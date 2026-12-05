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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

func countFor(t *testing.T, controller, result, statusClass string) float64 {
	t.Helper()
	return testutil.ToFloat64(haAPIRequests.WithLabelValues(controller, operationHealth, result, statusClass))
}

func TestOperationForRequest(t *testing.T) {
	tests := []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodGet, "/api/", operationHealth},
		{http.MethodGet, "/auth/login_flow", operationAuth},
		{http.MethodPost, "/api/onboarding/backup/upload", operationMigration},
		{http.MethodPost, "/api/onboarding/users", operationBootstrap},
		{http.MethodGet, "/api/onboarding", operationBootstrap},
		{http.MethodGet, "/api/backup/info", operationBackup},
		{http.MethodPost, "/api/services/homeassistant/reload_core_config", operationReload},
		{http.MethodPost, "/api/services/automation/reload", operationReload},
		{http.MethodPost, "/api/services/homeassistant/check_config", operationConfigValidate},
		{http.MethodPost, "/api/services/light/turn_on", operationServiceCall},
		{http.MethodPost, "/api/config/config_entries/flow", operationConfigFlow},
		{http.MethodGet, "/api/config/config_entries/entry", operationConfigRead},
		{http.MethodPost, "/api/config/config_entries/entry", operationConfigWrite},
		{http.MethodDelete, "/api/config/config_entries/entry/abc", operationConfigDelete},
		{http.MethodGet, "/api/config", operationConfigRead},
		{http.MethodPut, "/api/config/core", operationConfigWrite},
		{http.MethodDelete, "/api/config/automation/config/a", operationConfigDelete},
		{http.MethodPost, "/api/file_upload", operationFileUpload},
		{http.MethodGet, "/unknown", operationOther},
	}
	for _, test := range tests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			req, err := http.NewRequest(test.method, "http://example.invalid"+test.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := operationForRequest(req); got != test.want {
				t.Fatalf("operationForRequest() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestOperationForWebSocketMessage(t *testing.T) {
	tests := map[string]string{
		"backup/info":                  operationBackup,
		"config/area_registry/list":    operationRegistry,
		"config/label_registry/create": operationRegistry,
		"config/floor_registry/delete": operationRegistry,
		"auth/current_user":            operationAuth,
		"http/config":                  operationConfigRead,
		"lovelace/resources":           operationConfigRead,
		"lovelace/resources/create":    operationConfigWrite,
		"config/core/update":           operationConfigWrite,
		"config/entity_registry/list":  operationRegistry,
		"some/unknown/command":         operationWebSocket,
	}
	for message, want := range tests {
		if got := operationForWebSocketMessage(message); got != want {
			t.Fatalf("operationForWebSocketMessage(%q) = %q, want %q", message, got, want)
		}
	}
}

func TestStatusClassForCode(t *testing.T) {
	tests := map[int]string{
		200: statusClass2xx,
		204: statusClass2xx,
		301: statusClass3xx,
		401: statusClass4xx,
		404: statusClass4xx,
		500: statusClass5xx,
		503: statusClass5xx,
		0:   statusClassOther,
		199: statusClassOther,
		600: statusClassOther,
	}
	for code, want := range tests {
		if got := statusClassForCode(code); got != want {
			t.Fatalf("statusClassForCode(%d) = %q, want %q", code, got, want)
		}
	}
}

func TestClassifyTransportResult(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://example.invalid/api/", nil)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name       string
		ctx        context.Context
		resp       *http.Response
		err        error
		operation  string
		wantResult string
		wantClass  string
	}{
		{"success", context.Background(), &http.Response{StatusCode: 200}, nil, operationHealth, resultSuccess, statusClass2xx},
		{"redirect", context.Background(), &http.Response{StatusCode: 302}, nil, operationHealth, resultSuccess, statusClass3xx},
		{"unauthorized without token is healthy", context.Background(), &http.Response{StatusCode: 401}, nil, operationHealth, resultSuccess, statusClass4xx},
		{"unauthorized with token fails", context.Background(), &http.Response{StatusCode: 401}, nil, operationBootstrap, resultFailure, statusClass4xx},
		{"server error", context.Background(), &http.Response{StatusCode: 503}, nil, operationHealth, resultFailure, statusClass5xx},
		{"network failure", context.Background(), nil, errors.New("dial failed"), operationHealth, resultFailure, statusClassNetwork},
		{"timeout", context.Background(), nil, context.DeadlineExceeded, operationHealth, resultFailure, statusClassTimeout},
		{"client timeout cancellation race", deadlinePendingContext{Context: context.Background()}, nil, errors.New("net/http: request canceled"), operationHealth, resultFailure, statusClassTimeout},
		{"unrelated cancellation", context.Background(), nil, errors.New("net/http: request canceled"), operationHealth, resultFailure, statusClassNetwork},
		{"canceled", context.Background(), nil, context.Canceled, operationHealth, resultCanceled, statusClassOther},
		{"caller cancellation takes precedence", deadlinePendingContext{Context: canceled}, nil, errors.New("net/http: request canceled"), operationHealth, resultCanceled, statusClassOther},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotResult, gotClass := classifyTransportResult(test.ctx, req, test.resp, test.err, test.operation)
			if gotResult != test.wantResult || gotClass != test.wantClass {
				t.Fatalf("classifyTransportResult() = (%q, %q), want (%q, %q)",
					gotResult, gotClass, test.wantResult, test.wantClass)
			}
		})
	}
}

