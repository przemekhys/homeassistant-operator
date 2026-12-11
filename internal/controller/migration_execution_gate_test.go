package controller

import (
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestMigrationExecutionGateRequiresSafetyAndProbe(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err != nil {
		t.Fatal(err)
	}
	op.Status.Execution.Preflight.Checks[0].Result = "Unknown"
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("unknown readiness allowed worker execution")
	}
}

func TestProductionWorkerRequiresExecutionGate(t *testing.T) {
	op := &ha.HomeAssistantMigration{}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("production execution accepted without preflight")
	}
}

func TestMigrationExecutionGateRejectsNonPassingPublishedChecks(t *testing.T) {
	for _, id := range []string{"isolation", "execution-safety"} {
		for _, result := range []string{"Fail", "Unknown"} {
			t.Run(id+"/"+result, func(t *testing.T) {
				op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
					Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
						{ID: "execution-readiness", Result: "Pass"},
						{ID: id, Result: result},
					}},
				}}}
				if err := MigrationExecutionGate(op); err == nil {
					t.Fatal("non-passing published check allowed execution")
				}
			})
		}
	}
}

func TestMigrationExecutionGateRejectsDuplicateChecks(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "isolation", Result: "Pass"},
			{ID: "isolation", Result: "Fail"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("duplicate check allowed execution")
	}
}

func TestMigrationExecutionGateRejectsDisabledOrInvalidExecutionProfile(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err != nil {
		t.Fatal(err)
	}
	op.Status.Execution.Preflight.Ready = false
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("non-ready execution profile allowed")
	}
}
