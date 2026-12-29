package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MigrationTarget identifies an immutable HomeAssistant target by name and UID.
type MigrationTarget struct {
	// Name is the target HomeAssistant resource name in the migration namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
	// UID is the Kubernetes UID of that target, binding the operation to this instance.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
}

// MigrationApproval binds a user decision to the exact observed operation inputs.
type MigrationApproval struct {
	// ID identifies the action being approved.
	// +kubebuilder:validation:MaxLength=64
	ID string `json:"id"`
	// OperationUID binds new execution approvals to the operation reviewed.
	// Historical approvals without it remain readable but cannot authorise a
	// new backup dispatch without an explicit renewed approval.
	// +kubebuilder:validation:MaxLength=128
	OperationUID string `json:"operationUID,omitempty"`
	// Digest identifies the reviewed report or decision associated with the approval.
	// +kubebuilder:validation:MaxLength=128
	Digest string `json:"digest"`
	// TargetUID binds the approval to the target HomeAssistant UID.
	// +kubebuilder:validation:MaxLength=128
	TargetUID string `json:"targetUID,omitempty"`
	// ArchiveDigest binds a restore approval to the selected archive.
	// +kubebuilder:validation:MaxLength=128
	ArchiveDigest string `json:"archiveDigest,omitempty"`
	// VerificationDigest binds the approved non-secret verification set.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	VerificationDigest string `json:"verificationDigest,omitempty"`
	// ScopeDigest binds the approval to the reviewed backup or restore scope.
	// +kubebuilder:validation:MaxLength=128
	ScopeDigest string `json:"scopeDigest,omitempty"`
	// SourceUID binds the approval to the identified source workload when present.
	// +kubebuilder:validation:MaxLength=128
	SourceUID string `json:"sourceUID,omitempty"`
	// Approved records the user's decision for this action.
	Approved bool `json:"approved"`
	// BackupCommandAcknowledged records explicit consent to an unconfirmed
	// backup creation command. It does not confirm command availability.
	BackupCommandAcknowledged bool `json:"backupCommandAcknowledged,omitempty"`
}

// MigrationSourceWorkload identifies a source workload in the migration's
// namespace. The operator observes it but never modifies it.
type MigrationSourceWorkload struct {
	// Kind is the source workload's Kubernetes kind.
	// +kubebuilder:validation:Enum=Deployment;StatefulSet
	Kind string `json:"kind"`
	// Name is the source workload's name in the migration namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
	// UID identifies the specific source workload instance.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
}

// MigrationArchive identifies an encrypted native backup without serializing
// its contents or recovery key.
type MigrationArchive struct {
	// BackupID identifies the native backup in Home Assistant.
	BackupID string `json:"backupID"`
	// AgentID identifies the backup agent holding the archive.
	AgentID string `json:"agentID"`
	// Digest identifies the archive contents used by the migration.
	Digest string `json:"digest"`
}

// MigrationArchiveStorage names the independent archive volume and descriptor.
type MigrationArchiveStorage struct {
	// PVCName is the name of the independent archive PVC in the migration namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	PVCName string `json:"pvcName"`
	// DescriptorName is the name of the archive descriptor ConfigMap in the migration namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	DescriptorName string `json:"descriptorName"`
	// StorageClassName selects the class for an operator-created archive PVC.
	// It is required only when the cluster has zero or multiple default
	// classes. Existing bound PVCs remain validated by ownership and isolation.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	StorageClassName *string `json:"storageClassName,omitempty"`
}

// MigrationVerificationItem identifies a non-secret datum to verify after restore.
type MigrationVerificationItem struct {
	// Kind identifies the type of non-secret datum to verify.
	// +kubebuilder:validation:Enum=EntityRegistryIdentity;IntegrationEntryIdentity;TodoItems
	Kind string `json:"kind"`
	// ID identifies the datum within the selected kind.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	ID string `json:"id"`
	// ExpectedDigest identifies the approved non-secret data to compare.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	ExpectedDigest string `json:"expectedDigest"`
}

