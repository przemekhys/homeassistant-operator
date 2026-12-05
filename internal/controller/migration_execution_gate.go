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
		if check.Result != "Pass" {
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
