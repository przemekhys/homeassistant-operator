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

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
)

const (
	integrationFinalizerName = "ha.homeassistant.io/integration-finalizer"

	// Condition types and reasons for HomeAssistantIntegration
	reasonIntegrationConfigured        = "IntegrationConfigured"
	reasonAlreadyConfigured            = "AlreadyConfigured"
	reasonIntegrationHANotReady        = "HANotReady"
	reasonIntegrationTokenNotAvailable = "TokenNotAvailable"
	reasonConfigFlowFailed             = "ConfigFlowFailed"
	reasonSecretResolutionFailed       = "SecretResolutionFailed"
	reasonFileFieldInvalid             = "FileFieldInvalid"
	reasonFileUploadFailed             = "FileUploadFailed"
	reasonConfigFlowOutcomeUnknown     = "ConfigFlowOutcomeUnknown"
	reasonAdoptionAmbiguous            = "AdoptionAmbiguous"
	reasonAdoptedEntryKept             = "AdoptedEntryKept"

	// Event reasons
	eventIntegrationConfigured   = "IntegrationConfigured"
	eventIntegrationFailed       = "IntegrationFailed"
	eventIntegrationRemoved      = "IntegrationRemoved"
	eventIntegrationAdopted      = "IntegrationAdopted"
	eventIntegrationReconfigured = "IntegrationReconfigured"
	eventIntegrationKept         = "IntegrationKept"
)

// HomeAssistantIntegrationReconciler reconciles a HomeAssistantIntegration object
type HomeAssistantIntegrationReconciler struct {
	client.Client
	// APIReader bypasses the informer cache where an outdated list would let two
	// resources hold the same config entry. Falls back to Client if nil (e.g. in tests).
	APIReader   client.Reader
	Scheme      *runtime.Scheme
	Recorder    events.EventRecorder
	NewHAClient func(baseURL string) *haclient.Client // overridable for testing
	// FlowSubmitTimeout limits the submit of one spec.steps step. Zero means flowSubmitTimeout.
	FlowSubmitTimeout time.Duration
}

// haClientFor returns a HA API client for the given HomeAssistant instance.
func (r *HomeAssistantIntegrationReconciler) haClientFor(ha *hav1.HomeAssistant) *haclient.Client {
	return newHAClientForHA(ha, r.NewHAClient)
}

// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantintegrations,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantintegrations/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantintegrations/finalizers,verbs=update
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistants,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop.
func (r *HomeAssistantIntegrationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := telemetry.StartReconcile(ctx, "HomeAssistantIntegration", "HomeAssistantIntegration")
	result, err := r.reconcile(ctx, req)
	telemetry.EndReconcile(span, reconcileWaiting(result), err)
	observeReconcile(controllerNameHomeAssistantIntegration, start, result, err)
	return result, err
}

