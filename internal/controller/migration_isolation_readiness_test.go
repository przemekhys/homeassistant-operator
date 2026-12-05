package controller

import (
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestEvaluateMigrationIsolationIsFailClosed(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{UID: types.UID("migration-uid")}}
	cases := []struct {
		name      string
		readiness MigrationIsolationReadiness
		want      string
		result    string
	}{
		{"missing profile", MigrationIsolationReadiness{}, "IsolationProfileUnsupported", "Unknown"},
		{"missing probe", MigrationIsolationReadiness{Profile: migrationIsolationProfile}, "IsolationProbeUnavailable", "Unknown"},
		{"missing admission", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid"}, "IsolationAdmissionUnavailable", "Unknown"},
		{"missing cni", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid", AdmissionReady: true}, "NetworkPolicyEnforcementUnavailable", "Unknown"},
		{"missing rbac", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid", AdmissionReady: true, NetworkEnforced: true}, "MigrationWorkerRBACUnavailable", "Fail"},
		{"ready", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid", AdmissionReady: true, NetworkEnforced: true, WorkerRBACReady: true}, "IsolationVerified", "Pass"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := evaluateMigrationIsolation(op, tc.readiness)
			if err != nil {
				t.Fatal(err)
			}
			if got.Reason != tc.want {
				t.Fatalf("reason = %q, want %q (%#v)", got.Reason, tc.want, got)
			}
			if got.Result != tc.result {
				t.Fatalf("result = %q, want %q", got.Result, tc.result)
			}
		})
	}
}
