package controller

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

// managedConditionTarget is one of the 13 kinds registered in cmd/main.go. Each
// target exposes the same condition contract even though the CRD types differ.
type managedConditionTarget struct {
	kind       string
	conditions *[]metav1.Condition
	generation int64
}

func managedConditionTargets() []managedConditionTarget {
	ha := &hav1.HomeAssistant{}
	ha.Generation = 11
	config := &hav1.HomeAssistantConfiguration{}
	config.Generation = 11
	secrets := &hav1.HomeAssistantSecrets{}
	secrets.Generation = 11
	automation := &hav1.HomeAssistantAutomation{}
	automation.Generation = 11
	scene := &hav1.HomeAssistantScene{}
	scene.Generation = 11
	script := &hav1.HomeAssistantScript{}
	script.Generation = 11
	integration := &hav1.HomeAssistantIntegration{}
	integration.Generation = 11
	floor := &hav1.HomeAssistantFloor{}
	floor.Generation = 11
	area := &hav1.HomeAssistantArea{}
	area.Generation = 11
	label := &hav1.HomeAssistantLabel{}
	label.Generation = 11
	repo := &hav1.HomeAssistantCommunityRepository{}
	repo.Generation = 11
	dashboard := &hav1alpha1.HomeAssistantDashboard{}
	dashboard.Generation = 11
	migration := &hav1alpha1.HomeAssistantMigration{}
	migration.Generation = 11

	return []managedConditionTarget{
		{"HomeAssistant", &ha.Status.Conditions, 11},
		{"HomeAssistantConfiguration", &config.Status.Conditions, 11},
		{"HomeAssistantSecrets", &secrets.Status.Conditions, 11},
		{"HomeAssistantAutomation", &automation.Status.Conditions, 11},
		{"HomeAssistantScene", &scene.Status.Conditions, 11},
		{"HomeAssistantScript", &script.Status.Conditions, 11},
		{"HomeAssistantIntegration", &integration.Status.Conditions, 11},
		{"HomeAssistantFloor", &floor.Status.Conditions, 11},
		{"HomeAssistantArea", &area.Status.Conditions, 11},
		{"HomeAssistantLabel", &label.Status.Conditions, 11},
		{"HomeAssistantCommunityRepository", &repo.Status.Conditions, 11},
		{"HomeAssistantDashboard", &dashboard.Status.Conditions, 11},
		{"HomeAssistantMigration", &migration.Status.Conditions, 11},
	}
}

// TestConditionContractAcrossManagedKinds asserts the domain contract for every
// managed kind: unique types, valid status values, observedGeneration, stable
// reason/message and lastTransitionTime semantics.
func TestConditionContractAcrossManagedKinds(t *testing.T) {
	for _, target := range managedConditionTargets() {
		t.Run(target.kind, func(t *testing.T) {
			conditions := target.conditions
			*conditions = nil

			if !setReadyTransition(conditions, metav1.ConditionFalse, reasonDependencyPending, "waiting for dependency", target.generation) {
				t.Fatal("initial Ready transition must report a change")
			}
			setReconcilingTransition(conditions, true, "waiting for dependency", target.generation)
			setDegradedTransition(conditions, false, reasonAsExpected, "waiting for dependency", target.generation)

			ready := meta.FindStatusCondition(*conditions, conditionTypeReady)
			if ready == nil {
				t.Fatal("Ready condition missing")
			}
			if ready.Status != metav1.ConditionFalse || ready.Reason != reasonDependencyPending ||
				ready.Message != "waiting for dependency" || ready.ObservedGeneration != target.generation {
				t.Fatalf("Ready condition fields are incomplete: %#v", ready)
			}
			if setReconcilingTransition(conditions, true, "waiting for dependency", target.generation) {
				t.Fatal("identical Reconciling evaluation must not change the condition")
			}
			reconciling := meta.FindStatusCondition(*conditions, conditionTypeReconciling)
			if reconciling == nil || reconciling.Status != metav1.ConditionTrue || reconciling.Reason != reasonReconciling {
				t.Fatalf("Reconciling condition is not stable: %#v", reconciling)
			}
			degraded := meta.FindStatusCondition(*conditions, conditionDegraded)
			if degraded == nil || degraded.Status != metav1.ConditionFalse {
				t.Fatalf("Degraded condition must be explicitly false while waiting: %#v", degraded)
			}

			// The same evaluation must not rewrite lastTransitionTime.
			firstTransition := ready.LastTransitionTime
			time.Sleep(5 * time.Millisecond)
			if setReadyTransition(conditions, metav1.ConditionFalse, reasonDependencyPending, "waiting for dependency", target.generation) {
				t.Fatal("identical Ready evaluation must not report a change")
			}
			ready = meta.FindStatusCondition(*conditions, conditionTypeReady)
			if !ready.LastTransitionTime.Equal(&firstTransition) {
				t.Fatalf("lastTransitionTime changed without a status transition: %v -> %v",
					firstTransition, ready.LastTransitionTime)
			}

			// A real transition updates lastTransitionTime and recovery clears
			// the transient conditions.
			time.Sleep(5 * time.Millisecond)
			setReadyTransition(conditions, metav1.ConditionTrue, "ResourceReady", "resource is ready", target.generation)
			setReconcilingTransition(conditions, false, "resource is ready", target.generation)
			setDegradedTransition(conditions, false, reasonAsExpected, "resource is ready", target.generation)

			ready = meta.FindStatusCondition(*conditions, conditionTypeReady)
			if ready.Status != metav1.ConditionTrue || ready.Reason != "ResourceReady" {
				t.Fatalf("Ready did not recover: %#v", ready)
			}
			if !ready.LastTransitionTime.After(firstTransition.Time) {
				t.Fatal("lastTransitionTime did not advance on a status transition")
			}
			if got := meta.FindStatusCondition(*conditions, conditionTypeReconciling); got == nil || got.Status != metav1.ConditionFalse {
				t.Fatalf("stale Reconciling condition survived recovery: %#v", got)
			}

			// Exactly one Ready condition must remain after repeated writes.
			readyCount := 0
			seen := map[string]bool{}
			for _, condition := range *conditions {
				if condition.Type == conditionTypeReady {
					readyCount++
				}
				if seen[condition.Type] {
					t.Fatalf("duplicate condition type %q", condition.Type)
				}
				seen[condition.Type] = true
				switch condition.Status {
				case metav1.ConditionTrue, metav1.ConditionFalse, metav1.ConditionUnknown:
				default:
					t.Fatalf("invalid condition status %q", condition.Status)
				}
			}
			if readyCount != 1 {
				t.Fatalf("expected exactly one Ready condition, got %d", readyCount)
			}
		})
	}
}

func TestConditionSnapshotIsReadOnly(t *testing.T) {
	conditions := []metav1.Condition{{
		Type:               conditionTypeReady,
		Status:             metav1.ConditionTrue,
		Reason:             "ResourceReady",
		Message:            "ready",
		ObservedGeneration: 4,
	}}
	snapshot := snapshotConditions(conditions)
	if len(snapshot) != 1 || snapshot[0].Type != conditionTypeReady ||
		snapshot[0].Status != metav1.ConditionTrue || snapshot[0].ObservedGeneration != 4 {
		t.Fatalf("unexpected snapshot: %#v", snapshot)
	}
	conditions[0].Status = metav1.ConditionFalse
	if snapshot[0].Status != metav1.ConditionTrue {
		t.Fatal("snapshot must not alias the stored conditions")
	}
}
