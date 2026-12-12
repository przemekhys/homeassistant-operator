package controller

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func importedAnnotations() map[string]string {
	return map[string]string{
		migrationImportedAnnotation:  "true",
		migrationSourceIDAnnotation:  "source-1",
		migrationTargetUIDAnnotation: "target-uid",
	}
}

func newAdoptionScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

func assertReadOnlyAdoption(t *testing.T, conditions []metav1.Condition) {
	t.Helper()
	ready := findCondition(conditions, conditionTypeReady)
	if ready == nil || ready.Status != metav1.ConditionFalse {
		t.Fatalf("imported resource must stay Ready=False: %#v", ready)
	}
	reconciling := findCondition(conditions, conditionTypeReconciling)
	if reconciling == nil || reconciling.Status != metav1.ConditionFalse {
		t.Fatalf("read-only observation is not active reconciliation: %#v", reconciling)
	}
	if adoption := findCondition(conditions, "MigrationAdoption"); adoption == nil || adoption.Reason == "" {
		t.Fatalf("adoption condition missing or unstable: %#v", adoption)
	}
	if reload := findCondition(conditions, "ReloadReady"); reload == nil || reload.Status != metav1.ConditionTrue {
		t.Fatalf("unrelated ReloadReady condition was lost: %#v", reload)
	}
}

// TestMigrationAdoptionObserversPreserveIndependentConditions covers the four
// independent adoption authors: definition, registry, dashboard and integration.
// Each must keep its own adoption signal, keep Ready=False and never erase the
// ordinary controller's independent conditions.
func TestMigrationAdoptionObserversPreserveIndependentConditions(t *testing.T) {
	ctx := context.Background()
	scheme := newAdoptionScheme(t)
	baseConditions := []metav1.Condition{{
		Type: "ReloadReady", Status: metav1.ConditionTrue, Reason: "ReloadSuccessful", Message: "before import",
	}}

	t.Run("definition", func(t *testing.T) {
		automation := &hav1.HomeAssistantAutomation{
			ObjectMeta: metav1.ObjectMeta{
				Name: "imported", Namespace: "default", Generation: 2,
				Annotations: importedAnnotations(),
			},
			Spec: hav1.HomeAssistantAutomationSpec{
				HomeAssistantRef: hav1.HomeAssistantReference{Name: "missing"},
			},
			Status: hav1.HomeAssistantAutomationStatus{Conditions: baseConditions},
		}
		kube := fake.NewClientBuilder().WithScheme(scheme).
			WithStatusSubresource(&hav1.HomeAssistantAutomation{}).
			WithObjects(automation).Build()
		if _, err := observeImportedDefinition(ctx, kube, automation, "automation", "missing", "source-1", nil); err != nil {
			t.Fatal(err)
		}
		stored := &hav1.HomeAssistantAutomation{}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(automation), stored); err != nil {
			t.Fatal(err)
		}
		assertReadOnlyAdoption(t, stored.Status.Conditions)
	})

	t.Run("registry", func(t *testing.T) {
		label := &hav1.HomeAssistantLabel{
			ObjectMeta: metav1.ObjectMeta{
				Name: "imported", Namespace: "default", Generation: 2,
				Annotations: importedAnnotations(),
			},
			Spec: hav1.HomeAssistantLabelSpec{
				HomeAssistantRef: hav1.HomeAssistantReference{Name: "missing"},
			},
			Status: hav1.HomeAssistantLabelStatus{Conditions: baseConditions},
		}
		kube := fake.NewClientBuilder().WithScheme(scheme).
			WithStatusSubresource(&hav1.HomeAssistantLabel{}).
			WithObjects(label).Build()
		if _, err := observeMigrationRegistry(ctx, kube, label, "label", "missing", nil); err != nil {
			t.Fatal(err)
		}
		stored := &hav1.HomeAssistantLabel{}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(label), stored); err != nil {
			t.Fatal(err)
		}
		assertReadOnlyAdoption(t, stored.Status.Conditions)
	})

	t.Run("dashboard", func(t *testing.T) {
		dashboard := &hav1alpha1.HomeAssistantDashboard{
			ObjectMeta: metav1.ObjectMeta{
				Name: "imported", Namespace: "default", Generation: 2,
				Annotations: importedAnnotations(),
			},
			Spec: hav1alpha1.HomeAssistantDashboardSpec{
				HomeAssistantRef: hav1alpha1.HomeAssistantReference{Name: "missing"},
			},
			Status: hav1alpha1.HomeAssistantDashboardStatus{Conditions: baseConditions},
		}
		kube := fake.NewClientBuilder().WithScheme(scheme).
			WithStatusSubresource(&hav1alpha1.HomeAssistantDashboard{}).
			WithObjects(dashboard).Build()
		reconciler := &HomeAssistantDashboardReconciler{Client: kube, Scheme: scheme}
		if _, err := reconciler.observeImportedDashboard(ctx, dashboard); err != nil {
			t.Fatal(err)
		}
		stored := &hav1alpha1.HomeAssistantDashboard{}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(dashboard), stored); err != nil {
			t.Fatal(err)
		}
		assertReadOnlyAdoption(t, stored.Status.Conditions)
	})

	t.Run("integration", func(t *testing.T) {
		integration := &hav1.HomeAssistantIntegration{
			ObjectMeta: metav1.ObjectMeta{
				Name: "imported", Namespace: "default", Generation: 2,
				Annotations: importedAnnotations(),
			},
			Spec: hav1.HomeAssistantIntegrationSpec{
				HomeAssistantRef: hav1.HomeAssistantReference{Name: "missing"},
			},
			Status: hav1.HomeAssistantIntegrationStatus{Conditions: baseConditions},
		}
		kube := fake.NewClientBuilder().WithScheme(scheme).
			WithStatusSubresource(&hav1.HomeAssistantIntegration{}).
			WithObjects(integration).Build()
		reconciler := &HomeAssistantIntegrationReconciler{Client: kube, Scheme: scheme}
		if _, err := reconciler.observeImportedIntegration(ctx, integration); err != nil {
			t.Fatal(err)
		}
		stored := &hav1.HomeAssistantIntegration{}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(integration), stored); err != nil {
			t.Fatal(err)
		}
		assertReadOnlyAdoption(t, stored.Status.Conditions)
	})
}
