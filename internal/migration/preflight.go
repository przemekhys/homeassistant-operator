package migration

import (
	"context"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func observeTargetReadiness(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration) hav1alpha1.MigrationPreflightCheck {
	check := hav1alpha1.MigrationPreflightCheck{ID: "target", Stage: "preparation", Result: "Unknown", Reason: "TargetUnavailable"}
	if reader == nil || op == nil || op.Namespace == "" || op.Spec.Target.Name == "" || op.Spec.Target.UID == "" {
		return check
	}
	target := &hav1.HomeAssistant{}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: op.Spec.Target.Name}, target); err != nil {
		return check
	}
	if string(target.UID) != op.Spec.Target.UID || !target.DeletionTimestamp.IsZero() {
		check.Result, check.Reason = "Fail", "TargetIdentityMismatch"
		return check
	}
	check.SubjectUID = string(target.UID)
	if CheckVersionDirection(target.Spec.Version, target.Spec.Version) != nil {
		check.Reason = "TargetVersionUncomparable"
		check.Remediation = "configure a comparable stable Home Assistant version"
		return check
	}
	if !SupportedHomeAssistantVersion(target.Spec.Version) {
		check.Result, check.Reason = "Fail", "UnsupportedTargetVersion"
		check.Remediation = UnsupportedVersionRemediation(target.Spec.Version)
		return check
	}
	if target.Spec.Alpha == nil || target.Spec.Alpha.MigrationRestore == nil || !target.Spec.Alpha.MigrationRestore.Enabled ||
		(target.Spec.Bootstrap != nil && target.Spec.Bootstrap.Enabled) ||
		(target.Spec.HostNetwork != nil && *target.Spec.HostNetwork) || target.Spec.AdditionalVolumes != nil {
		check.Result, check.Reason = "Fail", "UnsupportedTargetLayout"
		return check
	}
	pvc := &corev1.PersistentVolumeClaim{}
	err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: target.Name + "-data"}, pvc)
	switch {
	case apierrors.IsNotFound(err):
		check.Result, check.Reason = "Pass", "NewTargetAvailable"
	case err != nil:
		check.Reason = "TargetPVCUnavailable"
	default:
		owner := metav1.GetControllerOf(pvc)
		if op.UID == "" || owner == nil || owner.UID != op.UID {
			check.Result, check.Reason = "Fail", "TargetPVCCollision"
		} else {
			check.Result, check.Reason = "Pass", "TargetPVCOwned"
		}
	}
	return check
}

// Target layout and declared version are not evidence of the runtime restore
// capability. A later stage must replace this Unknown with live evidence.
func observeTargetCapability() hav1alpha1.MigrationPreflightCheck {
	return hav1alpha1.MigrationPreflightCheck{
		ID: "target-capability", Stage: "restore", Result: "Unknown", Reason: "TargetCapabilityUnproven",
		Remediation: "verify the running target version and restore capabilities before continuing",
	}
}

// observeArchiveSeparation supports explicit PVC volumes and single-instance
// StatefulSet claim templates backed by CSI. Other layouts remain unknown.
func observeArchiveSeparation(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration, archive *corev1.PersistentVolume) (string, string) {
	if !hasArchiveSeparationInputs(op, archive) {
		return "Unknown", "ArchiveSeparationUnproven"
	}
	volumes, result, reason := sourceWorkloadVolumes(ctx, reader, op)
	if result != "" {
		return result, reason
	}
	return compareArchiveToSourceVolumes(ctx, reader, op, archive, volumes)
}

func hasArchiveSeparationInputs(op *hav1alpha1.HomeAssistantMigration, archive *corev1.PersistentVolume) bool {
	ref := op.Spec.SourceWorkload
	return ref != nil && ref.Name != "" && ref.UID != "" &&
		archive.Spec.CSI != nil && archive.Spec.CSI.Driver != "" && archive.Spec.CSI.VolumeHandle != ""
}

