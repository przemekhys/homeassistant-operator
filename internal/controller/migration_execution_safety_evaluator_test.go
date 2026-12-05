package controller

import "testing"

func TestEvaluateMigrationExecutionSafetyFailsClosed(t *testing.T) {
	ready := MigrationExecutionSafetyEvidence{
		Isolation:            MigrationIsolationReadiness{Profile: migrationIsolationProfile, AdmissionReady: true, NetworkEnforced: true, WorkerRBACReady: true},
		AdmissionCertificate: true, CredentialsPinned: true, PoliciesExclusive: true, WorkerEffectiveRBAC: true, IndividualControllers: true,
	}
	if code, err := EvaluateMigrationExecutionSafety(ready); err != nil || code != "" {
		t.Fatalf("ready evidence blocked: %q %v", code, err)
	}
	cases := []struct {
		name   string
		mutate func(*MigrationExecutionSafetyEvidence)
		want   string
	}{
		{"host network", func(e *MigrationExecutionSafetyEvidence) { e.HostNetwork = true }, "HostNetworkUnsupported"},
		{"credentials", func(e *MigrationExecutionSafetyEvidence) { e.CredentialsPinned = false }, "CredentialBindingUnavailable"},
		{"policy", func(e *MigrationExecutionSafetyEvidence) { e.PoliciesExclusive = false }, "NetworkPolicyNotExclusive"},
		{"worker can mutate source", func(e *MigrationExecutionSafetyEvidence) { e.WorkerEffectiveRBAC = false }, "MigrationWorkerRBACUnavailable"},
		{"controller identity", func(e *MigrationExecutionSafetyEvidence) { e.IndividualControllers = false }, "ControllerIdentityUnavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evidence := ready
			tc.mutate(&evidence)
			if code, err := EvaluateMigrationExecutionSafety(evidence); err == nil || code != tc.want {
				t.Fatalf("code=%q err=%v", code, err)
			}
		})
	}
}
