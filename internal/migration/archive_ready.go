package migration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ReadValidatedBackupEvidence checks persistent bindings, not just a historical
// protected flag. It is used by the controller only after an owned validation
// Job has completed; the worker reopens and verifies bytes on the actual PVC.
func ReadValidatedBackupEvidence(
	ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, r ha.MigrationExecutionRequest,
) (*ArchiveDescriptor, *corev1.ConfigMap, error) {
	if op == nil || r.ArchiveStorage == nil || r.RecoveryKey == nil {
		return nil, nil, fmt.Errorf("archive binding unavailable")
	}
	if migrationprotocol.ValidateAccepted(op) != nil {
		return nil, nil, fmt.Errorf("archive request invalid")
	}
	if !acceptedBackupDispatched(op, r) {
		return nil, nil, fmt.Errorf("archive execution binding invalid")
	}
	if _, err := ReadPinnedCredential(ctx, reader, op.Namespace, r.RecoveryKey); err != nil {
		return nil, nil, err
	}
	receipt, err := observedBackupReceipt(ctx, reader, op, r)
	if err != nil {
		return nil, nil, err
	}
	if receipt.Phase != "Accepted" || isTerminalObservationReason(receipt.BlockedReason) {
		return nil, nil, fmt.Errorf("archive observation blocked")
	}
	if receipt.SourceVersion == "" {
		return nil, nil, fmt.Errorf("source version evidence unavailable; independent revalidation required")
	}
	pvc := &corev1.PersistentVolumeClaim{}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: r.ArchiveStorage.PVCName}, pvc); err != nil {
		return nil, nil, fmt.Errorf("archive PVC unavailable")
	}
	owner := metav1.GetControllerOf(pvc)
	if owner == nil || owner.UID != op.UID || pvc.UID == "" {
		return nil, nil, fmt.Errorf("archive PVC binding invalid")
	}
	e, err := readSourceEvidence(ctx, reader, op, r)
	if err != nil || validateSourceEvidence(*e, op, r, pvc, receipt) != nil {
		return nil, nil, fmt.Errorf("ArchiveProvenanceUnavailable")
	}
	for _, name := range []string{r.ArchiveStorage.DescriptorName, revalidatedDescriptorName(r.RequestID)} {
		if name == "" {
			continue
		}
		cm := &corev1.ConfigMap{}
		if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: name}, cm); err != nil {
			if !apierrors.IsNotFound(err) {
				return nil, nil, fmt.Errorf("archive descriptor unavailable")
			}
			continue
		}
		var d ArchiveDescriptor
		if cm.UID != "" && ownedImmutableEvidence(cm, op) &&
			migrationprotocol.Decode([]byte(cm.Data["descriptor.json"]), &d) == nil &&
			validatedDescriptorMatches(d, *e, r) {
			return &d, cm, nil
		}
	}
	return nil, nil, fmt.Errorf("archive descriptor invalid; revalidation required")
}

// ReadValidatedSourceVersion returns a source version only after the accepted
// backup receipt, pinned key and immutable archive evidence are all verified.
func ReadValidatedSourceVersion(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration) (string, error) {
	if op == nil {
		return "", fmt.Errorf("source version evidence unavailable")
	}
	for _, backup := range op.Spec.ExecutionRequests {
		if backup.Stage != "backup" {
			continue
		}
		if _, _, err := ReadValidatedBackupEvidence(ctx, reader, op, backup); err != nil {
			return "", fmt.Errorf("source version evidence unavailable")
		}
		source, err := ReadBackupSourceEvidence(ctx, reader, op, backup)
		if err != nil {
			return "", fmt.Errorf("source version evidence unavailable")
		}
		return source.HomeAssistantVersion, nil
	}
	return "", fmt.Errorf("source version evidence unavailable")
}

// readOnboardingArchiveEvidence rechecks the original backup receipt, source
// evidence, immutable descriptor and pinned recovery key for the next stage.
func readOnboardingArchiveEvidence(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, next ha.MigrationExecutionRequest) (*ArchiveDescriptor, error) {
	if op == nil || next.ArchiveRef == nil || (next.Stage != "upload" && next.Stage != "restore") {
		return nil, fmt.Errorf("archive evidence unavailable")
	}
	for _, backup := range op.Spec.ExecutionRequests {
		if backup.Stage != "backup" {
			continue
		}
		descriptor, cm, err := ReadValidatedBackupEvidence(ctx, reader, op, backup)
		if err != nil || descriptor == nil || cm == nil || next.ArchiveRef.Name != cm.Name ||
			next.ArchiveRef.UID != string(cm.UID) || next.ArchiveDigest != descriptor.Digest ||
			next.ArchivePVCUID != descriptor.PVCUID {
			return nil, fmt.Errorf("archive evidence unavailable")
		}
		return descriptor, nil
	}
	return nil, fmt.Errorf("archive evidence unavailable")
}

