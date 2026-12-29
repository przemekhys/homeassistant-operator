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
	"context"
	"fmt"
	"slices"
	"testing"

	dto "github.com/prometheus/client_model/go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func integrationObserverScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := observerScheme(t)
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

func TestIntegrationLoadedMetricContract(t *testing.T) {
	observer := newResourceConditionObserver()
	observer.publish(resourceConditionsSnapshot{
		synced: true,
		integrations: map[resourceKey]integrationValue{
			{kind: "HomeAssistant", namespace: "home", name: "ha"}: {
				declared: []string{"homeassistant", "recorder", "supla"},
				missing:  []string{"supla"},
			},
		},
	})

	family := gatherFamily(t, observer, integrationLoadedMetricName)
	if family == nil {
		t.Fatalf("metric %s not found", integrationLoadedMetricName)
	}
	if family.GetType() != dto.MetricType_GAUGE {
		t.Fatalf("%s must be a gauge", integrationLoadedMetricName)
	}
	if got := len(family.GetMetric()); got != 3 {
		t.Fatalf("expected three series (one per declared domain), got %d", got)
	}
	values := map[string]float64{}
	for _, metric := range family.GetMetric() {
		labels := map[string]string{}
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		if len(labels) != 3 || labels["namespace"] != "home" || labels["name"] != "ha" || labels["integration"] == "" {
			t.Fatalf("unexpected labels on %s: %v", integrationLoadedMetricName, labels)
		}
		for _, forbidden := range []string{"reason", "message", "uid", "generation", "state"} {
			if _, ok := labels[forbidden]; ok {
				t.Fatalf("volatile identifier %q must not be a metric label", forbidden)
			}
		}
		values[labels["integration"]] = metric.GetGauge().GetValue()
	}
	if values["homeassistant"] != 1 || values["recorder"] != 1 || values["supla"] != 0 {
		t.Fatalf("unexpected integration values: %v", values)
	}

	observer.publish(emptyResourceConditionsSnapshot())
	if family := gatherFamily(t, observer, integrationLoadedMetricName); family != nil && len(family.GetMetric()) != 0 {
		t.Fatalf("a cleared snapshot must not publish integration series: %#v", family)
	}
}

func TestIntegrationLoadedMetricCardinalityUsesDeclaredDomains(t *testing.T) {
	scheme := integrationObserverScheme(t)
	configuration := "homeassistant:\nrecorder:\nsupla:\n"
	generation := int64(3)
	components := make([]string, 0, 200)
	for i := 0; i < 200; i++ {
		components = append(components, fmt.Sprintf("component_%d", i))
	}
	components = append(components, "homeassistant", "recorder")
	observation := buildIntegrationObservation(
		calculateConfigHash(configuration),
		[]string{"homeassistant", "recorder", "supla"},
		components,
		generation,
	)
	if !slices.Equal(observation.Declared, []string{"homeassistant", "recorder", "supla"}) {
		t.Fatalf("unexpected declared domains: %v", observation.Declared)
	}
	if !slices.Equal(observation.Missing, []string{"supla"}) {
		t.Fatalf("unexpected missing domains: %v", observation.Missing)
	}
	observation.PodUID = "pod-uid"
	observation.ContainerID = "pod-container-id"
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: generation},
		Status: hav1.HomeAssistantStatus{
			Phase: hav1.PhaseRunning, Ready: true,
			Conditions:             []metav1.Condition{readyCondition(generation)},
			IntegrationObservation: observation,
		},
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "home-configuration", Namespace: "default"},
		Data:       map[string]string{configurationYamlKey: configuration},
	}
	pod := integrationPod("default", "home-0", "pod-uid", "pod-container-id")
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, configMap, pod).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	family := gatherFamily(t, observer, integrationLoadedMetricName)
	if family == nil || len(family.GetMetric()) != 3 {
		t.Fatalf("expected series bounded by declared top-level domains (3), got %#v", family)
	}
}

