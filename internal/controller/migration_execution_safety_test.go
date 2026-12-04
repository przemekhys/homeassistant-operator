package controller

import (
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestMigrationExecutionSafetyFailsClosedForEveryMissingProof(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("operation")},
	}
	ready := MigrationIsolationReadiness{
		Profile: migrationIsolationProfile, ProbeBoundUID: "operation",
		AdmissionReady: true, NetworkEnforced: true, WorkerRBACReady: true,
	}
	cases := []struct {
		name      string
		readiness MigrationIsolationReadiness
		want      string
	}{
		{"missing admission", func() MigrationIsolationReadiness { r := ready; r.AdmissionReady = false; return r }(), "IsolationAdmissionUnavailable"},
		{"excessive worker rbac", func() MigrationIsolationReadiness { r := ready; r.WorkerRBACReady = false; return r }(), "MigrationWorkerRBACUnavailable"},
		{"additional allowing policy", func() MigrationIsolationReadiness { r := ready; r.NetworkEnforced = false; return r }(), "NetworkPolicyEnforcementUnavailable"},
		{"stale probe", func() MigrationIsolationReadiness { r := ready; r.ProbeBoundUID = "old-operation"; return r }(), "IsolationProbeUnavailable"},
		{"credential replacement", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "operation", AdmissionReady: true, NetworkEnforced: true}, "MigrationWorkerRBACUnavailable"},
		{"unsupported profile", func() MigrationIsolationReadiness { r := ready; r.Profile = "label-only"; return r }(), "IsolationProfileUnsupported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check, err := evaluateMigrationIsolation(op, tc.readiness)
			if err != nil {
				t.Fatal(err)
			}
			if check.Reason != tc.want || check.Result == "Pass" {
				t.Fatalf("unsafe safety decision: %#v, want %s", check, tc.want)
			}
		})
	}
}