func sourceWorkloadVolumes(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration) ([]corev1.Volume, string, string) {
	ref := op.Spec.SourceWorkload
	key := client.ObjectKey{Namespace: op.Namespace, Name: ref.Name}
	var volumes []corev1.Volume
	var selector *metav1.LabelSelector
	switch ref.Kind {
	case "Deployment":
		source := &appsv1.Deployment{}
		if err := reader.Get(ctx, key, source); err != nil || string(source.UID) != ref.UID {
			return nil, "Unknown", "SourceWorkloadUnavailable"
		}
		volumes = append(volumes, source.Spec.Template.Spec.Volumes...)
		selector = source.Spec.Selector
	case "StatefulSet":
		source := &appsv1.StatefulSet{}
		if err := reader.Get(ctx, key, source); err != nil || string(source.UID) != ref.UID {
			return nil, "Unknown", "SourceWorkloadUnavailable"
		}
		if source.Spec.Replicas == nil || *source.Spec.Replicas > 1 ||
			(source.Spec.Ordinals != nil && source.Spec.Ordinals.Start != 0) {
			return nil, "Unknown", "UnsupportedSourceLayout"
		}
		volumes = append(volumes, source.Spec.Template.Spec.Volumes...)
		selector = source.Spec.Selector
		for _, template := range source.Spec.VolumeClaimTemplates {
			if template.Name == "" {
				return nil, "Unknown", "UnsupportedSourceLayout"
			}
			volumes = append(volumes, corev1.Volume{
				Name: template.Name,
				VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: template.Name + "-" + source.Name + "-0",
				}},
			})
		}
	default:
		return nil, "Unknown", "UnsupportedSourceLayout"
	}
	if selector == nil {
		return nil, "Unknown", "SourceSelectorUnavailable"
	}
	match, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil || match.Empty() {
		return nil, "Unknown", "SourceSelectorUnavailable"
	}
	var pods corev1.PodList
	if err := reader.List(ctx, &pods, client.InNamespace(op.Namespace), client.MatchingLabelsSelector{Selector: match}); err != nil {
		return nil, "Unknown", "SourcePodsUnavailable"
	}
	for _, pod := range pods.Items {
		// Include old and terminating Pods, not only the current template.
		volumes = append(volumes, pod.Spec.Volumes...)
	}
	return volumes, "", ""
}

func compareArchiveToSourceVolumes(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration, archive *corev1.PersistentVolume, volumes []corev1.Volume) (string, string) {
	claims := 0
	for _, volume := range volumes {
		if result, reason := compareArchiveToSourceVolume(ctx, reader, op, archive, volume); result != "" {
			return result, reason
		}
		if volume.PersistentVolumeClaim != nil {
			claims++
		}
	}
	if claims == 0 {
		return "Unknown", "SourcePVCUnavailable"
	}
	return "Pass", "ArchiveSeparatedFromSource"
}

func compareArchiveToSourceVolume(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration, archive *corev1.PersistentVolume, volume corev1.Volume) (string, string) {
	if volume.PersistentVolumeClaim == nil {
		if volume.Secret != nil || volume.ConfigMap != nil || volume.Projected != nil || volume.DownwardAPI != nil {
			return "", ""
		}
		return "Unknown", "UnsupportedSourceVolume"
	}
	if op.Spec.ArchiveStorage != nil && volume.PersistentVolumeClaim.ClaimName == op.Spec.ArchiveStorage.PVCName {
		return "Fail", "ArchiveSharesSourcePVC"
	}
	claim := &corev1.PersistentVolumeClaim{}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: volume.PersistentVolumeClaim.ClaimName}, claim); err != nil ||
		claim.UID == "" || claim.Spec.VolumeName == "" || claim.Status.Phase != corev1.ClaimBound {
		return "Unknown", "SourcePVCUnavailable"
	}
	pv := &corev1.PersistentVolume{}
	if err := reader.Get(ctx, client.ObjectKey{Name: claim.Spec.VolumeName}, pv); err != nil ||
		pv.UID == "" || pv.Spec.ClaimRef == nil || pv.Spec.ClaimRef.UID != claim.UID ||
		pv.Spec.ClaimRef.Name != claim.Name || pv.Spec.ClaimRef.Namespace != claim.Namespace {
		return "Unknown", "SourcePVUnavailable"
	}
	if pv.UID == archive.UID || pv.Name == archive.Name {
		return "Fail", "ArchiveSharesSourcePV"
	}
	if pv.Spec.CSI == nil || pv.Spec.CSI.Driver == "" || pv.Spec.CSI.VolumeHandle == "" {
		return "Unknown", "UnsupportedSourceVolume"
	}
	if pv.Spec.CSI.Driver != archive.Spec.CSI.Driver {
		return "Unknown", "CrossDriverSeparationUnproven"
	}
	if pv.Spec.CSI.VolumeHandle == archive.Spec.CSI.VolumeHandle {
		return "Fail", "ArchiveSharesSourceVolume"
	}
	return "", ""
}

