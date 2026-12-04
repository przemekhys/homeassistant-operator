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
	}{
		{"missing profile", MigrationIsolationReadiness{}, "IsolationProfileUnsupported"},
		{"missing probe", MigrationIsolationReadiness{Profile: migrationIsolationProfile}, "IsolationProbeUnavailable"},
		{"missing admission", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid"}, "IsolationAdmissionUnavailable"},
		{"missing cni", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid", AdmissionReady: true}, "NetworkPolicyEnforcementUnavailable"},
		{"missing rbac", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid", AdmissionReady: true, NetworkEnforced: true}, "MigrationWorkerRBACUnavailable"},
		{"ready", MigrationIsolationReadiness{Profile: migrationIsolationProfile, ProbeBoundUID: "migration-uid", AdmissionReady: true, NetworkEnforced: true, WorkerRBACReady: true}, "IsolationVerified"},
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
			if tc.want != "IsolationVerified" && got.Result == "Pass" {
				t.Fatalf("unsafe pass: %#v", got)
			}
		})
	}
}
