package controller

import (
	"context"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestRecoveryUnknownReceiptDoesNotCreateNewDispatch(t *testing.T) {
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
	observed := migrationStageObservation{OperationUID: string(op.UID), RequestID: request.RequestID, Stage: "backup", Phase: "Unknown"}
	phase, reason := migrationObservedStage(*request, observed)
	if phase != "Unknown" || reason == "" {
		t.Fatalf("unknown result = %s/%s", phase, reason)
	}
	if len(op.Spec.ExecutionDispatches) != 1 || op.Spec.ExecutionDispatches[0].RequestID != request.RequestID {
		t.Fatalf("unknown result changed dispatch history: %#v", op.Spec.ExecutionDispatches)
	}
}
