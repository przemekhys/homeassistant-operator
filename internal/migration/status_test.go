package migration

import (
	"strings"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestPreflightForMigrationUnknownWithoutControllerObservation(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: types.UID("uid")}}
	got, err := PreflightForMigration(op)
	if err != nil {
		t.Fatal(err)
	}
	if got.Ready || len(got.Checks) != 1 || got.Checks[0].Result != "Unknown" {
		t.Fatalf("unexpected preflight: %#v", got)
	}
}

func TestPreflightForMigrationStaleObservationIsNotReady(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", Generation: 2},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			ObservedGeneration: 1,
			Preflight:          &hav1alpha1.MigrationPreflightStatus{Ready: true, Checks: []hav1alpha1.MigrationPreflightCheck{{ID: "target", Result: "Pass"}}},
		}},
	}
	view, err := PreflightForMigration(op)
	if err != nil || view.Ready || len(view.Checks) != 1 {
		t.Fatalf("stale observation = %#v, %v", view, err)
	}
}

func TestStatusViewsExcludeSecretReferences(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"},
		Status: hav1alpha1.HomeAssistantMigrationStatus{
			Phase:      "Blocked",
			Conditions: []metav1.Condition{{Type: "Progressing", Reason: "IsolationUnavailable", Message: "token=should-not-be-exported"}},
			Execution: &hav1alpha1.MigrationExecutionStatus{
				Preflight: &hav1alpha1.MigrationPreflightStatus{
					Ready: false,
					Checks: []hav1alpha1.MigrationPreflightCheck{{
						ID: "network", Result: "Fail", Reason: "policy missing", Remediation: "install policy",
					}},
				},
				NextActions: []hav1alpha1.MigrationNextAction{{ID: "repair-isolation"}},
			},
		},
	}
	status, err := StatusForMigration(op)
	if err != nil {
		t.Fatal(err)
	}
	if status.Reason != "IsolationUnavailable" || len(status.NextActions) != 1 {
		t.Fatalf("unexpected status: %#v", status)
	}
	preflight, err := PreflightForMigration(op)
	if err != nil {
		t.Fatal(err)
	}
	if preflight.Ready || preflight.Checks[0].Result != "Fail" {
		t.Fatalf("unexpected preflight: %#v", preflight)
	}
	for _, value := range []string{status.Reason, preflight.Checks[0].Reason, preflight.Checks[0].Remediation} {
		if strings.Contains(value, "token") {
			t.Fatalf("secret-like value in view: %q", value)
		}
	}
}
