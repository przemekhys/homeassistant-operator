package controller

import (
	"context"
	"fmt"
	"reflect"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	migrationpkg "github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// publishRestoreBinding derives the reviewable restore intent exclusively from
// the already validated, operation-bound backup descriptor. It never approves
// a restore or replaces a previously recorded intent.
func publishRestoreBinding(ctx context.Context, writer client.Client, reader client.Reader, op *ha.HomeAssistantMigration) (bool, error) {
	var backup *ha.MigrationExecutionRequest
	for i := range op.Spec.ExecutionRequests {
		if op.Spec.ExecutionRequests[i].Stage == "backup" {
			backup = &op.Spec.ExecutionRequests[i]
			break
		}
	}
	if backup == nil {
		return false, fmt.Errorf("backup request unavailable")
	}
	descriptor, _, err := migrationpkg.ReadValidatedBackupEvidence(ctx, reader, op, *backup)
	if err != nil {
		return false, fmt.Errorf("validated archive unavailable")
	}
	archive := &ha.MigrationArchive{BackupID: descriptor.BackupID, AgentID: descriptor.AgentID, Digest: descriptor.Digest}
	scope, err := migrationprotocol.Digest(struct {
		Version              string `json:"version"`
		ArchiveDigest        string `json:"archiveDigest"`
		RestoreDatabase      bool   `json:"restoreDatabase"`
		RestoreHomeAssistant bool   `json:"restoreHomeAssistant"`
	}{"v1", descriptor.Digest, descriptor.DatabaseIncluded, true})
	if err != nil {
		return false, err
	}
	if op.Spec.Archive != nil || op.Spec.RestoreScopeDigest != "" {
		if !reflect.DeepEqual(op.Spec.Archive, archive) || op.Spec.RestoreScopeDigest != scope {
			return false, fmt.Errorf("restore intent conflicts with validated archive")
		}
		return false, nil
	}
	updated := op.DeepCopy()
	updated.Spec.Archive = archive
	updated.Spec.RestoreScopeDigest = scope
	if err := writer.Update(ctx, updated); err != nil {
		return false, fmt.Errorf("restore intent update was not confirmed")
	}
	return true, nil
}