//nolint:gocyclo // Integration lifecycle branches reflect Home Assistant flow states.
func (r *HomeAssistantIntegrationReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctx, _ = reconcileLogger(ctx, "HomeAssistantIntegration", "HomeAssistantIntegration", req)

	integration := &hav1.HomeAssistantIntegration{}
	if err := r.Get(ctx, req.NamespacedName, integration); err != nil {
		if k8serrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	if handled, err := removeBlockedMigrationFinalizer(ctx, r.Client, integration, integrationFinalizerName); handled ||
		err != nil {
		return ctrl.Result{}, err
	}
	if migrationWritesBlocked(integration) {
		return r.observeImportedIntegration(ctx, integration)
	}

	// Remove legacy condition type from before the Ready rename (one-time migration).
	meta.RemoveStatusCondition(&integration.Status.Conditions, "IntegrationReady")

	haRef := types.NamespacedName{Name: integration.Spec.HomeAssistantRef.Name, Namespace: integration.Namespace}
	ctx, log := withHomeAssistant(ctx, haRef.Name)

	// --- DELETION ---
	if !integration.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(integration, integrationFinalizerName) {
			r.handleDeletion(ctx, integration)
			controllerutil.RemoveFinalizer(integration, integrationFinalizerName)
			if err := r.Update(ctx, integration); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	// --- FINALIZER ---
	if !controllerutil.ContainsFinalizer(integration, integrationFinalizerName) {
		controllerutil.AddFinalizer(integration, integrationFinalizerName)
		if err := r.Update(ctx, integration); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	// --- FETCH HomeAssistant CR ---
	ha, err := getHomeAssistant(ctx, r.Client, haRef)
	if err != nil {
		log.Info("HomeAssistant not found, requeueing", "homeAssistantName", haRef.Name)
		return r.setFailedCondition(ctx, integration, reasonIntegrationHANotReady,
			fmt.Sprintf("HomeAssistant %s not found", haRef.Name), 30*time.Second)
	}

	// --- API TOKEN ---
	token, tokenErr := getAPIToken(ctx, r.Client, ha)
	if tokenErr != nil {
		log.Info("API token not available, requeueing")
		return r.setFailedCondition(ctx, integration, reasonIntegrationTokenNotAvailable,
			errMsgTokenNotAvailable, 30*time.Second)
	}

	haClient := r.haClientFor(ha)

	// --- RESOLVE CONFIGURATION ---
	resolvedConfig, pendingFiles, fp, err := r.resolveConfiguration(
		ctx, integration.Namespace, integration.Spec.Configuration)
	if err != nil {
		log.Error(err, "Failed to resolve configuration values")
		return r.setFailedCondition(ctx, integration, reasonSecretResolutionFailed,
			fmt.Sprintf("Failed to resolve configuration: %v", err), 30*time.Second)
	}

	// --- CONFIG HASH ---
	fp.domain = integration.Spec.Domain
	configHash := r.calculateConfigHash(fp)

	// --- MULTI-STEP CONFIG FLOW ---
	if len(integration.Spec.Steps) > 0 {
		answers, stepsErr := r.resolveSteps(ctx, integration)
		if stepsErr != nil {
			log.Error(stepsErr, "Failed to resolve step configuration values")
			return r.setFailedCondition(ctx, integration, reasonSecretResolutionFailed,
				fmt.Sprintf("Failed to resolve configuration: %v", stepsErr), 30*time.Second)
		}
		answers.first = flowAnswer{values: resolvedConfig, files: pendingFiles, fingerprint: fp}
		return r.reconcileSteps(ctx, integration, haClient, token, answers)
	}
	integration.Status.FlowAttempt = nil

	// --- RECONFIGURATION ---
	// If config changed and we already have an entry, delete it and start fresh
	if integration.Status.EntryID != "" && integration.Status.ConfigHash != configHash {
		log.Info("Configuration changed, removing old config entry",
			"entryID", integration.Status.EntryID,
			"oldHash", integration.Status.ConfigHash,
			"newHash", configHash)
		if delErr := haClient.RemoveConfigEntry(ctx, token, integration.Status.EntryID); delErr != nil {
			log.Error(delErr, "Failed to remove old config entry")
			r.emitEvent(integration, corev1.EventTypeWarning, eventIntegrationFailed,
				fmt.Sprintf("Failed to remove old config entry: %v", delErr))
			return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
				fmt.Sprintf("Failed to remove old config entry: %v", delErr), 30*time.Second)
		}
		integration.Status.EntryID = ""
		integration.Status.EntryOrigin = ""
		r.emitEvent(integration, corev1.EventTypeNormal, eventIntegrationReconfigured,
			"Configuration changed, re-creating config entry")
	}

	// --- VERIFY EXISTING ENTRY ---
	if integration.Status.EntryID != "" {
		exists, verifyErr := r.verifyEntryExists(ctx, haClient, token, integration.Status.EntryID)
		if verifyErr != nil {
			log.Error(verifyErr, "Failed to verify config entry existence, will retry")
			return r.setFailedCondition(ctx, integration, reasonIntegrationHANotReady,
				fmt.Sprintf("Failed to verify config entry: %v", verifyErr), 30*time.Second)
		} else if !exists {
			log.Info("Config entry no longer exists in HA, will re-create", "entryID", integration.Status.EntryID)
			integration.Status.EntryID = ""
			integration.Status.EntryOrigin = ""
		} else {
			// Entry exists and config hasn't changed — idempotent, update status
			return r.setReadyCondition(ctx, integration, reasonIntegrationConfigured,
				"Integration is configured and active", configHash)
		}
	}

	// --- ADOPT or CREATE ---
	// Check if integration is already configured in HA (e.g. configured via UI)
	configured, checkErr := haClient.IsIntegrationConfigured(ctx, token, integration.Spec.Domain)
	if checkErr != nil {
		log.Error(checkErr, "Failed to check if integration is configured")
		return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
			fmt.Sprintf("Failed to check integration status: %v", checkErr), 30*time.Second)
	}

	if configured {
		// Adopt existing entry
		entryID, adoptErr := r.findEntryID(ctx, haClient, token, integration.Spec.Domain)
		if adoptErr != nil {
			log.Error(adoptErr, "Failed to find entry ID for adoption")
			return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
				fmt.Sprintf("Failed to adopt integration: %v", adoptErr), 30*time.Second)
		}
		log.Info("Adopting existing integration", "domain", integration.Spec.Domain, "entryID", entryID)
		r.emitEvent(integration, corev1.EventTypeNormal, eventIntegrationAdopted,
			fmt.Sprintf("Adopted existing %s integration (entryID: %s)", integration.Spec.Domain, entryID))
		integration.Status.EntryID = entryID
		integration.Status.EntryOrigin = hav1.IntegrationEntryAdopted
		return r.setReadyCondition(ctx, integration, reasonAlreadyConfigured,
			fmt.Sprintf("Adopted existing %s integration", integration.Spec.Domain), configHash)
	}

	// --- START CONFIG FLOW ---
	flowResp, flowErr := haClient.StartConfigFlow(ctx, token, integration.Spec.Domain)
	if flowErr != nil {
		log.Error(flowErr, "Failed to start config flow")
		r.emitEvent(integration, corev1.EventTypeWarning, eventIntegrationFailed,
			fmt.Sprintf("Failed to start config flow for %s: %v", integration.Spec.Domain, flowErr))
		return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
			fmt.Sprintf("Failed to start config flow: %v", flowErr), 30*time.Second)
	}

	// If flow immediately reached create_entry (zero-config integrations like recorder)
	if flowResp.Type == "create_entry" {
		if len(pendingFiles) > 0 {
			return r.setFailedCondition(ctx, integration, reasonFileFieldInvalid,
				"Config flow completed before file fields could be verified", 30*time.Second)
		}
		return r.handleCreateEntry(ctx, integration, configHash, flowResp, log)
	}

	// If flow aborted — only adopt when reason is "already_configured"
	if flowResp.Type == "abort" {
		if len(pendingFiles) > 0 {
			return r.setFailedCondition(ctx, integration, reasonFileFieldInvalid,
				"Config flow aborted before file fields could be verified", 30*time.Second)
		}
		if flowResp.Reason != "already_configured" {
			r.emitEvent(integration, corev1.EventTypeWarning, eventIntegrationFailed,
				fmt.Sprintf("Config flow for %s aborted: %s", integration.Spec.Domain, safeFlowKey(flowResp.Reason)))
			return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
				fmt.Sprintf("Config flow aborted: %s", safeFlowKey(flowResp.Reason)), 30*time.Second)
		}
		log.Info("Config flow aborted (already_configured), adopting", "domain", integration.Spec.Domain)
		entryID, adoptErr := r.findEntryID(ctx, haClient, token, integration.Spec.Domain)
		if adoptErr != nil {
			return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
				fmt.Sprintf("Flow aborted, failed to adopt: %v", adoptErr), 30*time.Second)
		}
		r.emitEvent(integration, corev1.EventTypeNormal, eventIntegrationAdopted,
			fmt.Sprintf("Adopted existing %s integration (entryID: %s)", integration.Spec.Domain, entryID))
		integration.Status.EntryID = entryID
		integration.Status.EntryOrigin = hav1.IntegrationEntryAdopted
		return r.setReadyCondition(ctx, integration, reasonAlreadyConfigured,
			fmt.Sprintf("Adopted existing %s integration", integration.Spec.Domain), configHash)
	}

	// --- SUBMIT CONFIG FLOW ---
	uploadedIDs, uploadErr := uploadFiles(ctx, haClient, token, flowResp.DataSchema, pendingFiles, resolvedConfig)
	if uploadErr != nil {
		cleanupUploadedFiles(ctx, haClient, token, uploadedIDs)
		reason := reasonFileUploadFailed
		var fieldErr *fileFieldError
		if errors.As(uploadErr, &fieldErr) {
			reason = reasonFileFieldInvalid
		}
		return r.setFailedCondition(ctx, integration, reason, uploadErr.Error(), 30*time.Second)
	}
	if len(resolvedConfig) > 0 {
		submitResp, submitErr := haClient.SubmitConfigFlow(ctx, token, flowResp.FlowID, resolvedConfig)
		if submitErr != nil {
			cleanupUploadedFiles(ctx, haClient, token, uploadedIDs)
			log.Error(submitErr, "Failed to submit config flow")
			r.emitEvent(integration, corev1.EventTypeWarning, eventIntegrationFailed,
				fmt.Sprintf("Failed to submit config flow for %s: %v", integration.Spec.Domain, submitErr))
			return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
				fmt.Sprintf("Failed to submit config flow: %v", submitErr), 30*time.Second)
		}
		if submitResp.Type == "create_entry" {
			return r.handleCreateEntry(ctx, integration, configHash, submitResp, log)
		}

		// Generic Camera validates the stream and then requires an explicit
		// confirmation of its preview. This is intentionally the only supported
		// second step: Config Flow step IDs and payloads are integration-specific.
		if isGenericCameraUserConfirm(integration.Spec.Domain, submitResp) {
			confirmResp, confirmErr := haClient.SubmitConfigFlow(ctx, token, submitResp.FlowID,
				map[string]interface{}{"confirmed_ok": true})
			if confirmErr != nil {
				cleanupUploadedFiles(ctx, haClient, token, uploadedIDs)
				log.Error(confirmErr, "Failed to confirm Generic Camera config flow")
				return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
					fmt.Sprintf("Failed to confirm Generic Camera config flow: %v", confirmErr), 30*time.Second)
			}
			if confirmResp.Type == "create_entry" {
				return r.handleCreateEntry(ctx, integration, configHash, confirmResp, log)
			}
			cleanupUploadedFiles(ctx, haClient, token, uploadedIDs)
			r.emitEvent(integration, corev1.EventTypeWarning, eventIntegrationFailed,
				fmt.Sprintf("Generic Camera confirmation did not reach create_entry (got: %s)", confirmResp.Type))
			return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
				fmt.Sprintf("Generic Camera confirmation did not complete: type=%s", confirmResp.Type), 30*time.Second)
		}

		cleanupUploadedFiles(ctx, haClient, token, uploadedIDs)
		r.emitEvent(
			integration,
			corev1.EventTypeWarning,
			eventIntegrationFailed,
			fmt.Sprintf(
				"Config flow for %s did not reach create_entry (got: %s)",
				integration.Spec.Domain,
				submitResp.Type,
			),
		)
		return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
			fmt.Sprintf("Config flow did not complete: type=%s%s", submitResp.Type, describeStep(submitResp)), 30*time.Second)
	}

	// No configuration and flow returned a form — we can't proceed without data_schema fields
	r.emitEvent(integration, corev1.EventTypeWarning, eventIntegrationFailed,
		fmt.Sprintf("Config flow for %s requires configuration fields but none provided", integration.Spec.Domain))
	return r.setFailedCondition(ctx, integration, reasonConfigFlowFailed,
		"Config flow requires configuration fields but spec.configuration is empty", 0)
}

