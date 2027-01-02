package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	migrationpkg "github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
)

const migrationOperationFinalizer = "ha.homeassistant.io/migration-operation-finalizer"

const migrationReceiptAnnotation = "ha.homeassistant.io/migration-receipt"

type migrationReceipt struct {
	Generation int64  `json:"generation"`
	SourceID   string `json:"sourceID"`
	TargetUID  string `json:"targetUID"`
	Stage      string `json:"stage"`
}

// HomeAssistantMigrationReconciler owns exactly the HomeAssistantMigration Kind.
// Destructive backup and restore steps are intentionally not sent until a durable
// approval is present; unknown outcomes are never retried here.
type HomeAssistantMigrationReconciler struct {
	client.Client
	Scheme    *runtime.Scheme
	APIReader client.Reader
	// stageObserver is deliberately unset in production until execution,
	// isolation, and cancellation can be enforced together.
	stageObserver              migrationStageObserver
	isolationReadinessObserver MigrationIsolationReadinessObserver
	executionSafetyObserver    MigrationExecutionSafetyObserver
	preparationObserver        MigrationPreparationObserver
}

// MigrationPreparationObserver creates only Kubernetes preparation/probe
// resources. It must never accept requests or start workers.
type MigrationPreparationObserver interface {
	PrepareMigration(context.Context, *hav1alpha1.HomeAssistantMigration) (bool, error)
}

// MigrationIsolationReadinessObserver provides a current, migration-bound
// proof of the admission, CNI and worker-RBAC boundaries. Returning no proof
// is intentionally handled as Unknown.
type MigrationIsolationReadinessObserver interface {
	MigrationIsolationReadiness(context.Context, *hav1alpha1.HomeAssistantMigration) (MigrationIsolationReadiness, error)
}

type MigrationExecutionSafetyObserver interface {
	MigrationExecutionSafety(context.Context, *hav1alpha1.HomeAssistantMigration) (MigrationExecutionSafetyEvidence, error)
}

func publishMigrationExecutionStatus(
	migration *hav1alpha1.HomeAssistantMigration,
	phase, reason string,
) bool {
	if migration == nil {
		return false
	}
	next := "inspect-status"
	switch phase {
	case "AwaitingBackupApproval":
		next = "approve-backup"
	case "BackupReady":
		next = "stop-source-and-approve-restore"
	case "AwaitingSourceStop":
		next = "stop-source"
	case "AwaitingResumeApproval":
		next = "approve-resume"
	case "AwaitingManualCutover":
		next = "confirm-manual-cutover"
	case "Unknown":
		next = "resolve-or-abort"
	case "Blocked":
		next = "repair-preflight"
	}
	previous := migration.Status.Execution
	current := &hav1alpha1.MigrationExecutionStatus{
		ObservedGeneration: migration.Generation,
		NextActions: []hav1alpha1.MigrationNextAction{{
			ID: next, Reason: reason,
		}},
	}
	if previous != nil {
		current.Preflight = previous.Preflight
		current.Verification = previous.Verification
	}
	if reflect.DeepEqual(previous, current) {
		return false
	}
	migration.Status.Execution = current
	return true
}

func publishMigrationPreflight(
	migration *hav1alpha1.HomeAssistantMigration,
	phase, reason string,
) bool {
	if migration == nil {
		return false
	}
	result := "Pass"
	ready := true
	if phase == "Blocked" || phase == "Unknown" || phase == "AwaitingSourceStop" {
		result, ready = "Fail", false
	}
	if reason == "ExecutionStarterUnavailable" || reason == "OnboardingIsolationUnavailable" ||
		reason == "OnboardingIsolationPreparationUnavailable" || reason == "ExecutionObserverUnavailable" {
		result, ready = "Unknown", false
	}
	check := hav1alpha1.MigrationPreflightCheck{ID: "execution-readiness", Stage: "all", Result: result, Reason: reason}
	if result != "Pass" {
		if check.Reason == "" {
			check.Reason = "ExecutionEvidenceUnavailable"
		}
		check.Remediation = "inspect the migration status and restore the required execution evidence"
	} else if check.Reason == "" {
		check.Reason = "ExecutionReady"
	}
	current := &hav1alpha1.MigrationPreflightStatus{
		Ready:  ready,
		Checks: []hav1alpha1.MigrationPreflightCheck{check},
	}
	if migration.Status.Execution == nil {
		migration.Status.Execution = &hav1alpha1.MigrationExecutionStatus{}
	}
	if reflect.DeepEqual(migration.Status.Execution.Preflight, current) {
		return false
	}
	migration.Status.Execution.Preflight = current
	return true
}