func acceptedBackupDispatched(op *ha.HomeAssistantMigration, r ha.MigrationExecutionRequest) bool {
	accepted, dispatched := false, false
	for _, request := range op.Spec.ExecutionRequests {
		if reflect.DeepEqual(request, r) {
			accepted = true
		}
	}
	for _, marker := range op.Spec.ExecutionDispatches {
		if marker.Stage == "backup" && marker.RequestID == r.RequestID {
			dispatched = true
		}
	}
	return accepted && dispatched
}

func validatedDescriptorMatches(d ArchiveDescriptor, e BackupSourceEvidence, r ha.MigrationExecutionRequest) bool {
	if r.RecoveryKey == nil {
		return false
	}
	digest, err := migrationprotocol.Digest(e)
	profile, profileOK := ArchiveProfileForVersion(e.HomeAssistantVersion)
	if d.Validation != nil && d.Validation.Profile == detectedArchiveProfile {
		profile, profileOK = detectedArchiveProfile, true
	}
	if err != nil || !profileOK || d.Version != "v1" || d.OperationUID != e.OperationUID || d.RequestID != r.RequestID ||
		d.SourceID != r.SourceID || d.PVCUID != e.PVCUID || d.JobID != e.JobID || d.BackupID != e.BackupID ||
		d.AgentID != e.AgentID || d.ScopeDigest != r.ScopeDigest || d.Size != e.Size || d.Filename != "backup.tar" ||
		d.DatabaseIncluded != e.IncludeDatabase || !d.Protected || !migrationprotocol.ValidDigest(d.Digest) || d.Validation == nil ||
		!SupportedArchiveProfile(d.Validation.Profile) {
		return false
	}
	want := ArchiveValidation{
		Profile: profile, ValidatorVersion: ArchiveValidatorVersion, CiphertextDigest: d.Digest,
		SourceEvidenceDigest: digest, KeyRef: *r.RecoveryKey, PayloadAuthenticated: true, StructureValid: true,
	}
	return reflect.DeepEqual(*d.Validation, want)
}

// validateStoredProfile authenticates, parses and hashes the same regular file
// descriptor. A producer must be terminated before the observer mounts the PVC.
type validatedArchiveReceipt struct {
	ArchiveReceipt
	Profile string
}

func validateStoredProfile(
	ctx context.Context, dir string, e BackupSourceEvidence, key []byte,
) (validatedArchiveReceipt, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return validatedArchiveReceipt{}, fmt.Errorf("archive storage unavailable")
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat("backup.tar")
	if err != nil || !info.Mode().IsRegular() || info.Size() != e.Size {
		return validatedArchiveReceipt{}, fmt.Errorf("ArchiveValidationFailed")
	}
	f, err := root.Open("backup.tar")
	if err != nil {
		return validatedArchiveReceipt{}, fmt.Errorf("archive unavailable")
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return validatedArchiveReceipt{}, fmt.Errorf("ArchiveValidationFailed")
	}
	expected := archiveMetadataExpectation{Slug: e.BackupID, IncludeDatabase: e.IncludeDatabase, Date: e.Date, SourceVersion: e.HomeAssistantVersion}
	profile, digest, size, err := detectArchiveProfile(ctx, f, key, expected)
	if ctx.Err() != nil {
		return validatedArchiveReceipt{}, fmt.Errorf("archive validation interrupted")
	}
	if errors.Is(err, errArchiveValidationLimit) {
		return validatedArchiveReceipt{}, errArchiveValidationLimit
	}
	if errors.Is(err, errUnsupportedArchiveProfile) {
		return validatedArchiveReceipt{}, errUnsupportedArchiveProfile
	}
	if err != nil || size != e.Size {
		return validatedArchiveReceipt{}, fmt.Errorf("ArchiveValidationFailed")
	}
	after, err := f.Stat()
	if err != nil || after.Size() != opened.Size() || after.ModTime() != opened.ModTime() {
		return validatedArchiveReceipt{}, fmt.Errorf("ArchiveValidationFailed")
	}
	return validatedArchiveReceipt{ArchiveReceipt: ArchiveReceipt{Digest: digest, Size: size}, Profile: profile}, nil
}
