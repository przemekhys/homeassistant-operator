package testutil

import (
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func TestFixturesDescribeBoundOperationWithoutSecretValues(t *testing.T) {
	operation := ValidOperation()
	request := AcceptedBackupRequest(operation)
	request.BackupCommandAcknowledged = true
	var err error
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	verification, err := migrationprotocol.VerificationDigest(operation.Spec.Verification)
	if err != nil {
		t.Fatal(err)
	}
	operation.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup-settings-stable", OperationUID: string(operation.UID), SourceUID: SourceUID, Digest: operation.Spec.ReportID, ScopeDigest: request.ScopeDigest, TargetUID: TargetUID, Approved: true},
		{ID: "backup", OperationUID: string(operation.UID), SourceUID: SourceUID, Digest: operation.Spec.ReportID, ScopeDigest: request.ScopeDigest, TargetUID: TargetUID, VerificationDigest: verification, BackupCommandAcknowledged: true, Approved: true},
	}
	if err := migrationprotocol.ValidateNewRequest(operation, request); err != nil {
		t.Fatalf("valid operation/request fixture: %v", err)
	}
	if request.OperationUID != OperationUID || request.RequestID == "" {
		t.Fatalf("invalid accepted request fixture: %#v", request)
	}
	if operation.Spec.SourceTokenSecretRef.Name == "" || operation.Spec.SourceTokenSecretRef.Key != "token" {
		t.Fatal("fixture must use a secret reference, not a token value")
	}
}
