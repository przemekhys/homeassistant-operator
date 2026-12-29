package migrationprotocol_test

import (
	"encoding/json"
	"strings"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func TestExecutionRecordsRemainBoundAndLimitedToThreeStages(t *testing.T) {
	op := testutil.ValidOperation()
	backup := testutil.AcceptedBackupRequest(op)
	op.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{backup}
	op.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: backup.RequestID}}
	if err := migrationprotocol.ValidateAccepted(op); err != nil {
		t.Fatalf("accepted backup should validate: %v", err)
	}

	tooMany := op.DeepCopy()
	tooMany.Spec.ExecutionAttempts = append(tooMany.Spec.ExecutionAttempts,
		hav1alpha1.MigrationExecutionAttempt{Stage: "upload", RequestID: backup.RequestID},
		hav1alpha1.MigrationExecutionAttempt{Stage: "restore", RequestID: backup.RequestID},
		hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: backup.RequestID},
	)
	if err := migrationprotocol.ValidateAccepted(tooMany); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("more than three execution stages accepted: %v", err)
	}

	restoreWithoutUpload := op.DeepCopy()
	restoreWithoutUpload.Spec.ExecutionRequests = append(restoreWithoutUpload.Spec.ExecutionRequests,
		hav1alpha1.MigrationExecutionRequest{Version: "v1", Stage: "restore", RequestID: backup.RequestID, OperationUID: string(op.UID), SourceID: op.Spec.SourceID, Target: op.Spec.Target, ReportID: op.Spec.ReportID},
	)
	if err := migrationprotocol.ValidateAccepted(restoreWithoutUpload); err == nil {
		t.Fatal("restore without a bound accepted upload was accepted")
	}
}

func TestAcceptedRequestBindingsAndOneShotRecords(t *testing.T) {
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	op.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{request}
	op.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	op.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}

	// Historical requests remain readable without re-creating or re-approving them.
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrationprotocol.ParseRequest(raw); err != nil {
		t.Fatalf("historical request rejected: %v", err)
	}
	if err := migrationprotocol.ValidateAccepted(op); err != nil {
		t.Fatalf("accepted request rejected without current approvals: %v", err)
	}

	for _, tc := range []struct {
		name   string
		mutate func(*hav1alpha1.HomeAssistantMigration)
	}{
		{"operation UID", func(o *hav1alpha1.HomeAssistantMigration) { o.UID = "other" }},
		{"target UID", func(o *hav1alpha1.HomeAssistantMigration) { o.Spec.Target.UID = "other" }},
		{"request digest", func(o *hav1alpha1.HomeAssistantMigration) {
			o.Spec.ExecutionRequests[0].ScopeDigest = "sha256:" + strings.Repeat("b", 64)
		}},
		{"attempt stage", func(o *hav1alpha1.HomeAssistantMigration) { o.Spec.ExecutionAttempts[0].Stage = "restore" }},
		{"dispatch without attempt", func(o *hav1alpha1.HomeAssistantMigration) { o.Spec.ExecutionAttempts = nil }},
		{"duplicate dispatch", func(o *hav1alpha1.HomeAssistantMigration) {
			o.Spec.ExecutionDispatches = append(o.Spec.ExecutionDispatches, o.Spec.ExecutionDispatches[0])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := op.DeepCopy()
			tc.mutate(changed)
			if err := migrationprotocol.ValidateAccepted(changed); err == nil {
				t.Fatal("invalid binding accepted")
			}
		})
	}
}

func TestNewBackupRequiresBothIndependentlyBoundApprovals(t *testing.T) {
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	request.BackupCommandAcknowledged = true
	var err error
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup", Approved: true, SourceUID: testutil.SourceUID, TargetUID: request.Target.UID, Digest: request.ReportID, ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest, BackupCommandAcknowledged: true},
		{ID: "backup-settings-stable", Approved: true, SourceUID: testutil.SourceUID, TargetUID: request.Target.UID, Digest: request.ReportID, ScopeDigest: request.ScopeDigest},
	}
	for i := range op.Spec.Approvals {
		op.Spec.Approvals[i].OperationUID = string(op.UID)
	}
	if err := migrationprotocol.ValidateNewRequest(op, request); err != nil {
		t.Fatalf("bound approvals rejected: %v", err)
	}
	for _, index := range []int{0, 1} {
		t.Run(op.Spec.Approvals[index].ID, func(t *testing.T) {
			changed := op.DeepCopy()
			changed.Spec.Approvals[index].Approved = false
			if err := migrationprotocol.ValidateNewRequest(changed, request); err == nil {
				t.Fatal("request accepted without required approval")
			}
			changed = op.DeepCopy()
			changed.Spec.Approvals[index].ScopeDigest = "sha256:" + strings.Repeat("b", 64)
			if err := migrationprotocol.ValidateNewRequest(changed, request); err == nil {
				t.Fatal("request accepted with approval for a different scope")
			}
		})
	}
}

