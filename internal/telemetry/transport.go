package telemetry

import (
	"net/http"

	"go.opentelemetry.io/otel/attribute"
)

// Transport wraps an HTTP round tripper with a local span. It deliberately
// does not inject trace headers or use global automatic HTTP propagation.
type Transport struct {
	base  http.RoundTripper
	name  string
	attrs func(*http.Request) []attribute.KeyValue
}

// NewTransport wraps base with a local operation span for a bounded operation name.
func NewTransport(base http.RoundTripper, name string, attrs func(*http.Request) []attribute.KeyValue) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &Transport{base: base, name: name, attrs: attrs}
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	var attrs []attribute.KeyValue
	if t.attrs != nil {
		attrs = t.attrs(req)
	}
	ctx, span := StartOperation(req.Context(), t.name, attrs...)
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	EndOperation(span, false, err)
	return resp, err
}