// MigrationResolution records an administrator's decision about an ambiguous request.
// +structType=atomic
// +kubebuilder:validation:XValidation:rule="self.decision == 'ObserveExternalResult' ? has(self.evidenceRef) : !has(self.evidenceRef)",message="only observation requires an evidence reference"
type MigrationResolution struct {
	// Version identifies the resolution protocol version.
	// +kubebuilder:validation:Enum=v1
	Version string `json:"version"`
	// RequestID identifies the accepted request whose outcome is being resolved.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	RequestID string `json:"requestID"`
	// Stage identifies the request stage.
	// +kubebuilder:validation:Enum=backup;upload;restore
	Stage string `json:"stage"`
	// Decision records whether to observe supplied evidence or abort the operation.
	// +kubebuilder:validation:Enum=ObserveExternalResult;Abort
	Decision string `json:"decision"`
	// EvidenceRef identifies the evidence used by an ObserveExternalResult decision.
	EvidenceRef *MigrationEvidenceReference `json:"evidenceRef,omitempty"`
}

// MigrationRetryOrigin identifies the original backup attempt; it never
// authorises a repeated dispatch on the original operation.
type MigrationRetryOrigin struct {
	// Name is the name of the original migration operation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
	// UID is the Kubernetes UID of the original operation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
	// RequestID identifies the original backup request.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	RequestID string `json:"requestID"`
}

// HomeAssistantMigrationSpec is durable intent for one migration. It never stores
// tokens, recovery keys, archive contents, or a decision only in status.
type HomeAssistantMigrationSpec struct {
	// ExecutionProtocol has no default: legacy operations cannot be upgraded implicitly.
	// +kubebuilder:validation:Enum=v1
	ExecutionProtocol string `json:"executionProtocol,omitempty"`
	// ExecutionRequests contains accepted immutable snapshots of stage inputs.
	// A request does not by itself prove the stage was executed.
	// +listType=map
	// +listMapKey=stage
	// +kubebuilder:validation:MaxItems=3
	ExecutionRequests []MigrationExecutionRequest `json:"executionRequests,omitempty"`
	// ExecutionAttempts records stage attempts to prevent unsafe replay.
	// +listType=map
	// +listMapKey=stage
	// +kubebuilder:validation:MaxItems=3
	ExecutionAttempts []MigrationExecutionAttempt `json:"executionAttempts,omitempty"`
	// ExecutionDispatches prevents a lost receipt from reopening a POST permit.
	// +listType=map
	// +listMapKey=stage
	// +kubebuilder:validation:MaxItems=3
	ExecutionDispatches []MigrationExecutionAttempt `json:"executionDispatches,omitempty"`
	// RetryOf binds an explicitly acknowledged new operation to its original
	// attempt. The original operation and its evidence remain untouched.
	// +optional
	RetryOf *MigrationRetryOrigin `json:"retryOf,omitempty"`
	// ProxyCredentialBinding pins operational TLS material without its values.
	// +optional
	ProxyCredentialBinding *MigrationProxyCredentialBinding `json:"proxyCredentialBinding,omitempty"`
	// SourceID identifies the migration source and is immutable.
	// +kubebuilder:validation:MaxLength=2048
	SourceID string `json:"sourceID"`
	// SourceEndpoint is the endpoint observed in the approved scan, without credentials.
	SourceEndpoint string `json:"sourceEndpoint,omitempty"`
	// Target identifies the destination HomeAssistant resource and its UID.
	Target MigrationTarget `json:"target"`
	// ReportID identifies the approved source scan report.
	// +kubebuilder:validation:MaxLength=128
	ReportID string `json:"reportID,omitempty"`
	// BackupScopeDigest is the redacted scope observed in the approved report.
	// It must be rechecked against the source before any backup is submitted.
	// +optional
	BackupScopeDigest string `json:"backupScopeDigest,omitempty"`
	// SourceTokenSecretRef identifies the source API token without storing its
	// value in the migration operation. The Secret is in this namespace.
	// +optional
	SourceTokenSecretRef *corev1.SecretKeySelector `json:"sourceTokenSecretRef,omitempty"`
	// TargetVerificationCredential pins an independently supplied target token
	// without placing its value in the operation.
	// +optional
	TargetVerificationCredential *MigrationSecretIdentity `json:"targetVerificationCredential,omitempty"`
	// RecoveryKeySecretRef identifies the separately stored backup recovery key.
	// The value is never copied to the migration object or its status.
	// +optional
	RecoveryKeySecretRef *corev1.SecretKeySelector `json:"recoveryKeySecretRef,omitempty"`
	// SourceWorkload is optional for external sources. When present, it must be
	// stopped and have no running or terminating selected Pods before cutover.
	// +optional
	SourceWorkload *MigrationSourceWorkload `json:"sourceWorkload,omitempty"`
	// Archive and RestoreScopeDigest bind the destructive restore approval to
	// one exact archive and declared restore scope.
	// +optional
	Archive *MigrationArchive `json:"archive,omitempty"`
	// RestoreScopeDigest identifies the restore scope bound to the archive approval.
	// +optional
	RestoreScopeDigest string `json:"restoreScopeDigest,omitempty"`
	// Approvals records user decisions bound to the reviewed operation inputs.
	// +kubebuilder:validation:MaxItems=16
	Approvals []MigrationApproval `json:"approvals,omitempty"`
	// ArchiveStorage identifies the archive PVC and descriptor used by the operation.
	ArchiveStorage *MigrationArchiveStorage `json:"archiveStorage,omitempty"`
	// Verification lists the non-secret items to check after restoring the target.
	// +listType=map
	// +listMapKey=kind
	// +listMapKey=id
	// +kubebuilder:validation:MaxItems=256
	Verification []MigrationVerificationItem `json:"verification,omitempty"`
	// Resolutions records decisions about ambiguous execution requests.
	// +kubebuilder:validation:MaxItems=64
	// +listType=set
	Resolutions []MigrationResolution `json:"resolutions,omitempty"`
	// CancelRequested asks the controller to stop owned local work; it does not
	// undo an accepted external request or restore the source.
	CancelRequested bool `json:"cancelRequested,omitempty"`
}

