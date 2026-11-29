package controller

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func gatherFamily(t *testing.T, collector prometheus.Collector, name string) *dto.MetricFamily {
	t.Helper()
	registry := prometheus.NewRegistry()
	if err := registry.Register(collector); err != nil {
		t.Fatal(err)
	}
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() == name {
			return family
		}
	}
	return nil
}

// TestResourceConditionMetricContract asserts the public metric contract:
// exact labels, one-hot values and no volatile identifiers.
func TestResourceConditionMetricContract(t *testing.T) {
	observer := newResourceConditionObserver()
	observer.publish(resourceConditionsSnapshot{
		synced: true,
		resources: map[resourceKey][]conditionValue{
			{kind: "HomeAssistantLabel", namespace: "home", name: "kitchen"}: {
				{condition: conditionTypeReady, status: conditionStatusFalse},
				{condition: conditionTypeReconciling, status: conditionStatusTrue},
			},
		},
	})

	family := gatherFamily(t, observer, resourceConditionMetricName)
	if family == nil {
		t.Fatalf("metric %s not found", resourceConditionMetricName)
	}

	labelNames := map[string]bool{}
	for _, label := range family.GetMetric()[0].GetLabel() {
		labelNames[label.GetName()] = true
	}
	expectedLabels := []string{"kind", "namespace", "name", "condition", "status"}
	if len(labelNames) != len(expectedLabels) {
		t.Fatalf("unexpected label set: %v", labelNames)
	}
	for _, label := range expectedLabels {
		if !labelNames[label] {
			t.Fatalf("missing label %q in %v", label, labelNames)
		}
	}
	for _, forbidden := range []string{"reason", "message", "uid", "generation"} {
		if labelNames[forbidden] {
			t.Fatalf("volatile identifier %q must not be a metric label", forbidden)
		}
	}

	if got := len(family.GetMetric()); got != 6 {
		t.Fatalf("expected three series per condition (6 total), got %d", got)
	}
	sumByCondition := map[string]float64{}
	for _, metric := range family.GetMetric() {
		labels := map[string]string{}
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		status := labels["status"]
		if status != conditionStatusTrue && status != conditionStatusFalse && status != conditionStatusUnknown {
			t.Fatalf("unexpected status value %q", status)
		}
		if labels["kind"] != "HomeAssistantLabel" || labels["namespace"] != "home" || labels["name"] != "kitchen" {
			t.Fatalf("resource identity labels are wrong: %v", labels)
		}
		sumByCondition[labels["condition"]] += metric.GetGauge().GetValue()
	}
	if sumByCondition[conditionTypeReady] != 1 || sumByCondition[conditionTypeReconciling] != 1 {
		t.Fatalf("each condition must have exactly one active series: %v", sumByCondition)
	}
}

func TestResourceObserverSyncedMetric(t *testing.T) {
	observer := newResourceConditionObserver()
	family := gatherFamily(t, observer, resourceObserverSyncedName)
	if family == nil || len(family.GetMetric()) != 1 || family.GetMetric()[0].GetGauge().GetValue() != 0 {
		t.Fatalf("unsynchronized observer must expose 0: %#v", family)
	}

	observer.publish(resourceConditionsSnapshot{synced: true, resources: map[resourceKey][]conditionValue{}})
	family = gatherFamily(t, observer, resourceObserverSyncedName)
	if family.GetMetric()[0].GetGauge().GetValue() != 1 {
		t.Fatal("synchronized empty fleet must expose 1")
	}
}

// TestConditionValuesSyntheticReady covers missing and stale Ready: only the
// synthetic Ready Unknown is exposed, and no reason/message leaks into series.
func TestConditionValuesSyntheticReady(t *testing.T) {
	missing := conditionValues(nil, 4)
	if len(missing) != 1 || missing[0].condition != conditionTypeReady || missing[0].status != conditionStatusUnknown {
		t.Fatalf("missing Ready must expose a single synthetic Unknown: %#v", missing)
	}

	stale := conditionValues([]metav1.Condition{
		{Type: conditionTypeReady, Status: metav1.ConditionTrue, Reason: "OldReady", Message: "secret detail", ObservedGeneration: 3},
		{Type: conditionTypeReconciling, Status: metav1.ConditionFalse, ObservedGeneration: 3},
	}, 4)
	if len(stale) != 1 || stale[0].status != conditionStatusUnknown {
		t.Fatalf("stale Ready must expose synthetic Unknown only: %#v", stale)
	}

	current := conditionValues([]metav1.Condition{
		{Type: conditionTypeReady, Status: metav1.ConditionTrue, ObservedGeneration: 4},
		{Type: conditionTypeDegraded, Status: metav1.ConditionFalse, ObservedGeneration: 4},
	}, 4)
	if len(current) != 2 {
		t.Fatalf("current conditions must all be exposed: %#v", current)
	}
	for _, value := range current {
		if strings.Contains(value.condition, " ") {
			t.Fatalf("condition label %q is not an identifier", value.condition)
		}
	}
}
