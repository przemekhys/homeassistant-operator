package haclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func installHATraceRecorder(t *testing.T) *tracetest.SpanRecorder {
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

func haTraceAttr(span sdktrace.ReadOnlySpan, key string) string {
	for _, attr := range span.Attributes() {
		if string(attr.Key) == key {
			return attr.Value.AsString()
		}
	}
	return ""
}

func TestHARESTTraceKeepsContextLocallyAndNeverSendsTraceHeaders(t *testing.T) {
	recorder := installHATraceRecorder(t)
	var gotTraceparent, gotTracestate, gotBaggage string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("traceparent")
		gotTracestate = r.Header.Get("tracestate")
		gotBaggage = r.Header.Get("baggage")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	if err := client.CheckHealth(context.Background()); err != nil {
		t.Fatalf("health: %v", err)
	}
	if gotTraceparent != "" || gotTracestate != "" || gotBaggage != "" {
		t.Fatalf("trace headers leaked to HA: traceparent=%q tracestate=%q baggage=%q", gotTraceparent, gotTracestate, gotBaggage)
	}
	ended := recorder.Ended()
	if len(ended) == 0 {
		t.Fatal("HA REST call produced no local span")
	}
	var span sdktrace.ReadOnlySpan
	for _, candidate := range ended {
		if candidate.Name() == "ha.rest" {
			span = candidate
			break
		}
	}
	if span == nil {
		t.Fatalf("ha.rest span missing from %d spans", len(ended))
	}
	if haTraceAttr(span, "operation") != operationHealth {
		t.Fatalf("operation = %q", haTraceAttr(span, "operation"))
	}
	if haTraceAttr(span, "result") != "success" {
		t.Fatalf("result = %q", haTraceAttr(span, "result"))
	}
}

func TestHARESTTraceClassifiesCancellation(t *testing.T) {
	recorder := installHATraceRecorder(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	client := NewClient(server.URL).WithTimeout(time.Second)
	if err := client.CheckHealth(ctx); err == nil {
		t.Fatal("expected canceled request error")
	}
	var found bool
	for _, span := range recorder.Ended() {
		if span.Name() == "ha.rest" && haTraceAttr(span, "reason") == "canceled" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cancellation reason missing from spans: %v", recorder.Ended())
	}
}

func TestHAWebSocketTraceUsesLocalContextAndClassifiesCancellation(t *testing.T) {
	recorder := installHATraceRecorder(t)
	client := NewClient("http://127.0.0.1:1").WithTimeout(100 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.SendWebSocketCommand(ctx, "test-token", "config/get", map[string]interface{}{"path": "secret"})
	if err == nil {
		t.Fatal("expected canceled websocket call error")
	}
	var found bool
	for _, span := range recorder.Ended() {
		if span.Name() == "ha.websocket" && haTraceAttr(span, "reason") == "canceled" {
			found = true
		}
		for _, attr := range span.Attributes() {
			if attr.Value.AsString() == "secret" {
				t.Fatal("websocket payload leaked into trace attribute")
			}
		}
	}
	if !found {
		t.Fatalf("websocket cancellation span missing: %v", recorder.Ended())
	}
}
