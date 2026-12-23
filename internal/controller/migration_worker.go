package controller

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	migrationpkg "github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// ensureMigrationArchivePVC never adopts an existing volume. The caller must
// pass the same class used by preflight so the declared intention and the
// created object cannot diverge. With WaitForFirstConsumer the PVC binds when
// the worker Pod consumes it; preflight proves the provisioner, not an early
// binding, and the execution path re-validates ownership and isolation.
func ensureMigrationArchivePVC(ctx context.Context, kube client.Client, scheme *runtime.Scheme, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, size resource.Quantity, storageClass *string) error {
	if ctx == nil || kube == nil || scheme == nil || op == nil || op.UID == "" || op.Namespace == "" || op.Spec.CancelRequested || !op.DeletionTimestamp.IsZero() || request.Stage != "backup" || request.ArchiveStorage == nil || request.OperationUID != string(op.UID) || request.ArchiveStorage.PVCName == op.Spec.Target.Name+"-data" || size.Sign() <= 0 || migrationprotocol.ValidateAccepted(op) != nil {
		return fmt.Errorf("archive PVC inputs are invalid")
	}
	accepted := false
	for _, existing := range op.Spec.ExecutionRequests {
		if reflect.DeepEqual(existing, request) {
			accepted = true
		}
	}
	if !accepted {
		return fmt.Errorf("archive request not accepted")
	}
	key := client.ObjectKey{Namespace: op.Namespace, Name: request.ArchiveStorage.PVCName}
	existing := &corev1.PersistentVolumeClaim{}
	if err := kube.Get(ctx, key, existing); err == nil {
		owner := metav1.GetControllerOf(existing)
		quantity := existing.Spec.Resources.Requests[corev1.ResourceStorage]
		if owner == nil || owner.UID != op.UID || quantity.Cmp(size) != 0 || (storageClass != nil && !reflect.DeepEqual(existing.Spec.StorageClassName, storageClass)) || !reflect.DeepEqual(existing.Spec.AccessModes, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}) || (existing.Spec.VolumeMode != nil && *existing.Spec.VolumeMode != corev1.PersistentVolumeFilesystem) {
			return fmt.Errorf("archive PVC collides with existing resource")
		}
		return nil
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("archive PVC unavailable")
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}, Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, StorageClassName: storageClass, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}}}}
	if err := controllerutil.SetControllerReference(op, pvc, scheme); err != nil {
		return fmt.Errorf("cannot set archive owner")
	}
	if err := kube.Create(ctx, pvc); err != nil {
		return fmt.Errorf("cannot create archive PVC")
	}
	return nil
}

// claimMigrationAttempt creates the durable one-shot marker using the observed
// resourceVersion. An uncertain response is not permission to start work.
func claimMigrationAttempt(ctx context.Context, writer client.Client, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) error {
	if writer == nil || op == nil || op.UID == "" || op.ResourceVersion == "" || op.Spec.ExecutionProtocol != "v1" || op.Spec.CancelRequested || migrationprotocol.AbortRequested(op) || !op.DeletionTimestamp.IsZero() || migrationprotocol.ValidateAccepted(op) != nil {
		return fmt.Errorf("migration attempt is not authorized")
	}
	accepted := false
	for _, item := range op.Spec.ExecutionRequests {
		if reflect.DeepEqual(item, request) {
			accepted = true
		}
	}
	if !accepted {
		return fmt.Errorf("migration request is not accepted")
	}
	for _, marker := range op.Spec.ExecutionAttempts {
		if marker.Stage == request.Stage {
			return fmt.Errorf("migration attempt already started or outcome unknown")
		}
	}
	updated := op.DeepCopy()
	updated.Spec.ExecutionAttempts = append(updated.Spec.ExecutionAttempts, ha.MigrationExecutionAttempt{Stage: request.Stage, RequestID: request.RequestID})
	if err := writer.Update(ctx, updated); err != nil {
		return fmt.Errorf("migration attempt claim outcome unknown")
	}
	return nil
}

// startMigrationWorker remains disconnected from the production reconciler.
// The caller must independently establish that isolation is actually enforced.
func startMigrationWorker(ctx context.Context, kube client.Client, scheme *runtime.Scheme, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, image, serviceAccount, pvcName string, isolationVerified bool) error {
	return startMigrationWorkerWithJobOperation(ctx, kube, scheme, op, op, request, image, serviceAccount, pvcName, isolationVerified)
}

