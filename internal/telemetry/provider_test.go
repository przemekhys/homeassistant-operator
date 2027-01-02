package telemetry

import (
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestDisabledProviderInstallsNoExporter(t *testing.T) {
	p, err := NewProvider(context.Background(), DefaultConfig(), ResourceConfig{}, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	if p.Enabled() || p.TracerProvider() != nil {
		t.Fatal("disabled provider must not instantiate an exporter")
	}
	if err := p.Shutdown(); err != nil {
		t.Fatal(err)
	}
}

func TestProviderRejectsBadCAAndAuthWithoutLeakingValues(t *testing.T) {
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(ca, []byte("not-a-certificate-secret-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	auth := filepath.Join(dir, "auth")
	if err := os.WriteFile(auth, []byte("Bearer super-secret-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Protocol = ProtocolHTTPProtobuf
	cfg.Endpoint = "https://collector.example/v1/traces"
	cfg.TLSCAFile = ca
	cfg.AuthHeaderFile = auth
	_, err := NewProvider(context.Background(), cfg, ResourceConfig{}, logr.Discard())
	if err == nil {
		t.Fatal("expected invalid CA error")
	}
	if strings.Contains(err.Error(), "super-secret-value") || strings.Contains(err.Error(), "not-a-certificate-secret-value") {
		t.Fatalf("error leaked file contents: %v", err)
	}
}

func TestProviderExportsHTTPWithTLSAndAuthorization(t *testing.T) {
	received := make(chan *coltracepb.ExportTraceServiceRequest, 1)
	var mu sync.Mutex
	var auth string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req coltracepb.ExportTraceServiceRequest
		if len(body) > 0 && proto.Unmarshal(body, &req) == nil {
			select {
			case received <- &req:
			default:
			}
		}
		mu.Lock()
		auth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	server.StartTLS()
	defer server.Close()

	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.crt")
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	authFile := filepath.Join(dir, "authorization")
	if err := os.WriteFile(authFile, []byte("Bearer test-headers-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Protocol = ProtocolHTTPProtobuf
	cfg.Endpoint = server.URL + "/v1/traces"
	cfg.TLSCAFile = caFile
	cfg.AuthHeaderFile = authFile
	cfg.SamplerRatio = 1
	cfg.BatchTimeout = 10 * time.Millisecond

	p, err := NewProvider(context.Background(), cfg, ResourceConfig{
		ServiceName: "homeassistant-operator", ServiceVersion: "test-version", InstanceID: "pod-a",
	}, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(p.TracerProvider())
	defer otel.SetTracerProvider(previous)
	ctx, span := StartReconcile(context.Background(), "HomeAssistant", "HomeAssistant")
	_, child := StartOperation(ctx, "ha.rest", attribute.String("operation", "health"))
	EndOperation(child, false, errors.New("secret token should never appear"))
	EndReconcile(span, false, nil)
	if err := p.Shutdown(); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-received:
		if len(req.ResourceSpans) == 0 {
			t.Fatal("missing resource spans")
		}
		attrs := req.ResourceSpans[0].Resource.Attributes
		foundService, foundInstance := false, false
		for _, a := range attrs {
			if a.Key == "service.name" && a.Value.GetStringValue() == "homeassistant-operator" {
				foundService = true
			}
			if a.Key == "service.instance.id" && a.Value.GetStringValue() == "pod-a" {
				foundInstance = true
			}
		}
		if !foundService || !foundInstance {
			t.Fatalf("resource attributes missing: %v", attrs)
		}
		if len(req.ResourceSpans[0].ScopeSpans) == 0 || len(req.ResourceSpans[0].ScopeSpans[0].Spans) < 2 {
			t.Fatal("expected root and child spans")
		}
		for _, exportedSpan := range req.ResourceSpans[0].ScopeSpans[0].Spans {
			for _, attr := range exportedSpan.Attributes {
				if strings.Contains(attr.Value.GetStringValue(), "secret token") {
					t.Fatal("raw error leaked into span attributes")
				}
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("collector did not receive traces before bound shutdown")
	}
	mu.Lock()
	gotAuth := auth
	mu.Unlock()
	if gotAuth != "Bearer test-headers-value" {
		t.Fatalf("collector did not receive Authorization header, got %q", gotAuth)
	}
}

func TestProviderGRPCDoesNotBlockProducerOrShutdownWhenUnavailable(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Protocol = ProtocolGRPC
	cfg.Endpoint = "https://127.0.0.1:1"
	cfg.SamplerRatio = 1
	cfg.MaxQueueSize = 10
	cfg.MaxExportBatch = 5
	cfg.BatchTimeout = 10 * time.Millisecond
	cfg.ExportTimeout = 50 * time.Millisecond
	cfg.ShutdownTimeout = 100 * time.Millisecond

	start := time.Now()
	p, err := NewProvider(context.Background(), cfg, ResourceConfig{ServiceName: "operator", InstanceID: "replica-1"}, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	if !p.Enabled() {
		t.Fatal("gRPC provider should be enabled")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("provider creation blocked on unavailable collector for %s", elapsed)
	}
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(p.TracerProvider())
	defer otel.SetTracerProvider(previous)

	producerStart := time.Now()
	for i := 0; i < 1000; i++ {
		_, span := StartReconcile(context.Background(), "HomeAssistant", "HomeAssistant")
		EndReconcile(span, false, nil)
	}
	if elapsed := time.Since(producerStart); elapsed > 2*time.Second {
		t.Fatalf("filled trace queue blocked reconcile producer for %s", elapsed)
	}
	shutdownStart := time.Now()
	_ = p.Shutdown()
	if elapsed := time.Since(shutdownStart); elapsed > 2*time.Second {
		t.Fatalf("shutdown exceeded its bounded context: %s", elapsed)
	}
}

func TestConfigFromEnvIgnoresUnrelatedOTELVariables(t *testing.T) {
	env := map[string]string{
		"OTEL_TRACES_SAMPLER":         "always_on",
		"OTEL_SERVICE_NAME":           "wrong-name",
		"OTEL_EXPORTER_OTLP_ENDPOINT": "https://wrong.example:4317",
	}
	cfg, err := ConfigFromEnv(func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled || cfg.SamplerRatio != defaultSamplerRatio || cfg.Endpoint != "" {
		t.Fatalf("unrelated OTEL_* variables changed operator config: %+v", cfg)
	}
}

func TestTransportNeverInjectsTraceHeaders(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(previous)

	var seenHeader string
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seenHeader = req.Header.Get("traceparent")
		return &http.Response{StatusCode: 200, Body: http.NoBody, Header: make(http.Header)}, nil
	})
	transport := NewTransport(rt, "kubernetes.api", func(*http.Request) []attribute.KeyValue {
		return []attribute.KeyValue{attribute.String("operation", "get")}
	})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://kubernetes.example/api/v1", nil)
	parentCtx, parent := StartOperation(context.Background(), "parent")
	req = req.WithContext(parentCtx)
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	EndOperation(parent, false, nil)
	if seenHeader != "" {
		t.Fatalf("unexpected outgoing trace header %q", seenHeader)
	}
	if len(recorder.Ended()) != 2 {
		t.Fatalf("expected parent and local operation spans, got %d", len(recorder.Ended()))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestOutcomeClassificationAndBoundLimits(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(recorder),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithRawSpanLimits(sdktrace.SpanLimits{
			AttributeValueLengthLimit: MaxTraceAttributeValueLength,
			AttributeCountLimit:       64,
			EventCountLimit:           8,
		}),
	)
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(previous)

	ctx, span := StartReconcile(context.Background(), "HomeAssistant", "HomeAssistant")
	EndReconcile(span, false, context.Canceled)
	_, span2 := StartReconcile(context.Background(), "HomeAssistant", "HomeAssistant")
	EndReconcile(span2, true, nil)
	ctx3, span3 := StartReconcile(context.Background(), "HomeAssistant", "HomeAssistant")
	SetAttributes(ctx3, attribute.String("huge", strings.Repeat("x", 2000)))
	EndReconcile(span3, false, context.DeadlineExceeded)
	_ = ctx
	ended := recorder.Ended()
	if len(ended) != 3 {
		t.Fatalf("expected 3 spans, got %d", len(ended))
	}
	if got := spanAttr(ended[0], "result"); got != ResultError {
		t.Fatalf("canceled result = %q", got)
	}
	if got := spanAttr(ended[0], "reason"); got != ReasonCanceled {
		t.Fatalf("canceled reason = %q", got)
	}
	if ended[0].Status().Code == codes.Error {
		t.Fatal("cancellation must not be marked as an error span")
	}
	if got := spanAttr(ended[1], "result"); got != ResultWaiting {
		t.Fatalf("waiting result = %q", got)
	}
	if ended[1].Status().Code == codes.Error {
		t.Fatal("waiting must not be marked as an error span")
	}
	if got := spanAttr(ended[2], "reason"); got != ReasonTimeout {
		t.Fatalf("timeout reason = %q", got)
	}
	for _, a := range ended[2].Attributes() {
		if a.Key == "huge" && len(a.Value.AsString()) >= 2000 {
			t.Fatal("attribute length was not bounded")
		}
	}
}

func TestWebhookRecordsAcceptedAndDeniedWithoutObjectData(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(previous)

	_, accepted := StartWebhook(context.Background(), "HomeAssistant", "create")
	EndWebhook(accepted, true)
	_, denied := StartWebhook(context.Background(), "HomeAssistant", "update")
	EndWebhook(denied, false)
	ended := recorder.Ended()
	if len(ended) != 2 {
		t.Fatalf("expected 2 spans, got %d", len(ended))
	}
	if spanAttr(ended[0], "result") != WebhookAccepted || spanAttr(ended[1], "result") != WebhookDenied {
		t.Fatalf("unexpected webhook results: %v %v", spanAttr(ended[0], "result"), spanAttr(ended[1], "result"))
	}
}

func spanAttr(span sdktrace.ReadOnlySpan, key string) string {
	for _, a := range span.Attributes() {
		if string(a.Key) == key {
			return a.Value.AsString()
		}
	}
	return ""
}

// Ensure trace IDs are unique and the span context is usable by logging.
func TestStartReconcileCreatesIndependentRoot(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(previous)

	parentCtx, parent := StartOperation(context.Background(), "parent")
	rootCtx, root := StartReconcile(parentCtx, "HomeAssistant", "HomeAssistant")
	if !trace.SpanFromContext(rootCtx).SpanContext().IsValid() {
		t.Fatal("root span context invalid")
	}
	if trace.SpanContextFromContext(rootCtx).TraceID() == parent.SpanContext().TraceID() {
		t.Fatal("reconcile must not inherit parent trace")
	}
	EndOperation(parent, false, nil)
	EndReconcile(root, false, nil)
}
