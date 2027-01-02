package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-logr/logr"
	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func installTraceRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(recorder),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		_ = provider.Shutdown(context.Background())
	})
	return recorder
}

func traceAttr(span sdktrace.ReadOnlySpan, key string) string {
	for _, attr := range span.Attributes() {
		if string(attr.Key) == key {
			return attr.Value.AsString()
		}
	}
	return ""
}

func TestReconcileWrapperCreatesIndependentRootAndOutcome(t *testing.T) {
	recorder := installTraceRecorder(t)
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	client := fake.NewClientBuilder().WithScheme(scheme).Build()
	reconciler := &HomeAssistantAreaReconciler{Client: client, Scheme: scheme}

	parentCtx, parent := telemetry.StartOperation(context.Background(), "unrelated.parent")
	result, err := reconciler.Reconcile(parentCtx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "default", Name: "missing"}})
	if err != nil || result.Requeue || result.RequeueAfter > 0 {
		t.Fatalf("missing resource must be a clean success, got result=%+v err=%v", result, err)
	}
	telemetry.EndOperation(parent, false, nil)

	var reconcileSpan sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == "reconcile" {
			reconcileSpan = span
		}
	}
	if reconcileSpan == nil {
		t.Fatal("reconcile root span was not recorded")
	}
	if reconcileSpan.SpanContext().TraceID() == parent.SpanContext().TraceID() {
		t.Fatal("a reconcile must not be a child of the caller's unrelated trace")
	}
	if got := traceAttr(reconcileSpan, "controller"); got != "HomeAssistantArea" {
		t.Fatalf("controller attribute = %q", got)
	}
	if got := traceAttr(reconcileSpan, "resource.kind"); got != "HomeAssistantArea" {
		t.Fatalf("resource.kind attribute = %q", got)
	}
	if got := traceAttr(reconcileSpan, "result"); got != telemetry.ResultSuccess {
		t.Fatalf("result attribute = %q", got)
	}
}

func TestTraceResultStepClassifiesWaitingTimeoutAndError(t *testing.T) {
	recorder := installTraceRecorder(t)
	ctx, root := telemetry.StartReconcile(context.Background(), "Example", "Example")
	_, err := traceResultStep(ctx, "step.waiting", "waiting_stage", func(context.Context) (ctrl.Result, error) {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = traceErrorStep(ctx, "step.timeout", "timeout_stage", func(context.Context) error {
		return context.DeadlineExceeded
	})
	_ = traceErrorStep(ctx, "step.error", "error_stage", func(context.Context) error {
		return errors.New("secret-token-must-not-be-recorded")
	})
	telemetry.EndReconcile(root, false, nil)

	byName := map[string]sdktrace.ReadOnlySpan{}
	for _, span := range recorder.Ended() {
		byName[span.Name()] = span
	}
	if got := traceAttr(byName["step.waiting"], "result"); got != telemetry.ResultWaiting {
		t.Fatalf("waiting result = %q", got)
	}
	if byName["step.waiting"].Status().Code.String() == "Error" {
		t.Fatal("waiting must not have error status")
	}
	if got := traceAttr(byName["step.timeout"], "reason"); got != telemetry.ReasonTimeout {
		t.Fatalf("timeout reason = %q", got)
	}
	if got := traceAttr(byName["step.error"], "reason"); got != telemetry.ReasonError {
		t.Fatalf("error reason = %q", got)
	}
	for _, span := range recorder.Ended() {
		for _, attr := range span.Attributes() {
			if attr.Value.AsString() == "secret-token-must-not-be-recorded" {
				t.Fatal("raw error text leaked into a span")
			}
		}
	}
}

type capturingSink struct {
	values *[]any
}

func newCapturingSink() *capturingSink {
	values := []any{}
	return &capturingSink{values: &values}
}

func (s *capturingSink) Init(logr.RuntimeInfo) {}
func (s *capturingSink) Enabled(int) bool      { return true }
func (s *capturingSink) Info(_ int, _ string, kv ...any) {
	*s.values = append(*s.values, kv...)
}
func (s *capturingSink) Error(_ error, _ string, kv ...any) {
	*s.values = append(*s.values, kv...)
}
func (s *capturingSink) WithValues(kv ...any) logr.LogSink {
	copy := *s
	*s.values = append(*s.values, kv...)
	return &copy
}
func (s *capturingSink) WithName(string) logr.LogSink { return s }

func TestReconcileLoggerAddsActiveTraceIDsAndOperationID(t *testing.T) {
	installTraceRecorder(t)
	sink := newCapturingSink()
	baseCtx := logf.IntoContext(context.Background(), logr.New(sink))
	ctx, span := telemetry.StartReconcile(baseCtx, "HomeAssistant", "HomeAssistant")
	ctx, log := reconcileLogger(ctx, "HomeAssistant", "HomeAssistant", reconcile.Request{Namespace: "home", Name: "instance"})
	spanContext := trace.SpanContextFromContext(ctx)
	if !spanContext.IsValid() {
		t.Fatal("active span missing from logger context")
	}
	ctx, log = withOperationID(ctx, "operation-123")
	log.Info("reconciled")
	telemetry.EndReconcile(span, false, nil)

	values := *sink.values
	if !containsLogValue(values, "trace_id") || !containsLogValue(values, spanContext.TraceID().String()) {
		t.Fatalf("trace_id not attached to active span log: %v", values)
	}
	if !containsLogValue(values, "span_id") || !containsLogValue(values, spanContext.SpanID().String()) {
		t.Fatalf("span_id not attached to active span log: %v", values)
	}
	if !containsLogValue(values, "operation_id") || !containsLogValue(values, "operation-123") {
		t.Fatalf("durable operation_id missing: %v", values)
	}
	if !containsLogValue(values, "controller") || !containsLogValue(values, "HomeAssistant") {
		t.Fatalf("controller context missing: %v", values)
	}
	_ = ctx
}

func TestLoggingWithoutActiveSpanHasNoFakeTraceFields(t *testing.T) {
	sink := newCapturingSink()
	baseCtx := logf.IntoContext(context.Background(), logr.New(sink))
	_, log := reconcileLogger(baseCtx, "HomeAssistant", "HomeAssistant", reconcile.Request{})
	log.Info("outside span")
	if containsLogValue(*sink.values, "trace_id") || containsLogValue(*sink.values, "span_id") {
		t.Fatalf("fabricated trace IDs: %v", *sink.values)
	}
}

func containsLogValue(values []any, want any) bool {
	for _, value := range values {
		if s, ok := value.(string); ok {
			if expected, ok := want.(string); ok && s == expected {
				return true
			}
		}
	}
	return false
}
