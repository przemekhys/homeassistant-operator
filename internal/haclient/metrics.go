/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package haclient

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

const (
	haAPIRequestsMetricName        = "homeassistant_operator_ha_api_requests_total"
	haAPIRequestDurationMetricName = "homeassistant_operator_ha_api_request_duration_seconds"
)

var (
	haAPIRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: haAPIRequestsMetricName,
			Help: "Total Home Assistant API and WebSocket calls by controller, operation, result and status class.",
		},
		[]string{metricLabelController, metricLabelOperation, metricLabelResult, metricLabelStatusClass},
	)
	haAPIRequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    haAPIRequestDurationMetricName,
			Help:    "Duration of Home Assistant API and WebSocket calls in seconds.",
			Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
		},
		[]string{metricLabelController, metricLabelOperation},
	)
)

func init() {
	crmetrics.Registry.MustRegister(haAPIRequests, haAPIRequestDuration)
}

// instrumentTransport wraps a RoundTripper so every HTTP call is classified
// without changing any call site.
func instrumentTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &instrumentedTransport{base: base}
}

type instrumentedTransport struct {
	base http.RoundTripper
}

func (t *instrumentedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	operation := operationForRequest(req)
	ctx, span := telemetry.StartOperation(req.Context(), "ha.rest", attribute.String("operation", operation))
	// The extended context is local only: no traceparent or tracestate header
	// is added to the outgoing Home Assistant request.
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	result, statusClass := classifyTransportResult(ctx, req, resp, err, operation)
	spanErr := err
	if spanErr == nil && result != resultSuccess {
		spanErr = errors.New("remote request failed")
	}
	telemetry.EndOperation(span, false, spanErr)
	observeHAAPI(ControllerFromContext(ctx), operation, result, statusClass, time.Since(start))
	return resp, err
}

func observeHAAPI(controller, operation, result, statusClass string, duration time.Duration) {
	haAPIRequests.WithLabelValues(controller, operation, result, statusClass).Inc()
	haAPIRequestDuration.WithLabelValues(controller, operation).Observe(duration.Seconds())
}

func observeWebSocketOperation(ctx context.Context, operation string, start time.Time, err error) {
	result, statusClass := classifyWebSocketResult(ctx, err)
	observeHAAPI(ControllerFromContext(ctx), operation, result, statusClass, time.Since(start))
}

func classifyWebSocketResult(ctx context.Context, err error) (string, string) {
	if err == nil {
		return resultSuccess, statusClassOther
	}
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return resultCanceled, statusClassOther
	}
	if errors.Is(err, context.DeadlineExceeded) ||
		(ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) ||
		isTimeout(err) {
		return resultFailure, statusClassTimeout
	}
	// Application-level WebSocket errors (rejected credentials, protocol
	// responses) are failures but not transport failures. Classifying them as
	// `network` would let a rejected token feed the API-failure alert.
	var haErr *Error
	if errors.As(err, &haErr) {
		switch haErr.Type {
		case ErrorTypeAuth, ErrorTypeLoginNoUser, ErrorTypeOnboardingDone,
			ErrorTypeInvalidResponse, ErrorTypeOutcomeUnknown:
			if haErr.Err != nil {
				return resultFailure, statusClassNetwork
			}
			return resultFailure, statusClassOther
		case ErrorTypeBanned:
			if haErr.StatusCode > 0 {
				return resultFailure, statusClassForCode(haErr.StatusCode)
			}
			return resultFailure, statusClass4xx
		case ErrorTypeHTTP:
			if haErr.StatusCode > 0 {
				return resultFailure, statusClassForCode(haErr.StatusCode)
			}
			if haErr.Err != nil {
				return resultFailure, statusClassNetwork
			}
			return resultFailure, statusClassOther
		}
	}
	return resultFailure, statusClassNetwork
}

