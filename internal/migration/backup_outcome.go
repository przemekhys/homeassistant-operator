package migration

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// BackupOutcomeView never claims that an indicated backup originated from an
// attempt without an independently persisted accepted dispatch receipt.
type BackupOutcomeView struct {
	State    string `json:"state"`
	Reason   string `json:"reason"`
	Guidance string `json:"guidance,omitempty"`
}

func backupOutcomeBinding(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, candidate string) (*ha.MigrationExecutionRequest, error) {
	if op == nil || op.UID == "" || op.Spec.CancelRequested || !op.DeletionTimestamp.IsZero() ||
		migrationprotocol.AbortRequested(op) || migrationprotocol.ValidateAccepted(op) != nil || !nativeBackupIDPattern.MatchString(candidate) ||
		op.Spec.SourceWorkload == nil || op.Spec.SourceWorkload.UID == "" {
		return nil, fmt.Errorf("backup outcome binding unavailable")
	}
	if !backupOutcomeSourceApprovalsBound(op) {
		return nil, fmt.Errorf("backup outcome binding unavailable")
	}
	for i := range op.Spec.ExecutionRequests {
		r := &op.Spec.ExecutionRequests[i]
		if r.Stage != "backup" {
			continue
		}
		if !acceptedBackupDispatched(op, *r) || !backupOutcomeInputsBound(op, r) {
			return nil, fmt.Errorf("backup outcome binding unavailable")
		}
		receipt, err := ReadWorkerBackupReceipt(ctx, reader, op, *r)
		if err != nil || receipt.Phase != "Accepted" || receipt.JobID != candidate ||
			CheckVersionDirection(receipt.SourceVersion, receipt.SourceVersion) != nil {
			return nil, fmt.Errorf("backup outcome binding unavailable")
		}
		if _, err := ReadPinnedCredential(ctx, reader, op.Namespace, r.SourceToken); err != nil {
			return nil, fmt.Errorf("backup outcome binding unavailable")
		}
		if _, err := ReadPinnedCredential(ctx, reader, op.Namespace, r.RecoveryKey); err != nil {
			return nil, fmt.Errorf("backup outcome binding unavailable")
		}
		return r, nil
	}
	return nil, fmt.Errorf("backup outcome binding unavailable")
}

func backupOutcomeSourceApprovalsBound(op *ha.HomeAssistantMigration) bool {
	sourceBindings := map[string]bool{}
	for _, approval := range op.Spec.Approvals {
		if approval.ID == "backup" || approval.ID == "backup-settings-stable" {
			if _, duplicate := sourceBindings[approval.ID]; duplicate {
				return false
			}
			sourceBindings[approval.ID] = approval.SourceUID == op.Spec.SourceWorkload.UID
		}
	}
	return sourceBindings["backup"] && sourceBindings["backup-settings-stable"]
}

func backupOutcomeInputsBound(op *ha.HomeAssistantMigration, r *ha.MigrationExecutionRequest) bool {
	return r.SourceEndpoint == op.Spec.SourceEndpoint && r.ScopeDigest == op.Spec.BackupScopeDigest &&
		reflect.DeepEqual(r.ArchiveStorage, op.Spec.ArchiveStorage) && op.Spec.SourceTokenSecretRef != nil && op.Spec.RecoveryKeySecretRef != nil &&
		(op.Spec.SourceTokenSecretRef.Optional == nil || !*op.Spec.SourceTokenSecretRef.Optional) &&
		(op.Spec.RecoveryKeySecretRef.Optional == nil || !*op.Spec.RecoveryKeySecretRef.Optional) &&
		op.Spec.SourceTokenSecretRef.Name == r.SourceToken.Name && op.Spec.SourceTokenSecretRef.Key == r.SourceToken.Key &&
		op.Spec.RecoveryKeySecretRef.Name == r.RecoveryKey.Name && op.Spec.RecoveryKeySecretRef.Key == r.RecoveryKey.Key
}

// ValidateBackupOutcomeBinding re-reads the original receipt and pinned
// credentials. It does not validate archive bytes or authorize a new dispatch.
func ValidateBackupOutcomeBinding(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, candidate string) error {
	_, err := backupOutcomeBinding(ctx, reader, op, candidate)
	return err
}

// RequestBackupOutcomeObservation records a read-only observation hint only
// after explicit confirmation and a matching durable receipt. It never writes a
// receipt, changes dispatch history, or treats the hint as a verified archive.
func RequestBackupOutcomeObservation(ctx context.Context, kube client.Client, namespace, name, candidate string, confirm bool) (BackupOutcomeView, error) {
	unknown := BackupOutcomeView{State: "Unknown", Reason: "OriginalDispatchEvidenceUnavailable",
		Guidance: "Do not retry automatically. A new attempt requires a new operation and new approval; two backups, concurrent work, storage use, and retention effects are possible."}
	if ctx == nil || kube == nil || namespace == "" || name == "" || !nativeBackupIDPattern.MatchString(candidate) {
		return unknown, fmt.Errorf("backup outcome request is invalid")
	}
	op := &ha.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, op); err != nil {
		return unknown, fmt.Errorf("migration operation unavailable")
	}
	request, err := backupOutcomeBinding(ctx, kube, op, candidate)
	if err != nil {
		return unknown, nil
	}
	if !confirm {
		return BackupOutcomeView{State: "ConfirmationRequired", Reason: "ReadOnlyObservationNotRequested"}, nil
	}
	hint := migrationprotocol.Evidence{Version: "v1", Stage: "backup", OperationUID: string(op.UID), RequestID: request.RequestID,
		SourceID: request.SourceID, TargetUID: request.Target.UID, BackupID: candidate}
	hintName := "migration-resolution-" + strings.TrimPrefix(request.RequestID, "sha256:")[:40]
	cm, err := createImmutableEvidence(ctx, kube, kube.Scheme(), op, hintName, "result.json", hint)
	if err != nil || cm.UID == "" {
		return unknown, fmt.Errorf("backup observation hint unavailable")
	}
	resolution := ha.MigrationResolution{Version: "v1", Stage: "backup", RequestID: request.RequestID, Decision: "ObserveExternalResult",
		EvidenceRef: &ha.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: cm.Name, UID: string(cm.UID), Key: "result.json"}}
	key := client.ObjectKeyFromObject(op)
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current := &ha.HomeAssistantMigration{}
		if err := kube.Get(ctx, key, current); err != nil || current.UID != op.UID {
			return fmt.Errorf("migration operation unavailable")
		}
		currentRequest, err := backupOutcomeBinding(ctx, kube, current, candidate)
		if err != nil || !reflect.DeepEqual(*currentRequest, *request) {
			return fmt.Errorf("backup outcome binding changed")
		}
		existing, err := migrationprotocol.ObservationResolution(current, "backup", request.RequestID)
		if err != nil {
			return fmt.Errorf("backup observation is ambiguous")
		}
		if existing != nil {
			if !reflect.DeepEqual(*existing, resolution) {
				return fmt.Errorf("a different backup observation already exists")
			}
			return nil
		}
		current.Spec.Resolutions = append(current.Spec.Resolutions, resolution)
		return kube.Update(ctx, current)
	})
	if err != nil {
		// A lost update response is not a reason to append another resolution.
		// A subsequent invocation can re-read the exact persisted binding.
		return unknown, fmt.Errorf("backup observation request outcome unavailable")
	}
	return BackupOutcomeView{State: "ObservationRequested", Reason: "ArchiveVerificationStillRequired"}, nil
}