// isGenericCameraUserConfirm recognizes the exact confirmation form exposed by
// Home Assistant's Generic Camera Config Flow. Do not generalize this to other
// forms: both their step IDs and required payloads are integration-specific.
func isGenericCameraUserConfirm(domain string, response *haclient.FlowResponse) bool {
	if domain != "generic" || response.Type != "form" ||
		response.StepID != "user_confirm" || len(response.DataSchema) != 1 {
		return false
	}
	field := response.DataSchema[0]
	return field.Name == "confirmed_ok" && field.Required && field.Type == "boolean"
}

// handleDeletion removes the config entry from HA (best-effort)
func (r *HomeAssistantIntegrationReconciler) handleDeletion(
	ctx context.Context,
	integration *hav1.HomeAssistantIntegration,
) {
	log := logf.FromContext(ctx)
	if integration.Status.EntryID == "" {
		return
	}
	if len(integration.Spec.Steps) > 0 && integration.Status.EntryOrigin != hav1.IntegrationEntryCreated {
		log.Info("Config entry was not created by the operator, leaving it in place", "entryID", integration.Status.EntryID)
		r.emitEvent(integration, corev1.EventTypeNormal, eventIntegrationKept,
			fmt.Sprintf("Config entry %s was not created by the operator and stays in Home Assistant", integration.Status.EntryID))
		return
	}

	haRef := types.NamespacedName{Name: integration.Spec.HomeAssistantRef.Name, Namespace: integration.Namespace}
	ha, err := getHomeAssistant(ctx, r.Client, haRef)
	if err != nil {
		log.Info("HA not found during deletion, skipping config entry removal")
		return
	}

	token, tokenErr := getAPIToken(ctx, r.Client, ha)
	if tokenErr != nil {
		log.Info("API token not available during deletion, skipping config entry removal")
		return
	}

	haClient := r.haClientFor(ha)
	if delErr := haClient.RemoveConfigEntry(ctx, token, integration.Status.EntryID); delErr != nil {
		log.Info("Failed to remove config entry during deletion (best-effort)", "error", delErr)
		return
	}

	log.Info("Config entry removed", "entryID", integration.Status.EntryID)
	r.emitEvent(integration, corev1.EventTypeNormal, eventIntegrationRemoved,
		fmt.Sprintf("Config entry %s removed from Home Assistant", integration.Status.EntryID))
}

