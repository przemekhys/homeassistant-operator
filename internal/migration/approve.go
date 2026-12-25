package migration

import (
	"context"
	"fmt"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

// approvalRetryAttempts bounds how many times a transient resourceVersion
// conflict may be retried. A retry is allowed only while the approval identity
// (operation, stage and every bound digest) stays identical; any change forces
// a new human decision instead of silently approving different evidence.
const approvalRetryAttempts = 5

func CreateApprovalPreview(ctx context.Context, reader client.Reader, namespace, name, stage string) (migrationprotocol.ApprovalPreview, error) {
	op := &hav1alpha1.HomeAssistantMigration{}
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, op); err != nil {
		return migrationprotocol.ApprovalPreview{}, err
	}
	return migrationprotocol.NewApprovalPreview(op, stage)
}

// ApproveStage reads the operation immediately before recording an approval.
// It never reuses client-supplied preview data, so a changed operation must be
// reviewed again. A bounded retry tolerates a concurrent status write, but it
// re-reads and rejects any change to the approval's bound evidence.
func ApproveStage(ctx context.Context, kube client.Client, namespace, name, stage string, acknowledgement ...bool) (migrationprotocol.ApprovalPreview, error) {
	ack := len(acknowledgement) == 1 && acknowledgement[0]
	if stage == "backup" && !ack {
		return migrationprotocol.ApprovalPreview{}, fmt.Errorf("backup command acknowledgement is required")
	}
	var baseline *approvalBinding
	for attempt := 0; attempt < approvalRetryAttempts; attempt++ {
		op := &hav1alpha1.HomeAssistantMigration{}
		if err := kube.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, op); err != nil {
			return migrationprotocol.ApprovalPreview{}, err
		}
		preview, digest, err := readApprovalBinding(op, stage)
		if err != nil {
			return migrationprotocol.ApprovalPreview{}, err
		}
		if baseline == nil {
			baseline = &approvalBinding{preview: preview, digest: digest, archiveStorage: op.Spec.ArchiveStorage.DeepCopy()}
		} else if !baseline.matches(preview, digest, op.Spec.ArchiveStorage) {
			return migrationprotocol.ApprovalPreview{}, fmt.Errorf(
				"migration evidence changed while recording the approval; review the current state and confirm again",
			)
		}
		if approvalRecorded(op, preview, digest, ack) {
			return preview, nil
		}
		if err := recordApproval(op, preview, digest, ack); err != nil {
			return migrationprotocol.ApprovalPreview{}, err
		}
		if err := kube.Update(ctx, op); err == nil {
			return preview, nil
		} else if !apierrors.IsConflict(err) {
			return migrationprotocol.ApprovalPreview{}, fmt.Errorf("record approval: %w", err)
		}
	}
	return migrationprotocol.ApprovalPreview{}, fmt.Errorf(
		"record approval: concurrent updates did not settle; review the operation and retry",
	)
}

// ApplyApprovalPreview records a saved review. The saved preview must match the
// authoritative operation at the start. A concurrent status write may change
// only the resourceVersion; the durable review identity still has to match.
func ApplyApprovalPreview(ctx context.Context, kube client.Client, namespace, name string, preview migrationprotocol.ApprovalPreview, acknowledgement ...bool) error {
	ack := len(acknowledgement) == 1 && acknowledgement[0]
	if preview.ApprovalID == "backup" && !ack {
		return fmt.Errorf("backup command acknowledgement is required")
	}
	var baseline *approvalBinding
	for attempt := 0; attempt < approvalRetryAttempts; attempt++ {
		op := &hav1alpha1.HomeAssistantMigration{}
		if err := kube.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, op); err != nil {
			return err
		}
		digest := approvalDigest(op, preview)
		if baseline != nil && !reflect.DeepEqual(baseline.archiveStorage, op.Spec.ArchiveStorage) {
			return fmt.Errorf("migration evidence changed while recording the approval; review the current state and confirm again")
		}
		if approvalRecorded(op, preview, digest, ack) {
			return nil
		}
		current, digest, err := readApprovalBinding(op, preview.ApprovalID)
		if err != nil {
			return fmt.Errorf("approval preview is stale or does not match authoritative operation")
		}
		if baseline == nil {
			// The first read is the saved preview: resourceVersion is part of
			// its staleness fence, not of the durable approval identity.
			saved := approvalBinding{preview: preview, digest: digest, archiveStorage: op.Spec.ArchiveStorage.DeepCopy()}
			if current.ResourceVersion != preview.ResourceVersion || !saved.matches(current, digest, op.Spec.ArchiveStorage) {
				return fmt.Errorf("approval preview is stale or does not match authoritative operation")
			}
			baseline = &saved
		} else if !baseline.matches(current, digest, op.Spec.ArchiveStorage) {
			return fmt.Errorf("migration evidence changed while recording the approval; review the current state and confirm again")
		}
		if err := recordApproval(op, current, digest, ack); err != nil {
			return err
		}
		if err := kube.Update(ctx, op); err == nil {
			return nil
		} else if !apierrors.IsConflict(err) {
			return err
		}
	}
	return fmt.Errorf("record approval: concurrent updates did not settle; review the operation and retry")
}

