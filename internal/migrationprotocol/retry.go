package migrationprotocol

import (
	"fmt"
	"reflect"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

// ValidateRetryPair validates intent only. It never authorises a backup POST
// and does not establish that the original external outcome is known.
func ValidateRetryPair(old, next *ha.HomeAssistantMigration) (*ha.MigrationRetryOrigin, error) {
	if !independentRetryOperations(old, next) {
		return nil, fmt.Errorf("new retry operation is not independent")
	}
	for _, approval := range next.Spec.Approvals {
		if approval.ID == "backup" || approval.ID == "backup-settings-stable" {
			return nil, fmt.Errorf("retry risk must be accepted before backup approvals")
		}
	}
	for _, request := range old.Spec.ExecutionRequests {
		if request.Stage != "backup" || request.ArchiveStorage == nil {
			continue
		}
		dispatched := false
		for _, marker := range old.Spec.ExecutionDispatches {
			if marker.Stage == "backup" && marker.RequestID == request.RequestID {
				dispatched = true
			}
		}
		if !dispatched || request.ArchiveStorage.PVCName == next.Spec.ArchiveStorage.PVCName ||
			request.ArchiveStorage.DescriptorName == next.Spec.ArchiveStorage.DescriptorName {
			return nil, fmt.Errorf("original backup dispatch or separate storage unavailable")
		}
		return &ha.MigrationRetryOrigin{Name: old.Name, UID: string(old.UID), RequestID: request.RequestID}, nil
	}
	return nil, fmt.Errorf("original backup dispatch unavailable")
}

func independentRetryOperations(old, next *ha.HomeAssistantMigration) bool {
	if old == nil || next == nil || old.UID == "" || next.UID == "" || old.UID == next.UID ||
		old.Namespace == "" || old.Namespace != next.Namespace || old.Name == next.Name ||
		!old.DeletionTimestamp.IsZero() || !next.DeletionTimestamp.IsZero() ||
		next.Spec.CancelRequested || AbortRequested(next) || next.Spec.ExecutionProtocol != "v1" ||
		ValidateAccepted(old) != nil || ValidateAccepted(next) != nil ||
		old.Spec.SourceID != next.Spec.SourceID || old.Spec.Target != next.Spec.Target ||
		old.Spec.SourceWorkload == nil || next.Spec.SourceWorkload == nil ||
		!reflect.DeepEqual(old.Spec.SourceWorkload, next.Spec.SourceWorkload) ||
		next.Spec.ArchiveStorage == nil || !ValidDigest(next.Spec.BackupScopeDigest) ||
		len(next.Spec.ExecutionRequests) != 0 || len(next.Spec.ExecutionAttempts) != 0 || len(next.Spec.ExecutionDispatches) != 0 {
		return false
	}
	return true
}