// ObserveCLIPermissions asks the Kubernetes authorization API about the
// current caller. SelfSubjectAccessReviews are non-persistent API requests;
// they do not prove permissions of the operator or a future worker.
func ObserveCLIPermissions(ctx context.Context, kube client.Client, op *hav1alpha1.HomeAssistantMigration) hav1alpha1.MigrationPreflightCheck {
	check := hav1alpha1.MigrationPreflightCheck{ID: "cli-write-permissions", Result: "Unknown", Reason: "CLIPermissionsUnproven"}
	if kube == nil || op == nil || op.Namespace == "" || op.Name == "" ||
		op.Spec.SourceWorkload == nil || op.Spec.SourceWorkload.Name == "" ||
		op.Spec.SourceTokenSecretRef == nil || op.Spec.RecoveryKeySecretRef == nil ||
		op.Spec.SourceTokenSecretRef.Name == "" || op.Spec.RecoveryKeySecretRef.Name == "" {
		return check
	}
	workloadResource := ""
	switch op.Spec.SourceWorkload.Kind {
	case "Deployment":
		workloadResource = "deployments"
	case "StatefulSet":
		workloadResource = "statefulsets"
	default:
		return check
	}
	actions := []authorizationv1.ResourceAttributes{
		{Namespace: op.Namespace, Group: "ha.homeassistant.io", Resource: "homeassistantmigrations", Verb: "create"},
		{Namespace: op.Namespace, Group: "ha.homeassistant.io", Resource: "homeassistantmigrations", Name: op.Name, Verb: "get"},
		{Namespace: op.Namespace, Group: "ha.homeassistant.io", Resource: "homeassistantmigrations", Name: op.Name, Verb: "update"},
		{Namespace: op.Namespace, Group: "ha.homeassistant.io", Resource: "homeassistantfloors", Verb: "create"},
		{Namespace: op.Namespace, Resource: "pods", Verb: "list"},
		{Namespace: op.Namespace, Group: "apps", Resource: workloadResource, Name: op.Spec.SourceWorkload.Name, Verb: "get"},
		{Namespace: op.Namespace, Resource: "secrets", Name: op.Spec.SourceTokenSecretRef.Name, Verb: "get"},
		{Namespace: op.Namespace, Resource: "secrets", Name: op.Spec.RecoveryKeySecretRef.Name, Verb: "get"},
	}
	for _, action := range actions {
		review := &authorizationv1.SelfSubjectAccessReview{
			Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &action},
		}
		if err := kube.Create(ctx, review); err != nil || review.Status.EvaluationError != "" {
			return check
		}
		if !review.Status.Allowed || review.Status.Denied {
			check.Result, check.Reason = "Fail", "CLIPermissionDenied"
			return check
		}
	}
	check.Result, check.Reason = "Pass", "SelectedCLIPermissionsAllowed"
	return check
}

// ObservePreparationResources reads only explicitly referenced resources.
// Unknown results must not be interpreted as permission or provisioning proof.
func ObservePreparationResources(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration) []hav1alpha1.MigrationPreflightCheck {
	checks := []hav1alpha1.MigrationPreflightCheck{
		{ID: "credentials", Stage: "backup", Result: "Unknown", Reason: "CredentialsUnavailable"},
		{ID: "archive-storage", Stage: "backup", Result: "Unknown", Reason: "ArchiveStorageUnavailable"},
		{ID: "archive-provisioning", Stage: "backup", Result: "Unknown", Reason: "ArchiveProvisioningUnproven"},
	}
	if reader == nil || op == nil || op.Namespace == "" {
		return checks
	}
	checks[0] = observeCredentials(ctx, reader, op, checks[0])
	checks[1], checks[2] = observeArchiveStorage(ctx, reader, op, checks[1], checks[2])
	return checks
}

func observeCredentials(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration, check hav1alpha1.MigrationPreflightCheck) hav1alpha1.MigrationPreflightCheck {
	source, recovery := op.Spec.SourceTokenSecretRef, op.Spec.RecoveryKeySecretRef
	if source == nil || recovery == nil || source.Name == "" || source.Key == "" ||
		recovery.Name == "" || recovery.Key == "" || source.Name == recovery.Name {
		return check
	}
	for _, ref := range []*corev1.SecretKeySelector{source, recovery} {
		secret := &corev1.Secret{}
		if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: ref.Name}, secret); err != nil ||
			secret.UID == "" || len(secret.Data[ref.Key]) == 0 {
			return check
		}
	}
	check.Result, check.Reason = "Pass", "CredentialsReadable"
	return check
}