func TestNewBackupRejectsReplacedOrUnapprovedSourceWorkload(t *testing.T) {
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	request.BackupCommandAcknowledged = true
	var err error
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup", Approved: true, SourceUID: testutil.SourceUID, TargetUID: request.Target.UID, Digest: request.ReportID, ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest, BackupCommandAcknowledged: true},
		{ID: "backup-settings-stable", Approved: true, SourceUID: testutil.SourceUID, TargetUID: request.Target.UID, Digest: request.ReportID, ScopeDigest: request.ScopeDigest},
	}
	for i := range op.Spec.Approvals {
		op.Spec.Approvals[i].OperationUID = string(op.UID)
	}
	if err := migrationprotocol.ValidateNewRequest(op, request); err != nil {
		t.Fatalf("bound source rejected: %v", err)
	}
	for _, change := range []string{"replacement", "missing", "backup approval", "settings approval"} {
		t.Run(change, func(t *testing.T) {
			changed := op.DeepCopy()
			switch change {
			case "replacement":
				changed.Spec.SourceWorkload.UID = "replacement"
			case "missing":
				changed.Spec.SourceWorkload = nil
			case "backup approval":
				changed.Spec.Approvals[0].SourceUID = ""
			case "settings approval":
				changed.Spec.Approvals[1].SourceUID = ""
			}
			if err := migrationprotocol.ValidateNewRequest(changed, request); err == nil {
				t.Fatal("backup accepted without source-bound approvals")
			}
		})
	}
}

func TestNewBackupRequiresDurableCommandAcknowledgement(t *testing.T) {
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	op.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup", Approved: true, SourceUID: testutil.SourceUID, TargetUID: request.Target.UID, Digest: request.ReportID, ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest},
		{ID: "backup-settings-stable", Approved: true, SourceUID: testutil.SourceUID, TargetUID: request.Target.UID, Digest: request.ReportID, ScopeDigest: request.ScopeDigest},
	}
	for i := range op.Spec.Approvals {
		op.Spec.Approvals[i].OperationUID = string(op.UID)
	}
	if err := migrationprotocol.ValidateNewRequest(op, request); err == nil {
		t.Fatal("new backup was accepted without a durable acknowledgement")
	}
	// Legacy accepted requests must remain readable after an upgrade.
	op.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{request}
	if err := migrationprotocol.ValidateAccepted(op); err != nil {
		t.Fatalf("historical accepted request no longer readable: %v", err)
	}
	op.Spec.ExecutionRequests = nil
	request.BackupCommandAcknowledged = true
	var err error
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrationprotocol.ValidateNewRequest(op, request); err == nil {
		t.Fatal("request assertion without an approval acknowledgement was accepted")
	}
	op.Spec.Approvals[0].BackupCommandAcknowledged = true
	if err := migrationprotocol.ValidateNewRequest(op, request); err != nil {
		t.Fatalf("new request with bound acknowledgement rejected: %v", err)
	}
}

func TestUpgradeReadsLegacyDispatchWithoutAuthorisingNewBackup(t *testing.T) {
	old := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(old) // Historical request has no acknowledgement field.
	old.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup", Approved: true, Digest: old.Spec.ReportID, SourceUID: testutil.SourceUID, TargetUID: old.Spec.Target.UID, ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest},
		{ID: "backup-settings-stable", Approved: true, Digest: old.Spec.ReportID, SourceUID: testutil.SourceUID, TargetUID: old.Spec.Target.UID, ScopeDigest: request.ScopeDigest},
	}
	old.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{request}
	marker := hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: request.RequestID}
	old.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{marker}
	old.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{marker}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var restored hav1alpha1.HomeAssistantMigration
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if err := migrationprotocol.ValidateAccepted(&restored); err != nil {
		t.Fatalf("historical record unreadable after upgrade: %v", err)
	}
	if err := migrationprotocol.ValidateNewRequest(&restored, request); err == nil {
		t.Fatal("historical approval authorised a new backup")
	}
	restored.Spec.ExecutionDispatches[0].RequestID = "sha256:" + strings.Repeat("f", 64)
	if err := migrationprotocol.ValidateAccepted(&restored); err == nil {
		t.Fatal("replacement dispatch was accepted as the historical record")
	}
}
