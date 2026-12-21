package controller

import (
	"fmt"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	migrationpkg "github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

// MigrationExecutionGate verifies the controller-published safety evidence
// immediately before a worker attempt is claimed. Missing or stale status is
// not evidence and therefore blocks execution.
func MigrationExecutionGate(op *ha.HomeAssistantMigration) error {
	return MigrationExecutionGateForStage(op, "")
}

// MigrationExecutionGateForStage permits only the explicitly specified
// pre-backup exceptions. Unknown IDs, stages and results remain fail-closed.
func MigrationExecutionGateForStage(op *ha.HomeAssistantMigration, stage string) error {
	if op == nil || op.Status.Execution == nil || op.Status.Execution.Preflight == nil {
		return fmt.Errorf("migration execution preflight is unavailable")
	}
	if op.Status.Execution.ObservedGeneration != op.Generation {
		return fmt.Errorf("migration execution preflight is stale")
	}
	ready := false
	seen := make(map[string]struct{}, len(op.Status.Execution.Preflight.Checks))
	for _, check := range op.Status.Execution.Preflight.Checks {
		if check.ID == "" {
			return fmt.Errorf("migration execution preflight has an unnamed check")
		}
		if _, duplicate := seen[check.ID]; duplicate {
			return fmt.Errorf("migration execution preflight has duplicate check %s", check.ID)
		}
		seen[check.ID] = struct{}{}
		switch check.Stage {
		case "", "all", "preparation", "backup", "upload", "restore":
		default:
			return fmt.Errorf("migration execution preflight has invalid check stage")
		}
		if check.Result != "Pass" {
			if !migrationpkg.PreflightCheckRequired(op, stage, check) {
				continue
			}
			return fmt.Errorf("migration execution blocked by %s", check.ID)
		}
		ready = ready || check.ID == "execution-readiness"
	}
	if !ready {
		return fmt.Errorf("migration execution blocked by execution-readiness")
	}
	if !op.Status.Execution.Preflight.Ready {
		return fmt.Errorf("migration execution preflight is not ready")
	}
	return nil
}

func backupCommandAcknowledged(op *ha.HomeAssistantMigration) bool {
	if migrationprotocol.ValidateAccepted(op) != nil {
		return false
	}
	for _, request := range op.Spec.ExecutionRequests {
		if request.Stage == "backup" {
			return request.BackupCommandAcknowledged && migrationprotocol.ValidateNewRequest(op, request) == nil
		}
	}
	return false
}