type approvalBinding struct {
	preview        migrationprotocol.ApprovalPreview
	digest         string
	archiveStorage *hav1alpha1.MigrationArchiveStorage
}

func (b approvalBinding) matches(preview migrationprotocol.ApprovalPreview, digest string, storage *hav1alpha1.MigrationArchiveStorage) bool {
	return b.preview.ReviewID == preview.ReviewID &&
		b.preview.OperationUID == preview.OperationUID &&
		b.preview.ApprovalID == preview.ApprovalID &&
		b.preview.TargetUID == preview.TargetUID &&
		b.preview.SourceUID == preview.SourceUID &&
		b.preview.SourceID == preview.SourceID &&
		b.preview.ArchiveDigest == preview.ArchiveDigest &&
		b.preview.ScopeDigest == preview.ScopeDigest &&
		b.preview.VerificationDigest == preview.VerificationDigest &&
		b.preview.ResultDigest == preview.ResultDigest &&
		b.preview.BackupCommandNotice == preview.BackupCommandNotice &&
		b.digest == digest &&
		reflect.DeepEqual(b.archiveStorage, storage)
}

func readApprovalBinding(op *hav1alpha1.HomeAssistantMigration, stage string) (migrationprotocol.ApprovalPreview, string, error) {
	preview, err := migrationprotocol.NewApprovalPreview(op, stage)
	if err != nil {
		return migrationprotocol.ApprovalPreview{}, "", err
	}
	return preview, approvalDigest(op, preview), nil
}

func approvalRecorded(op *hav1alpha1.HomeAssistantMigration, preview migrationprotocol.ApprovalPreview, digest string, ack bool) bool {
	for _, approval := range op.Spec.Approvals {
		uidBound := approval.OperationUID == preview.OperationUID ||
			(approval.OperationUID == "" && preview.ApprovalID != "backup" && preview.ApprovalID != "backup-settings-stable")
		if approval.ID == preview.ApprovalID && approval.Approved && uidBound &&
			approval.Digest == digest && approval.TargetUID == preview.TargetUID &&
			approval.SourceUID == preview.SourceUID && approval.ArchiveDigest == preview.ArchiveDigest &&
			approval.ScopeDigest == preview.ScopeDigest && approval.VerificationDigest == preview.VerificationDigest &&
			(!ack || preview.ApprovalID != "backup" || approval.BackupCommandAcknowledged) {
			return true
		}
	}
	return false
}

func approvalFor(preview migrationprotocol.ApprovalPreview, digest string, ack bool) hav1alpha1.MigrationApproval {
	return hav1alpha1.MigrationApproval{
		ID: preview.ApprovalID, OperationUID: preview.OperationUID, Digest: digest, TargetUID: preview.TargetUID,
		SourceUID: preview.SourceUID, ArchiveDigest: preview.ArchiveDigest, ScopeDigest: preview.ScopeDigest,
		VerificationDigest: preview.VerificationDigest, Approved: true,
		BackupCommandAcknowledged: preview.ApprovalID == "backup" && ack,
	}
}

func recordApproval(op *hav1alpha1.HomeAssistantMigration, preview migrationprotocol.ApprovalPreview, digest string, ack bool) error {
	for i := range op.Spec.Approvals {
		existing := &op.Spec.Approvals[i]
		if existing.ID != preview.ApprovalID {
			continue
		}
		if (preview.ApprovalID == "backup" || preview.ApprovalID == "backup-settings-stable") &&
			existing.OperationUID == "" && existing.Approved && existing.Digest == digest &&
			existing.TargetUID == preview.TargetUID && existing.SourceUID == preview.SourceUID &&
			existing.ArchiveDigest == preview.ArchiveDigest && existing.ScopeDigest == preview.ScopeDigest &&
			existing.VerificationDigest == preview.VerificationDigest {
			*existing = approvalFor(preview, digest, ack)
			return nil
		}
		if preview.ApprovalID == "backup" && ack && existing.Approved &&
			existing.Digest == digest && existing.TargetUID == preview.TargetUID &&
			existing.OperationUID == preview.OperationUID &&
			existing.SourceUID == preview.SourceUID && existing.ArchiveDigest == preview.ArchiveDigest &&
			existing.ScopeDigest == preview.ScopeDigest && existing.VerificationDigest == preview.VerificationDigest &&
			!existing.BackupCommandAcknowledged {
			existing.BackupCommandAcknowledged = true
			return nil
		}
		return fmt.Errorf("existing approval differs; review the migration before confirming")
	}
	op.Spec.Approvals = append(op.Spec.Approvals, approvalFor(preview, digest, ack))
	return nil
}

func approvalDigest(op *hav1alpha1.HomeAssistantMigration, preview migrationprotocol.ApprovalPreview) string {
	switch preview.ApprovalID {
	case "backup-settings-stable", "backup", "source-stop":
		return op.Spec.ReportID
	case "resume":
		return preview.ResultDigest
	default:
		return preview.ReviewID
	}
}