func TestIntegrationLoadedMetricWithheldUnlessObservationMatchesCurrentState(t *testing.T) {
	scheme := integrationObserverScheme(t)
	const configuration = "homeassistant:\nsupla:\n"
	const generation = int64(4)
	type mutation func(t *testing.T, ha *hav1.HomeAssistant, configMap *corev1.ConfigMap)
	cases := []struct {
		name   string
		mutate mutation
	}{
		{
			name:   "valid observation publishes series",
			mutate: func(*testing.T, *hav1.HomeAssistant, *corev1.ConfigMap) {},
		},
		{
			name: "configuration content changed after observation",
			mutate: func(_ *testing.T, _ *hav1.HomeAssistant, configMap *corev1.ConfigMap) {
				configMap.Data[configurationYamlKey] = "homeassistant:\nsupla:\nrecorder:\n"
			},
		},
		{
			name: "observation generation is stale",
			mutate: func(_ *testing.T, ha *hav1.HomeAssistant, _ *corev1.ConfigMap) {
				ha.Status.IntegrationObservation.ObservedGeneration = generation - 1
			},
		},
		{
			name: "instance is not ready",
			mutate: func(_ *testing.T, ha *hav1.HomeAssistant, _ *corev1.ConfigMap) {
				ha.Status.Conditions = []metav1.Condition{{
					Type: conditionTypeReady, Status: metav1.ConditionFalse,
					Reason: "StatefulSetNotReady", ObservedGeneration: generation,
				}}
			},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			ha := &hav1.HomeAssistant{
				ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: generation},
				Status: hav1.HomeAssistantStatus{
					Phase: hav1.PhaseRunning, Ready: true,
					Conditions: []metav1.Condition{readyCondition(generation)},
					IntegrationObservation: &hav1.IntegrationObservation{
						ConfigHash:         calculateConfigHash(configuration),
						Declared:           []string{"homeassistant", "supla"},
						Missing:            []string{"supla"},
						PodUID:             "pod-uid",
						ContainerID:        "pod-container-id",
						ObservedGeneration: generation,
					},
				},
			}
			configMap := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "home-configuration", Namespace: "default"},
				Data:       map[string]string{configurationYamlKey: configuration},
			}
			pod := integrationPod("default", "home-0", "pod-uid", "pod-container-id")
			tt.mutate(t, ha, configMap)
			kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, configMap, pod).Build()
			observer := newResourceConditionObserver()
			observer.setReader(kube)
			if err := observer.refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			family := gatherFamily(t, observer, integrationLoadedMetricName)
			if tt.name == "valid observation publishes series" {
				if family == nil || len(family.GetMetric()) != 2 {
					t.Fatalf("expected two integration series for matching state, got %#v", family)
				}
				return
			}
			if family != nil && len(family.GetMetric()) != 0 {
				t.Fatalf("expected integration series to be withheld, got %#v", family)
			}
		})
	}

	t.Run("generated configuration ConfigMap is absent", func(t *testing.T) {
		ha := &hav1.HomeAssistant{
			ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: generation},
			Status: hav1.HomeAssistantStatus{
				Phase: hav1.PhaseRunning, Ready: true,
				Conditions: []metav1.Condition{readyCondition(generation)},
				IntegrationObservation: &hav1.IntegrationObservation{
					ConfigHash:         calculateConfigHash(configuration),
					Declared:           []string{"homeassistant", "supla"},
					Missing:            []string{"supla"},
					PodUID:             "pod-uid",
					ContainerID:        "pod-container-id",
					ObservedGeneration: generation,
				},
			},
		}
		pod := integrationPod("default", "home-0", "pod-uid", "pod-container-id")
		kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, pod).Build()
		observer := newResourceConditionObserver()
		observer.setReader(kube)
		if err := observer.refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if family := gatherFamily(t, observer, integrationLoadedMetricName); family != nil && len(family.GetMetric()) != 0 {
			t.Fatalf("expected integration series to be withheld without configuration.yaml, got %#v", family)
		}
	})

	t.Run("serving pod was replaced after observation", func(t *testing.T) {
		ha := &hav1.HomeAssistant{
			ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: generation},
			Status: hav1.HomeAssistantStatus{
				Phase: hav1.PhaseRunning, Ready: true,
				Conditions: []metav1.Condition{readyCondition(generation)},
				IntegrationObservation: &hav1.IntegrationObservation{
					ConfigHash:         calculateConfigHash(configuration),
					Declared:           []string{"homeassistant", "supla"},
					Missing:            []string{"supla"},
					PodUID:             "old-pod-uid",
					ContainerID:        "old-pod-container-id",
					ObservedGeneration: generation,
				},
			},
		}
		configMap := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "home-configuration", Namespace: "default"},
			Data:       map[string]string{configurationYamlKey: configuration},
		}
		pod := integrationPod("default", "home-0", "new-pod-uid", "pod-container-id")
		kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, configMap, pod).Build()
		observer := newResourceConditionObserver()
		observer.setReader(kube)
		if err := observer.refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if family := gatherFamily(t, observer, integrationLoadedMetricName); family != nil && len(family.GetMetric()) != 0 {
			t.Fatalf("expected integration series to be withheld after pod replacement, got %#v", family)
		}
	})

	t.Run("home-assistant container restarted in the same pod", func(t *testing.T) {
		ha := &hav1.HomeAssistant{
			ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: generation},
			Status: hav1.HomeAssistantStatus{
				Phase: hav1.PhaseRunning, Ready: true,
				Conditions: []metav1.Condition{readyCondition(generation)},
				IntegrationObservation: &hav1.IntegrationObservation{
					ConfigHash:         calculateConfigHash(configuration),
					Declared:           []string{"homeassistant", "supla"},
					Missing:            []string{"supla"},
					PodUID:             "pod-uid",
					ContainerID:        "old-container-id",
					ObservedGeneration: generation,
				},
			},
		}
		configMap := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "home-configuration", Namespace: "default"},
			Data:       map[string]string{configurationYamlKey: configuration},
		}
		pod := integrationPod("default", "home-0", "pod-uid", "new-container-id")
		kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, configMap, pod).Build()
		observer := newResourceConditionObserver()
		observer.setReader(kube)
		if err := observer.refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if family := gatherFamily(t, observer, integrationLoadedMetricName); family != nil && len(family.GetMetric()) != 0 {
			t.Fatalf("expected integration series to be withheld after container restart, got %#v", family)
		}
	})
}

