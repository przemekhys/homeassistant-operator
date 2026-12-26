package controller

import (
	"fmt"
	"strings"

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
	switch stage {
	case "", "backup", "upload", "restore":
	default:
		return fmt.Errorf("migration execution stage is invalid")
	}
	if op == nil || op.Status.Execution == nil || op.Status.Execution.Preflight == nil {
		return fmt.Errorf("migration execution preflight is unavailable")
	}
	if op.Status.Execution.ObservedGeneration != op.Generation {
		return fmt.Errorf("migration execution preflight is stale")
	}
	ready := false
	var sourceCheck, archiveCheck *ha.MigrationPreflightCheck
	seen := make(map[string]struct{}, len(op.Status.Execution.Preflight.Checks))
	for _, check := range op.Status.Execution.Preflight.Checks {
		if strings.TrimSpace(check.ID) == "" || strings.TrimSpace(check.ID) != check.ID {
			return fmt.Errorf("migration execution preflight has an unnamed check")
		}
		if _, duplicate := seen[check.ID]; duplicate {
			return fmt.Errorf("migration execution preflight has duplicate check %s", check.ID)
		}
		seen[check.ID] = struct{}{}
		if check.ID == "source-backup" {
			observed := check
			sourceCheck = &observed
		}
		if check.ID == "archive-profile" {
			observed := check
			archiveCheck = &observed
		}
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
	if err := validateStagePreflightBindings(op, stage, seen, sourceCheck, archiveCheck); err != nil {
		return err
	}
	if !op.Status.Execution.Preflight.Ready {
		return fmt.Errorf("migration execution preflight is not ready")
	}
	return nil
}

func validateStagePreflightBindings(op *ha.HomeAssistantMigration, stage string, seen map[string]struct{}, sourceCheck, archiveCheck *ha.MigrationPreflightCheck) error {
	hasStage := false
	for _, request := range op.Spec.ExecutionRequests {
		hasStage = hasStage || request.Stage == stage
	}
	if stage == "backup" && hasStage {
		if _, ok := seen["backup-command"]; !ok {
			return fmt.Errorf("migration execution blocked by missing backup-command")
		}
		if _, ok := seen["source-backup"]; !ok {
			return fmt.Errorf("migration execution blocked by missing source-backup")
		}
		if op.Spec.SourceWorkload == nil || op.Spec.SourceWorkload.UID == "" || sourceCheck == nil ||
			sourceCheck.Stage != "backup" || sourceCheck.SubjectUID != op.Spec.SourceWorkload.UID {
			return fmt.Errorf("migration execution blocked by unbound source-backup")
		}
	}
	if hasStage && (stage == "backup" || stage == "upload" || stage == "restore") {
		if _, ok := seen["archive-profile"]; !ok {
			return fmt.Errorf("migration execution blocked by missing archive-profile")
		}
		if archiveCheck == nil || archiveCheck.Stage != "restore" {
			return fmt.Errorf("migration execution blocked by invalid archive-profile")
		}
		if stage == "backup" && op.Spec.Archive == nil &&
			(archiveCheck.Result != "Unknown" || archiveCheck.Reason != "ArchivePending") {
			return fmt.Errorf("migration execution blocked by invalid pending archive observation")
		}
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
