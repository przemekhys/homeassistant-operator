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

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// HomeAssistantIntegrationSpec defines the desired state of HomeAssistantIntegration
// +kubebuilder:validation:XValidation:rule="!has(self.configuration) || size(self.configuration) == 0 || !has(self.steps) || !self.steps.exists(s, s.stepId == 'user')",message="configuration and the steps entry 'user' both answer the first Config Flow step; use only one of them"
type HomeAssistantIntegrationSpec struct {
	// HomeAssistantRef references the HomeAssistant instance to configure
	// +kubebuilder:validation:Required
	HomeAssistantRef HomeAssistantReference `json:"homeAssistantRef"`

	// Domain is the integration name in Home Assistant (e.g. "mqtt", "esphome", "recorder")
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Domain string `json:"domain"`

	// Configuration contains fields submitted to the initial Config Flow form, whatever its step_id.
	// Keys are field names from the data_schema; values are plain text or Secret references.
	// It cannot be combined with a steps entry for the same step.
	// +optional
	Configuration map[string]IntegrationValue `json:"configuration,omitempty"`

	// Steps answers Config Flow steps by their step_id: a menu with menuOption, a
	// form with configuration. The first step can be answered here or by
	// spec.configuration, not by both. Each entry is submitted at most once per flow.
	// With steps set, the operator only replaces or deletes a config entry it created
	// itself, and does not retry a flow whose outcome is unknown.
	// +optional
	// +listType=map
	// +listMapKey=stepId
	// +kubebuilder:validation:MaxItems=10
	Steps []IntegrationFlowStep `json:"steps,omitempty"`
}

// IntegrationFlowStep answers one Config Flow step, identified by its step_id.
// A step with menuOption answers a menu; any other step answers a form with its
// configuration, and a step with neither field submits a form that has no fields.
// +kubebuilder:validation:XValidation:rule="!has(self.menuOption) || !has(self.configuration)",message="menuOption and configuration are mutually exclusive"
type IntegrationFlowStep struct {
	// StepID is the Config Flow step_id this entry answers (e.g. "user", "setup_tcp").
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	StepID string `json:"stepId"`

	// MenuOption is the menu option to choose when the step is a menu (sent as next_step_id).
	// +optional
	// +kubebuilder:validation:MinLength=1
	MenuOption *string `json:"menuOption,omitempty"`

	// Configuration contains the fields submitted when the step is a form.
	// Omit it to submit a form that has no fields.
	// +optional
	Configuration map[string]IntegrationValue `json:"configuration,omitempty"`
}

// IntegrationValue holds a plain text value, a JSON value, a text Secret reference, or a file Secret reference.
// Exactly one source must be set.
// +kubebuilder:validation:XValidation:rule="has(self.value) || has(self.jsonValue) || has(self.secretKeyRef) || has(self.fileSecretKeyRef)",message="at least one of value, jsonValue, secretKeyRef, or fileSecretKeyRef must be set"
// +kubebuilder:validation:XValidation:rule="(has(self.value) ? 1 : 0) + (has(self.jsonValue) ? 1 : 0) + (has(self.secretKeyRef) ? 1 : 0) + (has(self.fileSecretKeyRef) ? 1 : 0) == 1",message="only one of value, jsonValue, secretKeyRef, or fileSecretKeyRef may be set"
type IntegrationValue struct {
	// Value is a plain text configuration value sent as a string to the Config Flow API.
	// +optional
	Value *string `json:"value,omitempty"`

	// JSONValue is a JSON-encoded value that will be parsed and sent as a native JSON
	// object to the Config Flow API. Use this for fields that expect a dictionary or
	// array (e.g. location: '{"latitude": 54.17, "longitude": 18.55}').
	// +optional
	JSONValue *string `json:"jsonValue,omitempty"`

	// SecretKeyRef references a key in a Kubernetes Secret
	// +optional
	SecretKeyRef *IntegrationSecretKeyRef `json:"secretKeyRef,omitempty"`

	// FileSecretKeyRef references binary file content in a Kubernetes Secret.
	// The operator uploads it only when the corresponding Home Assistant flow field accepts a file.
	// +optional
	FileSecretKeyRef *IntegrationFileSecretKeyRef `json:"fileSecretKeyRef,omitempty"`
}

// IntegrationSecretKeyRef references a specific key within a Kubernetes Secret
type IntegrationSecretKeyRef struct {
	// Name of the Secret
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// Key within the Secret
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`
}

// IntegrationFileSecretKeyRef references a file stored in a specific Kubernetes Secret key.
type IntegrationFileSecretKeyRef struct {
	// Name of the Secret.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// Key within the Secret containing the file bytes.
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`
	// FileName is the name presented to Home Assistant. Defaults to Key when omitted.
	// +optional
	FileName string `json:"fileName,omitempty"`
}

// IntegrationEntryOrigin tells where the config entry of an integration comes from.
// +kubebuilder:validation:Enum=Created;Adopted
type IntegrationEntryOrigin string

const (
	// IntegrationEntryCreated marks a config entry created by this resource's Config Flow.
	IntegrationEntryCreated IntegrationEntryOrigin = "Created"
	// IntegrationEntryAdopted marks a config entry that already existed in Home Assistant.
	IntegrationEntryAdopted IntegrationEntryOrigin = "Adopted"
)