func startMigrationWorkerWithJobOperation(ctx context.Context, kube client.Client, scheme *runtime.Scheme, op, jobOp *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, image, serviceAccount, pvcName string, isolationVerified bool) error {
	if !isolationVerified || kube == nil || op == nil {
		return fmt.Errorf("worker isolation is unavailable")
	}
	job, err := buildMigrationWorkerJob(scheme, jobOp, request, image, serviceAccount, pvcName)
	if err != nil {
		return notReady(err.Error())
	}
	pvc := &corev1.PersistentVolumeClaim{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: pvcName}, pvc); err != nil || pvc.UID == "" ||
		!pvc.DeletionTimestamp.IsZero() || pvc.Status.Phase == corev1.ClaimLost {
		return notReady("archive PVC is unavailable")
	}
	owner := metav1.GetControllerOf(pvc)
	if owner == nil || owner.UID != op.UID {
		return notReady("archive PVC is not owned by migration")
	}
	if err := claimMigrationAttempt(ctx, kube, op, request); err != nil {
		return err
	}
	// Failure or lost response after the marker was persisted is ambiguous.
	// Neither a missing Job nor a restart authorizes creating it again.
	if err := kube.Create(ctx, job); err != nil {
		return fmt.Errorf("worker creation outcome unknown")
	}
	return nil
}

// startProductionMigrationWorker is the only production entrypoint. The
// qualification constructor remains test-only and intentionally does not claim
// that its synthetic isolation callback is live execution evidence.
func startProductionMigrationWorker(ctx context.Context, kube client.Client, reader client.Reader, scheme *runtime.Scheme, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, image, serviceAccount, pvcName string) error {
	if reader == nil || op == nil {
		return notReady("authoritative migration reader unavailable")
	}
	fresh := &ha.HomeAssistantMigration{}
	if err := reader.Get(ctx, client.ObjectKeyFromObject(op), fresh); err != nil || fresh.UID != op.UID {
		return notReady("authoritative migration operation unavailable")
	}
	if err := MigrationExecutionGateForStage(fresh, request.Stage); err != nil {
		return notReady("migration execution gate rejected request")
	}
	if request.Stage == "upload" || request.Stage == "restore" {
		stopped, err := sourceStopVerified(ctx, reader, fresh)
		if err != nil || !stopped {
			return notReady("source stop is not verified")
		}
		if err := checkRestoreTargetCompatibility(ctx, reader, fresh, request); err != nil {
			return notReady("target restore capability is unavailable or unconfirmed")
		}
	}
	if err := migrationprotocol.ValidateNewRequest(fresh, request); err != nil {
		return notReady("migration approval or bindings are unavailable or changed")
	}
	if request.Stage == "backup" && migrationpkg.VerifyBackupRetryOrigin(ctx, reader, fresh) != nil {
		return notReady("backup retry origin is unavailable or changed")
	}
	if request.Stage == "backup" && verifyBackupSourceIdentity(ctx, reader, fresh) != nil {
		return notReady("source identity is unavailable or changed")
	}
	jobOp := fresh.DeepCopy()
	if op.Annotations["ha.homeassistant.io/migration-trusted-homelab-http"] == "true" {
		if jobOp.Annotations == nil {
			jobOp.Annotations = map[string]string{}
		}
		jobOp.Annotations["ha.homeassistant.io/migration-trusted-homelab-http"] = "true"
	}
	return startMigrationWorkerWithJobOperation(ctx, kube, scheme, fresh, jobOp, request, image, serviceAccount, pvcName, true)
}

func verifyBackupSourceIdentity(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration) error {
	if reader == nil || op == nil || op.Spec.SourceWorkload == nil || op.Spec.SourceWorkload.UID == "" {
		return fmt.Errorf("source identity unavailable")
	}
	ref := op.Spec.SourceWorkload
	var object client.Object
	switch ref.Kind {
	case "Deployment":
		object = &appsv1.Deployment{}
	case "StatefulSet":
		object = &appsv1.StatefulSet{}
	default:
		return fmt.Errorf("source identity unavailable")
	}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: ref.Name}, object); err != nil ||
		string(object.GetUID()) != ref.UID || !object.GetDeletionTimestamp().IsZero() {
		return fmt.Errorf("source identity unavailable")
	}
	return nil
}