func classifyTransportResult(
	ctx context.Context,
	req *http.Request,
	resp *http.Response,
	err error,
	operation string,
) (string, string) {
	if err != nil {
		if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
			return resultCanceled, statusClassOther
		}
		if errors.Is(err, context.DeadlineExceeded) ||
			(ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) ||
			isTimeout(err) {
			return resultFailure, statusClassTimeout
		}
		// http.Client uses both a context deadline and the legacy Request.Cancel
		// timer for wrapped transports. The legacy timer may fire first, returning
		// this error just before the context reports DeadlineExceeded.
		if ctx != nil && err.Error() == "net/http: request canceled" {
			if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
				return resultFailure, statusClassTimeout
			}
		}
		return resultFailure, statusClassNetwork
	}
	if resp == nil {
		return resultFailure, statusClassOther
	}

	statusClass := statusClassForCode(resp.StatusCode)
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		return resultSuccess, statusClass
	}
	// An unauthenticated health probe treats 401 as "HA is listening". The same
	// response to a token-bearing probe is a real authentication failure.
	if resp.StatusCode == http.StatusUnauthorized &&
		operation == operationHealth &&
		req != nil && req.Method == http.MethodGet && req.URL.Path == "/api/" &&
		req.Header.Get("Authorization") == "" {
		return resultSuccess, statusClass
	}
	return resultFailure, statusClass
}

func statusClassForCode(code int) string {
	switch {
	case code >= 200 && code < 300:
		return statusClass2xx
	case code >= 300 && code < 400:
		return statusClass3xx
	case code >= 400 && code < 500:
		return statusClass4xx
	case code >= 500 && code < 600:
		return statusClass5xx
	default:
		return statusClassOther
	}
}

func isTimeout(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// operationForRequest maps method and path to the closed operation domain. The
// ordering matters: migration before bootstrap, config_flow before config_*,
// and reload/config_validate before the generic service_call.
func operationForRequest(req *http.Request) string {
	if req == nil || req.URL == nil {
		return operationOther
	}
	path := req.URL.Path
	switch {
	case req.Method == http.MethodGet && path == "/api/":
		return operationHealth
	case strings.HasPrefix(path, "/auth/"):
		return operationAuth
	case strings.HasPrefix(path, "/api/onboarding/backup/"):
		return operationMigration
	case strings.HasPrefix(path, "/api/onboarding/"):
		return operationBootstrap
	case path == "/api/onboarding":
		return operationBootstrap
	case strings.HasPrefix(path, "/api/backup/"):
		return operationBackup
	case strings.HasPrefix(path, "/api/services/") && strings.Contains(path, "reload"):
		return operationReload
	case path == "/api/services/homeassistant/check_config":
		return operationConfigValidate
	case strings.HasPrefix(path, "/api/services/"):
		return operationServiceCall
	case strings.HasPrefix(path, "/api/config/config_entries/flow"):
		return operationConfigFlow
	case strings.HasPrefix(path, "/api/config/config_entries/"),
		strings.HasPrefix(path, "/api/config/"),
		path == "/api/config":
		return configOperationForMethod(req.Method)
	case path == "/api/file_upload":
		return operationFileUpload
	default:
		return operationOther
	}
}

func configOperationForMethod(method string) string {
	switch method {
	case http.MethodDelete:
		return operationConfigDelete
	case http.MethodGet, http.MethodHead:
		return operationConfigRead
	default:
		return operationConfigWrite
	}
}

// operationForWebSocketMessage maps a WebSocket command type to the same closed
// operation domain. Unknown commands stay "websocket", never the raw type.
func operationForWebSocketMessage(msgType string) string {
	switch {
	case strings.HasPrefix(msgType, "backup/"):
		return operationBackup
	case msgType == "config/area_registry",
		strings.HasPrefix(msgType, "config/area_registry/"),
		msgType == "config/label_registry",
		strings.HasPrefix(msgType, "config/label_registry/"),
		msgType == "config/floor_registry",
		strings.HasPrefix(msgType, "config/floor_registry/"),
		msgType == "config/entity_registry",
		strings.HasPrefix(msgType, "config/entity_registry/"),
		msgType == "config/device_registry",
		strings.HasPrefix(msgType, "config/device_registry/"):
		return operationRegistry
	case strings.HasPrefix(msgType, "auth/"):
		return operationAuth
	case strings.HasPrefix(msgType, "http/config"),
		strings.HasPrefix(msgType, "lovelace/"),
		strings.HasPrefix(msgType, "config/"):
		if websocketMessageWrites(msgType) {
			return operationConfigWrite
		}
		return operationConfigRead
	default:
		return operationWebSocket
	}
}

func websocketMessageWrites(msgType string) bool {
	return strings.Contains(msgType, "create") ||
		strings.Contains(msgType, "update") ||
		strings.Contains(msgType, "delete") ||
		strings.Contains(msgType, "save")
}