// handleCreateEntry processes a successful create_entry flow response
func (r *HomeAssistantIntegrationReconciler) handleCreateEntry(
	ctx context.Context,
	integration *hav1.HomeAssistantIntegration,
	configHash string,
	flowResp *haclient.FlowResponse,
	log interface{ Info(string, ...interface{}) },
) (ctrl.Result, error) {
	entryResult, parseErr := haclient.ParseConfigEntryResult(flowResp)
	if parseErr != nil {
		// Could not parse entry_id — still mark as configured (best effort)
		log.Info("Could not parse entry_id from flow response, integration may be configured", "error", parseErr)
		r.emitEvent(integration, corev1.EventTypeNormal, eventIntegrationConfigured,
			fmt.Sprintf("Integration %s configured (entry_id unknown)", integration.Spec.Domain))
		return r.setReadyCondition(ctx, integration, reasonIntegrationConfigured,
			fmt.Sprintf("Integration %s configured via config flow", integration.Spec.Domain), configHash)
	}

	log.Info("Integration configured via config flow",
		"domain", integration.Spec.Domain,
		"entryID", entryResult.EntryID)
	r.emitEvent(integration, corev1.EventTypeNormal, eventIntegrationConfigured,
		fmt.Sprintf("Integration %s configured (entryID: %s)", integration.Spec.Domain, entryResult.EntryID))
	integration.Status.EntryID = entryResult.EntryID
	integration.Status.EntryOrigin = hav1.IntegrationEntryCreated
	return r.setReadyCondition(ctx, integration, reasonIntegrationConfigured,
		fmt.Sprintf("Integration %s configured via config flow", integration.Spec.Domain), configHash)
}

