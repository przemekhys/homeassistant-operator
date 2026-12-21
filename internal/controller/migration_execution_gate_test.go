package controller

import (
	"context"
	"testing"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRestoreTargetRetainsLegacyQualificationUntilRuntimeEvidence(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Namespace: "home"},
		Spec:       ha.HomeAssistantMigrationSpec{Target: ha.MigrationTarget{Name: "target", UID: "target-uid"}},
	}
	for _, tc := range []struct {
		name, version, uid string
		wantErr            bool
	}{
		{"qualified legacy", "2026.11.0", "target-uid", false},
		{"unconfirmed newer", "2027.1.0", "target-uid", true},
		{"changed identity", "2026.11.0", "other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &hav1.HomeAssistant{
				ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: types.UID(tc.uid)},
				Spec:       hav1.HomeAssistantSpec{Version: tc.version},
			}
			reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target).Build()
			err := checkRestoreTargetCompatibility(context.Background(), reader, op)
			if (err != nil) != tc.wantErr {
				t.Fatalf("compatibility error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestMigrationExecutionGateBackupCommandExceptionRequiresBoundAcknowledgement(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Status.Execution = &ha.MigrationExecutionStatus{ObservedGeneration: op.Generation,
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "backup-command", Stage: "backup", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed"},
			{ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending"},
		}}}
	if err := MigrationExecutionGateForStage(op, request.Stage); err != nil {
		t.Fatalf("bound single backup was rejected: %v", err)
	}
	if err := MigrationExecutionGateForStage(op, "restore"); err == nil {
		t.Fatal("backup exception or pending archive permitted restore")
	}
	op.Spec.Approvals[0].BackupCommandAcknowledged = false
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("revoked acknowledgement permitted backup")
	}
	op.Spec.Approvals[0].BackupCommandAcknowledged = true
	op.Status.Execution.Preflight.Checks[1].Result = "Fail"
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("known unavailable command permitted backup")
	}
	op.Status.Execution.Preflight.Checks[1].Result = "Unknown"
	op.Status.Execution.Preflight.Checks = append(op.Status.Execution.Preflight.Checks,
		ha.MigrationPreflightCheck{ID: "isolation", Stage: "restore", Result: "Unknown"})
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("unrelated unknown condition was ignored")
	}
}

func TestPublishedBackupPreflightKeepsCommandUnknown(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if _, err := acceptBackupRequest(ctx, kube, kube, op); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	reconciler := &HomeAssistantMigrationReconciler{}
	reconciler.publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	status := op.Status.Execution.Preflight
	if !status.Ready {
		t.Fatalf("bound backup acknowledgement rejected: %#v", status)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "backup-command" {
			found = true
			if check.Result != "Unknown" || check.Stage != "backup" || check.Reason == "" || check.Remediation == "" {
				t.Fatalf("command availability was misstated: %#v", check)
			}
		}
	}
	if !found {
		t.Fatal("published preflight omitted the unconfirmed command")
	}
	op.Spec.Approvals[0].BackupCommandAcknowledged = false
	reconciler.publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	if op.Status.Execution.Preflight.Ready {
		t.Fatal("revoked acknowledgement left preflight ready")
	}
}

func TestPublishedRestorePreflightDoesNotAssumeArchiveVerification(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	op.Spec.ExecutionRequests = append(op.Spec.ExecutionRequests, ha.MigrationExecutionRequest{Stage: "upload"})
	reconciler := &HomeAssistantMigrationReconciler{}
	reconciler.publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	status := op.Status.Execution.Preflight
	if status.Ready {
		t.Fatal("unobserved archive validation was treated as ready")
	}
	for _, check := range status.Checks {
		if check.ID == "archive-profile" {
			if check.Result != "Unknown" || check.Stage != "restore" || check.Reason == "" || check.Remediation == "" {
				t.Fatalf("unsafe archive status: %#v", check)
			}
			return
		}
	}
	t.Fatal("preflight omitted unverified archive for upload")
}

func TestMigrationExecutionGateRejectsStaleGeneration(t *testing.T) {
	op := &ha.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Generation: 3},
		Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
			ObservedGeneration: 2,
			Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
				{ID: "execution-readiness", Result: "Pass"},
			}},
		}},
	}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("stale preflight allowed execution")
	}
	op.Status.Execution.ObservedGeneration = op.Generation
	if err := MigrationExecutionGate(op); err != nil {
		t.Fatalf("current preflight rejected: %v", err)
	}
}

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

func TestMigrationExecutionGateDoesNotTreatUnknownCommandAsApproval(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "backup-command", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("unknown backup command enabled dispatch without a bound approval")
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

func TestMigrationExecutionGateRejectsMalformedStageEvenWhenPass(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "isolation", Stage: "restroe", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("invalid stage on a passing check allowed execution")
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
