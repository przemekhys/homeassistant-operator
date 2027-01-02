package telemetry

import (
	"context"
	"errors"
	"net"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const instrumentationScope = "github.com/przemekhys/homeassistant-operator/internal/telemetry"

const (
	ResultSuccess                = "success"
	ResultWaiting                = "waiting"
	ResultError                  = "error"
	ReasonNone                   = "none"
	ReasonRequeue                = "requeue"
	ReasonCanceled               = "canceled"
	ReasonTimeout                = "timeout"
	ReasonError                  = "error"
	ReasonValidation             = "validation"
	WebhookAccepted              = "accepted"
	WebhookDenied                = "denied"
	MaxTraceAttributeValueLength = 512
)

func tracer() trace.Tracer { return otel.Tracer(instrumentationScope) }

// StartReconcile starts an independent root span for one reconcile pass. A
// parent from a previous attempt, a queue item, or an untrusted caller is not
// inherited across this boundary.
func StartReconcile(ctx context.Context, controller, resourceKind string) (context.Context, trace.Span) {
	ctx = trace.ContextWithSpanContext(ctx, trace.SpanContext{})
	return tracer().Start(ctx, "reconcile",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("controller", controller),
			attribute.String("resource.kind", resourceKind),
			attribute.String("stage", "reconcile"),
		),
	)
}

// ReconcileOutcome classifies a completed call without exposing its error text.
func ReconcileOutcome(waiting bool, err error) (string, string) {
	if err == nil {
		if waiting {
			return ResultWaiting, ReasonRequeue
		}
		return ResultSuccess, ReasonNone
	}
	return ResultError, errReason(err)
}

// EndReconcile records only safe, closed-domain attributes and never records
// raw error text. Cancellation is not reported as a failed export/status error.
func EndReconcile(span trace.Span, waiting bool, err error) {
	if span == nil {
		return
	}
	result, reason := ReconcileOutcome(waiting, err)
	span.SetAttributes(attribute.String("result", result), attribute.String("reason", reason))
	switch {
	case err == nil:
	case reason == ReasonCanceled:
		// A canceled operation is distinct from a real failure and may be normal
		// during shutdown or an explicit cancellation.
	default:
		span.SetStatus(codes.Error, reason)
	}
	span.End()
}

// StartOperation starts a child span for a meaningful operation. Callers pass
// only bounded names and safe attributes.
func StartOperation(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return tracer().Start(ctx, name, trace.WithSpanKind(trace.SpanKindInternal), trace.WithAttributes(attrs...))
}

// EndOperation classifies an operation. Waiting means a normal requeue/wait,
// not an error.
func EndOperation(span trace.Span, waiting bool, err error) {
	if span == nil {
		return
	}
	result, reason := ReconcileOutcome(waiting, err)
	span.SetAttributes(attribute.String("result", result), attribute.String("reason", reason))
	if err != nil && reason != ReasonCanceled {
		span.SetStatus(codes.Error, reason)
	}
	span.End()
}

// SetStage updates the current span's safe stage attribute.
func SetStage(ctx context.Context, stage string) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attribute.String("stage", boundedStage(stage)))
	}
}

// SetAttributes adds only caller-vetted bounded attributes to the current span.
func SetAttributes(ctx context.Context, attrs ...attribute.KeyValue) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attrs...)
	}
}

// StartWebhook starts a server span for an incoming admission request. It
// accepts an existing span context only when a trusted HTTP boundary already
// established it; raw HTTP headers are never parsed here.
func StartWebhook(ctx context.Context, webhookName, operation string) (context.Context, trace.Span) {
	return tracer().Start(ctx, "webhook.admission",
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(
			attribute.String("webhook.name", boundedStage(webhookName)),
			attribute.String("operation", webhookOperation(operation)),
			attribute.String("stage", "admission"),
		),
	)
}

// EndWebhook records the admission result without object data or error text.
func EndWebhook(span trace.Span, allowed bool) {
	if span == nil {
		return
	}
	if allowed {
		span.SetAttributes(attribute.String("result", WebhookAccepted), attribute.String("reason", ReasonNone))
	} else {
		span.SetAttributes(attribute.String("result", WebhookDenied), attribute.String("reason", ReasonValidation))
	}
	span.End()
}

func webhookOperation(operation string) string {
	switch strings.ToLower(strings.TrimSpace(operation)) {
	case "create":
		return "create"
	case "update":
		return "update"
	case "delete":
		return "delete"
	case "connect":
		return "connect"
	default:
		return "other"
	}
}

func boundedStage(stage string) string {
	if len(stage) > MaxTraceAttributeValueLength {
		return stage[:MaxTraceAttributeValueLength]
	}
	return stage
}

func errReason(err error) string {
	if errors.Is(err, context.Canceled) {
		return ReasonCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ReasonTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ReasonTimeout
	}
	return ReasonError
}
