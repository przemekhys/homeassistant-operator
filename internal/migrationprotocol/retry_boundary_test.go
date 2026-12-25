package migrationprotocol_test

import (
	"reflect"
	"strings"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func TestSeparateBackupOperationRequiresFreshApprovalAndRequestIdentity(t *testing.T) {
	old := testutil.ValidOperation()
	oldRequest := testutil.AcceptedBackupRequest(old)
	oldRequest.BackupCommandAcknowledged = true
	var err error
	oldRequest.RequestID, err = migrationprotocol.RequestID(oldRequest)
	if err != nil {
		t.Fatal(err)
	}
	old.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{oldRequest}
	old.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: oldRequest.RequestID}}
	old.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), old.Spec.ExecutionAttempts...)
	before := old.DeepCopy()
	next := testutil.ValidOperation()
	next.Name, next.UID = "separate-operation", "separate-uid"
	newRequest := testutil.AcceptedBackupRequest(next)
	newRequest.BackupCommandAcknowledged = true
	newRequest.RequestID, err = migrationprotocol.RequestID(newRequest)
	if err != nil {
		t.Fatal(err)
	}
	if newRequest.RequestID == oldRequest.RequestID || newRequest.OperationUID == oldRequest.OperationUID {
		t.Fatal("separate operations share a backup request identity")
	}
	if err := migrationprotocol.ValidateNewRequest(next, newRequest); err == nil {
		t.Fatal("new operation accepted a backup without its own approvals")
	}
	next.Spec.Approvals = []ha.MigrationApproval{
		{ID: "backup", Approved: true, Digest: newRequest.ReportID, SourceUID: testutil.SourceUID,
			TargetUID: newRequest.Target.UID, ScopeDigest: newRequest.ScopeDigest,
			VerificationDigest: newRequest.VerificationDigest, BackupCommandAcknowledged: true},
		{ID: "backup-settings-stable", Approved: true, Digest: newRequest.ReportID, SourceUID: testutil.SourceUID,
			TargetUID: newRequest.Target.UID, ScopeDigest: newRequest.ScopeDigest},
	}
	for i := range next.Spec.Approvals {
		next.Spec.Approvals[i].OperationUID = string(next.UID)
	}
	if err := migrationprotocol.ValidateNewRequest(next, newRequest); err != nil {
		t.Fatalf("independently approved operation rejected: %v", err)
	}
	if !reflect.DeepEqual(old, before) || migrationprotocol.ValidateAccepted(old) != nil {
		t.Fatal("new operation changed historical one-shot evidence")
	}
}

// This test is intentionally red until T044 binds fresh approvals to the new
// operation; the existing v1 approval fields do not yet provide that binding.
func TestOldBackupApprovalCannotAuthorizeAnotherOperation(t *testing.T) {
	old := testutil.ValidOperation()
	oldRequest := testutil.AcceptedBackupRequest(old)
	oldRequest.BackupCommandAcknowledged = true
	var err error
	oldRequest.RequestID, err = migrationprotocol.RequestID(oldRequest)
	if err != nil {
		t.Fatal(err)
	}
	old.Spec.Approvals = []ha.MigrationApproval{
		{ID: "backup", Approved: true, OperationUID: string(old.UID), Digest: oldRequest.ReportID, SourceUID: testutil.SourceUID,
			TargetUID: oldRequest.Target.UID, ScopeDigest: oldRequest.ScopeDigest,
			VerificationDigest: oldRequest.VerificationDigest, BackupCommandAcknowledged: true},
		{ID: "backup-settings-stable", Approved: true, OperationUID: string(old.UID), Digest: oldRequest.ReportID, SourceUID: testutil.SourceUID,
			TargetUID: oldRequest.Target.UID, ScopeDigest: oldRequest.ScopeDigest},
	}
	if err := migrationprotocol.ValidateNewRequest(old, oldRequest); err != nil {
		t.Fatalf("old approval fixture invalid: %v", err)
	}
	next := testutil.ValidOperation()
	next.Name, next.UID = "separate-operation", "separate-uid"
	next.Spec.Approvals = append([]ha.MigrationApproval(nil), old.Spec.Approvals...)
	newRequest := testutil.AcceptedBackupRequest(next)
	newRequest.BackupCommandAcknowledged = true
	newRequest.RequestID, err = migrationprotocol.RequestID(newRequest)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrationprotocol.ValidateNewRequest(next, newRequest); err == nil {
		t.Fatal("approval copied from the old operation authorised a new backup")
	}
}

