package controller

import (
	"fmt"
	"strings"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

const migrationIsolationProfile = "enforced-networkpolicy-v1"

// MigrationIsolationReadiness is an explicitly supplied, independently
// observed readiness result. It intentionally cannot be inferred from a
// NetworkPolicy object or an environment variable: neither proves CNI
// enforcement nor a ready fail-closed admission webhook.
type MigrationIsolationReadiness struct {
	Profile         string
	AdmissionReady  bool
	NetworkEnforced bool
	WorkerRBACReady bool
	ProbeBoundUID   string
}

func evaluateMigrationIsolation(
	op *hav1alpha1.HomeAssistantMigration,
	readiness MigrationIsolationReadiness,
) (hav1alpha1.MigrationPreflightCheck, error) {
	check := hav1alpha1.MigrationPreflightCheck{ID: "isolation"}
	if op == nil || strings.TrimSpace(string(op.UID)) == "" {
		return check, fmt.Errorf("migration isolation requires an operation UID")
	}
	if readiness.Profile != migrationIsolationProfile {
		check.Result = "Unknown"
		check.Reason = "IsolationProfileUnsupported"
		check.Remediation = "configure the enforced-networkpolicy-v1 profile"
		return check, nil
	}
	if readiness.ProbeBoundUID != string(op.UID) {
		check.Result = "Unknown"
		check.Reason = "IsolationProbeUnavailable"
		check.Remediation = "run a current isolation probe bound to this migration"
		return check, nil
	}
	if !readiness.AdmissionReady {
		check.Result = "Unknown"
		check.Reason = "IsolationAdmissionUnavailable"
		check.Remediation = "restore the fail-closed migration admission webhook"
		return check, nil
	}
	if !readiness.NetworkEnforced {
		check.Result = "Unknown"
		check.Reason = "NetworkPolicyEnforcementUnavailable"
		check.Remediation = "use a cluster with verified NetworkPolicy enforcement"
		return check, nil
	}
	if !readiness.WorkerRBACReady {
		check.Result = "Fail"
		check.Reason = "MigrationWorkerRBACUnavailable"
		check.Remediation = "repair the per-stage worker ServiceAccount, Role, and RoleBinding"
		return check, nil
	}
	check.Result = "Pass"
	check.Reason = "IsolationVerified"
	return check, nil
}