func observeArchiveStorage(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration, archive, provisioning hav1alpha1.MigrationPreflightCheck) (hav1alpha1.MigrationPreflightCheck, hav1alpha1.MigrationPreflightCheck) {
	storage := op.Spec.ArchiveStorage
	if storage == nil || storage.PVCName == "" {
		return archive, provisioning
	}
	pvc := &corev1.PersistentVolumeClaim{}
	err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: storage.PVCName}, pvc)
	if apierrors.IsNotFound(err) {
		archive.Reason = "ArchiveProvisioningUnproven"
		archive.Remediation = "create the archive PVC or set spec.archiveStorage.storageClassName to a provisionable class"
		return archive, observeDefaultProvisioner(ctx, reader, storage.StorageClassName, provisioning)
	}
	if err != nil || pvc.UID == "" || !pvc.DeletionTimestamp.IsZero() || pvc.Status.Phase != corev1.ClaimBound {
		return archive, provisioning
	}
	return observeBoundArchiveStorage(ctx, reader, op, storage.PVCName, pvc, archive, provisioning)
}

// observeDefaultProvisioner proves provisioning only from an explicit class or
// exactly one usable default class. Multiple defaults are not guessed: the
// administrator must select a class instead of relying on cluster ordering.
func observeDefaultProvisioner(ctx context.Context, reader client.Reader, selectedClassName *string, check hav1alpha1.MigrationPreflightCheck) hav1alpha1.MigrationPreflightCheck {
	var classes storagev1.StorageClassList
	if err := reader.List(ctx, &classes); err != nil {
		return check
	}
	usable := func(class *storagev1.StorageClass) bool {
		return class.Provisioner != "" && class.Provisioner != "kubernetes.io/no-provisioner"
	}
	if selectedClassName != nil && strings.TrimSpace(*selectedClassName) != "" {
		name := strings.TrimSpace(*selectedClassName)
		for i := range classes.Items {
			if classes.Items[i].Name != name {
				continue
			}
			if usable(&classes.Items[i]) {
				check.Result, check.Reason = "Pass", "ArchiveProvisionerSelected"
			} else {
				check.Remediation = "selected archive StorageClass has no dynamic provisioner"
			}
			return check
		}
		check.Remediation = "selected archive StorageClass does not exist"
		return check
	}
	var selected *storagev1.StorageClass
	defaults := 0
	for i := range classes.Items {
		class := &classes.Items[i]
		if class.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" ||
			class.Annotations["storageclass.beta.kubernetes.io/is-default-class"] == "true" {
			defaults++
			selected = class
		}
	}
	switch {
	case defaults == 0:
		check.Remediation = "no default StorageClass; set spec.archiveStorage.storageClassName"
	case defaults > 1:
		check.Remediation = "multiple default StorageClasses; set spec.archiveStorage.storageClassName to choose one"
	case selected != nil && usable(selected):
		check.Result, check.Reason = "Pass", "DefaultProvisionerConfigured"
	default:
		check.Remediation = "the default StorageClass has no dynamic provisioner"
	}
	return check
}