// IntegrationFlowAttempt records a flow that did not create a config entry or, while
// the status has an entryID, did not change that entry in place. Neither an operator
// restart nor an unrelated event repeats it early.
// It only applies while both ConfigHash and ObservedGeneration still match.
type IntegrationFlowAttempt struct {
	// ConfigHash identifies the configuration, including Secret versions, that was attempted.
	ConfigHash string `json:"configHash"`

	// ObservedGeneration is the generation of the resource that was attempted.
	ObservedGeneration int64 `json:"observedGeneration"`

	// OutcomeUnknown is true when Home Assistant may have created a config entry without
	// the operator learning its ID, or may have changed the existing one. The flow is then
	// neither retried nor is an entry adopted until the spec or a referenced Secret changes.
	// +optional
	OutcomeUnknown bool `json:"outcomeUnknown,omitempty"`

	// Refused is true when Home Assistant received these values for the existing config
	// entry and did not apply them. The entry is then kept until the spec or a referenced
	// Secret changes, even if it turns out that it cannot be changed in place.
	// +optional
	Refused bool `json:"refused,omitempty"`

	// Failures counts the failed flows for this configuration.
	// +optional
	Failures int32 `json:"failures,omitempty"`

	// NextAttemptTime is the earliest time of the next flow.
	// +optional
	NextAttemptTime *metav1.Time `json:"nextAttemptTime,omitempty"`

	// PreviousEntryRemoved is true when the config entry this flow is meant to replace no
	// longer exists, whether the operator or someone else deleted it.
	// +optional
	PreviousEntryRemoved bool `json:"previousEntryRemoved,omitempty"`

	// Reason is the Ready condition reason of the failure.
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message is the Ready condition message of the failure.
	// +optional
	Message string `json:"message,omitempty"`
}

// IntegrationAppliedConfiguration records which configuration the config entry was
// created, adopted or last changed with, so that a later change can be narrowed down to
// fields. It holds no values.
type IntegrationAppliedConfiguration struct {
	// ConfigHash is the status.configHash this record belongs to. The record is ignored
	// when they differ, which happens after a downgrade of the operator.
	// +optional
	ConfigHash string `json:"configHash,omitempty"`

	// Fields lists the fields of spec.configuration and spec.steps.
	// +optional
	// +listType=atomic
	Fields []IntegrationAppliedField `json:"fields,omitempty"`
}

// IntegrationAppliedField records one applied field without its value.
type IntegrationAppliedField struct {
	// StepID is the spec.steps entry of the field. It is empty for spec.configuration.
	// +optional
	StepID string `json:"stepId,omitempty"`

	// Name is the field name, or next_step_id for a menuOption.
	Name string `json:"name"`

	// Fingerprint changes when the value changes. For a Secret it is the reference and
	// the version of the Secret, for any other value a hash keyed with the API token of
	// Home Assistant. It is empty while it is unknown which value the config entry has.
	// The format is internal to the operator.
	// +optional
	Fingerprint string `json:"fingerprint,omitempty"`
}

// HomeAssistantIntegrationStatus defines the observed state of HomeAssistantIntegration
type HomeAssistantIntegrationStatus struct {
	// EntryID is the Home Assistant config entry ID created or adopted by the Config Flow
	// +optional
	EntryID string `json:"entryID,omitempty"`

	// EntryOrigin records whether the operator created the config entry or adopted an
	// existing one. Empty means unknown (recorded by an older operator version) and is
	// treated as Adopted.
	// +optional
	EntryOrigin IntegrationEntryOrigin `json:"entryOrigin,omitempty"`

	// FlowAttempt describes the last unfinished flow: one that creates a config entry, for
	// a resource with spec.steps, or one that changes the config entry in place, for every
	// resource. It is cleared once the config entry has the configuration of the spec.
	// +optional
	FlowAttempt *IntegrationFlowAttempt `json:"flowAttempt,omitempty"`

	// ConfigHash is the SHA256 hash of the resolved configuration values.
	// Used to detect spec changes and trigger reconfiguration (in place if Home Assistant
	// supports it for the changed fields, otherwise delete + re-create).
	// +optional
	ConfigHash string `json:"configHash,omitempty"`

	// AppliedConfiguration records the applied fields, to tell which ones a change affects.
	// +optional
	AppliedConfiguration *IntegrationAppliedConfiguration `json:"appliedConfiguration,omitempty"`

	// Conditions represent the latest available observations of the integration state
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// LastError contains the error message from the last failed operation
	// Cleared when operation succeeds
	// +optional
	LastError string `json:"lastError,omitempty"`

	// ObservedGeneration reflects the generation of the most recently observed CR
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:storageversion
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=haint;haintegration,categories=homeassistant
// +kubebuilder:printcolumn:name="HomeAssistant",type=string,JSONPath=`.spec.homeAssistantRef.name`
// +kubebuilder:printcolumn:name="Domain",type=string,JSONPath=`.spec.domain`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec) || self.spec.homeAssistantRef == oldSelf.spec.homeAssistantRef",message="spec.homeAssistantRef is immutable after creation"

// HomeAssistantIntegration manages a Home Assistant integration (config entry) via the Config Flow API.
// It supports create, adopt, reconfigure (in place where possible, otherwise delete+re-create on
// spec change), and cleanup via finalizer.
// Multi-step Config Flows are answered through spec.steps; the Generic Camera
// user_confirm step is confirmed automatically. Flows that need physical device
// interaction are not supported (e.g. ZHA, Zigbee2MQTT).
type HomeAssistantIntegration struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   HomeAssistantIntegrationSpec   `json:"spec,omitempty"`
	Status HomeAssistantIntegrationStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// HomeAssistantIntegrationList contains a list of HomeAssistantIntegration
type HomeAssistantIntegrationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HomeAssistantIntegration `json:"items"`
}

func init() {
	SchemeBuilder.Register(&HomeAssistantIntegration{}, &HomeAssistantIntegrationList{})
}
