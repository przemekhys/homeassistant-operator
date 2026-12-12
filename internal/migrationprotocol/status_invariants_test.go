package migrationprotocol_test

import (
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
