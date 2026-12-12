//go:build observability_integration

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

package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/controller"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

const (
	automationController = "homeassistantautomation"
	apiRequestsMetric    = "homeassistant_operator_ha_api_requests_total"
)

// observedSeries is a metric series read back from the live registry, rendered
// as a Prometheus time series so promtool tests the labels the process emits.
type observedSeries struct {
	labels map[string]string
	value  float64
}

func (s observedSeries) prometheusSeries() string {
	keys := []string{"controller", "operation", "result", "status_class"}
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		if value, ok := s.labels[key]; ok {
			parts = append(parts, fmt.Sprintf("%s=%q", key, value))
		}
	}
	return fmt.Sprintf("%s{%s}", apiRequestsMetric, strings.Join(parts, ","))
}

func findSeries(t *testing.T, predicate func(map[string]string) bool) observedSeries {
	t.Helper()
	families, err := crmetrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != apiRequestsMetric {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if predicate(labels) {
				return observedSeries{labels: labels, value: metric.GetCounter().GetValue()}
			}
		}
	}
	t.Fatalf("series matching predicate not found in %s", apiRequestsMetric)
	return observedSeries{}
}

func TestFailureProducesLogMetricAndExactlyOneAlert(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"boom"}`))
	}))
	defer server.Close()

	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	generation := int64(2)
	automation := &hav1.HomeAssistantAutomation{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "kitchen",
			Namespace:  "default",
			Generation: generation,
			Finalizers: []string{"ha.homeassistant.io/automation-finalizer"},
		},
		Spec: hav1.HomeAssistantAutomationSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "ha"},
			Alias:            "Kitchen",
			ID:               "kitchen",
		},
	}
	homeAssistant := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "ha", Namespace: "default"},
	}
	token := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "ha-homeassistant-api-token", Namespace: "default"},
		Data:       map[string][]byte{"token": []byte("test-token")},
	}

	kube := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&hav1.HomeAssistantAutomation{}).
		WithObjects(automation, homeAssistant, token).
		Build()

	reconciler := &controller.HomeAssistantAutomationReconciler{
		Client: kube,
		Scheme: scheme,
		NewHAClient: func(string) *haclient.Client {
			return haclient.NewClient(server.URL)
		},
	}

	var logs bytes.Buffer
	ctx := logf.IntoContext(context.Background(), zap.New(zap.WriteTo(&logs)))
	ctx = haclient.WithController(ctx, automationController)
	request := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "default", Name: "kitchen"}}

	result, err := reconciler.Reconcile(ctx, request)
	if err == nil && result.RequeueAfter == 0 {
		t.Fatal("expected the failed HA call to requeue or error")
	}

	if !strings.Contains(logs.String(), "HomeAssistantAutomation") {
		t.Fatalf("structured log is missing the controller: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `"operation"`) || !strings.Contains(logs.String(), `"event"`) {
		t.Fatalf("structured log is missing operation/event: %s", logs.String())
	}
	if strings.Contains(logs.String(), "test-token") {
		t.Fatal("structured log leaked the API token")
	}

	failure := findSeries(t, func(labels map[string]string) bool {
		return labels["controller"] == automationController &&
			labels["result"] == "failure" && labels["status_class"] == "5xx"
	})
	if failure.value < 1 {
		t.Fatalf("failure metric was not incremented: %v", failure.value)
	}

	// Observe a real success series so the promtool fixture uses labels the
	// process actually emits for both sides of the ratio.
	successClient := haclient.NewClient(server.URL)
	if err := successClient.CheckHealth(ctx); err != nil {
		t.Fatal(err)
	}
	success := findSeries(t, func(labels map[string]string) bool {
		return labels["controller"] == automationController &&
			labels["result"] == "success" && labels["status_class"] == "2xx"
	})

	writeAndRunPromtool(t, failure, success)
}

func writeAndRunPromtool(t *testing.T, failure, success observedSeries) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rules, err := os.ReadFile(filepath.Join("..", "..", "config", "observability", "alerts.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alerts.yaml"), rules, 0o644); err != nil {
		t.Fatal(err)
	}

	successLabels := map[string]string{
		"controller":   success.labels["controller"],
		"operation":    success.labels["operation"],
		"result":       "success",
		"status_class": "2xx",
	}
	successSeries := observedSeries{labels: successLabels}

	summary := fmt.Sprintf("%s is failing to call Home Assistant", failure.labels["controller"])
	description := "More than half of Home Assistant API and command calls for this controller failed with 5xx, network or timeout for 10 minutes. Authentication-handshake samples are excluded so a successful handshake cannot mask a failed command. 4xx authentication and validation responses are deliberately excluded; inspect the API series by operation and status_class."

	test := map[string]any{
		"rule_files":          []string{"alerts.yaml"},
		"evaluation_interval": "1m",
		"tests": []any{
			map[string]any{
				"name":     "observed failure fires exactly one alert",
				"interval": "1m",
				"input_series": []any{
					map[string]any{"series": failure.prometheusSeries(), "values": "0+3x30"},
					map[string]any{"series": successSeries.prometheusSeries(), "values": "0+1x30"},
				},
				"alert_rule_test": []any{
					map[string]any{
						"eval_time":  "20m",
						"alertname":  "HomeAssistantOperatorHomeAssistantAPIFailing",
						"exp_alerts": []any{expectedAlert(failure.labels["controller"], summary, description)},
					},
				},
			},
			map[string]any{
				"name":     "observed recovery clears the alert",
				"interval": "1m",
				"input_series": []any{
					map[string]any{"series": failure.prometheusSeries(), "values": "0+3x30 90x10"},
					map[string]any{"series": successSeries.prometheusSeries(), "values": "0+1x40"},
				},
				"alert_rule_test": []any{
					map[string]any{
						"eval_time":  "30m",
						"alertname":  "HomeAssistantOperatorHomeAssistantAPIFailing",
						"exp_alerts": []any{expectedAlert(failure.labels["controller"], summary, description)},
					},
					map[string]any{
						"eval_time":  "40m",
						"alertname":  "HomeAssistantOperatorHomeAssistantAPIFailing",
						"exp_alerts": []any{},
					},
				},
			},
		},
	}
	payload, err := json.Marshal(test)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.yaml"), payload, 0o644); err != nil {
		t.Fatal(err)
	}

	if promtool, err := exec.LookPath("promtool"); err == nil {
		run(t, dir, promtool, "test", "rules", "test.yaml")
		return
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal("promtool is not installed and docker is unavailable; cannot verify alert rules")
	}
	image := os.Getenv("PROMTOOL_IMAGE")
	if image == "" {
		image = "prom/prometheus:v3.5.0"
	}
	run(t, dir, docker, "run", "--rm", "-w", "/rules",
		"-v", dir+":/rules:ro", "--entrypoint", "promtool", image,
		"test", "rules", "test.yaml")
}

func expectedAlert(controllerName, summary, description string) map[string]any {
	return map[string]any{
		"exp_labels": map[string]string{
			"severity":   "warning",
			"category":   "ha-api-failing",
			"controller": controllerName,
		},
		"exp_annotations": map[string]string{
			"summary":     summary,
			"description": description,
		},
	}
}

func run(t *testing.T, dir, binary string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", binary, args, err, output)
	}
}
