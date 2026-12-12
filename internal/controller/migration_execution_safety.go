package controller

import "fmt"

// MigrationExecutionSafetyEvidence is supplied by direct reads performed by
// the controller. Each boolean represents a positive proof, never a default.
type MigrationExecutionSafetyEvidence struct {
	Isolation             MigrationIsolationReadiness
	AdmissionCertificate  bool
	CredentialsPinned     bool
	PoliciesExclusive     bool
	WorkerEffectiveRBAC   bool
	HostNetwork           bool
	IndividualControllers bool
}

func EvaluateMigrationExecutionSafety(e MigrationExecutionSafetyEvidence) (string, error) {
	switch {
	case e.HostNetwork:
		return "HostNetworkUnsupported", fmt.Errorf("migration worker hostNetwork is unsupported")
	case !e.IndividualControllers:
		return "ControllerIdentityUnavailable", fmt.Errorf("individual controller identities are required")
	case !e.AdmissionCertificate:
		return "AdmissionCertificateUnavailable", fmt.Errorf("admission certificate is unavailable")
	case !e.CredentialsPinned:
		return "CredentialBindingUnavailable", fmt.Errorf("migration credentials are not pinned")
	case !e.PoliciesExclusive:
		return "NetworkPolicyNotExclusive", fmt.Errorf("additional allowing NetworkPolicy detected")
	case !e.WorkerEffectiveRBAC:
		return "MigrationWorkerRBACUnavailable", fmt.Errorf("effective worker RBAC is unsafe")
	case e.Isolation.Profile != migrationIsolationProfile:
		return "IsolationProfileUnsupported", fmt.Errorf("isolation profile unsupported")
	case !e.Isolation.AdmissionReady || !e.Isolation.NetworkEnforced || !e.Isolation.WorkerRBACReady:
		return "IsolationEvidenceUnavailable", fmt.Errorf("isolation proof incomplete")
	}
	return "", nil
}
