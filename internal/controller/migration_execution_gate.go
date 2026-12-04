package controller

import (
	"fmt"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

// MigrationExecutionGate verifies the controller-published safety evidence
// immediately before a worker attempt is claimed. Missing or stale status is
// not evidence and therefore blocks execution.
func MigrationExecutionGate(op *ha.HomeAssistantMigration) error {
	if op == nil || op.Status.Execution == nil || op.Status.Execution.Preflight == nil {
		return fmt.Errorf("migration execution preflight is unavailable")
	}
	required := map[string]bool{"execution-readiness": false}
	for _, check := range op.Status.Execution.Preflight.Checks {
		if _, wanted := required[check.ID]; wanted && check.Result == "Pass" {
			required[check.ID] = true
		}
	}
	for id, passed := range required {
		if !passed {
			return fmt.Errorf("migration execution blocked by %s", id)
		}
	}
	if !op.Status.Execution.Preflight.Ready {
		return fmt.Errorf("migration execution preflight is not ready")
	}
	return nil
}