// configFingerprint holds non-sensitive identifiers used to compute the config hash.
// Plain values are included directly; Secret references are represented by their
// name, key, and resourceVersion (so a secret rotation triggers reconfiguration
// without storing the actual secret bytes in status.configHash).
type configFingerprint struct {
	domain      string
	plainValues map[string]string // fieldKey → plain text value
	secretRefs  map[string]string // fieldKey → "secretName/secretKey/resourceVersion"
}

type pendingFile struct {
	fieldName string
	fileName  string
	data      []byte
}

// fileFieldError reports a Config Flow field that cannot accept an uploaded file.
type fileFieldError struct {
	fieldName string
}

func (e *fileFieldError) Error() string {
	return fmt.Sprintf("configuration field %q does not accept a file", e.fieldName)
}

// resolveConfiguration resolves ordinary values and keeps file bytes transient until flow validation.
// for submission to the HA Config Flow API. It also returns a configFingerprint with
// non-sensitive identifiers for stable hashing.
func (r *HomeAssistantIntegrationReconciler) resolveConfiguration(
	ctx context.Context,
	namespace string,
	configuration map[string]hav1.IntegrationValue,
) (map[string]interface{}, []pendingFile, configFingerprint, error) {
	resolved := make(map[string]interface{})
	files := make([]pendingFile, 0)
	fp := configFingerprint{
		plainValues: make(map[string]string),
		secretRefs:  make(map[string]string),
	}
	for key, val := range configuration {
		if val.Value != nil {
			resolved[key] = *val.Value
			fp.plainValues[key] = *val.Value
			continue
		}
		if val.JSONValue != nil {
			var parsed interface{}
			if err := json.Unmarshal([]byte(*val.JSONValue), &parsed); err != nil {
				return nil, nil, configFingerprint{}, fmt.Errorf(
					"field %q: jsonValue is not valid JSON", key)
			}
			canonical, err := json.Marshal(parsed)
			if err != nil {
				return nil, nil, configFingerprint{}, fmt.Errorf(
					"field %q: failed to re-marshal jsonValue: %w", key, err)
			}
			resolved[key] = parsed
			fp.plainValues[key] = string(canonical)
			continue
		}
		if val.SecretKeyRef != nil {
			secret := &corev1.Secret{}
			secretRef := types.NamespacedName{
				Name:      val.SecretKeyRef.Name,
				Namespace: namespace,
			}
			if err := r.Get(ctx, secretRef, secret); err != nil {
				return nil, nil, configFingerprint{}, fmt.Errorf(
					"failed to get Secret %s: %w",
					val.SecretKeyRef.Name,
					err,
				)
			}
			secretValue, ok := secret.Data[val.SecretKeyRef.Key]
			if !ok {
				return nil, nil, configFingerprint{}, fmt.Errorf(
					"key %q not found in Secret %s", val.SecretKeyRef.Key, val.SecretKeyRef.Name)
			}
			resolved[key] = string(secretValue)
			fp.secretRefs[key] = fmt.Sprintf(
				"%s/%s/%s",
				val.SecretKeyRef.Name,
				val.SecretKeyRef.Key,
				secret.ResourceVersion,
			)
			continue
		}
		if val.FileSecretKeyRef != nil {
			fileRef := val.FileSecretKeyRef
			fileName := fileRef.FileName
			if fileName == "" {
				fileName = fileRef.Key
			}
			if fileName == "." || fileName == "" || filepath.Base(fileName) != fileName ||
				strings.Contains(fileName, "\\") {
				return nil, nil, configFingerprint{}, fmt.Errorf("field %q: invalid fileName %q", key, fileName)
			}
			secret := &corev1.Secret{}
			secretRef := types.NamespacedName{Name: fileRef.Name, Namespace: namespace}
			if err := r.Get(ctx, secretRef, secret); err != nil {
				return nil, nil, configFingerprint{}, fmt.Errorf("failed to get file Secret %s: %w", fileRef.Name, err)
			}
			data, ok := secret.Data[fileRef.Key]
			if !ok {
				return nil, nil, configFingerprint{}, fmt.Errorf(
					"file key %q not found in Secret %s",
					fileRef.Key,
					fileRef.Name,
				)
			}
			files = append(files, pendingFile{fieldName: key, fileName: fileName, data: data})
			fp.secretRefs[key] = fmt.Sprintf("%s/%s/%s/%s", fileRef.Name, fileRef.Key, secret.ResourceVersion, fileName)
			continue
		}
		// Neither Value nor SecretKeyRef — skip (XValidation prevents this at admission)
	}
	return resolved, files, fp, nil
}

