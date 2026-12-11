package migration

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func CreateApprovalPreview(ctx context.Context, reader client.Reader, namespace, name, stage string) (migrationprotocol.ApprovalPreview, error) {
	op := &hav1alpha1.HomeAssistantMigration{}
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, op); err != nil {
		return migrationprotocol.ApprovalPreview{}, err
	}
	return migrationprotocol.NewApprovalPreview(op, stage)
}

// ApproveStage reads the operation immediately before recording an approval.
// It never reuses client-supplied preview data, so a changed operation must be
// reviewed again. Update uses the read resourceVersion for optimistic
// concurrency and leaves unrelated spec fields intact.
func ApproveStage(ctx context.Context, kube client.Client, namespace, name, stage string) (migrationprotocol.ApprovalPreview, error) {
	op := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, op); err != nil {
		return migrationprotocol.ApprovalPreview{}, err
	}
	preview, err := migrationprotocol.NewApprovalPreview(op, stage)
	if err != nil {
		return migrationprotocol.ApprovalPreview{}, err
	}
	digest := approvalDigest(op, preview)
	for _, approval := range op.Spec.Approvals {
		if approval.ID == preview.ApprovalID && approval.Approved &&
			approval.Digest == digest && approval.TargetUID == preview.TargetUID &&
			approval.SourceUID == preview.SourceUID && approval.ArchiveDigest == preview.ArchiveDigest &&
			approval.ScopeDigest == preview.ScopeDigest && approval.VerificationDigest == preview.VerificationDigest {
			return preview, nil
		}
	}
	op.Spec.Approvals = append(op.Spec.Approvals, hav1alpha1.MigrationApproval{
		ID: preview.ApprovalID, Digest: digest, TargetUID: preview.TargetUID,
		SourceUID: preview.SourceUID, ArchiveDigest: preview.ArchiveDigest, ScopeDigest: preview.ScopeDigest,
		VerificationDigest: preview.VerificationDigest, Approved: true,
	})
	if err := kube.Update(ctx, op); err != nil {
		return migrationprotocol.ApprovalPreview{}, fmt.Errorf("record approval: %w", err)
	}
	return preview, nil
}

func ApplyApprovalPreview(ctx context.Context, kube client.Client, namespace, name string, preview migrationprotocol.ApprovalPreview) error {
	op := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, op); err != nil {
		return err
	}
	digest := approvalDigest(op, preview)
	for _, approval := range op.Spec.Approvals {
		if approval.ID == preview.ApprovalID && approval.Approved &&
			approval.Digest == digest && approval.TargetUID == preview.TargetUID &&
			approval.SourceUID == preview.SourceUID && approval.ArchiveDigest == preview.ArchiveDigest &&
			approval.ScopeDigest == preview.ScopeDigest && approval.VerificationDigest == preview.VerificationDigest {
			return nil
		}
	}
	current, err := migrationprotocol.NewApprovalPreview(op, preview.ApprovalID)
	if err != nil || current.ReviewID != preview.ReviewID || current.OperationUID != preview.OperationUID ||
		current.ResourceVersion != preview.ResourceVersion {
		return fmt.Errorf("approval preview is stale or does not match authoritative operation")
	}
	digest = approvalDigest(op, current)
	op.Spec.Approvals = append(op.Spec.Approvals, hav1alpha1.MigrationApproval{
		ID: current.ApprovalID, Digest: digest, TargetUID: current.TargetUID,
		SourceUID: current.SourceUID, ArchiveDigest: current.ArchiveDigest, ScopeDigest: current.ScopeDigest,
		VerificationDigest: current.VerificationDigest, Approved: true,
	})
	return kube.Update(ctx, op)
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