func TestIntegrationLoadedMetricRequiresVerifiedDedicatedCredential(t *testing.T) {
	scheme := integrationObserverScheme(t)
	const configuration = "homeassistant:\nrecorder:\n"
	const generation = int64(5)
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: generation},
		Spec: hav1.HomeAssistantSpec{Bootstrap: &hav1.BootstrapSpec{
			OperatorAccount: &hav1.OperatorAccountSpec{Mode: "dedicated", TokenSecretName: "operator"},
		}},
		Status: hav1.HomeAssistantStatus{
			Phase: hav1.PhaseRunning, Ready: true,
			Conditions: []metav1.Condition{
				readyCondition(generation),
				{
					Type: conditionOperatorCredentialReady, Status: metav1.ConditionFalse,
					Reason: "CredentialMissing", ObservedGeneration: generation,
				},
			},
			IntegrationObservation: &hav1.IntegrationObservation{
				ConfigHash:         calculateConfigHash(configuration),
				Declared:           []string{"homeassistant", "recorder"},
				PodUID:             "pod-uid",
				ContainerID:        "pod-container-id",
				ObservedGeneration: generation,
			},
		},
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "home-configuration", Namespace: "default"},
		Data:       map[string]string{configurationYamlKey: configuration},
	}
	pod := integrationPod("default", "home-0", "pod-uid", "pod-container-id")
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, configMap, pod).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if family := gatherFamily(t, observer, integrationLoadedMetricName); family != nil && len(family.GetMetric()) != 0 {
		t.Fatalf("unavailable dedicated credential must withhold integration series, got %#v", family)
	}

	recovered := &hav1.HomeAssistant{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(ha), recovered); err != nil {
		t.Fatal(err)
	}
	recovered.Status.Conditions = []metav1.Condition{
		readyCondition(generation),
		{
			Type: conditionOperatorCredentialReady, Status: metav1.ConditionTrue,
			Reason: "Verified", ObservedGeneration: generation,
		},
	}
	if err := kube.Update(context.Background(), recovered); err != nil {
		t.Fatal(err)
	}
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if family := gatherFamily(t, observer, integrationLoadedMetricName); family == nil || len(family.GetMetric()) != 2 {
		t.Fatalf("verified dedicated credential must publish integration series again, got %#v", family)
	}
}

func TestIntegrationConditionProjectionUnknownWhenObservationInvalid(t *testing.T) {
	scheme := integrationObserverScheme(t)
	const configuration = "homeassistant:\nsupla:\n"
	const generation = int64(6)
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: generation},
		Status: hav1.HomeAssistantStatus{
			Phase: hav1.PhaseRunning, Ready: true,
			Conditions: []metav1.Condition{
				readyCondition(generation),
				{
					Type: conditionTypeIntegrationsReady, Status: metav1.ConditionFalse,
					Reason:             reasonDeclaredIntegrationNotRunning,
					Message:            "Declared integrations not present in the running instance: supla",
					ObservedGeneration: generation,
				},
			},
			IntegrationObservation: &hav1.IntegrationObservation{
				ConfigHash:         calculateConfigHash(configuration),
				Declared:           []string{"homeassistant", "supla"},
				Missing:            []string{"supla"},
				PodUID:             "pod-uid",
				ContainerID:        "old-container-id",
				ObservedGeneration: generation,
			},
		},
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "home-configuration", Namespace: "default"},
		Data:       map[string]string{configurationYamlKey: configuration},
	}
	// The Home Assistant container restarted in place; the stored observation
	// and its IntegrationsReady condition are no longer current.
	pod := integrationPod("default", "home-0", "pod-uid", "new-container-id")
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, configMap, pod).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if family := gatherFamily(t, observer, integrationLoadedMetricName); family != nil && len(family.GetMetric()) != 0 {
		t.Fatalf("expected integration gauge to be withheld, got %#v", family)
	}
	family := gatherFamily(t, observer, resourceConditionMetricName)
	if family == nil {
		t.Fatal("condition metric missing")
	}
	statusValues := map[string]float64{}
	for _, metric := range family.GetMetric() {
		labels := map[string]string{}
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		if labels["kind"] != "HomeAssistant" || labels["name"] != "home" ||
			labels["namespace"] != "default" || labels["condition"] != conditionTypeIntegrationsReady {
			continue
		}
		statusValues[labels["status"]] = metric.GetGauge().GetValue()
	}
	if statusValues["unknown"] != 1 || statusValues["true"] != 0 || statusValues["false"] != 0 {
		t.Fatalf("stale IntegrationsReady condition must project unknown: %v", statusValues)
	}
}
