package migration

import (
	"context"
	"fmt"
	"reflect"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type BackupRetryView struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// AcknowledgeBackupRetry records an informed risk decision on an already-created
// independent operation. It neither creates an operation nor approves or sends
// a backup. Ordinary preflight and separate backup approvals remain mandatory.
func AcknowledgeBackupRetry(ctx context.Context, kube client.Client, namespace, oldName, newName string, confirm, acknowledged bool) (BackupRetryView, error) {
	var empty BackupRetryView
	if ctx == nil || kube == nil || namespace == "" || oldName == "" || newName == "" || oldName == newName || !confirm || !acknowledged {
		return empty, fmt.Errorf("new attempt requires confirmation and duplicate-risk acknowledgement")
	}
	oldKey := client.ObjectKey{Namespace: namespace, Name: oldName}
	nextKey := client.ObjectKey{Namespace: namespace, Name: newName}
	var expectedOrigin *ha.MigrationRetryOrigin
	var expectedApproval *ha.MigrationApproval
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		old := &ha.HomeAssistantMigration{}
		next := &ha.HomeAssistantMigration{}
		if kube.Get(ctx, oldKey, old) != nil || kube.Get(ctx, nextKey, next) != nil {
			return fmt.Errorf("retry operations unavailable")
		}
		origin, err := migrationprotocol.ValidateRetryPair(old, next)
		if err != nil {
			return fmt.Errorf("retry operations are not safely bound")
		}
		vd, err := migrationprotocol.VerificationDigest(next.Spec.Verification)
		if err != nil {
			return fmt.Errorf("retry verification unavailable")
		}
		approval := ha.MigrationApproval{ID: "retry-risk", Approved: true, OperationUID: string(next.UID),
			Digest: origin.RequestID, SourceUID: next.Spec.SourceWorkload.UID, TargetUID: next.Spec.Target.UID,
			ScopeDigest: next.Spec.BackupScopeDigest, VerificationDigest: vd}
		if expectedOrigin != nil && (!reflect.DeepEqual(origin, expectedOrigin) || !reflect.DeepEqual(&approval, expectedApproval)) {
			return fmt.Errorf("retry bindings changed")
		}
		expectedOrigin, expectedApproval = origin, &approval
		if next.Spec.RetryOf != nil && !reflect.DeepEqual(next.Spec.RetryOf, origin) {
			return fmt.Errorf("retry origin already differs")
		}
		for _, existing := range next.Spec.Approvals {
			if existing.ID == "retry-risk" {
				if next.Spec.RetryOf == nil || !reflect.DeepEqual(existing, approval) {
					return fmt.Errorf("retry acknowledgement already differs")
				}
				return nil
			}
		}
		next.Spec.RetryOf = origin
		next.Spec.Approvals = append(next.Spec.Approvals, approval)
		return kube.Update(ctx, next)
	})
	if err != nil {
		// If the write response was lost, only an exact re-read of both bound
		// records can confirm this decision; never create a second attempt.
		current := &ha.HomeAssistantMigration{}
		if expectedOrigin == nil || expectedApproval == nil || kube.Get(ctx, nextKey, current) != nil ||
			!reflect.DeepEqual(current.Spec.RetryOf, expectedOrigin) || !containsRetryApproval(current, *expectedApproval) {
			return empty, fmt.Errorf("retry acknowledgement outcome unavailable")
		}
	}
	return BackupRetryView{State: "RiskAcknowledged", Reason: "FreshBackupApprovalsAndPreflightRequired"}, nil
}

func containsRetryApproval(op *ha.HomeAssistantMigration, expected ha.MigrationApproval) bool {
	matches := 0
	for _, approval := range op.Spec.Approvals {
		if approval.ID == "retry-risk" {
			if !reflect.DeepEqual(approval, expected) {
				return false
			}
			matches++
		}
	}
	return matches == 1
}

// VerifyBackupRetryOrigin re-reads the original operation by name and UID.
// The original marker is evidence of a spent attempt, not of its outcome.
func VerifyBackupRetryOrigin(ctx context.Context, reader client.Reader, next *ha.HomeAssistantMigration) error {
	if next == nil {
		return fmt.Errorf("retry operation unavailable")
	}
	if next.Spec.RetryOf == nil {
		return nil
	}
	if ctx == nil || reader == nil || next.Namespace == "" {
		return fmt.Errorf("retry origin unavailable")
	}
	origin := next.Spec.RetryOf
	old := &ha.HomeAssistantMigration{}
	if reader.Get(ctx, client.ObjectKey{Namespace: next.Namespace, Name: origin.Name}, old) != nil ||
		string(old.UID) != origin.UID || !old.DeletionTimestamp.IsZero() || migrationprotocol.ValidateAccepted(old) != nil ||
		old.Spec.SourceID != next.Spec.SourceID || old.Spec.Target != next.Spec.Target ||
		old.Spec.SourceWorkload == nil || next.Spec.SourceWorkload == nil ||
		!reflect.DeepEqual(old.Spec.SourceWorkload, next.Spec.SourceWorkload) || next.Spec.ArchiveStorage == nil {
		return fmt.Errorf("retry origin unavailable or changed")
	}
	for _, request := range old.Spec.ExecutionRequests {
		if request.Stage != "backup" || request.RequestID != origin.RequestID || request.ArchiveStorage == nil {
			continue
		}
		if request.ArchiveStorage.PVCName == next.Spec.ArchiveStorage.PVCName ||
			request.ArchiveStorage.DescriptorName == next.Spec.ArchiveStorage.DescriptorName {
			return fmt.Errorf("retry archive storage is not independent")
		}
		for _, marker := range old.Spec.ExecutionDispatches {
			if marker.Stage == "backup" && marker.RequestID == request.RequestID {
				return nil
			}
		}
	}
	return fmt.Errorf("retry original dispatch unavailable")
}