// The declaration is a preliminary check only. The restore worker separately
// observes the running target and verifies the direction against source evidence.
func checkRestoreTargetCompatibility(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) error {
	if reader == nil || op == nil || op.Namespace == "" || op.Spec.Target.Name == "" || op.Spec.Target.UID == "" {
		return fmt.Errorf("target identity unavailable")
	}
	var backup *ha.MigrationExecutionRequest
	accepted := false
	for i := range op.Spec.ExecutionRequests {
		candidate := &op.Spec.ExecutionRequests[i]
		if candidate.Stage == "backup" {
			backup = candidate
		}
		if reflect.DeepEqual(*candidate, request) {
			accepted = true
		}
	}
	if !accepted || backup == nil || (request.Stage != "upload" && request.Stage != "restore") {
		return fmt.Errorf("archive request unavailable")
	}
	descriptor, cm, err := migrationpkg.ReadValidatedBackupEvidence(ctx, reader, op, *backup)
	if err != nil {
		return fmt.Errorf("validated archive unavailable")
	}
	source, err := migrationpkg.ReadBackupSourceEvidence(ctx, reader, op, *backup)
	if err != nil {
		return fmt.Errorf("archive source evidence unavailable")
	}
	target := &hav1.HomeAssistant{}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: op.Spec.Target.Name}, target); err != nil ||
		string(target.UID) != op.Spec.Target.UID || !target.DeletionTimestamp.IsZero() ||
		!migrationpkg.SupportedHomeAssistantVersion(target.Spec.Version) {
		return fmt.Errorf("target restore capability is unavailable or unconfirmed")
	}
	return checkArchiveVersionDirection(request, descriptor, cm, source, target.Spec.Version)
}

func checkArchiveVersionDirection(request ha.MigrationExecutionRequest, descriptor *migrationpkg.ArchiveDescriptor, cm *corev1.ConfigMap, source *migrationpkg.BackupSourceEvidence, targetVersion string) error {
	if request.ArchiveRef == nil || descriptor == nil || descriptor.Validation == nil || cm == nil || source == nil ||
		request.ArchiveRef.Name != cm.Name || request.ArchiveRef.UID != string(cm.UID) ||
		request.ArchiveDigest != descriptor.Digest || request.ArchivePVCUID != descriptor.PVCUID {
		return fmt.Errorf("archive binding unavailable")
	}
	digest, err := migrationprotocol.Digest(*source)
	if err != nil || digest != descriptor.Validation.SourceEvidenceDigest {
		return fmt.Errorf("archive source evidence changed")
	}
	return migrationpkg.CheckVersionDirection(source.HomeAssistantVersion, targetVersion)
}

// buildMigrationWorkerJob only constructs a Job. Creating it requires an
// already persisted attempt marker and separately enforced worker isolation.
func buildMigrationWorkerJob(scheme *runtime.Scheme, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, image, serviceAccount, pvc string) (*batchv1.Job, error) {
	if err := validateMigrationWorkerInputs(scheme, op, request, image, serviceAccount, pvc); err != nil {
		return nil, err
	}
	if err := validateMigrationWorkerBinding(op, request, pvc); err != nil {
		return nil, err
	}
	imagePullSecrets, err := migrationWorkerImagePullSecrets()
	if err != nil {
		return nil, err
	}
	job := newMigrationWorkerJob(op, request, image, serviceAccount, pvc, imagePullSecrets)
	if request.Stage != "backup" {
		configureOnboardingWorker(op, request, job)
	}
	if err := controllerutil.SetControllerReference(op, job, scheme); err != nil {
		return nil, fmt.Errorf("cannot set worker owner")
	}
	return job, nil
}

func validateMigrationWorkerInputs(scheme *runtime.Scheme, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, image, serviceAccount, pvc string) error {
	if scheme == nil || op == nil || op.UID == "" || op.Namespace == "" || image == "" || len(validation.IsDNS1123Subdomain(serviceAccount)) != 0 || len(validation.IsDNS1123Subdomain(pvc)) != 0 || migrationprotocol.ValidateRequest(request) != nil || request.OperationUID != string(op.UID) || request.SourceID != op.Spec.SourceID || request.Target != op.Spec.Target {
		return fmt.Errorf("invalid migration worker inputs")
	}
	return nil
}

func validateMigrationWorkerBinding(op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, pvc string) error {
	accepted := false
	for _, r := range op.Spec.ExecutionRequests {
		if r.Stage == request.Stage && r.RequestID == request.RequestID {
			accepted = true
		}
	}
	if !accepted || (request.Stage == "backup" && (request.ArchiveStorage == nil || request.ArchiveStorage.PVCName != pvc)) {
		return fmt.Errorf("worker request or archive is not bound")
	}
	if request.Stage == "backup" {
		return nil
	}
	binding := op.Spec.ProxyCredentialBinding
	trustedHTTP := op.Annotations["ha.homeassistant.io/migration-trusted-homelab-http"] == "true"
	if !trustedHTTP && (binding == nil || binding.RequestID == "" || (request.Stage == "upload" && binding.RequestID != request.RequestID) || (request.Stage == "restore" && binding.RequestID != request.UploadRequestID)) {
		return fmt.Errorf("worker proxy credentials are not bound")
	}
	return nil
}

