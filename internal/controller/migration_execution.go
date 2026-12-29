package controller

import (
	"context"
	"fmt"
	"strings"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	migrationpkg "github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// HomelabExecutionOptions describes the explicitly enabled execution profile.
// No test callback is accepted: production dependencies must be concrete.
type HomelabExecutionOptions struct {
	Enabled        bool
	Image          string
	ServiceAccount string
	ArchiveSize    resource.Quantity
	// VerificationEndpoint is the internal trusted-homelab HTTP endpoint.
	// It is used only after a restore receipt is durably observed.
	VerificationEndpoint string
}

// NewHomelabExecutionReconciler constructs the default-off trusted-homelab
// execution path. It does not accept qualification callbacks: every permit is
// re-read from the API immediately before worker creation.
func NewHomelabExecutionReconciler(
	writer client.Client, reader client.Reader, scheme *runtime.Scheme, options HomelabExecutionOptions,
) (*HomeAssistantMigrationReconciler, error) {
	if err := ValidateHomelabExecutionDependencies(writer, reader, scheme, options); err != nil {
		return nil, err
	}
	var verifier *migrationpkg.VerificationClient
	if options.VerificationEndpoint != "" {
		var err error
		verifier, err = migrationpkg.NewVerificationClient(options.VerificationEndpoint, nil)
		if err != nil {
			return nil, err
		}
	}
	observer := &homelabMigrationExecutor{
		migrationWorkerObserver: migrationWorkerObserver{reader: reader},
		writer:                  writer,
		reader:                  reader,
		scheme:                  scheme,
		options:                 options,
		verify:                  verifier,
	}
	return &HomeAssistantMigrationReconciler{
		Client: writer, APIReader: reader, Scheme: scheme, stageObserver: observer,
	}, nil
}

// Observe reads durable receipts. A restore is verified only after its POST
// receipt is Accepted, using the operation-bound verification set.
func (o *homelabMigrationExecutor) Observe(ctx context.Context, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) (migrationStageObservation, error) {
	if request.Stage == "backup" {
		return o.observeBackup(ctx, op, request)
	}
	if o == nil || o.reader == nil || op == nil || (request.Stage != "upload" && request.Stage != "restore") {
		return migrationStageObservation{}, fmt.Errorf("homelab onboarding observation unavailable")
	}
	receipt, err := migrationpkg.ReadOnboardingReceipt(ctx, o.reader, op, request)
	if err != nil {
		return migrationStageObservation{OperationUID: string(op.UID), RequestID: request.RequestID, Stage: request.Stage, SourceID: request.SourceID, TargetUID: request.Target.UID, Phase: "Dispatching"}, nil
	}
	observed := migrationStageObservation{
		OperationUID: string(op.UID), RequestID: request.RequestID, Stage: request.Stage,
		SourceID: request.SourceID, TargetUID: request.Target.UID, Phase: receipt.Phase,
		ArchiveDigest: request.ArchiveDigest, ArchiveRef: request.ArchiveRef, ArchivePVCUID: request.ArchivePVCUID,
		ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest,
	}
	if request.Stage == "upload" && receipt.Phase == "Verified" {
		observed.Verified = true
	}
	if request.Stage != "restore" || receipt.Phase != "Accepted" {
		return observed, nil
	}
	if _, err := migrationpkg.ReadPinnedCredential(ctx, o.reader, op.Namespace, op.Spec.TargetVerificationCredential); err != nil {
		observed.Phase, observed.BlockedReason = "Blocked", "TargetVerificationCredentialUnavailable"
		return observed, nil
	}
	verifier := o.verify
	if verifier == nil {
		var err error
		verifier, err = migrationpkg.NewVerificationClient(fmt.Sprintf("http://%s.%s.svc:8125", request.Target.Name, op.Namespace), nil)
		if err != nil {
			return observed, nil
		}
	}
	result, err := verifier.Verify(ctx, string(op.UID), request.Target.UID, request.UploadRequestID, request.RequestID,
		request.VerificationDigest, op.Spec.Verification)
	if err != nil {
		return observed, nil
	}
	for _, item := range op.Spec.Verification {
		matched := false
		for _, actual := range result.Results {
			if actual.Kind == item.Kind && actual.ID == item.ID && actual.Digest == item.ExpectedDigest {
				matched = true
				break
			}
		}
		if !matched {
			return observed, nil
		}
	}
	observed.Phase, observed.Verified, observed.AccessVerified, observed.ResultDigest = "Verified", true, true, result.ResultDigest
	return observed, nil
}

// observeBackup continues an accepted dispatch with read-only archive
// validation; it never creates another backup dispatch or POST permit.
func (o *homelabMigrationExecutor) observeBackup(ctx context.Context, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) (migrationStageObservation, error) {
	observed, err := o.migrationWorkerObserver.Observe(ctx, op, request)
	if err != nil || observed.Phase != "Accepted" || observed.JobID == "" {
		return observed, err
	}
	helper := &migrationBackupQualification{
		migrationWorkerObserver: migrationWorkerObserver{reader: o.reader},
		kube:                    o.writer, scheme: o.scheme,
		options: BackupQualificationOptions{Image: o.options.Image, ServiceAccount: o.options.ServiceAccount},
	}
	jobs, pods, err := helper.localWorkers(ctx, op, request)
	if err != nil {
		return observed, err
	}
	if localBackupWorkersActive(jobs, pods) {
		return observed, nil
	}
	if descriptor, cm, err := migrationpkg.ReadValidatedBackupEvidence(ctx, o.reader, op, request); err == nil {
		for _, job := range jobs {
			if isBackupReadOnlyJob(job.Name) && job.Status.Succeeded > 0 &&
				validationPodProves(job, pods, migrationpkg.ProofForValidatedArchive(descriptor, cm)) {
				observed.Phase, observed.Verified = "Verified", true
				observed.ArchiveDigest, observed.ArchivePVCUID = descriptor.Digest, descriptor.PVCUID
				observed.ArchiveRef = &ha.MigrationObjectReference{Name: cm.Name, UID: string(cm.UID)}
				observed.ScopeDigest, observed.VerificationDigest = request.ScopeDigest, request.VerificationDigest
				return observed, nil
			}
		}
	}
	return helper.continueObservation(ctx, op, request, jobs, observed)
}

type homelabMigrationExecutor struct {
	migrationWorkerObserver
	writer  client.Client
	reader  client.Reader
	scheme  *runtime.Scheme
	options HomelabExecutionOptions
	verify  *migrationpkg.VerificationClient
}

// ObserveExternalResult only schedules read-only continuation for the
// explicitly enabled trusted-homelab profile. It does not infer network
// isolation or turn the supplied backup ID into provenance.
func (o *homelabMigrationExecutor) ObserveExternalResult(ctx context.Context, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, evidence migrationprotocol.Evidence) (migrationStageObservation, error) {
	if o == nil || !o.options.Enabled || o.reader == nil || o.writer == nil || op == nil {
		return migrationStageObservation{}, fmt.Errorf("backup observation unavailable")
	}
	fresh := &ha.HomeAssistantMigration{}
	if err := o.reader.Get(ctx, client.ObjectKeyFromObject(op), fresh); err != nil || fresh.UID != op.UID {
		return migrationStageObservation{}, fmt.Errorf("backup observation unavailable")
	}
	candidate := evidence.JobID
	if candidate == "" {
		candidate = evidence.BackupID
	}
	if migrationpkg.ValidateBackupOutcomeBinding(ctx, o.reader, fresh, candidate) != nil ||
		verifyBackupSourceIdentity(ctx, o.reader, fresh) != nil {
		return migrationStageObservation{}, fmt.Errorf("backup observation binding unavailable")
	}
	helper := &migrationBackupQualification{
		migrationWorkerObserver: migrationWorkerObserver{reader: o.reader}, kube: o.writer, scheme: o.scheme,
		options: BackupQualificationOptions{Image: o.options.Image, ServiceAccount: o.options.ServiceAccount,
			// This callback enforces the explicitly enabled trust profile; it is
			// not evidence of network isolation.
			VerifyIsolation: func(context.Context, *ha.HomeAssistantMigration) error { return nil }},
	}
	return helper.ObserveExternalResult(ctx, fresh, request, evidence)
}

// Prepare re-reads the verified backup and authoritative source-stop evidence
// before accepting upload or restore requests. It is read-only.
func (o *homelabMigrationExecutor) Prepare(ctx context.Context, op *ha.HomeAssistantMigration, stage string) (migrationRequestObservation, bool, error) {
	var none migrationRequestObservation
	if o == nil || o.reader == nil || op == nil || (stage != "upload" && stage != "restore") {
		return none, false, fmt.Errorf("homelab onboarding preparation is unavailable")
	}
	fresh := &ha.HomeAssistantMigration{}
	if err := o.reader.Get(ctx, client.ObjectKeyFromObject(op), fresh); err != nil || fresh.UID != op.UID {
		return none, false, fmt.Errorf("authoritative migration operation unavailable")
	}
	var backup *ha.MigrationExecutionRequest
	for i := range fresh.Spec.ExecutionRequests {
		if fresh.Spec.ExecutionRequests[i].Stage == "backup" {
			backup = &fresh.Spec.ExecutionRequests[i]
			break
		}
	}
	if backup == nil {
		return none, false, fmt.Errorf("verified backup unavailable")
	}
	descriptor, evidence, err := migrationpkg.ReadValidatedBackupEvidence(ctx, o.reader, fresh, *backup)
	if err != nil || descriptor.Digest == "" || descriptor.PVCUID == "" {
		return none, false, fmt.Errorf("verified backup unavailable")
	}
	stopped, err := sourceStopVerified(ctx, o.reader, fresh)
	if err != nil {
		return none, false, fmt.Errorf("source stop unavailable")
	}
	return migrationRequestObservation{
		ArchiveRef:    &ha.MigrationObjectReference{Name: evidence.Name, UID: string(evidence.UID)},
		ArchiveDigest: descriptor.Digest, ArchivePVCUID: descriptor.PVCUID,
	}, stopped, nil
}

func (o *homelabMigrationExecutor) Start(ctx context.Context, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) error {
	if o == nil || (request.Stage != "backup" && request.Stage != "upload" && request.Stage != "restore") {
		return notReady("homelab onboarding worker transport is unavailable")
	}
	fresh := &ha.HomeAssistantMigration{}
	if err := o.reader.Get(ctx, client.ObjectKeyFromObject(op), fresh); err != nil || fresh.UID != op.UID {
		return notReady("authoritative migration operation unavailable")
	}
	if err := MigrationExecutionGateForStage(fresh, request.Stage); err != nil || migrationprotocol.ValidateAccepted(fresh) != nil {
		return notReady("homelab migration execution is not permitted")
	}
	if fresh.Spec.ArchiveStorage == nil {
		return notReady("archive storage is unavailable")
	}
	if request.Stage == "upload" || request.Stage == "restore" {
		stopped, err := sourceStopVerified(ctx, o.reader, fresh)
		if err != nil || !stopped {
			return notReady("source stop is not verified")
		}
		if err := migrationprotocol.ValidateNewRequest(fresh, request); err != nil {
			return notReady("migration approval or bindings are unavailable or changed")
		}
		if request.Stage == "restore" {
			sourceVersion, err := migrationpkg.ReadValidatedSourceVersion(ctx, o.reader, fresh)
			if err != nil {
				return notReady("SourceVersionUnavailable: revalidate bound backup evidence")
			}
			if err := checkDeclaredRestoreDirection(ctx, o.reader, fresh, sourceVersion); err != nil {
				return notReady(err.Error())
			}
		}
		target := &appsv1.StatefulSet{}
		if err := o.reader.Get(ctx, client.ObjectKey{Namespace: fresh.Namespace, Name: request.Target.Name}, target); err != nil ||
			target.Status.ReadyReplicas < 1 || target.Status.ObservedGeneration < target.Generation || target.Status.UpdatedReplicas < 1 {
			return notReady("migration target is not ready")
		}
		if request.Stage == "restore" {
			if _, err := migrationpkg.ReadPinnedCredential(ctx, o.reader, fresh.Namespace, fresh.Spec.TargetVerificationCredential); err != nil {
				return notReady("target verification credential is unavailable or changed")
			}
			if !hasMigrationVerificationProxy(target) {
				return notReady("target verification proxy is not ready")
			}
		}
		// buildMigrationWorkerJob selects the narrow trusted HTTP transport only
		// for this explicitly constructed profile.
		fresh = fresh.DeepCopy()
		if fresh.Annotations == nil {
			fresh.Annotations = map[string]string{}
		}
		fresh.Annotations["ha.homeassistant.io/migration-trusted-homelab-http"] = "true"
		serviceAccount := o.options.ServiceAccount
		if strings.HasSuffix(serviceAccount, "-backup") {
			serviceAccount = strings.TrimSuffix(serviceAccount, "-backup") + "-" + request.Stage
		}
		return startProductionMigrationWorker(ctx, o.writer, o.reader, o.scheme, fresh, request,
			o.options.Image, serviceAccount, fresh.Spec.ArchiveStorage.PVCName)
	}
	return o.startBackup(ctx, fresh, request)
}

func (o *homelabMigrationExecutor) startBackup(ctx context.Context, fresh *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) error {
	if err := migrationprotocol.ValidateNewRequest(fresh, request); err != nil {
		return notReady("migration approval or bindings are unavailable or changed")
	}
	if err := migrationpkg.VerifyBackupRetryOrigin(ctx, o.reader, fresh); err != nil {
		return notReady("backup retry origin is unavailable or changed")
	}
	if err := verifyBackupSourceIdentity(ctx, o.reader, fresh); err != nil {
		return notReady("source identity is unavailable or changed")
	}
	if err := ensureMigrationArchivePVC(ctx, o.writer, o.scheme, fresh, request, o.options.ArchiveSize, archiveStorageClass(request.ArchiveStorage)); err != nil {
		return err
	}
	return startProductionMigrationWorker(ctx, o.writer, o.reader, o.scheme, fresh, request,
		o.options.Image, o.options.ServiceAccount, fresh.Spec.ArchiveStorage.PVCName)
}

func hasMigrationVerificationProxy(target *appsv1.StatefulSet) bool {
	for _, container := range target.Spec.Template.Spec.Containers {
		if container.Name == "migration-verification-proxy" {
			return true
		}
	}
	return false
}

// checkDeclaredRestoreDirection is a necessary controller-side check, not a
// substitute for the worker's independently observed runtime version.
func checkDeclaredRestoreDirection(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, source string) error {
	if reader == nil || op == nil || op.Namespace == "" || op.Spec.Target.Name == "" || op.Spec.Target.UID == "" {
		return fmt.Errorf("TargetIdentityUnavailable: verify the target identity")
	}
	target := &hav1.HomeAssistant{}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: op.Spec.Target.Name}, target); err != nil ||
		string(target.UID) != op.Spec.Target.UID || !target.DeletionTimestamp.IsZero() {
		return fmt.Errorf("TargetIdentityUnavailable: verify the target identity")
	}
	if migrationpkg.CheckVersionDirection(source, source) != nil || migrationpkg.CheckVersionDirection(target.Spec.Version, target.Spec.Version) != nil {
		return fmt.Errorf("TargetVersionUncomparable: use comparable stable source and target versions")
	}
	if migrationpkg.CheckVersionDirection(source, target.Spec.Version) != nil {
		return fmt.Errorf("TargetVersionDowngrade: target %s is older than source %s; use a target not older than the source", target.Spec.Version, source)
	}
	return nil
}

// ValidateHomelabExecutionDependencies checks construction prerequisites, not
// per-operation approval, source-stop or dispatch authorization.
func ValidateHomelabExecutionDependencies(writer client.Client, reader client.Reader, scheme *runtime.Scheme, options HomelabExecutionOptions) error {
	if !options.Enabled {
		return fmt.Errorf("homelab migration execution is disabled")
	}
	if writer == nil || reader == nil || scheme == nil {
		return fmt.Errorf("homelab migration requires writer, authoritative reader and scheme")
	}
	if strings.TrimSpace(options.Image) == "" || strings.TrimSpace(options.ServiceAccount) == "" || options.ArchiveSize.Sign() <= 0 {
		return fmt.Errorf("homelab migration requires worker image, service account and positive archive size")
	}
	return nil
}