func TestRetryBackupRequiresRiskConsentBoundToNewOperationAndOrigin(t *testing.T) {
	old := testutil.ValidOperation()
	oldRequest := testutil.AcceptedBackupRequest(old)
	next := testutil.ValidOperation()
	next.Name, next.UID = "separate-operation", "separate-uid"
	next.Spec.RetryOf = &ha.MigrationRetryOrigin{Name: old.Name, UID: string(old.UID), RequestID: oldRequest.RequestID}
	request := testutil.AcceptedBackupRequest(next)
	request.BackupCommandAcknowledged = true
	var err error
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	next.Spec.Approvals = []ha.MigrationApproval{
		{ID: "backup", Approved: true, OperationUID: string(next.UID), Digest: request.ReportID, SourceUID: testutil.SourceUID,
			TargetUID: request.Target.UID, ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest, BackupCommandAcknowledged: true},
		{ID: "backup-settings-stable", Approved: true, OperationUID: string(next.UID), Digest: request.ReportID, SourceUID: testutil.SourceUID,
			TargetUID: request.Target.UID, ScopeDigest: request.ScopeDigest},
	}
	if err := migrationprotocol.ValidateNewRequest(next, request); err == nil {
		t.Fatal("retry accepted without risk acknowledgement")
	}
	risk := ha.MigrationApproval{ID: "retry-risk", Approved: true, OperationUID: string(next.UID),
		Digest: oldRequest.RequestID, SourceUID: testutil.SourceUID, TargetUID: request.Target.UID,
		ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest}
	next.Spec.Approvals = append(next.Spec.Approvals, risk)
	if err := migrationprotocol.ValidateNewRequest(next, request); err != nil {
		t.Fatalf("bound risk and backup approvals rejected: %v", err)
	}
	for _, mutate := range []func(*ha.MigrationApproval){
		func(a *ha.MigrationApproval) { a.OperationUID = "different-operation" },
		func(a *ha.MigrationApproval) { a.Digest = "sha256:" + strings.Repeat("b", 64) },
		func(a *ha.MigrationApproval) { a.Approved = false },
	} {
		changed := next.DeepCopy()
		mutate(&changed.Spec.Approvals[2])
		if err := migrationprotocol.ValidateNewRequest(changed, request); err == nil {
			t.Fatal("foreign or revoked risk consent authorised retry")
		}
	}
}

func TestRetryPairRejectsReusedIdentityAndResources(t *testing.T) {
	old := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(old)
	old.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	old.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	old.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), old.Spec.ExecutionAttempts...)
	next := testutil.ValidOperation()
	next.Name, next.UID = "separate", "new-uid"
	next.Spec.ArchiveStorage = &ha.MigrationArchiveStorage{PVCName: "new-archive", DescriptorName: "new-descriptor"}
	if _, err := migrationprotocol.ValidateRetryPair(old, next); err != nil {
		t.Fatalf("separate pair rejected: %v", err)
	}
	for _, change := range []func(*ha.HomeAssistantMigration){
		func(n *ha.HomeAssistantMigration) { n.UID = old.UID },
		func(n *ha.HomeAssistantMigration) { n.Name = old.Name },
		func(n *ha.HomeAssistantMigration) { n.Spec.SourceWorkload.UID = "replacement" },
		func(n *ha.HomeAssistantMigration) { n.Spec.Target.UID = "replacement" },
		func(n *ha.HomeAssistantMigration) { n.Spec.ArchiveStorage.PVCName = old.Spec.ArchiveStorage.PVCName },
		func(n *ha.HomeAssistantMigration) {
			n.Spec.ArchiveStorage.DescriptorName = old.Spec.ArchiveStorage.DescriptorName
		},
		func(n *ha.HomeAssistantMigration) { n.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request} },
	} {
		changed := next.DeepCopy()
		change(changed)
		if _, err := migrationprotocol.ValidateRetryPair(old, changed); err == nil {
			t.Fatal("unsafe retry pair accepted")
		}
	}
}
