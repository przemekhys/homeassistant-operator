package controller

import (
	"context"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRecoveryUnknownReceiptPhaseIsInvalid(t *testing.T) {
	ctx := context.Background()
	old, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, old, old, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	op.Spec.ExecutionDispatches = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	observed := migrationStageObservation{OperationUID: string(op.UID), RequestID: request.RequestID, Stage: "backup", SourceID: request.SourceID, TargetUID: request.Target.UID, Phase: "Unknown"}
	phase, reason := migrationObservedStage(*request, observed)
	if phase != "Unknown" || reason != "ReceiptPhaseInvalid" {
		t.Fatalf("unknown result = %s/%s", phase, reason)
	}
	if len(op.Spec.ExecutionDispatches) != 1 || op.Spec.ExecutionDispatches[0].RequestID != request.RequestID {
		t.Fatalf("unknown result changed dispatch history: %#v", op.Spec.ExecutionDispatches)
	}
}

func TestRecoveryReconcileDoesNotRedispatchUnknownReceipt(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Finalizers = []string{migrationOperationFinalizer}
	marker := ha.MigrationExecutionAttempt{Stage: "backup", RequestID: request.RequestID}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{marker}
	op.Spec.ExecutionDispatches = []ha.MigrationExecutionAttempt{marker}
	kube = fake.NewClientBuilder().WithScheme(kube.Scheme()).WithStatusSubresource(op).WithObjects(op, modelTarget(op)).Build()
	executor := &modelTestStarter{kube: kube, modelTestExecutor: modelTestExecutor{observations: map[string]migrationStageObservation{
		"backup": {OperationUID: string(op.UID), RequestID: request.RequestID, Stage: "backup", SourceID: request.SourceID, TargetUID: request.Target.UID, Phase: "Unknown"},
	}}}
	r := &HomeAssistantMigrationReconciler{Client: kube, Scheme: kube.Scheme(), stageObserver: executor}
	for i := 0; i < 2; i++ {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(op)}); err != nil {
			t.Fatal(err)
		}
	}
	stored := &ha.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), stored); err != nil {
		t.Fatal(err)
	}
	if executor.starts != 0 || stored.Status.Phase != "Unknown" || len(stored.Spec.ExecutionDispatches) != 1 || stored.Spec.ExecutionDispatches[0] != marker {
		t.Fatalf("reconcile changed dispatch history: starts=%d phase=%s dispatches=%v", executor.starts, stored.Status.Phase, stored.Spec.ExecutionDispatches)
	}
}