func uploadFiles(
	ctx context.Context,
	haClient *haclient.Client,
	token string,
	fields []haclient.FlowField,
	files []pendingFile,
	resolved map[string]interface{},
) ([]string, error) {
	byName := make(map[string]haclient.FlowField, len(fields))
	for _, field := range fields {
		byName[field.Name] = field
	}
	uploadedIDs := make([]string, 0, len(files))
	for _, file := range files {
		field, ok := byName[file.fieldName]
		if !ok || !isFileSelector(field) {
			return uploadedIDs, &fileFieldError{fieldName: file.fieldName}
		}
		fileID, err := haClient.UploadFile(ctx, token, file.fileName, file.data)
		if err != nil {
			return uploadedIDs, fmt.Errorf("failed to upload file for field %q: %w", file.fieldName, err)
		}
		uploadedIDs = append(uploadedIDs, fileID)
		resolved[file.fieldName] = fileID
	}
	return uploadedIDs, nil
}

func isFileSelector(field haclient.FlowField) bool {
	_, ok := field.Selector["file"]
	return ok
}

func cleanupUploadedFiles(ctx context.Context, haClient *haclient.Client, token string, fileIDs []string) {
	for _, fileID := range fileIDs {
		if err := haClient.DeleteUploadedFile(ctx, token, fileID); err != nil {
			logf.FromContext(ctx).Info("Failed to clean up uploaded file", "error", err)
		}
	}
}

