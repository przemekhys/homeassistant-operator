/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import "time"

const (
	conditionOperatorCredentialReady = "OperatorCredentialReady"
	conditionDegraded                = "Degraded"
	reasonCredentialMissing          = "CredentialMissing"
	reasonCredentialMalformed        = "CredentialMalformed"
	reasonCredentialRejected         = "CredentialRejected"
	reasonSecretAccessDenied         = "SecretAccessDenied"
	reasonHomeAssistantUnavailable   = "HomeAssistantUnavailable"
	reasonRecoveryFailed             = "RecoveryFailed"
	reasonRequiresElevatedRole       = "RequiresElevatedRole"
	operatorPurposeLabel             = "homeassistant-operator.io/purpose"
)

// Shared constants used across multiple controllers

const (
	// Annotations
	// configHashAnnotationKey - Used by both HomeAssistant and
	// HomeAssistantConfiguration controllers
	configHashAnnotationKey = "ha.homeassistant.io/config-hash"

	// configReloadPendingAnnotationKey marks ConfigMap content restored by the
	// operator after an external edit. It is cleared only after a reload or
	// restart request has been issued, so a failed hot reload is retried.
	configReloadPendingAnnotationKey = "ha.homeassistant.io/config-reload-pending"

	// userAnnotationsAnnotationKey and userLabelsAnnotationKey - Used by HomeAssistant controller
	userAnnotationsAnnotationKey = "ha.homeassistant.io/user-annotations"
	userLabelsAnnotationKey      = "ha.homeassistant.io/user-labels"

	// lastAppliedIDAnnotationKey tracks the last ID sent to HA REST API.
	// Used to detect spec.id renames and delete the old resource from HA.
	lastAppliedIDAnnotationKey = "ha.homeassistant.io/last-applied-id"

	// Reload method names for status tracking
	// Used by Configuration and Automation controllers
	reloadMethodRestart   = "restart"
	reloadMethodHotReload = "hot-reload"
	reloadMethodNone      = "none"

	// Home Assistant defaults
	// Used across multiple controllers
	defaultHomeAssistantPort = 8123
	apiTokenSecretSuffix     = "-api-token"

	// Error messages shared across controllers
	errMsgTokenNotAvailable = "API token not found - bootstrap may not be configured"

	// Condition reasons for ReloadReady
	reasonTokenNotAvailable = "TokenNotAvailable"

	// HTTP config delivery (HomeAssistantConfiguration): condition, reasons, events.
	conditionHTTPConfigReady      = "HTTPConfigReady"
	reasonHTTPConfigApplied       = "Applied"
	reasonHTTPConfigManagedInYAML = "ManagedInYaml"
	reasonHTTPConfigRejected      = "Rejected"
	reasonHTTPConfigForeign       = "ForeignPendingChange"
	reasonHTTPConfigWaiting       = "WaitingForHomeAssistant"
	reasonHTTPConfigUnreadable    = "UnreadableSection"
	eventHTTPConfigRejected       = "HTTPConfigRejected"
	eventHTTPConfigForeignChange  = "HTTPConfigForeignChange"

	// Helper entity registry pruning (HomeAssistantConfiguration): condition and reasons.
	conditionHelperPruneReady    = "HelperPruneReady"
	reasonHelperPruneComplete    = "HelperPruneComplete"
	reasonHelperPruneFailed      = "HelperPruneFailed"
	reasonHelperPrunePending     = "HelperPrunePending"
	reasonHelperPruneUnsupported = "HelperPruneUnsupported"
	reasonHelperPruneWaiting     = "HelperPruneWaiting"

	// TLS / cert-manager integration condition types
	conditionCertManagerAvailable = "CertManagerAvailable"
	conditionExposureReady        = "ExposureReady"

	// TLS / cert-manager condition reasons (PascalCase per K8s convention)
	reasonCertManagerInstalled    = "CertManagerInstalled"
	reasonCertManagerNotInstalled = "CertManagerNotInstalled"
	reasonExposureReady           = "ExposureReady"

	// TLS / cert-manager event reasons
	eventCertManagerUnavailable = "CertManagerUnavailable"
	eventCertificateRequested   = "CertificateRequested"
	eventExposureConfigured     = "ExposureConfigured"

	// certManagerGroup is the cert-manager API group used for detection and
	// Certificate resources.
	certManagerGroup   = "cert-manager.io"
	certManagerVersion = "v1"
	certManagerKind    = "Certificate"

	// certManagerDetectionTTL bounds how often the operator re-checks whether
	// cert-manager CRDs are installed (a cache optimization; recoverable by
	// reconcile per constitution principle IV).
	certManagerDetectionTTL = 60 * time.Second
)