func publishMigrationReadOnlyPreflight(ctx context.Context, migration *hav1alpha1.HomeAssistantMigration, reader client.Reader) bool {
	if migration == nil || reader == nil {
		return false
	}
	checks := migrationpkg.ExplainPreflightChecks(migrationpkg.ObservePreflight(ctx, reader, migration))
	ready := len(checks) > 0
	for _, check := range checks {
		if check.Result != "Pass" && migrationpkg.PreflightCheckRequired(migration, "backup", check) {
			ready = false
			break
		}
	}
	current := &hav1alpha1.MigrationPreflightStatus{Ready: ready, Checks: checks}
	if migration.Status.Execution == nil {
		migration.Status.Execution = &hav1alpha1.MigrationExecutionStatus{}
	}
	if reflect.DeepEqual(migration.Status.Execution.Preflight, current) {
		return false
	}
	migration.Status.Execution.Preflight = current
	return true
}

func publishMigrationIsolationPreflight(
	ctx context.Context,
	migration *hav1alpha1.HomeAssistantMigration,
	observer MigrationIsolationReadinessObserver,
) bool {
	if migration == nil || observer == nil {
		// The trusted-homelab profile does not require CNI probes, an admission
		// guard or per-stage RBAC. Without an explicitly configured observer this
		// optional check must not downgrade the required readiness result.
		return false
	}
	readiness, err := observer.MigrationIsolationReadiness(ctx, migration)
	if err != nil {
		readiness = MigrationIsolationReadiness{Profile: ""}
	}
	check, err := evaluateMigrationIsolation(migration, readiness)
	if err != nil {
		check = hav1alpha1.MigrationPreflightCheck{
			ID: "isolation", Result: "Unknown", Reason: "IsolationProbeUnavailable",
			Remediation: "run a current isolation probe bound to this migration",
		}
	}
	check.Stage = "all"
	if migration.Status.Execution == nil {
		migration.Status.Execution = &hav1alpha1.MigrationExecutionStatus{}
	}
	previous := migration.Status.Execution.Preflight
	if previous == nil {
		migration.Status.Execution.Preflight = &hav1alpha1.MigrationPreflightStatus{
			Ready: false, Checks: []hav1alpha1.MigrationPreflightCheck{check},
		}
		return true
	}
	checks := append([]hav1alpha1.MigrationPreflightCheck(nil), previous.Checks...)
	replaced := false
	for i := range checks {
		if checks[i].ID == check.ID {
			checks[i], replaced = check, true
			break
		}
	}
	if !replaced {
		checks = append(checks, check)
	}
	ready := previous.Ready && check.Result == "Pass"
	current := &hav1alpha1.MigrationPreflightStatus{Ready: ready, Checks: checks}
	if reflect.DeepEqual(previous, current) {
		return false
	}
	migration.Status.Execution.Preflight = current
	return true
}

func publishMigrationSafetyPreflight(ctx context.Context, migration *hav1alpha1.HomeAssistantMigration, observer MigrationExecutionSafetyObserver) bool {
	if migration == nil || observer == nil {
		// Optional hardening is skipped unless an observer is explicitly wired.
		return false
	}
	evidence := MigrationExecutionSafetyEvidence{}
	if observed, err := observer.MigrationExecutionSafety(ctx, migration); err == nil {
		evidence = observed
	}
	code, err := EvaluateMigrationExecutionSafety(evidence)
	if err == nil && (migration.UID == "" || evidence.Isolation.ProbeBoundUID != string(migration.UID)) {
		code, err = "IsolationEvidenceUnavailable", fmt.Errorf("isolation proof is bound to another migration")
	}
	check := hav1alpha1.MigrationPreflightCheck{ID: "execution-safety", Stage: "all", Result: "Pass", Reason: "ExecutionSafetyVerified"}
	if err != nil {
		check.Result, check.Reason = "Unknown", code
		check.Remediation = "restore direct-read migration execution safety evidence"
	}
	if migration.Status.Execution == nil {
		migration.Status.Execution = &hav1alpha1.MigrationExecutionStatus{}
	}
	previous := migration.Status.Execution.Preflight
	if previous == nil {
		previous = &hav1alpha1.MigrationPreflightStatus{}
	}
	checks := append([]hav1alpha1.MigrationPreflightCheck(nil), previous.Checks...)
	found := false
	for i := range checks {
		if checks[i].ID == check.ID {
			checks[i], found = check, true
			break
		}
	}
	if !found {
		checks = append(checks, check)
	}
	current := &hav1alpha1.MigrationPreflightStatus{Ready: previous.Ready && check.Result == "Pass", Checks: checks}
	if reflect.DeepEqual(migration.Status.Execution.Preflight, current) {
		return false
	}
	migration.Status.Execution.Preflight = current
	return true
}

