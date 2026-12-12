package controller

import (
	"context"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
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

func TestHomeAssistantReadyMetric(t *testing.T) {
	observer := newResourceConditionObserver()
	observer.publish(resourceConditionsSnapshot{
		synced:    true,
		resources: map[resourceKey][]conditionValue{},
		counts:    map[string]int{},
		readiness: map[resourceKey]bool{
			{kind: "HomeAssistant", namespace: "home", name: "ready"}:   true,
			{kind: "HomeAssistant", namespace: "home", name: "unready"}: false,
		},
	})

	family := gatherFamily(t, observer, homeAssistantReadyMetricName)
	if family == nil {
		t.Fatalf("metric %s not found", homeAssistantReadyMetricName)
	}
	if family.GetType() != dto.MetricType_GAUGE {
		t.Fatalf("%s must be a gauge", homeAssistantReadyMetricName)
	}
	values := map[string]float64{}
	for _, metric := range family.GetMetric() {
		labels := map[string]string{}
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		if labels["namespace"] != "home" {
			t.Fatalf("unexpected namespace label: %v", labels)
		}
		values[labels["name"]] = metric.GetGauge().GetValue()
	}
	if len(values) != 2 || values["ready"] != 1 || values["unready"] != 0 {
		t.Fatalf("unexpected readiness series: %v", values)
	}

	observer.publish(emptyResourceConditionsSnapshot())
	if family := gatherFamily(t, observer, homeAssistantReadyMetricName); family != nil && len(family.GetMetric()) != 0 {
		t.Fatalf("an unsynchronized snapshot must not publish readiness: %#v", family)
	}
}

func TestManagedResourcesMetric(t *testing.T) {
	observer := newResourceConditionObserver()
	observer.publish(resourceConditionsSnapshot{
		synced:    true,
		resources: map[resourceKey][]conditionValue{},
		counts:    map[string]int{"HomeAssistantAutomation": 4},
		readiness: map[resourceKey]bool{},
	})

	family := gatherFamily(t, observer, managedResourcesMetricName)
	if family == nil {
		t.Fatalf("metric %s not found", managedResourcesMetricName)
	}
	if got := len(family.GetMetric()); got != len(managedResourceKinds) {
		t.Fatalf("expected a series for every managed kind (%d), got %d", len(managedResourceKinds), got)
	}
	values := map[string]float64{}
	for _, metric := range family.GetMetric() {
		labels := map[string]string{}
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		values[labels["kind"]] = metric.GetGauge().GetValue()
	}
	if values["HomeAssistantAutomation"] != 4 {
		t.Fatalf("automation count = %v, want 4", values["HomeAssistantAutomation"])
	}
	if values["HomeAssistant"] != 0 {
		t.Fatalf("an empty kind must still publish 0, got %v", values["HomeAssistant"])
	}

	observer.publish(emptyResourceConditionsSnapshot())
	if family := gatherFamily(t, observer, managedResourcesMetricName); family != nil && len(family.GetMetric()) != 0 {
		t.Fatalf("an unsynchronized snapshot must not publish resource counts: %#v", family)
	}
}

// TestConditionFailureRecoveryAcrossManagedKinds proves that a failure and its
// recovery are visible as distinct condition values for every managed kind, and
// that the HomeAssistant readiness gauge follows the same transition.
func TestConditionFailureRecoveryAcrossManagedKinds(t *testing.T) {
	for _, target := range managedConditionTargets() {
		t.Run(target.kind, func(t *testing.T) {
			conditions := target.conditions
			*conditions = []metav1.Condition{{
				Type:               conditionTypeReady,
				Status:             metav1.ConditionFalse,
				Reason:             reasonReconciliationFailed,
				Message:            "failed",
				ObservedGeneration: target.generation,
			}}
			failed := conditionValues(*conditions, target.generation)
			if len(failed) != 1 || failed[0].status != conditionStatusFalse {
				t.Fatalf("failure must be visible: %#v", failed)
			}

			(*conditions)[0].Status = metav1.ConditionTrue
			(*conditions)[0].Reason = "ResourceReady"
			recovered := conditionValues(*conditions, target.generation)
			if len(recovered) != 1 || recovered[0].status != conditionStatusTrue {
				t.Fatalf("recovery must be visible: %#v", recovered)
			}

			ready, known := homeAssistantReadiness(conditionedResource{
				namespace: "default", name: "home", generation: target.generation, conditions: *conditions,
			})
			if !known || !ready {
				t.Fatalf("recovered HomeAssistant must publish ready=1: ready=%v known=%v", ready, known)
			}
		})
	}
}

func TestResourceObserverPublishesCountsAndReadiness(t *testing.T) {
	kube := fake.NewClientBuilder().WithScheme(observerScheme(t)).WithObjects(seededManagedKinds()...).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	family := gatherFamily(t, observer, managedResourcesMetricName)
	if family == nil || len(family.GetMetric()) != len(managedResourceKinds) {
		t.Fatalf("expected every kind after a complete refresh: %#v", family)
	}
	for _, metric := range family.GetMetric() {
		if metric.GetGauge().GetValue() != 1 {
			t.Fatalf("seeded fleet must count exactly one resource per kind: %#v", metric)
		}
	}

	readiness := gatherFamily(t, observer, homeAssistantReadyMetricName)
	if readiness == nil || len(readiness.GetMetric()) != 1 {
		t.Fatalf("expected one HomeAssistant readiness series: %#v", readiness)
	}
	if readiness.GetMetric()[0].GetGauge().GetValue() != 1 {
		t.Fatal("seeded HomeAssistant with current Ready=True must publish 1")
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