func observeBoundArchiveStorage(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration, storageName string, pvc *corev1.PersistentVolumeClaim, archive, provisioning hav1alpha1.MigrationPreflightCheck) (hav1alpha1.MigrationPreflightCheck, hav1alpha1.MigrationPreflightCheck) {
	owner := metav1.GetControllerOf(pvc)
	if op.UID == "" || owner == nil || owner.UID != op.UID || storageName == op.Spec.Target.Name+"-data" {
		archive.Result, archive.Reason = "Fail", "ArchivePVCOwnershipMismatch"
		return archive, provisioning
	}
	selected := op.Spec.ArchiveStorage.StorageClassName
	if selected != nil && strings.TrimSpace(*selected) != "" &&
		(pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName != strings.TrimSpace(*selected)) {
		archive.Result, archive.Reason = "Fail", "ArchivePVCStorageClassMismatch"
		archive.Remediation = "use an archive PVC with the selected StorageClass"
		return archive, provisioning
	}
	if pvc.Spec.VolumeName == "" {
		archive.Reason = "ArchivePVIdentityUnproven"
		return archive, provisioning
	}
	pv := &corev1.PersistentVolume{}
	if err := reader.Get(ctx, client.ObjectKey{Name: pvc.Spec.VolumeName}, pv); err != nil {
		archive.Reason = "ArchivePVUnavailable"
		return archive, provisioning
	}
	if pv.UID == "" || pv.Spec.ClaimRef == nil || pv.Spec.ClaimRef.UID != pvc.UID ||
		pv.Spec.ClaimRef.Name != pvc.Name || pv.Spec.ClaimRef.Namespace != pvc.Namespace {
		archive.Result, archive.Reason = "Fail", "ArchivePVBindingMismatch"
		return archive, provisioning
	}
	capacity := pv.Spec.Capacity[corev1.ResourceStorage]
	if capacity.Sign() <= 0 {
		archive.Reason = "ArchiveCapacityUnproven"
		return archive, provisioning
	}
	provisioning.Result, provisioning.Reason = "Pass", "ArchivePVCBound"
	archive.Result, archive.Reason = observeArchiveSeparation(ctx, reader, op, pv)
	return archive, provisioning
}

// ObservePreflight evaluates the controller-owned, read-only readiness facts.
// It deliberately does not perform SelfSubjectAccessReviews: those reviews
// describe the interactive CLI caller, not the controller service account.
func ObservePreflight(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration) []hav1alpha1.MigrationPreflightCheck {
	checks := ObservePreparationResources(ctx, reader, op)
	checks = append(checks, ObserveSourceBackup(ctx, reader, op))
	checks = append(checks, observeTargetReadiness(ctx, reader, op))
	checks = append(checks, observeTargetCapability())
	checks = append(checks, backupCommandCheck(), archiveProfileCheck(ctx, reader, op))
	return checks
}

func backupCommandCheck() hav1alpha1.MigrationPreflightCheck {
	return hav1alpha1.MigrationPreflightCheck{
		ID: "backup-command", Stage: "backup", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed",
		Remediation: "review and explicitly acknowledge that backup command availability cannot be confirmed before dispatch",
	}
}

func archiveProfileCheck(ctx context.Context, reader client.Reader, op *hav1alpha1.HomeAssistantMigration) hav1alpha1.MigrationPreflightCheck {
	check := hav1alpha1.MigrationPreflightCheck{
		ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending",
		Remediation: "complete the backup and validate the resulting archive before restore",
	}
	if op != nil && op.Spec.Archive != nil {
		check.Reason = "ArchiveVerificationNotObserved"
		check.Remediation = "verify the archive and its bound evidence before restore"
	}
	stage := preflightStage(op)
	if reader == nil || op == nil || (stage != "upload" && stage != "restore") {
		return check
	}
	var backup, next *hav1alpha1.MigrationExecutionRequest
	for i := range op.Spec.ExecutionRequests {
		request := &op.Spec.ExecutionRequests[i]
		if request.Stage == "backup" {
			backup = request
		}
		if request.Stage == stage {
			next = request
		}
	}
	if backup == nil || next == nil || next.ArchiveRef == nil {
		return check
	}
	descriptor, cm, err := ReadValidatedBackupEvidence(ctx, reader, op, *backup)
	if err != nil || descriptor == nil || cm == nil ||
		next.ArchiveRef.Name != cm.Name || next.ArchiveRef.UID != string(cm.UID) ||
		next.ArchiveDigest != descriptor.Digest || next.ArchivePVCUID != descriptor.PVCUID {
		return check
	}
	check.Result, check.Reason, check.Remediation = "Pass", "ArchiveEvidenceVerified", ""
	return check
}

// EvaluateObservedPreflight converts controller-owned read-only observations
// into a fail-closed preflight projection. It does not create resources or
// authorize execution.
func EvaluateObservedPreflight(checks []hav1alpha1.MigrationPreflightCheck) PreflightResult {
	return EvaluateObservedPreflightForStage(checks, "")
}