// Models the short interval when the client's legacy timer has fired but the
// request context's deadline timer has not yet published its error.
type deadlinePendingContext struct{ context.Context }

func (deadlinePendingContext) Deadline() (time.Time, bool) {
	return time.Now().Add(-time.Second), true
}

func TestHealthCheckUnauthorizedIsSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	ctx := WithController(context.Background(), "homeassistant")

	beforeSuccess := countFor(t, "homeassistant", resultSuccess, statusClass4xx)
	if err := client.CheckHealth(ctx); err != nil {
		t.Fatalf("unauthenticated 401 health probe must be healthy: %v", err)
	}
	if got := countFor(t, "homeassistant", resultSuccess, statusClass4xx); got != beforeSuccess+1 {
		t.Fatalf("expected one success observation, got %v -> %v", beforeSuccess, got)
	}

	beforeFailure := countFor(t, "homeassistant", resultFailure, statusClass4xx)
	if err := client.CheckHealthWithToken(ctx, "token"); err == nil {
		t.Fatal("a token-bearing 401 must fail")
	}
	if got := countFor(t, "homeassistant", resultFailure, statusClass4xx); got != beforeFailure+1 {
		t.Fatalf("expected one failure observation, got %v -> %v", beforeFailure, got)
	}
}

func TestUnknownControllerFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	before := countFor(t, unknownController, resultSuccess, statusClass2xx)
	if err := client.CheckHealth(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := countFor(t, unknownController, resultSuccess, statusClass2xx); got != before+1 {
		t.Fatalf("calls without a controller context must use %q: %v -> %v", unknownController, before, got)
	}
}

func TestControllerContextIsNormalized(t *testing.T) {
	ctx := WithController(context.Background(), "HomeAssistantAutomation")
	if got := ControllerFromContext(ctx); got != "homeassistantautomation" {
		t.Fatalf("ControllerFromContext() = %q, want lowercase controller", got)
	}
	ctx = WithController(context.Background(), "not-a-controller")
	if got := ControllerFromContext(ctx); got != unknownController {
		t.Fatalf("unknown controller must fall back to %q, got %q", unknownController, got)
	}
	if got := ControllerFromContext(nil); got != unknownController { //nolint:staticcheck // nil is part of the defensive contract.
		t.Fatalf("nil context must fall back to %q, got %q", unknownController, got)
	}
}

