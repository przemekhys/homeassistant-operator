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

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Shared condition types. Ready exists on every managed kind after the first
// successful evaluation; Reconciling and Degraded are reported only where the
// resource lifecycle can distinguish them.
const (
	conditionTypeReconciling = "Reconciling"
	conditionTypeDegraded    = conditionDegraded

	// reasonReconciling is the stable reason used while work is in progress or
	// while a dependency (Home Assistant, credentials, another CR) is pending.
	reasonReconciling = "Reconciling"
	// reasonAsExpected marks a cleared/dormant conditional state.
	reasonAsExpected = "AsExpected"
	// reasonDependencyPending describes waiting that is not a failure.
	reasonDependencyPending = "DependencyPending"
)

// setReadyTransition records the Ready condition, preserving unrelated
// conditions and lastTransitionTime semantics of meta.SetStatusCondition.
func setReadyTransition(
	conditions *[]metav1.Condition,
	status metav1.ConditionStatus,
	reason, message string,
	generation int64,
) bool {
	return meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               conditionTypeReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: generation,
	})
}

// setReconcilingTransition reports active reconciliation. Active states always
// use the stable reasonReconciling; the inactive state is recorded explicitly
// so consumers never see a stale True after completion.
func setReconcilingTransition(
	conditions *[]metav1.Condition,
	active bool,
	message string,
	generation int64,
) bool {
	status, reason := metav1.ConditionFalse, reasonAsExpected
	if active {
		status, reason = metav1.ConditionTrue, reasonReconciling
	}
	return meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               conditionTypeReconciling,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: generation,
	})
}

// setDegradedTransition reports a condition that impairs operation. Degradation
// is not a synonym for "not ready": waiting must not set it.
func setDegradedTransition(
	conditions *[]metav1.Condition,
	degraded bool,
	reason, message string,
	generation int64,
) bool {
	status := metav1.ConditionFalse
	if degraded {
		status = metav1.ConditionTrue
	}
	if !degraded {
		reason = reasonAsExpected
	}
	if reason == "" {
		reason = reasonAsExpected
	}
	return meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               conditionDegraded,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: generation,
	})
}

// updateStatusWithConflictRetry re-reads the object and applies mutate under
// optimistic-concurrency retry. mutate reports whether it changed anything.
//
// evaluatedGeneration is the generation the caller actually observed and acted
// on. If a conflict reveals a newer generation, the stale evaluation MUST NOT
// be written under that newer generation; the caller is expected to reconcile
// again. In that case mutate is not called and the update is skipped.
func updateStatusWithConflictRetry(
	ctx context.Context,
	c client.Client,
	obj client.Object,
	evaluatedGeneration int64,
	mutate func() bool,
) error {
	key := client.ObjectKeyFromObject(obj)
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		if err := c.Get(ctx, key, obj); err != nil {
			return err
		}
		if evaluatedGeneration >= 0 && obj.GetGeneration() != evaluatedGeneration {
			return nil
		}
		if !mutate() {
			return nil
		}
		return c.Status().Update(ctx, obj)
	})
}

// isWaitingReason reports whether a not-ready reason describes pending work or
// a dependency that has not arrived yet, rather than a hard failure. Waiting is
// surfaced as Reconciling=True, never as Degraded.
func isWaitingReason(reason string) bool {
	switch reason {
	case "HANotReady", "HomeAssistantNotReady", "HomeAssistantNotFound", "TokenNotAvailable", "DependencyPending",
		"Pending", "WaitingForConfiguration", "WaitingForHomeAssistant", "FloorNotFound",
		"TargetUnavailable", "TokenUnavailable", "Reconciling":
		return true
	default:
		return false
	}
}

// migrationReadiness maps every migration phase to the standard condition
// trio. An uncertain external outcome is never reported as Ready=True.
//
// Returned values: Ready status, Ready reason, Reconciling active, Degraded.
func migrationReadiness(phase, reason string) (metav1.ConditionStatus, string, bool, bool) {
	switch phase {
	case "Completed":
		if reason == "MigrationVerified" {
			return metav1.ConditionTrue, reason, false, false
		}
		return metav1.ConditionUnknown, reason, false, false
	case "Unknown":
		return metav1.ConditionUnknown, reason, false, false
	case "Blocked":
		if reason == "CancellationInProgress" || reason == "Cancelling" {
			return metav1.ConditionFalse, reason, true, false
		}
		return metav1.ConditionFalse, reason, false, true
	case "CancellationInProgress", "LocalWorkTerminationBlocked":
		return metav1.ConditionFalse, reason, false, true
	case "AwaitingBackupApproval", "AwaitingRestoreApproval", "AwaitingSourceStop",
		"AwaitingResumeApproval", "AwaitingManualCutover", "AwaitingVerification",
		"BackupReady", "ReadyToExecute", "BackupInProgress", "RestoreInProgress":
		return metav1.ConditionFalse, reason, true, false
	default:
		// Any unknown/not-yet-classified phase is uncertainty, not success.
		return metav1.ConditionUnknown, reason, false, false
	}
}

// applyMigrationConditions writes Ready, Reconciling and Degraded for the
// observed migration phase while preserving Progressing and any additional
// conditions written by adoption observers.
func applyMigrationConditions(conditions *[]metav1.Condition, generation int64, phase, reason, message string) bool {
	ready, readyReason, reconciling, degraded := migrationReadiness(phase, reason)
	changed := setReadyTransition(conditions, ready, readyReason, message, generation)
	if setReconcilingTransition(conditions, reconciling, message, generation) {
		changed = true
	}
	degradedReason := reasonAsExpected
	if degraded {
		degradedReason = reason
	}
	if setDegradedTransition(conditions, degraded, degradedReason, message, generation) {
		changed = true
	}
	return changed
}

// findCondition returns the stored condition with the given type, or nil.
func findCondition(conditions []metav1.Condition, conditionType string) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == conditionType {
			return &conditions[i]
		}
	}
	return nil
}

// conditionSnapshot is a read-only view of a resource's stored conditions used
// by the metrics collector and by condition tests.
type conditionSnapshot struct {
	Type               string
	Status             metav1.ConditionStatus
	Reason             string
	Message            string
	ObservedGeneration int64
}

func snapshotConditions(conditions []metav1.Condition) []conditionSnapshot {
	out := make([]conditionSnapshot, 0, len(conditions))
	for _, condition := range conditions {
		out = append(out, conditionSnapshot{
			Type:               condition.Type,
			Status:             condition.Status,
			Reason:             condition.Reason,
			Message:            condition.Message,
			ObservedGeneration: condition.ObservedGeneration,
		})
	}
	return out
}
