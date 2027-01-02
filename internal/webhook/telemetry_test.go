package webhook_test

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
)

func installWebhookTraceRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		_ = provider.Shutdown(context.Background())
	})
	return recorder
}

type fakeValidator struct {
	deny bool
}

func (v fakeValidator) ValidateCreate(context.Context, *hav1.HomeAssistant) (admission.Warnings, error) {
	if v.deny {
		return nil, errors.New("rejected home payload secret-value")
	}
	return nil, nil
}
func (v fakeValidator) ValidateUpdate(context.Context, *hav1.HomeAssistant, *hav1.HomeAssistant) (admission.Warnings, error) {
	return nil, nil
}
func (v fakeValidator) ValidateDelete(context.Context, *hav1.HomeAssistant) (admission.Warnings, error) {
	return nil, nil
}

type fakeHandler struct {
	allow       bool
	contextSeen *bool
}

func (h fakeHandler) Handle(ctx context.Context, _ admission.Request) admission.Response {
	if h.contextSeen != nil {
		*h.contextSeen = trace.SpanFromContext(ctx).SpanContext().IsValid()
	}
	if h.allow {
		return admission.Allowed("ok")
	}
	return admission.Denied("denied secret-value")
}

func webhookResultAttr(span sdktrace.ReadOnlySpan, key string) string {
	for _, attr := range span.Attributes() {
		if string(attr.Key) == key {
			return attr.Value.AsString()
		}
	}
	return ""
}

func TestTracedValidatorDistinguishesAcceptedAndRejectedWithoutObjectData(t *testing.T) {
	recorder := installWebhookTraceRecorder(t)
	obj := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "private-home", Namespace: "home", UID: types.UID("home-uid")}}
	allowed := telemetry.NewTracedValidator("HomeAssistant", fakeValidator{})
	if _, err := allowed.ValidateCreate(context.Background(), obj); err != nil {
		t.Fatalf("allowed validator: %v", err)
	}
	denied := telemetry.NewTracedValidator("HomeAssistant", fakeValidator{deny: true})
	if _, err := denied.ValidateCreate(context.Background(), obj); err == nil {
		t.Fatal("expected rejection")
	}
	ended := recorder.Ended()
	if len(ended) != 2 {
		t.Fatalf("expected two spans, got %d", len(ended))
	}
	if webhookResultAttr(ended[0], "result") != telemetry.WebhookAccepted || webhookResultAttr(ended[1], "result") != telemetry.WebhookDenied {
		t.Fatalf("unexpected results: %q %q", webhookResultAttr(ended[0], "result"), webhookResultAttr(ended[1], "result"))
	}
	for _, span := range ended {
		for _, attr := range span.Attributes() {
			value := attr.Value.AsString()
			if value == "private-home" || value == "home-uid" || value == "secret-value" {
				t.Fatalf("object data leaked into span attribute %q=%q", attr.Key, value)
			}
		}
	}
}

func TestTracedAdmissionHandlerDistinguishesAllowAndDeny(t *testing.T) {
	recorder := installWebhookTraceRecorder(t)
	req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{Operation: admissionv1.Create}}
	seen := make([]bool, 2)
	for i, handler := range []admission.Handler{fakeHandler{allow: true, contextSeen: &seen[0]}, fakeHandler{allow: false, contextSeen: &seen[1]}} {
		wrapped := telemetry.NewTracedAdmissionHandler("migration-isolation", handler)
		_ = wrapped.Handle(context.Background(), req)
		if !seen[i] {
			t.Fatalf("handler %d did not receive active span context", i)
		}
	}
	ended := recorder.Ended()
	if len(ended) != 2 {
		t.Fatalf("expected two webhook spans, got %d", len(ended))
	}
	if webhookResultAttr(ended[0], "result") != telemetry.WebhookAccepted || webhookResultAttr(ended[1], "result") != telemetry.WebhookDenied {
		t.Fatal("admission allow and deny outcomes were not distinguished")
	}
}