func (r *HomeAssistantMigrationReconciler) publishCompleteExecutionPreflight(ctx context.Context, migration *hav1alpha1.HomeAssistantMigration, phase, reason string) bool {
	var previous *hav1alpha1.MigrationPreflightStatus
	if migration.Status.Execution != nil && migration.Status.Execution.Preflight != nil {
		previous = migration.Status.Execution.Preflight.DeepCopy()
	}
	publishMigrationPreflight(migration, phase, reason)
	publishMigrationIsolationPreflight(ctx, migration, r.isolationReadinessObserver)
	publishMigrationSafetyPreflight(ctx, migration, r.executionSafetyObserver)
	if reason == "ExecutionAttemptNotStarted" {
		var backup *hav1alpha1.MigrationExecutionRequest
		for i := range migration.Spec.ExecutionRequests {
			request := &migration.Spec.ExecutionRequests[i]
			if request.Stage == "backup" {
				backup = request
				break
			}
		}
		for _, request := range migration.Spec.ExecutionRequests {
			if request.Stage != "backup" {
				continue
			}
			attempted := false
			for _, attempt := range migration.Spec.ExecutionAttempts {
				if attempt.Stage == "backup" {
					attempted = true
				}
			}
			if attempted {
				continue
			}
			preflight := migration.Status.Execution.Preflight
			reader := r.APIReader
			if reader == nil {
				reader = r.Client
			}
			sourceCheck := migrationpkg.ObserveSourceBackup(ctx, reader, migration)
			preflight.Checks = append(preflight.Checks, sourceCheck)
			if sourceCheck.Result != "Pass" {
				preflight.Ready = false
			}
			preflight.Checks = append(preflight.Checks, hav1alpha1.MigrationPreflightCheck{
				ID: "backup-command", Stage: "backup", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed",
				Remediation: "acknowledge that command availability cannot be confirmed before a single dispatch",
			})
			if !backupCommandAcknowledged(migration) {
				preflight.Ready = false
			}
			if migration.Spec.Archive == nil {
				preflight.Checks = append(preflight.Checks, hav1alpha1.MigrationPreflightCheck{
					ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending",
					Remediation: "complete backup and validate its archive before restore",
				})
			} else {
				preflight.Checks = append(preflight.Checks, hav1alpha1.MigrationPreflightCheck{
					ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchiveVerificationNotObserved",
					Remediation: "verify archive evidence before restore",
				})
			}
		}
		if backup != nil {
			for _, request := range migration.Spec.ExecutionRequests {
				if request.Stage != "upload" && request.Stage != "restore" {
					continue
				}
				attempted := false
				for _, attempt := range migration.Spec.ExecutionAttempts {
					if attempt.Stage == request.Stage {
						attempted = true
					}
				}
				if attempted {
					continue
				}
				check := r.observeExecutionArchive(ctx, migration, *backup, request)
				preflight := migration.Status.Execution.Preflight
				preflight.Checks = append(preflight.Checks, check)
				preflight.Ready = preflight.Ready && check.Result == "Pass"
				break
			}
		}
	}
	return !reflect.DeepEqual(previous, migration.Status.Execution.Preflight)
}

func (r *HomeAssistantMigrationReconciler) observeExecutionArchive(
	ctx context.Context, op *hav1alpha1.HomeAssistantMigration,
	backup, next hav1alpha1.MigrationExecutionRequest,
) hav1alpha1.MigrationPreflightCheck {
	check := hav1alpha1.MigrationPreflightCheck{
		ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchiveVerificationNotObserved",
		Remediation: "verify the archive and its bound evidence before continuing",
	}
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	if reader == nil || next.ArchiveRef == nil {
		return check
	}
	descriptor, evidence, err := migrationpkg.ReadValidatedBackupEvidence(ctx, reader, op, backup)
	if err != nil || descriptor == nil || evidence == nil ||
		next.ArchiveRef.Name != evidence.Name || next.ArchiveRef.UID != string(evidence.UID) ||
		next.ArchiveDigest != descriptor.Digest || next.ArchivePVCUID != descriptor.PVCUID {
		return check
	}
	check.Result, check.Reason, check.Remediation = "Pass", "ArchiveEvidenceVerified", ""
	return check
}

// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantmigrations,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantmigrations/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantmigrations/finalizers,verbs=update
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=get;list;watch;create;delete

func (r *HomeAssistantMigrationReconciler) Reconcile(
	ctx context.Context,
	req ctrl.Request,
) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := telemetry.StartReconcile(ctx, "HomeAssistantMigration", "HomeAssistantMigration")
	ctx, _ = reconcileLogger(ctx, "HomeAssistantMigration", "HomeAssistantMigration", req)
	ctx = haclient.WithController(ctx, controllerNameHomeAssistantMigration)
	result, err := r.reconcile(ctx, req)
	telemetry.EndReconcile(span, reconcileWaiting(result), err)
	observeReconcile(controllerNameHomeAssistantMigration, start, result, err)
	return result, err
}