// EvaluateObservedPreflightForStage excludes only the recognised pending
// archive check before backup. Unrecognised or malformed checks remain required.
func EvaluateObservedPreflightForStage(checks []hav1alpha1.MigrationPreflightCheck, stage string) PreflightResult {
	result := PreflightResult{
		SchemaVersion: "migration-preflight/v1",
		Checks:        append([]hav1alpha1.MigrationPreflightCheck(nil), checks...),
	}
	switch stage {
	case "", "backup", "upload", "restore":
	default:
		result.Reasons = []string{"migration execution stage is invalid"}
		return result
	}
	if len(checks) == 0 {
		result.Reasons = []string{"preflight evidence is unknown"}
		return result
	}
	seen := make(map[string]struct{}, len(checks))
	for _, check := range checks {
		if strings.TrimSpace(check.ID) == "" || strings.TrimSpace(check.ID) != check.ID {
			result.Reasons = append(result.Reasons, "preflight check identity is missing")
			continue
		}
		if _, duplicate := seen[check.ID]; duplicate {
			result.Reasons = append(result.Reasons, "preflight checks contain a duplicate identity")
			continue
		}
		seen[check.ID] = struct{}{}
		switch check.Stage {
		case "", "all", "preparation", "backup", "upload", "restore":
		default:
			result.Reasons = append(result.Reasons, "preflight check stage is invalid")
			continue
		}
		if !PreflightCheckRequired(nil, stage, check) {
			continue
		}
		if check.Result != "Pass" {
			reason := safePreflightReason(check.Reason)
			if reason == "" {
				reason = safePreflightID(check.ID) + " is not proven"
			}
			result.Reasons = append(result.Reasons, reason)
		}
	}
	result.Ready = len(result.Reasons) == 0
	return result
}

// PreflightCheckRequired permits only the explicitly identified pre-backup
// exceptions. Metadata alone never authorises skipping an unrelated check.
func PreflightCheckRequired(op *hav1alpha1.HomeAssistantMigration, stage string, check hav1alpha1.MigrationPreflightCheck) bool {
	if sourceBackupNoLongerRequired(op, stage, check) {
		return false
	}
	if (stage == "upload" || stage == "restore") && check.ID == "backup-command" &&
		check.Stage == "backup" && check.Result == "Unknown" && check.Reason == "CommandAvailabilityUnconfirmed" &&
		op != nil && migrationprotocol.ValidateAccepted(op) == nil {
		for _, request := range op.Spec.ExecutionRequests {
			if request.Stage == "backup" {
				return false
			}
		}
	}
	if stage != "backup" || check.Result != "Unknown" {
		return true
	}
	if check.ID == "archive-profile" && check.Stage == "restore" &&
		(check.Reason == "ArchivePending" || check.Reason == "ArchiveVerificationNotObserved") {
		return false
	}
	if check.ID == "target-capability" && check.Stage == "restore" && check.Reason == "TargetCapabilityUnproven" {
		return false
	}
	if check.ID != "backup-command" || check.Stage != "backup" ||
		check.Reason != "CommandAvailabilityUnconfirmed" || op == nil ||
		migrationprotocol.ValidateAccepted(op) != nil {
		return true
	}
	for _, request := range op.Spec.ExecutionRequests {
		if request.Stage == "backup" {
			if historicalBackupDispatched(op, request) {
				return false
			}
			return !request.BackupCommandAcknowledged || migrationprotocol.ValidateNewRequest(op, request) != nil
		}
	}
	return true
}

// historicalBackupDispatched only recognises the exact pre-acknowledgement request.
func historicalBackupDispatched(op *hav1alpha1.HomeAssistantMigration, request hav1alpha1.MigrationExecutionRequest) bool {
	if request.BackupCommandAcknowledged {
		return false
	}
	for _, dispatch := range op.Spec.ExecutionDispatches {
		if dispatch.Stage == "backup" && dispatch.RequestID == request.RequestID {
			return true
		}
	}
	return false
}

func sourceBackupNoLongerRequired(op *hav1alpha1.HomeAssistantMigration, stage string, check hav1alpha1.MigrationPreflightCheck) bool {
	if (stage == "upload" || stage == "restore") && check.ID == "source-backup" &&
		check.Stage == "backup" && check.Result == "Unknown" &&
		(check.Reason == "SourceBackupObservationUnavailable" || check.Reason == "SourceVersionUncomparableOrUnavailable") &&
		op != nil && migrationprotocol.ValidateAccepted(op) == nil {
		for _, request := range op.Spec.ExecutionRequests {
			if request.Stage != "backup" {
				continue
			}
			for _, dispatch := range op.Spec.ExecutionDispatches {
				if dispatch.Stage == "backup" && dispatch.RequestID == request.RequestID {
					return true
				}
			}
		}
	}
	return false
}