func TestTimeoutClassification(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1 * time.Second)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewClient(server.URL).WithTimeout(100 * time.Millisecond)
	ctx := WithController(context.Background(), "homeassistant")
	before := countFor(t, "homeassistant", resultFailure, statusClassTimeout)
	if err := client.CheckHealth(ctx); err == nil {
		t.Fatal("expected a timeout")
	}
	if got := countFor(t, "homeassistant", resultFailure, statusClassTimeout); got != before+1 {
		t.Fatalf("expected one timeout observation, got %v -> %v", before, got)
	}
}

func TestHAAPIClientMetricContract(t *testing.T) {
	observeHAAPI("homeassistant", operationHealth, resultSuccess, statusClass2xx, 10*time.Millisecond)

	families, err := crmetrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	contract := map[string][]string{
		haAPIRequestsMetricName:        {metricLabelController, metricLabelOperation, metricLabelResult, metricLabelStatusClass},
		haAPIRequestDurationMetricName: {metricLabelController, metricLabelOperation},
	}
	for name, expectedLabels := range contract {
		var family *dto.MetricFamily
		for _, candidate := range families {
			if candidate.GetName() == name {
				family = candidate
				break
			}
		}
		if family == nil {
			t.Fatalf("metric %s not registered", name)
		}
		for _, metric := range family.GetMetric() {
			labels := map[string]bool{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = true
			}
			if len(labels) != len(expectedLabels) {
				t.Fatalf("%s has labels %v, want %v", name, labels, expectedLabels)
			}
			for _, expected := range expectedLabels {
				if !labels[expected] {
					t.Fatalf("%s is missing label %q", name, expected)
				}
			}
			for _, forbidden := range []string{"uid", "url", "host", "path", "error", "message", "pod", "instance", "replica"} {
				if labels[forbidden] {
					t.Fatalf("%s must not use forbidden label %q", name, forbidden)
				}
			}
		}
	}
}

func TestClosedValueDomains(t *testing.T) {
	check := func(name string, values []string, want int) {
		t.Helper()
		if len(values) != want {
			t.Fatalf("%s has %d values, want %d", name, len(values), want)
		}
		seen := map[string]bool{}
		for _, value := range values {
			if value == "" || seen[value] {
				t.Fatalf("%s contains an empty or duplicate value %q", name, value)
			}
			seen[value] = true
		}
	}
	check("operation", operationValues, 16)
	check("result", resultValues, 3)
	check("status class", statusClassValues, 7)
}

func TestClassifyWebSocketResult(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantResult string
		wantClass  string
	}{
		{"success", nil, resultSuccess, statusClassOther},
		{"canceled", context.Canceled, resultCanceled, statusClassOther},
		{"timeout", context.DeadlineExceeded, resultFailure, statusClassTimeout},
		{"rejected token", &Error{Type: ErrorTypeAuth, Message: "auth failed"}, resultFailure, statusClassOther},
		{"auth transport", &Error{Type: ErrorTypeAuth, Message: "failed to send", Err: errors.New("write failed")}, resultFailure, statusClassNetwork},
		{"banned", &Error{Type: ErrorTypeBanned, StatusCode: http.StatusForbidden}, resultFailure, statusClass4xx},
		{"unexpected message", &Error{Type: ErrorTypeHTTP, Message: "unexpected message type"}, resultFailure, statusClassOther},
		{"dial error", &Error{Type: ErrorTypeHTTP, Message: "failed to connect", Err: errors.New("dial failed")}, resultFailure, statusClassNetwork},
		{"generic error", errors.New("boom"), resultFailure, statusClassNetwork},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotResult, gotClass := classifyWebSocketResult(context.Background(), test.err)
			if gotResult != test.wantResult || gotClass != test.wantClass {
				t.Fatalf("classifyWebSocketResult() = (%q, %q), want (%q, %q)",
					gotResult, gotClass, test.wantResult, test.wantClass)
			}
		})
	}
}