// calculateConfigHash computes a stable hash from non-sensitive identifiers:
// domain, plain text field values, and secret name/key/resourceVersion references.
// Secret contents are never included in the hash.
func (r *HomeAssistantIntegrationReconciler) calculateConfigHash(fp configFingerprint) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "domain=%s", fp.domain)
	// Sort plain value keys for stability
	plainKeys := make([]string, 0, len(fp.plainValues))
	for k := range fp.plainValues {
		plainKeys = append(plainKeys, k)
	}
	sortStrings(plainKeys)
	for _, k := range plainKeys {
		_, _ = fmt.Fprintf(h, "|plain:%s=%s", k, fp.plainValues[k])
	}
	// Sort secret ref keys for stability
	secretKeys := make([]string, 0, len(fp.secretRefs))
	for k := range fp.secretRefs {
		secretKeys = append(secretKeys, k)
	}
	sortStrings(secretKeys)
	for _, k := range secretKeys {
		_, _ = fmt.Fprintf(h, "|secret:%s=%s", k, fp.secretRefs[k])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// sortStrings sorts a string slice in-place (insertion sort for small slices)
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// verifyEntryExists checks if the given entry ID still exists in HA
func (r *HomeAssistantIntegrationReconciler) verifyEntryExists(
	ctx context.Context,
	haClient *haclient.Client,
	token, entryID string,
) (bool, error) {
	entries, err := haClient.ListConfigEntries(ctx, token)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.EntryID == entryID {
			return true, nil
		}
	}
	return false, nil
}

// findEntryID finds the first entry ID for the given domain
func (r *HomeAssistantIntegrationReconciler) findEntryID(
	ctx context.Context,
	haClient *haclient.Client,
	token, domain string,
) (string, error) {
	entries, err := haClient.ListConfigEntries(ctx, token)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Domain == domain {
			return e.EntryID, nil
		}
	}
	return "", fmt.Errorf("no config entry found for domain %s", domain)
}