// PreflightInput contains read-only observations used to decide whether a
// migration may be prepared. Missing or unsupported evidence blocks progress.
type PreflightInput struct {
	HomeAssistantVersion string
	SourceBackupProven   bool
	// Stage is backup, upload, or restore. An empty stage represents
	// preparation before backup approval.
	Stage string

	StorageProvisionable bool
	SupportedLayout      bool
	CredentialsReadable  bool
	PermissionsReadable  bool
	IsolationProbeFresh  bool
	SourceStopped        bool
}

// PreflightResult reports whether every required safety condition is proven.
type PreflightResult struct {
	SchemaVersion    string                               `json:"schemaVersion"`
	Ready            bool                                 `json:"ready"`
	Reasons          []string                             `json:"reasons,omitempty"`
	Checks           []hav1alpha1.MigrationPreflightCheck `json:"checks,omitempty"`
	ControllerChecks []hav1alpha1.MigrationPreflightCheck `json:"controllerChecks,omitempty"`
	FreshChecks      []hav1alpha1.MigrationPreflightCheck `json:"freshChecks,omitempty"`
}

func safePreflightID(value string) string {
	if value == "credentials" {
		return value
	}
	return safeObservationText(value)
}

func safePreflightReason(value string) string {
	switch value {
	case "CredentialsUnavailable", "CredentialVersionChanged":
		return value
	default:
		return safeObservationText(value)
	}
}

// ExplainPreflightChecks adds a safe fallback for older controller statuses and
// fresh checks that lack a specific next step. It never changes the verdict.
func ExplainPreflightChecks(checks []hav1alpha1.MigrationPreflightCheck) []hav1alpha1.MigrationPreflightCheck {
	explained := append([]hav1alpha1.MigrationPreflightCheck(nil), checks...)
	for i := range explained {
		check := &explained[i]
		check.ID = safePreflightID(check.ID)
		check.Reason = safePreflightReason(check.Reason)
		check.Remediation = safeObservationText(check.Remediation)
		if check.Remediation == "Redacted" {
			check.Remediation = ""
		}
		switch check.Result {
		case "Pass", "Fail", "Unknown":
		default:
			check.Result, check.Reason, check.Remediation = "Unknown", "InvalidCheckResult", ""
		}
		switch check.Stage {
		case "", "all", "preparation", "backup", "upload", "restore":
		default:
			check.Stage, check.Result, check.Reason, check.Remediation = "all", "Unknown", "InvalidCheckStage", ""
		}
		if check.Stage == "" {
			// A historical status may not record a stage. "all" is
			// conservative and does not infer a subject identity.
			check.Stage = "all"
		}
		if check.Result == "Pass" {
			if check.Reason == "" {
				check.Reason = "EvidenceVerified"
			}
			continue
		}
		if check.Reason == "" {
			check.Reason = "EvidenceUnavailable"
		}
		if check.Remediation == "" {
			switch check.ID {
			case "credentials":
				check.Remediation = "verify the referenced credentials and read permissions, then rerun preflight"
			case "target":
				check.Remediation = "verify the target identity and read access, then rerun preflight"
			case "archive-storage", "archive-provisioning":
				check.Remediation = "verify archive storage configuration and access, then rerun preflight"
			case "cli-write-permissions":
				check.Remediation = "verify the CLI user's required Kubernetes permissions, then rerun preflight"
			default:
				check.Remediation = "inspect the named check and restore its required evidence, then rerun preflight"
			}
		}
	}
	return explained
}

// EvaluatePreflight fails closed for compatibility and access. Source stop is
// required for upload and restore, but not preparation or backup.
func EvaluatePreflight(input PreflightInput) PreflightResult {
	var reasons []string

	if CheckVersionDirection(input.HomeAssistantVersion, input.HomeAssistantVersion) != nil {
		reasons = append(reasons, "source Home Assistant version is unavailable or not comparable")
	}
	if !input.SourceBackupProven {
		reasons = append(reasons, "source backup capabilities are not proven")
	}
	if !input.StorageProvisionable {
		reasons = append(reasons, "target storage is not provisionable")
	}
	if !input.SupportedLayout {
		reasons = append(reasons, "source layout is unsupported")
	}
	if !input.CredentialsReadable {
		reasons = append(reasons, "source credentials are not readable")
	}
	if !input.PermissionsReadable {
		reasons = append(reasons, "required permissions are not readable")
	}
	if input.Stage != "" && input.Stage != "backup" && input.Stage != "upload" && input.Stage != "restore" {
		reasons = append(reasons, "unsupported migration stage")
	}
	if (input.Stage == "upload" || input.Stage == "restore") && !input.SourceStopped {
		reasons = append(reasons, "source workload is still active")
	}

	return PreflightResult{SchemaVersion: "migration-preflight/v1", Ready: len(reasons) == 0, Reasons: reasons}
}

