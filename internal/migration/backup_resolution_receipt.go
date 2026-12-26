package migration

import (
	"context"
	"fmt"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// observedBackupReceipt requires a persisted response to the original dispatch.
// User-supplied IDs, even inside immutable evidence, are observation hints and
// cannot establish which backup resulted from that dispatch.
func observedBackupReceipt(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, r ha.MigrationExecutionRequest) (*BackupDispatchReceipt, error) {
	if op == nil || reader == nil || !acceptedBackupDispatched(op, r) || migrationprotocol.ValidateAccepted(op) != nil {
		return nil, fmt.Errorf("backup dispatch binding invalid")
	}
	receipt, err := ReadWorkerBackupReceipt(ctx, reader, op, r)
	if err != nil || receipt.Phase != "Accepted" || !nativeBackupIDPattern.MatchString(receipt.JobID) {
		return nil, fmt.Errorf("backup outcome unknown")
	}
	return receipt, nil
}
