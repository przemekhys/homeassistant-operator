package controller

import (
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TestMigrationReadyMappingIsPhaseComplete asserts that every migration phase
// maps to a standard Ready/Reconciling/Degraded triple, that in-progress states
// are Reconciling and that no uncertain outcome is ever Ready=True.
func TestMigrationReadyMappingIsPhaseComplete(t *testing.T) {
	waitingPhases := []string{
		"AwaitingBackupApproval", "AwaitingRestoreApproval", "AwaitingSourceStop",
		"AwaitingResumeApproval", "AwaitingManualCutover", "AwaitingVerification",
		"BackupReady", "ReadyToExecute", "BackupInProgress", "RestoreInProgress",
	}
	for _, phase := range waitingPhases {
		ready, reason, reconciling, degraded := migrationReadiness(phase, "SomeReason")
		if ready != metav1.ConditionFalse || !reconciling || degraded {
			t.Fatalf("%s: got ready=%s reconciling=%v degraded=%v reason=%s",
				phase, ready, reconciling, degraded, reason)
		}
	}

	failingPhases := []string{"Blocked"}
	for _, phase := range failingPhases {
		ready, _, reconciling, degraded := migrationReadiness(phase, "ExecutionInputsInvalid")
		if ready != metav1.ConditionFalse || reconciling || !degraded {
			t.Fatalf("%s: expected a degraded failure, got ready=%s reconciling=%v degraded=%v",
				phase, ready, reconciling, degraded)
		}
	}

	// Cancellation is an explicit false, but still progress is being stopped.
	ready, _, reconciling, degraded := migrationReadiness("Blocked", "CancellationInProgress")
	if ready != metav1.ConditionFalse || !reconciling || degraded {
		t.Fatalf("cancellation: got ready=%s reconciling=%v degraded=%v", ready, reconciling, degraded)
	}

	// Uncertainty must never become success.
	uncertain := []struct{ phase, reason string }{
		{"Unknown", "ExecutionOutcomeUnknown"},
		{"Unknown", "OutcomeUnknown"},
		{"Unknown", "ObservationUnavailable"},
		{"Unknown", "ReceiptInvalid"},
		{"Completed", "SomethingUnexpected"},
		{"NotAClassifiedPhase", "Whatever"},
	}
	for _, entry := range uncertain {
		ready, _, _, _ := migrationReadiness(entry.phase, entry.reason)
		if ready == metav1.ConditionTrue {
			t.Fatalf("%s/%s must not be Ready=True", entry.phase, entry.reason)
		}
		if ready != metav1.ConditionUnknown {
			t.Fatalf("%s/%s: expected Unknown, got %s", entry.phase, entry.reason, ready)
		}
	}

	ready, reason, reconciling, degraded := migrationReadiness("Completed", "MigrationVerified")
	if ready != metav1.ConditionTrue || reason != "MigrationVerified" || reconciling || degraded {
		t.Fatalf("verified migration: got ready=%s reason=%s reconciling=%v degraded=%v",
			ready, reason, reconciling, degraded)
	}
}

func TestApplyMigrationConditionsPreservesProgressingAndAdoption(t *testing.T) {
	conditions := []metav1.Condition{
		{Type: "Progressing", Status: metav1.ConditionUnknown, Reason: "AwaitingBackupApproval"},
		{Type: "MigrationAdoption", Status: metav1.ConditionFalse, Reason: "Adopted", Message: "read-only"},
	}
	if !applyMigrationConditions(&conditions, 5, "AwaitingBackupApproval", "AwaitingBackupApproval", "waiting") {
		t.Fatal("expected a change")
	}
	if got := meta.FindStatusCondition(conditions, "Progressing"); got == nil || got.Status != metav1.ConditionUnknown {
		t.Fatalf("Progressing condition was not preserved: %#v", got)
	}
	if got := meta.FindStatusCondition(conditions, "MigrationAdoption"); got == nil || got.Reason != "Adopted" {
		t.Fatalf("adoption condition was not preserved: %#v", got)
	}
	if got := meta.FindStatusCondition(conditions, conditionTypeReady); got == nil ||
		got.Status != metav1.ConditionFalse || got.Reason != "AwaitingBackupApproval" || got.ObservedGeneration != 5 {
		t.Fatalf("Ready mapping is incomplete: %#v", got)
	}
	if got := meta.FindStatusCondition(conditions, conditionTypeReconciling); got == nil || got.Status != metav1.ConditionTrue {
		t.Fatalf("Reconciling mapping is incomplete: %#v", got)
	}

	// A repeated evaluation must be idempotent.
	if applyMigrationConditions(&conditions, 5, "AwaitingBackupApproval", "AwaitingBackupApproval", "waiting") {
		t.Fatal("identical migration evaluation must not change conditions")
	}
}