// setReadyCondition updates status to ready and persists
func (r *HomeAssistantIntegrationReconciler) setReadyCondition(
	ctx context.Context,
	integration *hav1.HomeAssistantIntegration,
	reason, message, configHash string,
) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	evaluatedGeneration := integration.Generation
	integration.Status.ConfigHash = configHash
	integration.Status.ObservedGeneration = evaluatedGeneration
	integration.Status.LastError = ""
	setReadyTransition(&integration.Status.Conditions,
		metav1.ConditionTrue, reason, message, evaluatedGeneration)
	setReconcilingTransition(&integration.Status.Conditions, false, message, evaluatedGeneration)
	desired := integration.Status.DeepCopy()
	if err := updateStatusWithConflictRetry(ctx, r.Client, integration, evaluatedGeneration, func() bool {
		integration.Status = *desired
		return true
	}); err != nil {
		log.Error(err, "Failed to update integration status")
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// setFailedCondition updates status to not-ready and requeues
func (r *HomeAssistantIntegrationReconciler) setFailedCondition(
	ctx context.Context,
	integration *hav1.HomeAssistantIntegration,
	reason, message string,
	requeueAfter time.Duration,
) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	evaluatedGeneration := integration.Generation
	integration.Status.ObservedGeneration = evaluatedGeneration
	integration.Status.LastError = message
	setReadyTransition(&integration.Status.Conditions,
		metav1.ConditionFalse, reason, message, evaluatedGeneration)
	setReconcilingTransition(&integration.Status.Conditions, isWaitingReason(reason), message, evaluatedGeneration)
	desired := integration.Status.DeepCopy()
	if err := updateStatusWithConflictRetry(ctx, r.Client, integration, evaluatedGeneration, func() bool {
		integration.Status = *desired
		return true
	}); err != nil {
		log.Error(err, "Failed to update integration status")
		return ctrl.Result{}, err
	}
	if requeueAfter > 0 {
		return ctrl.Result{RequeueAfter: requeueAfter}, nil
	}
	return ctrl.Result{}, nil
}

// emitEvent emits a Kubernetes event for the integration
func (r *HomeAssistantIntegrationReconciler) emitEvent(
	integration *hav1.HomeAssistantIntegration,
	eventType, reason, message string,
) {
	if r.Recorder != nil {
		r.Recorder.Eventf(integration, nil, eventType, reason, reason, message)
	}
}

// SetupWithManager sets up the controller with the Manager.
func (r *HomeAssistantIntegrationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hav1.HomeAssistantIntegration{}).
		Watches(
			&hav1.HomeAssistant{},
			handler.EnqueueRequestsFromMapFunc(r.findIntegrationsForHomeAssistant),
		).
		Watches(
			&corev1.Secret{},
			handler.EnqueueRequestsFromMapFunc(r.findIntegrationsForSecret),
		).
		Named("homeassistantintegration").
		Complete(r)
}

// findIntegrationsForSecret returns reconcile requests for integrations that reference a Secret in their configuration or steps
func (r *HomeAssistantIntegrationReconciler) findIntegrationsForSecret(
	ctx context.Context,
	obj client.Object,
) []reconcile.Request {
	secret := obj.(*corev1.Secret)
	list := &hav1.HomeAssistantIntegrationList{}
	if err := r.List(ctx, list, client.InNamespace(secret.Namespace)); err != nil {
		return nil
	}
	var requests []reconcile.Request
	for _, item := range list.Items {
		if integrationReferencesSecret(&item, secret.Name) {
			requests = append(requests, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: item.Name, Namespace: item.Namespace},
			})
		}
	}
	return requests
}

// integrationReferencesSecret reports whether spec.configuration or any spec.steps entry references the Secret.
func integrationReferencesSecret(integration *hav1.HomeAssistantIntegration, secretName string) bool {
	configurations := make([]map[string]hav1.IntegrationValue, 0, 1+len(integration.Spec.Steps))
	configurations = append(configurations, integration.Spec.Configuration)
	for _, step := range integration.Spec.Steps {
		configurations = append(configurations, step.Configuration)
	}
	for _, configuration := range configurations {
		for _, val := range configuration {
			if (val.SecretKeyRef != nil && val.SecretKeyRef.Name == secretName) ||
				(val.FileSecretKeyRef != nil && val.FileSecretKeyRef.Name == secretName) {
				return true
			}
		}
	}
	return false
}

// findIntegrationsForHomeAssistant returns reconcile requests for all integrations referencing the HA
func (r *HomeAssistantIntegrationReconciler) findIntegrationsForHomeAssistant(
	ctx context.Context,
	obj client.Object,
) []reconcile.Request {
	ha := obj.(*hav1.HomeAssistant)
	list := &hav1.HomeAssistantIntegrationList{}
	if err := r.List(ctx, list, client.InNamespace(ha.Namespace)); err != nil {
		return nil
	}
	var requests []reconcile.Request
	for _, item := range list.Items {
		if item.Spec.HomeAssistantRef.Name == ha.Name {
			requests = append(requests, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: item.Name, Namespace: item.Namespace},
			})
		}
	}
	return requests
}