func newMigrationWorkerJob(op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, image, serviceAccount, pvc string, imagePullSecrets []corev1.LocalObjectReference) *batchv1.Job {
	name := migrationWorkerJobName(request.RequestID)
	zero, deadline := int32(0), int64(3300)
	no, yes := false, true
	uid, gid := int64(65532), int64(65532)
	labels := migrationWorkerLabels(op, request)
	return &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: op.Namespace, Labels: labels}, Spec: batchv1.JobSpec{
		BackoffLimit: &zero, ActiveDeadlineSeconds: &deadline, PodReplacementPolicy: func() *batchv1.PodReplacementPolicy { policy := batchv1.Failed; return &policy }(),
		Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{
			ServiceAccountName: serviceAccount, RestartPolicy: corev1.RestartPolicyNever, ImagePullSecrets: imagePullSecrets,
			SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: &yes, RunAsUser: &uid, RunAsGroup: &gid, FSGroup: &gid, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
			Containers: []corev1.Container{{Name: "worker", Image: image, Command: []string{"/migrate-worker"}, Args: []string{"--namespace", op.Namespace, "--migration", op.Name, "--stage", request.Stage, "--request-id", request.RequestID},
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
				Resources:       corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("64Mi")}, Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("256Mi")}},
				VolumeMounts:    []corev1.VolumeMount{{Name: "archive", MountPath: "/archive"}},
			}},
			Volumes: []corev1.Volume{{Name: "archive", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvc}}}},
		}},
	}}
}

func migrationWorkerLabels(op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) map[string]string {
	labels := map[string]string{migrationRequestLabel: strings.TrimPrefix(request.RequestID, "sha256:")[:40]}
	if request.Stage != "backup" {
		if op.Spec.ProxyCredentialBinding != nil {
			labels[migrationRequestLabel] = strings.TrimPrefix(op.Spec.ProxyCredentialBinding.RequestID, "sha256:")[:40]
		}
		labels[migrationOnboardingRequestLabel] = strings.TrimPrefix(request.RequestID, "sha256:")[:40]
	}
	return labels
}

func configureOnboardingWorker(op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, job *batchv1.Job) {
	container := &job.Spec.Template.Spec.Containers[0]
	container.VolumeMounts[0].ReadOnly = true
	job.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ReadOnly = true
	if op.Annotations["ha.homeassistant.io/migration-trusted-homelab-http"] == "true" {
		container.Env = append(container.Env,
			corev1.EnvVar{Name: "MIGRATION_TRUSTED_HOMELAB_HTTP", Value: "true"},
			corev1.EnvVar{Name: "MIGRATION_ONBOARDING_ENDPOINT", Value: fmt.Sprintf("http://%s.%s.svc:8124", request.Target.Name, op.Namespace)},
		)
	} else {
		job.Spec.Template.Spec.Volumes = append(job.Spec.Template.Spec.Volumes, corev1.Volume{Name: "migration-proxy-worker", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: proxyWorkerCredentialName(op.Spec.ProxyCredentialBinding.Bundle.Name)}}})
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: "migration-proxy-worker", MountPath: "/var/run/migration-worker", ReadOnly: true})
		container.Env = append(container.Env, corev1.EnvVar{Name: "MIGRATION_ONBOARDING_ENDPOINT", Value: fmt.Sprintf("https://%s.%s.svc:8124", request.Target.Name, op.Namespace)})
	}
	container.Args = append(container.Args, "--mode", "dispatch-onboarding")
}

func migrationWorkerJobName(requestID string) string {
	return "migration-" + strings.TrimPrefix(requestID, "sha256:")[:40]
}

// archiveStorageClass returns the administrator-selected class for an
// operator-created archive PVC, or nil to use the cluster default.
func archiveStorageClass(storage *ha.MigrationArchiveStorage) *string {
	if storage == nil || storage.StorageClassName == nil {
		return nil
	}
	value := strings.TrimSpace(*storage.StorageClassName)
	if value == "" {
		return nil
	}
	return &value
}