// HomeAssistantMigrationStatus contains only observations that can be rebuilt.
type HomeAssistantMigrationStatus struct {
	// Phase is the observed migration lifecycle state.
	Phase string `json:"phase,omitempty"`
	// Execution contains rebuildable, non-secret observations for user-facing
	// migration tooling. It is deliberately not an authorization boundary:
	// requests, attempts, dispatches and approvals remain in spec.
	// +optional
	Execution *MigrationExecutionStatus `json:"execution,omitempty"`
	// Conditions report the observed readiness, progress and degradation states.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// MigrationExecutionStatus is a typed projection of execution readiness and
// restore verification. Every field can be rebuilt from durable intent and
// independently observed evidence.
type MigrationExecutionStatus struct {
	// ObservedGeneration is the migration generation reflected in this status.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Preflight reports preparation checks and their results.
	Preflight *MigrationPreflightStatus `json:"preflight,omitempty"`
	// Verification describes the observed restore verification result.
	Verification *MigrationVerificationStatus `json:"verification,omitempty"`
	// NextActions lists informational actions available to the user.
	NextActions []MigrationNextAction `json:"nextActions,omitempty"`
}

// MigrationPreflightStatus reports whether all preparation checks are proven.
// Unknown is intentionally distinct from Fail: missing evidence is never Pass.
type MigrationPreflightStatus struct {
	// Ready indicates whether the required preparation checks passed.
	Ready bool `json:"ready"`
	// Checks lists the individual readiness observations.
	Checks []MigrationPreflightCheck `json:"checks,omitempty"`
}

// MigrationPreflightCheck is a non-secret readiness observation.
type MigrationPreflightCheck struct {
	// ID identifies the readiness check.
	ID string `json:"id"`
	// Result is the observed check outcome, such as Pass, Fail or Unknown.
	Result string `json:"result"`
	// Reason gives the machine-readable reason for the result.
	Reason string `json:"reason,omitempty"`
	// Remediation describes a possible action for the user.
	Remediation string `json:"remediation,omitempty"`
	// Stage identifies when this check is relevant; older observations may omit it.
	// +kubebuilder:validation:Enum=all;preparation;backup;upload;restore
	Stage string `json:"stage,omitempty"`
	// SubjectUID is set only when the observed subject identity was verified.
	// +kubebuilder:validation:MaxLength=128
	SubjectUID string `json:"subjectUID,omitempty"`
}

// MigrationVerificationStatus records the exact restore result that may bind
// a later resume approval. It never contains projections or credentials.
type MigrationVerificationStatus struct {
	// RestoreRequestID identifies the restore request that produced this result.
	RestoreRequestID string `json:"restoreRequestID,omitempty"`
	// TargetUID identifies the target checked after restore.
	TargetUID string `json:"targetUID,omitempty"`
	// ArchiveDigest identifies the archive checked by the restore.
	ArchiveDigest string `json:"archiveDigest,omitempty"`
	// VerificationDigest identifies the approved set of checks.
	VerificationDigest string `json:"verificationDigest,omitempty"`
	// ResultDigest identifies the resulting verification evidence.
	ResultDigest string `json:"resultDigest,omitempty"`
	// AccessVerified reports whether target access was verified.
	AccessVerified bool `json:"accessVerified,omitempty"`
}

// MigrationNextAction describes a possible next user-visible action. It is
// informational and cannot authorize controller execution by itself.
type MigrationNextAction struct {
	// ID identifies a possible next action.
	ID string `json:"id"`
	// Reason explains why the action is suggested.
	Reason string `json:"reason,omitempty"`
}

// HomeAssistantMigration records the intent and observed state of an experimental migration.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=hamigration,categories=homeassistant
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Target",type=string,JSONPath=`.spec.target.name`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec) || self.spec.sourceID == oldSelf.spec.sourceID",message="spec.sourceID is immutable"
// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || ((!has(self.spec.executionRequests) || size(self.spec.executionRequests) == 0) && (!has(self.spec.executionAttempts) || size(self.spec.executionAttempts) == 0) && (!has(self.spec.executionDispatches) || size(self.spec.executionDispatches) == 0) && !has(self.spec.proxyCredentialBinding))",message="new migration cannot contain execution records",optionalOldSelf=true
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec) || self.spec.target == oldSelf.spec.target",message="spec.target is immutable"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec) || (has(self.spec.reportID) == has(oldSelf.spec.reportID) && (!has(self.spec.reportID) || self.spec.reportID == oldSelf.spec.reportID))",message="spec.reportID is immutable"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec) || (has(self.spec.backupScopeDigest) == has(oldSelf.spec.backupScopeDigest) && (!has(self.spec.backupScopeDigest) || self.spec.backupScopeDigest == oldSelf.spec.backupScopeDigest))",message="spec.backupScopeDigest is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.sourceEndpoint) || self.spec.sourceEndpoint == self.spec.sourceID",message="source endpoint must match the approved source identity"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec) || !has(oldSelf.spec.resolutions) || (has(self.spec.resolutions) && oldSelf.spec.resolutions.all(r, r in self.spec.resolutions))",message="migration resolutions are append-only"
// +kubebuilder:validation:XValidation:rule="has(self.spec.executionProtocol) == has(oldSelf.spec.executionProtocol) && (!has(self.spec.executionProtocol) || self.spec.executionProtocol == oldSelf.spec.executionProtocol)",message="execution protocol and its presence are immutable"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec.executionRequests) || (has(self.spec.executionRequests) && oldSelf.spec.executionRequests.all(r, self.spec.executionRequests.exists(n, n == r)))",message="execution requests are append-only"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec.executionAttempts) || (has(self.spec.executionAttempts) && oldSelf.spec.executionAttempts.all(r, self.spec.executionAttempts.exists(n, n == r)))",message="execution attempts are append-only"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec.executionDispatches) || (has(self.spec.executionDispatches) && oldSelf.spec.executionDispatches.all(r, self.spec.executionDispatches.exists(n, n == r)))",message="execution dispatches are append-only"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec.retryOf) || (has(self.spec.retryOf) && self.spec.retryOf == oldSelf.spec.retryOf)",message="retry origin is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.retryOf) || has(oldSelf.spec.retryOf) || ((!has(oldSelf.spec.executionRequests) || size(oldSelf.spec.executionRequests) == 0) && (!has(oldSelf.spec.executionAttempts) || size(oldSelf.spec.executionAttempts) == 0) && (!has(oldSelf.spec.executionDispatches) || size(oldSelf.spec.executionDispatches) == 0))",message="retry origin must be bound before execution"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec.proxyCredentialBinding) || (has(self.spec.proxyCredentialBinding) && self.spec.proxyCredentialBinding == oldSelf.spec.proxyCredentialBinding)",message="proxy credential binding is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.proxyCredentialBinding) || (has(self.spec.executionRequests) && self.spec.executionRequests.exists(r, r.stage == 'upload' && r.requestID == self.spec.proxyCredentialBinding.requestID))",message="proxy credential binding requires accepted upload"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.proxyCredentialBinding) || has(oldSelf.spec.proxyCredentialBinding) || !has(self.spec.cancelRequested) || !self.spec.cancelRequested",message="proxy credential binding cannot be added after cancellation"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.proxyCredentialBinding) || has(oldSelf.spec.proxyCredentialBinding) || !has(self.spec.resolutions) || !self.spec.resolutions.exists(r, r.decision == 'Abort')",message="proxy credential binding cannot be added after abort"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec.executionRequests) || size(oldSelf.spec.executionRequests) == 0 || (has(self.spec.verification) && self.spec.verification == oldSelf.spec.verification)",message="accepted verification set is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || size(self.spec.executionRequests) == 0 || (has(self.spec.executionProtocol) && self.spec.executionProtocol == 'v1' && has(self.spec.verification) && size(self.spec.verification) > 0)",message="execution requires protocol and verification"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionAttempts) || self.spec.executionAttempts.all(a, has(self.spec.executionRequests) && self.spec.executionRequests.exists(r, r.stage == a.stage && r.requestID == a.requestID))",message="attempt must identify an accepted request"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionDispatches) || self.spec.executionDispatches.all(d, has(self.spec.executionAttempts) && self.spec.executionAttempts.exists(a, a.stage == d.stage && a.requestID == d.requestID))",message="dispatch must identify a started attempt"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionDispatches) || self.spec.executionDispatches.all(d, (has(oldSelf.spec.executionDispatches) && oldSelf.spec.executionDispatches.exists(o, o == d)) || !has(self.spec.cancelRequested) || !self.spec.cancelRequested)",message="new dispatches cannot be claimed after cancellation"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionDispatches) || self.spec.executionDispatches.all(d, (has(oldSelf.spec.executionDispatches) && oldSelf.spec.executionDispatches.exists(o, o == d)) || !has(self.spec.resolutions) || !self.spec.resolutions.exists(r, r.decision == 'Abort'))",message="new dispatches cannot be claimed after abort"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || ((!has(self.spec.cancelRequested) || !self.spec.cancelRequested) && r.sourceID == self.spec.sourceID && r.target.name == self.spec.target.name && r.target.uid == self.spec.target.uid && has(self.spec.reportID) && r.reportID == self.spec.reportID && has(self.spec.approvals) && self.spec.approvals.exists(a, a.id == (r.stage == 'backup' ? 'backup' : 'restore') && a.approved && has(a.targetUID) && a.targetUID == r.target.uid && has(a.scopeDigest) && a.scopeDigest == r.scopeDigest && has(a.verificationDigest) && a.verificationDigest == r.verificationDigest && (r.stage == 'backup' ? a.digest == r.reportID : (has(a.archiveDigest) && a.archiveDigest == r.archiveDigest)))))",message="new requests require current bound approval and must not be cancelled"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || r.stage != 'backup' || (has(r.backupCommandAcknowledged) && r.backupCommandAcknowledged && has(self.spec.approvals) && self.spec.approvals.exists(a, a.id == 'backup' && a.approved && has(a.backupCommandAcknowledged) && a.backupCommandAcknowledged)))",message="new backup requests require explicit backup command acknowledgement"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || r.stage != 'backup' || (has(self.spec.approvals) && self.spec.approvals.exists(a, a.id == 'backup' && a.approved && has(a.operationUID) && a.operationUID == r.operationUID) && self.spec.approvals.exists(a, a.id == 'backup-settings-stable' && a.approved && has(a.operationUID) && a.operationUID == r.operationUID)))",message="new backup approvals must bind the request operation"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || (has(self.spec.approvals) && (r.stage == 'backup' ? self.spec.approvals.exists(a, a.id == 'backup-settings-stable' && a.approved && a.digest == r.reportID && has(a.scopeDigest) && a.scopeDigest == r.scopeDigest && has(a.targetUID) && a.targetUID == r.target.uid) : self.spec.approvals.exists(a, a.id == 'source-stop' && a.approved && a.digest == r.reportID && has(a.targetUID) && a.targetUID == r.target.uid))))",message="new requests require settings stability or source stop consent"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, r.stage != 'restore' || self.spec.executionRequests.exists(u, u.stage == 'upload' && u.requestID == r.uploadRequestID && u.archiveRef == r.archiveRef && u.archiveDigest == r.archiveDigest && u.archivePVCUID == r.archivePVCUID && u.scopeDigest == r.scopeDigest && has(u.sourceWorkload) == has(r.sourceWorkload) && (!has(u.sourceWorkload) || u.sourceWorkload == r.sourceWorkload)))",message="restore must bind accepted upload"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || (r.stage == 'backup' ? (has(self.spec.sourceEndpoint) && r.sourceEndpoint == self.spec.sourceEndpoint && has(self.spec.backupScopeDigest) && r.scopeDigest == self.spec.backupScopeDigest && has(self.spec.archiveStorage) && r.archiveStorage.pvcName == self.spec.archiveStorage.pvcName && r.archiveStorage.descriptorName == self.spec.archiveStorage.descriptorName) : (has(self.spec.archive) && r.archiveDigest == self.spec.archive.digest && has(self.spec.restoreScopeDigest) && r.scopeDigest == self.spec.restoreScopeDigest)))",message="new request must bind current scope and archive inputs"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || (r.stage != 'backup' || (has(self.spec.sourceTokenSecretRef) && has(self.spec.recoveryKeySecretRef) && r.sourceToken.name == self.spec.sourceTokenSecretRef.name && r.sourceToken.key == self.spec.sourceTokenSecretRef.key && r.recoveryKey.name == self.spec.recoveryKeySecretRef.name && r.recoveryKey.key == self.spec.recoveryKeySecretRef.key)))",message="backup credentials must bind current secret references"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || (r.stage != 'restore' || (has(self.spec.recoveryKeySecretRef) && r.recoveryKey.name == self.spec.recoveryKeySecretRef.name && r.recoveryKey.key == self.spec.recoveryKeySecretRef.key)))",message="restore credentials must bind current secret reference"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionRequests) || self.spec.executionRequests.all(r, (has(oldSelf.spec.executionRequests) && oldSelf.spec.executionRequests.exists(o, o == r)) || (r.stage == 'backup' || (has(r.sourceWorkload) == has(self.spec.sourceWorkload) && (!has(r.sourceWorkload) || (r.sourceWorkload.uid == self.spec.sourceWorkload.uid && r.sourceWorkload.name == self.spec.sourceWorkload.name && r.sourceWorkload.kind == self.spec.sourceWorkload.kind && has(self.spec.approvals) && self.spec.approvals.exists(a, a.id == 'source-stop' && a.approved && has(a.sourceUID) && a.sourceUID == r.sourceWorkload.uid))))))",message="new restore stages must bind the source workload and stop approval"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.executionProtocol) || self.spec.executionProtocol != 'v1' || !has(self.spec.resolutions) || self.spec.resolutions.all(x, has(self.spec.executionRequests) && self.spec.executionRequests.exists(r, r.stage == x.stage && r.requestID == x.requestID))",message="resolutions must bind an accepted request"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.resolutions) || self.spec.resolutions.all(x, x.decision != 'ObserveExternalResult' || self.spec.resolutions.filter(y, y.decision == 'ObserveExternalResult' && y.stage == x.stage && y.requestID == x.requestID).size() == 1)",message="observation resolution must be unique per request"
type HomeAssistantMigration struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	// Spec holds the durable migration intent and execution records.
	Spec HomeAssistantMigrationSpec `json:"spec,omitempty"`
	// Status reports rebuildable observations of the migration.
	Status HomeAssistantMigrationStatus `json:"status,omitempty"`
}

// HomeAssistantMigrationList contains a list of migrations.
// +kubebuilder:object:root=true
type HomeAssistantMigrationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	// Items contains the migrations in this list.
	Items []HomeAssistantMigration `json:"items"`
}

func init() { SchemeBuilder.Register(&HomeAssistantMigration{}, &HomeAssistantMigrationList{}) }
