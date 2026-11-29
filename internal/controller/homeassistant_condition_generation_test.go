package controller

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

// TestStatusWriteNeverAttributesStaleEvaluationToNewerGeneration covers the
// conflict re-read path: when the object was observed at generation N and the
// API returns generation N+1 after a conflict, the stale evaluation must not be
// published as an evaluation of N+1.
func TestStatusWriteNeverAttributesStaleEvaluationToNewerGeneration(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: 2},
		Status: hav1.HomeAssistantStatus{
			Phase:              hav1.PhaseRunning,
			Ready:              true,
			ObservedGeneration: 1,
		},
	}
	kube := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&hav1.HomeAssistant{}).
		WithObjects(ha).
		Build()

	called := false
	err := updateStatusWithConflictRetry(context.Background(), kube, ha, 1, func() bool {
		called = true
		ha.Status.Ready = false
		return true
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if called {
		t.Fatal("stale evaluation must not be applied after the object generation changed")
	}

	stored := &hav1.HomeAssistant{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(ha), stored); err != nil {
		t.Fatal(err)
	}
	if !stored.Status.Ready || stored.Status.ObservedGeneration != 1 {
		t.Fatalf("stale write leaked into status: %#v", stored.Status)
	}
}

// TestStatusWriteKeepsExistingConditionsAndFields verifies that a status
// transition preserves unrelated conditions, Degraded and existing fields.
func TestStatusWriteKeepsExistingConditionsAndFields(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: 3},
		Status: hav1.HomeAssistantStatus{
			Phase:              hav1.PhasePending,
			Version:            "2026.11.3",
			ObservedGeneration: 3,
			Conditions: []metav1.Condition{
				{Type: conditionDegraded, Status: metav1.ConditionTrue, Reason: "CredentialRejected", Message: "bad token"},
				{Type: conditionTypeBackupConfigured, Status: metav1.ConditionTrue, Reason: "Configured"},
			},
		},
	}
	kube := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&hav1.HomeAssistant{}).
		WithObjects(ha).
		Build()

	err := updateStatusWithConflictRetry(context.Background(), kube, ha, 3, func() bool {
		return setReadyTransition(&ha.Status.Conditions, metav1.ConditionTrue, "StatefulSetReady", "running", 3)
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	stored := &hav1.HomeAssistant{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(ha), stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status.Version != "2026.11.3" || stored.Status.Phase != hav1.PhasePending {
		t.Fatalf("unrelated status fields were overwritten: %#v", stored.Status)
	}
	if got := findCondition(stored.Status.Conditions, conditionDegraded); got == nil || got.Status != metav1.ConditionTrue {
		t.Fatalf("existing Degraded condition was not preserved: %#v", got)
	}
	if got := findCondition(stored.Status.Conditions, conditionTypeBackupConfigured); got == nil || got.Status != metav1.ConditionTrue {
		t.Fatalf("existing backup predicate was not preserved: %#v", got)
	}
	if got := findCondition(stored.Status.Conditions, conditionTypeReady); got == nil || got.Status != metav1.ConditionTrue {
		t.Fatalf("Ready was not written: %#v", got)
	}
}
