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

package controller

import (
	"errors"
	"fmt"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	ctrl "sigs.k8s.io/controller-runtime"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

func findMetricFamily(t *testing.T, name string) *dto.MetricFamily {
	t.Helper()
	families, err := crmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() == name {
			return family
		}
	}
	return nil
}

func metricLabelNames(metric *dto.Metric) map[string]bool {
	names := map[string]bool{}
	for _, label := range metric.GetLabel() {
		names[label.GetName()] = true
	}
	return names
}

func TestReconcileMetricContract(t *testing.T) {
	reconcileTotal.WithLabelValues(controllerNameHomeAssistant, reconcileResultSuccess).Inc()
	reconcileTotal.WithLabelValues(controllerNameHomeAssistant, reconcileResultError).Inc()
	reconcileDuration.WithLabelValues(controllerNameHomeAssistant).Observe(0.25)

	totalFamily := findMetricFamily(t, reconcileTotalMetricName)
	if totalFamily == nil {
		t.Fatalf("metric %s not registered", reconcileTotalMetricName)
	}
	if totalFamily.GetType() != dto.MetricType_COUNTER {
		t.Fatalf("%s must be a counter, got %s", reconcileTotalMetricName, totalFamily.GetType())
	}
	for _, metric := range totalFamily.GetMetric() {
		labels := metricLabelNames(metric)
		if len(labels) != 2 || !labels["controller"] || !labels["result"] {
			t.Fatalf("unexpected labels on %s: %v", reconcileTotalMetricName, labels)
		}
	}
	allowedResults := map[string]bool{}
	for _, value := range reconcileResultValues {
		allowedResults[value] = true
	}
	for _, metric := range totalFamily.GetMetric() {
		for _, label := range metric.GetLabel() {
			if label.GetName() == "result" && !allowedResults[label.GetValue()] {
				t.Fatalf("result %q is outside the closed domain", label.GetValue())
			}
		}
	}

	durationFamily := findMetricFamily(t, reconcileDurationMetricName)
	if durationFamily == nil {
		t.Fatalf("metric %s not registered", reconcileDurationMetricName)
	}
	if durationFamily.GetType() != dto.MetricType_HISTOGRAM {
		t.Fatalf("%s must be a histogram, got %s", reconcileDurationMetricName, durationFamily.GetType())
	}
	for _, metric := range durationFamily.GetMetric() {
		labels := metricLabelNames(metric)
		if len(labels) != 1 || !labels["controller"] {
			t.Fatalf("unexpected labels on %s: %v", reconcileDurationMetricName, labels)
		}
	}
}

func TestReconcileResultClassification(t *testing.T) {
	failure := errors.New("boom")
	tests := []struct {
		name   string
		result ctrl.Result
		err    error
		want   string
	}{
		{"success", ctrl.Result{}, nil, reconcileResultSuccess},
		{"error wins", ctrl.Result{Requeue: true, RequeueAfter: time.Second}, failure, reconcileResultError},                         //nolint:staticcheck // Requeue is part of the contract.
		{"requeue after wins over requeue", ctrl.Result{Requeue: true, RequeueAfter: time.Second}, nil, reconcileResultRequeueAfter}, //nolint:staticcheck // Requeue is part of the contract.
		{"requeue", ctrl.Result{Requeue: true}, nil, reconcileResultRequeue},                                                         //nolint:staticcheck // Requeue is part of the contract.
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := classifyReconcileResult(test.result, test.err); got != test.want {
				t.Fatalf("classifyReconcileResult() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestMetricLabelDomainsAreClosed(t *testing.T) {
	if len(controllerMetricNames) != 13 {
		t.Fatalf("expected 13 controllers, got %d", len(controllerMetricNames))
	}
	seen := map[string]bool{}
	for _, name := range controllerMetricNames {
		if seen[name] {
			t.Fatalf("duplicate controller name %q", name)
		}
		seen[name] = true
	}
	if len(managedResourceKinds) != 13 {
		t.Fatalf("expected 13 managed kinds, got %d", len(managedResourceKinds))
	}
	kindSeen := map[string]bool{}
	for _, kind := range managedResourceKinds {
		if kindSeen[kind] {
			t.Fatalf("duplicate kind %q", kind)
		}
		kindSeen[kind] = true
	}
	for _, result := range reconcileResultValues {
		switch result {
		case reconcileResultSuccess, reconcileResultError, reconcileResultRequeue, reconcileResultRequeueAfter:
		default:
			t.Fatalf("result %q outside the domain", result)
		}
	}
}

func TestReloadLabelMapping(t *testing.T) {
	cases := map[string]string{
		reloadMethodHotReload:  reloadResultSuccess,
		reloadMethodFailed:     reloadResultFailed,
		reloadResultSkipped:    reloadResultSkipped,
		"anything-else-method": reloadResultFailed,
	}
	for method, want := range cases {
		if got := reloadResultValue(method); got != want {
			t.Fatalf("reloadResultValue(%q) = %q, want %q", method, got, want)
		}
	}
	components := map[string]string{
		reloadComponentCoreConfig: reloadComponentCoreConfig,
		"automation":              "automation",
		"scene":                   "scene",
		"script":                  "script",
		"unknown-component":       reloadComponentOther,
	}
	for component, want := range components {
		if got := reloadComponentValue(component); got != want {
			t.Fatalf("reloadComponentValue(%q) = %q, want %q", component, got, want)
		}
	}
}

// TestReconcileCardinalityDoesNotFollowResources proves that the fixed-label
// metric families do not grow when the number of managed resources grows. Only
// the per-resource condition gauge and the HA readiness gauge may scale.
func TestReconcileCardinalityDoesNotFollowResources(t *testing.T) {
	reconcileTotal.WithLabelValues(controllerNameHomeAssistant, reconcileResultSuccess).Inc()
	before := len(findMetricFamily(t, reconcileTotalMetricName).GetMetric())

	resources := map[resourceKey][]conditionValue{}
	for i := 0; i < 100; i++ {
		resources[resourceKey{
			kind:      "HomeAssistantAutomation",
			namespace: "default",
			name:      fmt.Sprintf("automation-%d", i),
		}] = []conditionValue{{condition: conditionTypeReady, status: conditionStatusTrue}}
	}

	observer := newResourceConditionObserver()
	observer.publish(resourceConditionsSnapshot{
		resources: resources,
		counts:    map[string]int{"HomeAssistantAutomation": len(resources)},
		readiness: map[resourceKey]bool{},
		synced:    true,
	})
	if family := gatherFamily(t, observer, resourceConditionMetricName); family == nil {
		t.Fatal("condition gauge must still be exposed")
	}
	managed := gatherFamily(t, observer, managedResourcesMetricName)
	if managed == nil || len(managed.GetMetric()) != len(managedResourceKinds) {
		t.Fatalf("managed-resource series must stay bounded by kind, got %#v", managed)
	}

	after := len(findMetricFamily(t, reconcileTotalMetricName).GetMetric())
	if after != before {
		t.Fatalf("reconcile series grew with resource count: %d -> %d", before, after)
	}
}
