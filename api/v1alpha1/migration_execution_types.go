package v1alpha1

// MigrationSecretIdentity pins credentials without storing their values.
type MigrationSecretIdentity struct {
	// Name is the Secret name in the migration namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
	// Key is the Secret data key containing the credential.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Key string `json:"key"`
	// UID identifies the specific Secret object.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
	// ResourceVersion pins the observed version of the Secret.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	ResourceVersion string `json:"resourceVersion"`
}

// MigrationObjectReference identifies one particular namespaced object.
type MigrationObjectReference struct {
	// Name is the object's name in the migration namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	Name string `json:"name"`
	// UID identifies the specific object instance.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
}

// MigrationProxyCredentialBinding identifies immutable operational credentials
// without including private material. It is not proof of network isolation.
// +structType=atomic
type MigrationProxyCredentialBinding struct {
	// Version identifies the binding protocol version.
	// +kubebuilder:validation:Enum=v1
	Version string `json:"version"`
	// RequestID identifies the accepted upload request bound to the credentials.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	RequestID string `json:"requestID"`
	// Bundle identifies the Secret containing the proxy credential bundle.
	Bundle MigrationObjectReference `json:"bundle"`
	// BundleResourceVersion pins the observed version of the bundle.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	BundleResourceVersion string `json:"bundleResourceVersion"`
	// Claim identifies the ConfigMap binding the credentials to the operation and request.
	Claim MigrationObjectReference `json:"claim"`
}

// MigrationEvidenceReference only permits a data key of a ConfigMap in this namespace.
type MigrationEvidenceReference struct {
	// APIVersion is the evidence object's Kubernetes API version, v1.
	// +kubebuilder:validation:Enum=v1
	APIVersion string `json:"apiVersion"`
	// Kind is the evidence object kind, ConfigMap.
	// +kubebuilder:validation:Enum=ConfigMap
	Kind string `json:"kind"`
	// Name is the ConfigMap name in the migration namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	Name string `json:"name"`
	// UID identifies the specific ConfigMap instance.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	UID string `json:"uid"`
	// Key identifies the ConfigMap data entry containing the evidence.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[-._a-zA-Z0-9]+$`
	Key string `json:"key"`
}

// MigrationExecutionRequest is an accepted immutable snapshot, not proof of execution.
// +structType=atomic
// +kubebuilder:validation:XValidation:rule="self.stage == 'backup' ? (has(self.sourceEndpoint) && has(self.archiveStorage) && has(self.sourceToken) && has(self.recoveryKey) && !has(self.archiveRef) && !has(self.archiveDigest) && !has(self.archivePVCUID) && !has(self.sourceWorkload) && !has(self.uploadRequestID)) : (!has(self.sourceEndpoint) && !has(self.archiveStorage) && !has(self.sourceToken) && has(self.archiveRef) && has(self.archiveDigest) && has(self.archivePVCUID))",message="snapshot fields must match stage"
// +kubebuilder:validation:XValidation:rule="self.stage == 'restore' ? (has(self.uploadRequestID) && has(self.recoveryKey)) : (self.stage == 'backup' || (!has(self.uploadRequestID) && !has(self.recoveryKey)))",message="restore requires upload and recovery key"
type MigrationExecutionRequest struct {
	// Version identifies the request protocol version.
	// +kubebuilder:validation:Enum=v1
	Version string `json:"version"`
	// Stage identifies the requested backup, upload or restore stage.
	// +kubebuilder:validation:Enum=backup;upload;restore
	Stage string `json:"stage"`
	// OperationUID binds the request to the migration object's UID.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	OperationUID string `json:"operationUID"`
	// RequestID identifies the immutable stage request.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	RequestID string `json:"requestID"`
	// SourceID identifies the approved migration source.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	SourceID string `json:"sourceID"`
	// SourceEndpoint is the approved source endpoint used by a backup request.
	// +kubebuilder:validation:MaxLength=2048
	SourceEndpoint string `json:"sourceEndpoint,omitempty"`
	// ReportID identifies the source scan report bound to the request.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	ReportID string `json:"reportID"`
	// Target identifies the destination HomeAssistant and its UID.
	Target MigrationTarget `json:"target"`
	// ScopeDigest identifies the approved backup or restore scope.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	ScopeDigest string `json:"scopeDigest"`
	// VerificationDigest identifies the approved set of post-restore checks.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	VerificationDigest string `json:"verificationDigest"`
	// BackupCommandAcknowledged binds a new backup request to the explicit
	// acknowledgement. Legacy accepted requests may omit this field.
	BackupCommandAcknowledged bool `json:"backupCommandAcknowledged,omitempty"`
	// ArchiveStorage identifies the archive storage for a backup request.
	ArchiveStorage *MigrationArchiveStorage `json:"archiveStorage,omitempty"`
	// SourceToken pins the source API token Secret for a backup request.
	SourceToken *MigrationSecretIdentity `json:"sourceToken,omitempty"`
	// RecoveryKey pins the recovery-key Secret for a backup or restore request.
	RecoveryKey *MigrationSecretIdentity `json:"recoveryKey,omitempty"`
	// ArchiveRef identifies the archive descriptor for an upload or restore request.
	ArchiveRef *MigrationObjectReference `json:"archiveRef,omitempty"`
	// ArchiveDigest identifies the archive bound to an upload or restore request.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	ArchiveDigest string `json:"archiveDigest,omitempty"`
	// ArchivePVCUID identifies the PVC holding the archive for upload or restore.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	ArchivePVCUID string `json:"archivePVCUID,omitempty"`
	// SourceWorkload identifies the workload whose stop is checked when supplied.
	SourceWorkload *MigrationSourceWorkload `json:"sourceWorkload,omitempty"`
	// UploadRequestID binds a restore request to its accepted upload request.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	UploadRequestID string `json:"uploadRequestID,omitempty"`
}

// MigrationExecutionAttempt prevents lost Jobs or receipts from permitting another POST.
// +structType=atomic
type MigrationExecutionAttempt struct {
	// Stage identifies the backup, upload or restore stage.
	// +kubebuilder:validation:Enum=backup;upload;restore
	Stage string `json:"stage"`
	// RequestID identifies the accepted request for the stage.
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	// +kubebuilder:validation:MaxLength=71
	RequestID string `json:"requestID"`
}