// preflightStage derives the latest accepted stage without relying on mutable
// status. Invalid or duplicate stages keep the evaluation conservative.
func preflightStage(op *hav1alpha1.HomeAssistantMigration) string {
	if op == nil {
		return ""
	}
	stage, rank := "backup", 0
	seen := map[string]bool{}
	for _, request := range op.Spec.ExecutionRequests {
		if seen[request.Stage] {
			return ""
		}
		seen[request.Stage] = true
		var current int
		switch request.Stage {
		case "backup":
			current = 1
		case "upload":
			current = 2
		case "restore":
			current = 3
		default:
			return ""
		}
		if current > rank {
			rank, stage = current, request.Stage
		}
	}
	return stage
}

// ReadPreflight is the read-only operation projection used by the CLI. Status
// is informational: this function does not authorize execution.
func ReadPreflight(ctx context.Context, kube client.Reader, namespace, name string) (PreflightResult, error) {
	operation := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, operation); err != nil {
		return PreflightResult{}, err
	}
	result := PreflightResult{SchemaVersion: "migration-preflight/v1"}
	stage := preflightStage(operation)
	if operation.Status.Execution == nil || operation.Status.Execution.Preflight == nil {
		result.Reasons = append(result.Reasons, "preflight evidence is unknown")
	} else {
		status := operation.Status.Execution.Preflight
		result.Ready = status.Ready
		controllerChecks := ExplainPreflightChecks(status.Checks)
		result.Checks = append(result.Checks, controllerChecks...)
		result.ControllerChecks = append(result.ControllerChecks, controllerChecks...)
		if operation.Status.Execution.ObservedGeneration != operation.Generation {
			result.Ready = false
			result.Reasons = append(result.Reasons, "preflight evidence is stale")
		}
		if len(status.Checks) == 0 {
			result.Ready = false
			result.Reasons = append(result.Reasons, "preflight checks are missing")
		}
		seen := make(map[string]bool, len(status.Checks))
		for _, check := range status.Checks {
			if strings.TrimSpace(check.ID) == "" || strings.TrimSpace(check.ID) != check.ID || seen[check.ID] {
				result.Ready = false
				result.Reasons = append(result.Reasons, "preflight check identity is invalid or duplicated")
				continue
			}
			seen[check.ID] = true
			switch check.Stage {
			case "", "all", "preparation", "backup", "upload", "restore":
			default:
				result.Ready = false
				result.Reasons = append(result.Reasons, "preflight check stage is invalid")
				continue
			}
			if check.Result != "Pass" && PreflightCheckRequired(operation, stage, check) {
				result.Ready = false
				reason := safePreflightReason(check.Reason)
				if reason == "" {
					reason = safePreflightID(check.ID) + " is " + strings.ToLower(check.Result)
				}
				result.Reasons = append(result.Reasons, reason)
			}
		}
	}
	if stage == "" {
		result.Ready = false
		result.Reasons = append(result.Reasons, "migration execution stage is unavailable")
	}
	checks := ObservePreflight(ctx, kube, operation)
	if apiClient, ok := kube.(client.Client); ok {
		checks = append(checks, ObserveCLIPermissions(ctx, apiClient, operation))
	} else {
		checks = append(checks, hav1alpha1.MigrationPreflightCheck{ID: "cli-write-permissions", Result: "Unknown", Reason: "CLIPermissionsUnproven"})
	}
	checks = ExplainPreflightChecks(checks)
	result.Checks = append(result.Checks, checks...)
	result.FreshChecks = append(result.FreshChecks, checks...)
	for _, check := range checks {
		if check.Result != "Pass" && PreflightCheckRequired(operation, stage, check) {
			result.Ready = false
			result.Reasons = append(result.Reasons, check.Reason)
		}
	}
	if result.Ready && len(result.Reasons) != 0 {
		result.Ready = false
	}
	return result, nil
}