//nolint:gocyclo // Validation and lifecycle branches are intentionally fail-closed.
func (r *HomeAssistantMigrationReconciler) reconcile(
	ctx context.Context,
	req ctrl.Request,
) (ctrl.Result, error) {
	migration := &hav1alpha1.HomeAssistantMigration{}
	if err := r.Get(ctx, req.NamespacedName, migration); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if id := migrationOperationIdentifier(migration); id != "" {
		ctx, _ = withOperationID(ctx, id)
	}
	if !migration.DeletionTimestamp.IsZero() {
		return r.handleMigrationDeletion(ctx, migration)
	}
	if !controllerutil.ContainsFinalizer(migration, migrationOperationFinalizer) {
		controllerutil.AddFinalizer(migration, migrationOperationFinalizer)
		return ctrl.Result{}, r.Update(ctx, migration)
	}
	if migration.Spec.CancelRequested || migrationAbortRequested(migration) {
		return r.handleMigrationCancellation(ctx, migration)
	}
	if migration.Spec.ExecutionProtocol == "" {
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		evidence := migration.Annotations[migrationReceiptAnnotation] != "" || migration.Annotations["ha.homeassistant.io/migration-outcome"] == "unknown"
		for _, stage := range []string{"backup", "upload", "restore"} {
			evidence = evidence || migration.Annotations["ha.homeassistant.io/migration-request-"+stage] != ""
		}
		if migration.UID != "" {
			claim := &corev1.ConfigMap{}
			err := reader.Get(ctx, client.ObjectKey{Namespace: migration.Namespace, Name: migrationpkg.BackupDispatchReceiptName(string(migration.UID))}, claim)
			if err != nil && !apierrors.IsNotFound(err) {
				return ctrl.Result{}, fmt.Errorf("cannot read backup dispatch receipt")
			}
			evidence = evidence || err == nil
		}
		phase, reason := "Blocked", "LegacyExecutionProtocol"
		if evidence {
			phase, reason = "Unknown", "LegacyExecutionEvidence"
		}
		changed := migration.Status.Phase != phase
		migration.Status.Phase = phase
		if publishMigrationPreflight(migration, phase, reason) {
			changed = true
		}
		if publishMigrationIsolationPreflight(ctx, migration, r.isolationReadinessObserver) {
			changed = true
		}
		if publishMigrationSafetyPreflight(ctx, migration, r.executionSafetyObserver) {
			changed = true
		}
		if publishMigrationExecutionStatus(migration, phase, reason) {
			changed = true
		}
		if meta.SetStatusCondition(&migration.Status.Conditions, metav1.Condition{Type: "Progressing", Status: metav1.ConditionUnknown, ObservedGeneration: migration.Generation, Reason: reason, Message: "legacy operation cannot start a new execution; resolve any prior external action before a new migration"}) {
			changed = true
		}
		if applyMigrationConditions(&migration.Status.Conditions, migration.Generation, phase, reason,
			"legacy operation cannot start a new execution; resolve any prior external action before a new migration") {
			changed = true
		}
		if changed {
			if err := r.Status().Update(ctx, migration); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{RequeueAfter: time.Minute}, nil
	}
	if err := validateMigrationExecutionInputs(migration); err != nil {
		changed := migration.Status.Phase != "Blocked"
		migration.Status.Phase = "Blocked"
		if meta.SetStatusCondition(&migration.Status.Conditions, metav1.Condition{
			Type: "Progressing", Status: metav1.ConditionFalse, ObservedGeneration: migration.Generation,
			Reason: "ExecutionInputsInvalid", Message: "migration execution inputs or an accepted request are invalid",
		}) {
			changed = true
		}
		if applyMigrationConditions(&migration.Status.Conditions, migration.Generation, "Blocked", "ExecutionInputsInvalid",
			"migration execution inputs or an accepted request are invalid") {
			changed = true
		}
		if changed {
			if err := r.Status().Update(ctx, migration); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{RequeueAfter: time.Minute}, nil
	}
	if migration.Spec.ExecutionProtocol == "v1" && len(migration.Spec.ExecutionRequests) == 0 &&
		len(migration.Spec.Approvals) == 1 && migration.Spec.Approvals[0].ID == "import" {
		changed := false
		if r.preparationObserver != nil {
			requeue, err := r.preparationObserver.PrepareMigration(ctx, migration)
			if err != nil {
				changed = migration.Status.Phase != "Blocked"
				migration.Status.Phase = "Blocked"
				changed = publishMigrationPreflight(migration, "Blocked", "PreparationUnavailable") || changed
				changed = publishMigrationExecutionStatus(migration, "Blocked", "PreparationUnavailable") || changed
				if changed {
					if updateErr := r.Status().Update(ctx, migration); updateErr != nil {
						return ctrl.Result{}, updateErr
					}
				}
				return ctrl.Result{RequeueAfter: time.Minute}, nil
			} else if requeue {
				return ctrl.Result{RequeueAfter: time.Second}, nil
			}
		}
		if migration.Status.Phase != "AwaitingBackupApproval" {
			migration.Status.Phase = "AwaitingBackupApproval"
			changed = true
		}
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		changed = publishMigrationReadOnlyPreflight(ctx, migration, reader) || changed
		changed = publishMigrationExecutionStatus(migration, "AwaitingBackupApproval", "BackupApprovalRequired") || changed
		if changed {
			if err := r.Status().Update(ctx, migration); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{RequeueAfter: time.Minute}, nil
	}
	if r.stageObserver != nil {
		if err := r.ensureRestorePVC(ctx, migration); err != nil {
			return ctrl.Result{}, err
		}
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		observer := resolutionAwareObserver{reader: reader, delegate: r.stageObserver}
		phase, reason, err := migrationModelPhase(ctx, migration, observer)
		if err != nil {
			phase, reason = "Unknown", "ObservationUnavailable"
		}
		if reason == "BackupRequestMissing" {
			// Publish the same execution readiness used by the normal model path
			// before accepting the request. Approvals can arrive before the first
			// reconcile, so the worker must not depend on an earlier status update.
			changed := r.publishCompleteExecutionPreflight(ctx, migration, phase, reason)
			if changed {
				if err := r.Status().Update(ctx, migration); err != nil {
					return ctrl.Result{}, err
				}
				return ctrl.Result{RequeueAfter: time.Second}, nil
			}
			for _, approval := range migration.Spec.Approvals {
				if approval.ID == "backup" && approval.Approved {
					reader := r.APIReader
					if reader == nil {
						reader = r.Client
					}
					if _, err := acceptBackupRequest(ctx, r.Client, reader, migration); err != nil {
						phase, reason = "Blocked", "BackupRequestNotAccepted"
					} else {
						return ctrl.Result{RequeueAfter: time.Second}, nil
					}
				}
			}
		}
		if reason == "UploadRequestMissing" || reason == "RestoreRequestMissing" {
			if reason == "UploadRequestMissing" && migration.Spec.Archive == nil && migration.Spec.RestoreScopeDigest == "" {
				if updated, err := publishRestoreBinding(ctx, r.Client, reader, migration); err != nil {
					return ctrl.Result{}, fmt.Errorf("publish restore binding: %w", err)
				} else if updated {
					return ctrl.Result{RequeueAfter: time.Second}, nil
				}
			}
			stage := "upload"
			if reason == "RestoreRequestMissing" {
				stage = "restore"
			}
			restoreApproved, stopApproved := false, false
			for _, approval := range migration.Spec.Approvals {
				if approval.ID == "restore" && approval.Approved {
					restoreApproved = true
				}
				if approval.ID == "source-stop" && approval.Approved {
					stopApproved = true
				}
			}
			if !restoreApproved {
				phase, reason = "BackupReady", "RestoreApprovalRequired"
			} else if !stopApproved {
				phase, reason = "AwaitingSourceStop", "SourceStopApprovalRequired"
			} else if preparer, ok := r.stageObserver.(migrationStagePreparer); !ok {
				phase, reason = "Blocked", "RestorePreflightUnavailable"
			} else {
				observation, stopped, prepareErr := preparer.Prepare(ctx, migration, stage)
				if prepareErr != nil || !stopped {
					phase, reason = "AwaitingSourceStop", "SourceStopUnverified"
				} else {
					reader := r.APIReader
					if reader == nil {
						reader = r.Client
					}
					if _, err := acceptMigrationRequest(ctx, r.Client, reader, migration, stage, observation); err != nil {
						phase, reason = "Blocked", "RestoreRequestNotAccepted"
					} else {
						return ctrl.Result{RequeueAfter: time.Second}, nil
					}
				}
			}
		}
		startPreconditionMessage := ""
		if reason == "ExecutionAttemptNotStarted" {
			// Publish the current observation before the starter performs its
			// authoritative gate read. A prior source-stop failure must not
			// remain cached after the model has accepted the upload request.
			if r.publishCompleteExecutionPreflight(ctx, migration, "Preparing", reason) {
				if err := r.Status().Update(ctx, migration); err != nil {
					return ctrl.Result{}, err
				}
				return ctrl.Result{RequeueAfter: time.Second}, nil
			}
			starter, available := r.stageObserver.(migrationStageStarter)
			if available {
			attemptStages:
				for _, stage := range []string{"backup", "upload", "restore"} {
					for _, request := range migration.Spec.ExecutionRequests {
						if request.Stage != stage {
							continue
						}
						started := false
						for _, attempt := range migration.Spec.ExecutionAttempts {
							if attempt.Stage == stage {
								started = true
							}
						}
						if !started {
							if preparer, isolates := r.stageObserver.(migrationStageIsolationPreparer); isolates && stage == "upload" {
								requeue, prepErr := preparer.PrepareIsolation(ctx, migration, request)
								if prepErr != nil {
									phase, reason = "Blocked", "OnboardingIsolationPreparationUnavailable"
									break attemptStages
								}
								if requeue {
									return ctrl.Result{RequeueAfter: time.Second}, nil
								}
							}
							if err := starter.Start(ctx, migration, request); err != nil {
								if errors.Is(err, errMigrationStartPrecondition) {
									startPreconditionMessage = fmt.Sprintf("%s: %v", stage, err)
									// Refused before the attempt marker: nothing was
									// started and it will be evaluated again. The
									// transition log below fires only on change.
									phase, reason = "Blocked", "OnboardingStartPreconditionUnmet"
									break attemptStages
								}
								migration.Status.Phase = "Unknown"
								meta.SetStatusCondition(&migration.Status.Conditions, metav1.Condition{Type: "Progressing", Status: metav1.ConditionUnknown, ObservedGeneration: migration.Generation, Reason: "AttemptStartOutcomeUnknown", Message: "execution attempt creation could not be confirmed"})
								applyMigrationConditions(&migration.Status.Conditions, migration.Generation, "Unknown", "AttemptStartOutcomeUnknown", "execution attempt creation could not be confirmed")
								if err := r.Status().Update(ctx, migration); err != nil {
									return ctrl.Result{}, err
								}
								return ctrl.Result{RequeueAfter: time.Minute}, nil
							}
							return ctrl.Result{RequeueAfter: time.Second}, nil
						}
					}
				}
			} else {
				phase, reason = "Blocked", "ExecutionStarterUnavailable"
			}
		}
		changed := migration.Status.Phase != phase
		migration.Status.Phase = phase
		if r.publishCompleteExecutionPreflight(ctx, migration, phase, reason) {
			changed = true
		}
		var verified *hav1alpha1.MigrationVerificationStatus
		for i := range migration.Spec.ExecutionRequests {
			request := &migration.Spec.ExecutionRequests[i]
			if request.Stage != "restore" {
				continue
			}
			observation, observeErr := observer.Observe(ctx, migration, *request)
			if observeErr == nil && observation.Verified && observation.AccessVerified && migrationprotocol.ValidDigest(observation.ResultDigest) {
				verified = &hav1alpha1.MigrationVerificationStatus{
					RestoreRequestID: request.RequestID, TargetUID: request.Target.UID,
					ArchiveDigest: request.ArchiveDigest, VerificationDigest: request.VerificationDigest,
					ResultDigest: observation.ResultDigest, AccessVerified: true,
				}
			}
			break
		}
		if migration.Status.Execution != nil && !reflect.DeepEqual(migration.Status.Execution.Verification, verified) {
			migration.Status.Execution.Verification = verified
			changed = true
		}
		if publishMigrationExecutionStatus(migration, phase, reason) {
			changed = true
		}
		message := "migration progress is derived from execution observations"
		if startPreconditionMessage != "" {
			message = startPreconditionMessage
		}
		// Include result digest in message when awaiting resume approval
		if reason == "ResumeApprovalRequired" {
			// Try to get the result digest from observation
			var restoreRequest *hav1alpha1.MigrationExecutionRequest
			for i := range migration.Spec.ExecutionRequests {
				if migration.Spec.ExecutionRequests[i].Stage == "restore" {
					restoreRequest = &migration.Spec.ExecutionRequests[i]
					break
				}
			}
			if restoreRequest != nil && r.stageObserver != nil {
				obs, err := observer.Observe(ctx, migration, *restoreRequest)
				if err == nil && obs.ResultDigest != "" {
					message = fmt.Sprintf("awaiting resume approval with digest %s matching verified result", obs.ResultDigest)
				}
			}
		}
		if meta.SetStatusCondition(&migration.Status.Conditions, metav1.Condition{Type: "Progressing", Status: metav1.ConditionUnknown, ObservedGeneration: migration.Generation, Reason: reason, Message: message}) {
			changed = true
		}
		if applyMigrationConditions(&migration.Status.Conditions, migration.Generation, phase, reason, message) {
			changed = true
		}
		if changed {
			ctrl.LoggerFrom(ctx).Info("migration phase changed", "phase", phase, "reason", reason)
			if err := r.Status().Update(ctx, migration); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{RequeueAfter: time.Minute}, nil
	}
	if err := r.ensureRestorePVC(ctx, migration); err != nil {
		return ctrl.Result{}, err
	}

	phase, reason := migrationWaitingPhase(migration)
	if migration.UID != "" {
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		claim := &corev1.ConfigMap{}
		key := client.ObjectKey{Namespace: migration.Namespace, Name: migrationpkg.BackupDispatchReceiptName(string(migration.UID))}
		err := reader.Get(ctx, key, claim)
		if err != nil && !apierrors.IsNotFound(err) {
			return ctrl.Result{}, fmt.Errorf("cannot read backup dispatch receipt")
		}
		if err == nil {
			phase, reason = "Unknown", "BackupDispatchOutcomeUnknown"
		}
	}
	// Once an execution receipt exists, changing approvals or losing access to
	// the source cannot prove that the external operation did not happen.
	// Preserve the ambiguous outcome independently of the current spec.
	if migration.Annotations[migrationReceiptAnnotation] != "" {
		if err := validateMigrationExecutionReceipt(migration); err != nil {
			phase, reason = "Unknown", "ReceiptInvalid"
		} else {
			phase, reason = "Unknown", "ExecutionOutcomeUnknown"
		}
	}
	// Without an execution observer, durable attempt or dispatch markers can
	// outlive a Job or receipt. Their absence cannot prove that HA was untouched.
	if len(migration.Spec.ExecutionAttempts) != 0 || len(migration.Spec.ExecutionDispatches) != 0 {
		phase, reason = "Unknown", "ExecutionOutcomeUnknown"
	}
	if reason == "BackupExecutorUnavailable" {
		ref := migration.Spec.SourceTokenSecretRef
		secret := &corev1.Secret{}
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		err := reader.Get(ctx, client.ObjectKey{Namespace: migration.Namespace, Name: ref.Name}, secret)
		if err != nil && !apierrors.IsNotFound(err) {
			// Do not expose API errors that may contain sensitive details.
			return ctrl.Result{}, fmt.Errorf("cannot read source token Secret")
		}
		if apierrors.IsNotFound(err) || len(secret.Data[ref.Key]) == 0 {
			reason = "SourceTokenUnavailable"
		}
	}
	if phase == "ReadyToExecute" {
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		stopped, err := sourceStopVerified(ctx, reader, migration)
		if err != nil {
			return ctrl.Result{RequeueAfter: time.Minute}, nil
		}
		if !stopped {
			phase, reason = "AwaitingSourceStop", "SourceStopUnverified"
		}
	}
	if phase == "ReadyToExecute" && migration.Annotations[migrationReceiptAnnotation] == "" {
		// The target onboarding endpoint is not isolated yet, and there is no
		// durable executor. Do not write an intent receipt for an action that
		// cannot be sent: after restart that would falsely imply an unknown result.
		phase, reason = "Blocked", "OnboardingIsolationUnavailable"
	}
	// Provisioning the candidate is deliberately separate from authorizing a
	// target start. Its presence is not evidence of effective isolation.
	if r.APIReader != nil {
		for _, request := range migration.Spec.ExecutionRequests {
			if request.Stage != "upload" {
				continue
			}
			target := &hav1.HomeAssistant{}
			key := client.ObjectKey{Namespace: migration.Namespace, Name: migration.Spec.Target.Name}
			if err := r.APIReader.Get(ctx, key, target); err != nil ||
				ensureStoppedTargetPolicy(ctx, r.Client, r.APIReader, r.Scheme, migration, target, request) != nil ||
				observeTargetPolicySnapshot(ctx, r.APIReader, r.Scheme, migration, target, request) != nil {
				if phase != "Unknown" {
					phase, reason = "Blocked", "OnboardingIsolationPreparationUnavailable"
				}
			} else if migration.Spec.ProxyCredentialBinding == nil {
				binding, bindErr := createProxyCredentialBundle(ctx, r.Client, r.APIReader, r.Scheme, migration, request, time.Now())
				if bindErr != nil || bindProxyCredentialBundle(ctx, r.Client, r.APIReader, migration, *binding, time.Now()) != nil {
					phase, reason = "Blocked", "OnboardingCredentialBindingUnavailable"
				} else {
					// The spec update is the durable boundary. Re-read on the next
					// reconcile rather than writing a status from stale memory.
					return ctrl.Result{RequeueAfter: time.Second}, nil
				}
			}
			break
		}
	}
	changed := migration.Status.Phase != phase
	migration.Status.Phase = phase
	if publishMigrationExecutionStatus(migration, phase, reason) {
		changed = true
	}
	if meta.SetStatusCondition(&migration.Status.Conditions, metav1.Condition{
		Type: "Progressing", Status: metav1.ConditionUnknown, ObservedGeneration: migration.Generation,
		Reason: reason, Message: "migration is waiting for a durable approval or implementation evidence",
	}) {
		changed = true
	}
	if applyMigrationConditions(&migration.Status.Conditions, migration.Generation, phase, reason,
		"migration is waiting for a durable approval or implementation evidence") {
		changed = true
	}
	if changed {
		if err := r.Status().Update(ctx, migration); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: time.Minute}, nil
}

// ensureRestorePVC creates the fresh target PVC under the migration owner.
// An existing PVC is never adopted: it might contain unrelated data and would
// violate the migration lifecycle contract.
func (r *HomeAssistantMigrationReconciler) ensureRestorePVC(
	ctx context.Context,
	migration *hav1alpha1.HomeAssistantMigration,
) error {
	target := &hav1.HomeAssistant{}
	key := client.ObjectKey{Namespace: migration.Namespace, Name: migration.Spec.Target.Name}
	if err := r.Get(ctx, key, target); err != nil {
		return fmt.Errorf("read migration target for restore PVC: %w", err)
	}
	if string(target.UID) != migration.Spec.Target.UID {
		return fmt.Errorf("migration target UID changed before restore PVC preparation")
	}
	if !migrationRestorePreparationEnabled(target) {
		return nil
	}
	pvcName := target.Name + "-data"
	pvc := &corev1.PersistentVolumeClaim{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: migration.Namespace, Name: pvcName}, pvc); err == nil {
		for _, owner := range pvc.OwnerReferences {
			if owner.UID == migration.UID && owner.Controller != nil && *owner.Controller {
				return nil
			}
		}
		return fmt.Errorf("restore PVC already exists and is not owned by this migration")
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("read restore PVC: %w", err)
	}
	pvc = (&HomeAssistantReconciler{Scheme: r.Scheme}).buildPVC(target, pvcName)
	if err := controllerutil.SetControllerReference(migration, pvc, r.Scheme); err != nil {
		return fmt.Errorf("set restore PVC owner: %w", err)
	}
	if err := r.Create(ctx, pvc); err != nil {
		return fmt.Errorf("create restore PVC: %w", err)
	}
	return nil
}

func validateMigrationExecutionReceipt(
	migration *hav1alpha1.HomeAssistantMigration,
) error {
	var receipt migrationReceipt
	if err := json.Unmarshal([]byte(migration.Annotations[migrationReceiptAnnotation]), &receipt); err != nil {
		return err
	}
	if receipt.Generation != migration.Generation ||
		receipt.SourceID != migration.Spec.SourceID ||
		receipt.TargetUID != migration.Spec.Target.UID ||
		receipt.Stage == "" {
		return fmt.Errorf("receipt does not bind current migration intent")
	}
	return nil
}

func migrationWaitingPhase(migration *hav1alpha1.HomeAssistantMigration) (string, string) {
	if migration.Annotations["ha.homeassistant.io/migration-outcome"] == "unknown" {
		return "Unknown", "OutcomeUnknown"
	}
	approvals := make(map[string]bool, len(migration.Spec.Approvals))
	var restoreApproval *hav1alpha1.MigrationApproval
	var backupApproval *hav1alpha1.MigrationApproval
	for _, approval := range migration.Spec.Approvals {
		if _, exists := approvals[approval.ID]; exists {
			return "Blocked", "DuplicateApproval"
		}
		approvals[approval.ID] = approval.Approved
		if approval.ID == "restore" {
			copy := approval
			restoreApproval = &copy
		}
		if approval.ID == "backup" {
			copy := approval
			backupApproval = &copy
		}
	}
	if !approvals["backup"] {
		return "AwaitingBackupApproval", "AwaitingBackupApproval"
	}
	if !backupApprovalBound(migration, backupApproval) {
		return "Blocked", "BackupApprovalNotBound"
	}
	if migration.Spec.Archive == nil {
		ref := migration.Spec.SourceTokenSecretRef
		if ref == nil || strings.TrimSpace(ref.Name) == "" || strings.TrimSpace(ref.Key) == "" ||
			(ref.Optional != nil && *ref.Optional) {
			return "Blocked", "SourceTokenReferenceMissing"
		}
		return "Blocked", "BackupExecutorUnavailable"
	}
	if !approvals["restore"] {
		return "AwaitingRestoreApproval", "AwaitingRestoreApproval"
	}
	if !restoreApprovalBound(migration, restoreApproval) {
		return "Blocked", "RestoreApprovalNotBound"
	}
	if !approvals["source-stop"] {
		return "AwaitingSourceStop", "AwaitingSourceStop"
	}
	return "ReadyToExecute", "ExecutionReceiptRequired"
}

// The report identifier covers source identity, target and observed backup
// scope. A backup approval cannot be reused for a different report or target.
func backupApprovalBound(migration *hav1alpha1.HomeAssistantMigration, approval *hav1alpha1.MigrationApproval) bool {
	return approval != nil && approval.Approved && strings.TrimSpace(migration.Spec.ReportID) != "" &&
		strings.TrimSpace(migration.Spec.BackupScopeDigest) != "" &&
		migration.Spec.Target.UID != "" && approval.Digest == migration.Spec.ReportID &&
		approval.TargetUID == migration.Spec.Target.UID && approval.ScopeDigest == migration.Spec.BackupScopeDigest
}

func restoreApprovalBound(
	migration *hav1alpha1.HomeAssistantMigration,
	approval *hav1alpha1.MigrationApproval,
) bool {
	return approval != nil && approval.Approved && strings.TrimSpace(approval.Digest) != "" &&
		migration.Spec.Target.UID != "" &&
		migration.Spec.Archive != nil &&
		migration.Spec.Archive.BackupID != "" &&
		migration.Spec.Archive.AgentID != "" &&
		migration.Spec.Archive.Digest != "" &&
		migration.Spec.RestoreScopeDigest != "" &&
		approval.TargetUID == migration.Spec.Target.UID &&
		approval.ArchiveDigest == migration.Spec.Archive.Digest &&
		approval.ScopeDigest == migration.Spec.RestoreScopeDigest
}

func (r *HomeAssistantMigrationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hav1alpha1.HomeAssistantMigration{}).
		Complete(r)
}
