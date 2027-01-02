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
	stderrors "errors"
	"fmt"
	"reflect"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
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
	"go.opentelemetry.io/otel/attribute"
)

const (
	configurationYamlKey     = "configuration.yaml"
	generatedConfigmapSuffix = "-configuration"
	// recorderDBSecretSuffix is the suffix for the K8s Secret that holds the recorder
	// database URL when spec.recorder.databaseSecretRef is used. The Secret is mounted
	// into the HA pod at /config/recorder_db_url.yaml so that credentials are never
	// placed in a ConfigMap.
	recorderDBSecretSuffix = "-recorder-db"
	// configHashAnnotationKey moved to constants.go (shared with homeassistant_controller.go)

	// Condition reasons for HomeAssistantConfiguration
	reasonConfigurationGenerated = "ConfigurationGenerated"
	reasonConfigurationNotFound  = "ConfigurationNotFound"
	reasonInvalidConfig          = "InvalidConfiguration"
	// Note: reloadMethodRestart, reloadMethodHotReload, reloadMethodNone,
	// and defaultHomeAssistantPort are defined in constants.go

	// configChecksumWaitRetries × configChecksumWaitInterval bounds how long the
	// operator waits for kubelet to propagate a ConfigMap update into the pod
	// before refusing to reload (200 s covers two full kubelet sync periods).
	// configChecksumTimeout also bounds the individual HTTP requests, so a pod
	// that accepts connections but never answers cannot stretch the wait beyond
	// the documented budget.
	configChecksumWaitRetries  = 40
	configChecksumWaitInterval = 5 * time.Second
	configChecksumTimeout      = 200 * time.Second

	// reloadServiceRetries limits retries of an idempotent reload service call
	// after the configuration file is already confirmed to be current.
	reloadServiceRetries       = 3
	reloadServiceRetryInterval = 2 * time.Second

	// configCheckRetries retries transient check_config failures after the
	// checksum matches. A configuration rejection is not retried.
	configCheckRetries       = 3
	configCheckRetryInterval = 2 * time.Second
)

// Keys under homeassistant: that require restart. Home Assistant applies the
// other keys of that section through homeassistant.reload_core_config, but
// startup-only auth and package configuration cannot be changed at runtime.
var criticalHomeAssistantKeys = map[string]bool{
	"name":             true,
	"time_zone":        true,
	"auth_providers":   true,
	"auth_mfa_modules": true,
	"packages":         true,
}

// HomeAssistantConfigurationReconciler reconciles a HomeAssistantConfiguration object
type HomeAssistantConfigurationReconciler struct {
	client.Client
	Scheme      *runtime.Scheme
	Recorder    events.EventRecorder
	NewHAClient func(baseURL string) *haclient.Client // overridable for testing

	// ChecksumReader reads the SHA-256 digest of /config/configuration.yaml
	// from the running Home Assistant pod. A reload is only issued after the
	// digest matches the ConfigMap content, so Home Assistant can never reload
	// a stale file that kubelet has not propagated yet. SetupWithManager wires
	// the production implementation; nil skips the check for focused tests.
	ChecksumReader ConfigChecksumFunc
}

// haClientFor returns a HA API client for the given HomeAssistant instance.
func (r *HomeAssistantConfigurationReconciler) haClientFor(ha *hav1.HomeAssistant) *haclient.Client {
	return newHAClientForHA(ha, r.NewHAClient)
}

// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantconfigurations,verbs=get;list;watch
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantconfigurations,verbs=create;update;patch;delete
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantconfigurations/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantconfigurations/finalizers,verbs=update
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;list;watch;create;update;delete
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistants,verbs=get;list;watch
// +kubebuilder:rbac:groups=discovery.k8s.io,resources=endpointslices,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
func (r *HomeAssistantConfigurationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := telemetry.StartReconcile(ctx, "HomeAssistantConfiguration", "HomeAssistantConfiguration")
	result, err := r.reconcile(ctx, req)
	telemetry.EndReconcile(span, reconcileWaiting(result), err)
	observeReconcile(controllerNameHomeAssistantConfiguration, start, result, err)
	return result, err
}

func (r *HomeAssistantConfigurationReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctx, log := reconcileLogger(ctx, "HomeAssistantConfiguration", "HomeAssistantConfiguration", req)

	// Fetch the HomeAssistantConfiguration instance
	config := &hav1.HomeAssistantConfiguration{}
	if err := r.Get(ctx, req.NamespacedName, config); err != nil {
		if errors.IsNotFound(err) {
			log.Info("HomeAssistantConfiguration resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		log.Error(err, "Failed to get HomeAssistantConfiguration")
		return ctrl.Result{}, err
	}
	if id := configOperationIdentifier(config); id != "" {
		ctx, log = withOperationID(ctx, id)
	}

	// Validate HomeAssistant reference exists
	haRef := types.NamespacedName{
		Name:      config.Spec.HomeAssistantRef.Name,
		Namespace: config.Namespace,
	}
	ctx, log = withHomeAssistant(ctx, haRef.Name)
	ha, err := r.validateHomeAssistantRef(ctx, haRef, config)
	if err != nil {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	// A projected configuration.yaml or an API reload during native onboarding
	// restore can overwrite or reinterpret files extracted into /config. The
	// migration mode is durable in the target spec, so this remains safe after
	// a controller restart and requires an explicit opt-out to resume sync.
	if migrationRestorePreparationEnabled(ha) {
		passed, err := migrationVerificationAndResumePassed(ctx, r.Client, ha)
		if err != nil {
			return ctrl.Result{}, err
		}
		if !passed {
			return ctrl.Result{RequeueAfter: time.Minute}, nil
		}
	}

	// Compute the canonical configuration content (auto-includes + location + recorder secret
	// injection) once so that hash, ConfigMap data, sync detection, and needsRestart all use
	// identical bytes. Using buildEffectiveConfig here would exclude the recorder section,
	// causing syncConfigMapFromCRD to see a permanent mismatch and trigger spurious reloads.
	canonicalContent, trustedProxiesResult, err := r.buildConfigContent(ctx, config, ha)
	if err != nil {
		log.Error(err, "Failed to build canonical configuration content")
		meta.SetStatusCondition(&config.Status.Conditions, metav1.Condition{
			Type:               conditionTypeReady,
			Status:             metav1.ConditionFalse,
			Reason:             "ReconciliationFailed",
			Message:            fmt.Sprintf("Failed to build configuration content: %v", err),
			ObservedGeneration: config.Generation,
		})
		setReconcilingTransition(&config.Status.Conditions, false,
			fmt.Sprintf("Failed to build configuration content: %v", err), config.Generation)
		if statusErr := r.Status().Update(ctx, config); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	// Probe the instance for http config API support (HA 2026.8+). On the API
	// path the http: section is lifted out of the generated file and delivered
	// through the API instead — so Home Assistant does not ignore it and warn.
	httpDecision := r.decideHTTPConfigPath(ctx, ha)
	var httpSection haclient.HTTPConfigData
	httpReadable := true
	if httpDecision.path == httpPathAPI {
		httpSection, httpReadable, err = readHTTPSection(canonicalContent)
		if err != nil {
			log.Error(err, "Failed to read http: section; keeping it in configuration.yaml")
			httpReadable = false
		}
		if httpReadable {
			if stripped, serr := stripHTTPSection(canonicalContent); serr == nil {
				canonicalContent = stripped
			} else {
				log.Error(serr, "Failed to strip http: section; keeping it in configuration.yaml")
				httpReadable = false
			}
		}
	}

	configHash := calculateConfigHash(canonicalContent)

	// Capture old configuration BEFORE updating ConfigMap
	// This is critical for needsRestart() to work correctly in auto mode
	var oldConfig string
	configMapName := config.Spec.HomeAssistantRef.Name + generatedConfigmapSuffix
	existingConfigMap := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      configMapName,
		Namespace: config.Namespace,
	}, existingConfigMap); err == nil {
		oldConfig = existingConfigMap.Data[configurationYamlKey]
	}
	// On the API path, the http: section is not the operator's concern for the
	// restart-vs-hot-reload decision — Home Assistant restarts its own process
	// when the API change needs it. Strip http: from both sides so its
	// appearance/disappearance never drives a pod rollout (a second restart).
	oldHadHTTP := false
	if httpDecision.path == httpPathAPI && httpReadable {
		if stripped, serr := stripHTTPSection(oldConfig); serr == nil {
			oldHadHTTP = stripped != oldConfig
			oldConfig = stripped
		}
	}

	// Sync ConfigMap back to CRD state if it was modified externally (operator exclusivity).
	// Only when the spec has NOT changed: if spec changed, reconcileGeneratedConfigMap is the
	// sole writer. Running both would cause a cache-stale conflict (syncConfigMapFromCRD writes
	// version N→N+1; reconcileGeneratedConfigMap reads stale cache at N and gets a conflict),
	// and on retry oldConfig == transformedConfig triggers the restart fallback instead
	// of the correct hot-reload decision.
	syncedContent := false
	reloadPending := existingConfigMap.Annotations[configReloadPendingAnnotationKey] == "true"
	if config.Status.ConfigHash == configHash {
		var syncErr error
		syncedContent, syncErr = r.syncConfigMapFromCRD(ctx, config, canonicalContent)
		if syncErr != nil {
			log.Error(syncErr, "Failed to sync ConfigMap from CRD")
		}
	}
	reloadPending = reloadPending || syncedContent

	// Make the helper baseline durable before the ConfigMap replaces the YAML that
	// described the previous helper set. Only a ConfigMap already controlled by
	// this CR is trusted as prune history: an unowned, adopted or foreign object
	// may describe a set this resource never managed.
	helperPlan, err := r.prepareHelperRegistryForReconcile(
		ctx, config, existingConfigMap, canonicalContent, oldConfig, syncedContent,
	)
	if err != nil {
		return r.helperPrepareFailure(ctx, config, err)
	}

	// Create or update the ConfigMap
	configMapWritten, err := r.reconcileGeneratedConfigMap(ctx, config, canonicalContent)
	if err != nil {
		log.Error(err, "Failed to reconcile generated ConfigMap")
		meta.SetStatusCondition(&config.Status.Conditions, metav1.Condition{
			Type:               conditionTypeReady,
			Status:             metav1.ConditionFalse,
			Reason:             "ReconciliationFailed",
			Message:            fmt.Sprintf("Failed to create/update ConfigMap: %v", err),
			ObservedGeneration: config.Generation,
		})
		setReconcilingTransition(&config.Status.Conditions, false,
			fmt.Sprintf("Failed to create/update ConfigMap: %v", err), config.Generation)
		if statusErr := r.Status().Update(ctx, config); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{}, err
	}
	if !configMapWritten {
		// The write was skipped because the object belongs to another resource.
		// Do not prune against a plan this CR did not apply.
		helperPlan = nil
	}

	configApplied, err := r.applyConfigReload(
		ctx, config, ha, configHash, oldConfig, canonicalContent,
		reloadPending, syncedContent, oldHadHTTP,
	)
	if err != nil {
		log.Error(err, "Failed to reload configuration")
		return ctrl.Result{}, err
	}

	// Track helper definitions and, when opted in, prune entity registry entries
	// for helpers that no longer exist in the configuration. Pruning waits until
	// Home Assistant has actually applied the configuration that removed them.
	helperRegistryErr, stop := r.finalizeHelperRegistryOutcome(
		ctx, config, ha, helperPlan, configApplied,
	)
	if stop {
		return ctrl.Result{}, helperRegistryErr
	}
	setHelperPruneCondition(config, helperRegistryErr)

	// Update status
	config.Status.ConfigHash = configHash
	config.Status.ObservedGeneration = config.Generation
	trustedProxiesDefaulted := trustedProxiesResult == trustedProxiesApplied
	config.Status.TrustedProxiesDefaulted = &trustedProxiesDefaulted
	meta.SetStatusCondition(&config.Status.Conditions, metav1.Condition{
		Type:               conditionTypeReady,
		Status:             metav1.ConditionTrue,
		Reason:             reasonConfigurationGenerated,
		Message:            "Configuration successfully generated as ConfigMap",
		ObservedGeneration: config.Generation,
	})
	setReconcilingTransition(&config.Status.Conditions, false,
		"Configuration successfully generated as ConfigMap", config.Generation)

	// Deliver the http: configuration through the Home Assistant API when it is
	// available. Runs last and never aborts the reconcile: a transient failure
	// talking to Home Assistant must not freeze the ConfigMap or the status
	// above. Its status mutations are folded into the single Status().Update.
	httpResult := r.reconcileHTTPConfig(ctx, config, ha, httpDecision, httpSection, httpReadable)

	if err := r.Status().Update(ctx, config); err != nil {
		log.Error(err, "Failed to update HomeAssistantConfiguration status")
		return ctrl.Result{}, err
	}

	log.Info("Reconciled HomeAssistantConfiguration")
	return helperRegistryResult(helperRegistryErr, httpResult), nil
}

// helperRegistryResult turns a helper-registry outcome into the reconcile
// result. Capability limitations do not get a timed retry; transient failures
// and retained live entries do.
func helperRegistryResult(err error, httpResult ctrl.Result) ctrl.Result {
	if err == nil {
		return httpResult
	}
	if !helperPruneRetryable(err) {
		return httpResult
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}
}

// prepareHelperRegistryForReconcile trusts ConfigMap contents as prune history
// only when this CR already controls the object. Adopted or foreign content may
// describe helper entities this resource never managed.
func (r *HomeAssistantConfigurationReconciler) prepareHelperRegistryForReconcile(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	existingConfigMap *corev1.ConfigMap,
	canonicalContent, oldConfig string,
	syncedContent bool,
) (*helperRegistryPlan, error) {
	baseline := ""
	if existingConfigMap.UID != "" && metav1.IsControlledBy(existingConfigMap, config) && !syncedContent {
		baseline = oldConfig
	}
	return r.prepareHelperRegistry(ctx, config, canonicalContent, baseline)
}

func (r *HomeAssistantConfigurationReconciler) helperPrepareFailure(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	err error,
) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	if stderrors.Is(err, errHelperConfigGenerationChanged) {
		return ctrl.Result{}, err
	}
	log.Error(err, "Failed to persist helper entity registry baseline")
	setHelperPruneCondition(config, err)
	if statusErr := r.Status().Update(ctx, config); statusErr != nil {
		log.Error(statusErr, "Failed to update status")
	}
	return ctrl.Result{}, err
}

func (r *HomeAssistantConfigurationReconciler) finalizeHelperRegistryOutcome(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	ha *hav1.HomeAssistant,
	plan *helperRegistryPlan,
	applied bool,
) (error, bool) {
	err := r.finalizeHelperRegistry(ctx, config, ha, plan, applied)
	if err == nil {
		return nil, false
	}
	if stderrors.Is(err, errHelperConfigGenerationChanged) {
		return err, true
	}
	logf.FromContext(ctx).Error(err, "Failed to reconcile helper entity registry")
	return err, false
}

// reconcileGeneratedConfigMap creates or updates the ConfigMap containing
// configuration.yaml
func (r *HomeAssistantConfigurationReconciler) reconcileGeneratedConfigMap(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	canonicalContent string,
) (bool, error) {
	log := logf.FromContext(ctx)

	configMapName := config.Spec.HomeAssistantRef.Name + generatedConfigmapSuffix

	// Check if ConfigMap already exists
	existingConfigMap := &corev1.ConfigMap{}
	err := r.Get(ctx, types.NamespacedName{Name: configMapName, Namespace: config.Namespace}, existingConfigMap)
	if err != nil {
		if errors.IsNotFound(err) {
			// Create new ConfigMap WITHOUT hash annotation
			// The hash annotation is ONLY set by performConfigReload() when restart is needed
			configMap := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      configMapName,
					Namespace: config.Namespace,
					Labels: map[string]string{
						labelAppName:      "homeassistant",
						labelAppInstance:  config.Spec.HomeAssistantRef.Name,
						labelAppManagedBy: "homeassistant-operator",
					},
					// NO hash annotation on initial creation
				},
				Data: map[string]string{
					configurationYamlKey: canonicalContent,
				},
			}

			// Set HomeAssistantConfiguration as the owner
			if err := controllerutil.SetControllerReference(config, configMap, r.Scheme); err != nil {
				return false, err
			}

			log.Info("Creating new generated ConfigMap (no hash annotation initially)", "configMapName", configMapName)
			if err := r.Create(ctx, configMap); err != nil {
				return false, err
			}
			return true, nil
		}
		return false, err
	}

	// Update existing ConfigMap content if changed
	// IMPORTANT: We do NOT update the hash annotation here.
	// The hash annotation is ONLY updated by performConfigReload() when restart strategy is used.
	// For hot-reload, we update content but preserve the old annotation to avoid triggering pod restart.

	// Verify ownership before updating - check if owned by a DIFFERENT resource
	if len(existingConfigMap.OwnerReferences) > 0 {
		owner := existingConfigMap.OwnerReferences[0]
		// Check if owned by a different HomeAssistantConfiguration (by name, not UID)
		// This protects against accidentally modifying ConfigMaps from other resources
		if owner.Kind == "HomeAssistantConfiguration" && owner.Name != config.Name {
			log.Info("ConfigMap exists but is owned by different HomeAssistantConfiguration; skipping update",
				"configMapName", configMapName,
				"owner", owner.Name)
			return false, nil
		}
		// If owner name matches but UID different (e.g., CR was deleted and recreated),
		// update the owner reference to point to current CR
		if owner.Name == config.Name && owner.UID != config.UID {
			log.Info("ConfigMap owned by old instance of same CR, updating owner reference",
				"configMapName", configMapName)
			if err := controllerutil.SetControllerReference(config, existingConfigMap, r.Scheme); err != nil {
				return false, err
			}
			if err := r.Update(ctx, existingConfigMap); err != nil {
				return false, err
			}
		}
	} else {
		// ConfigMap exists but has no owner - adopt it by setting owner reference
		log.Info("Adopting existing ConfigMap (no owner reference)", "configMapName", configMapName)
		if err := controllerutil.SetControllerReference(config, existingConfigMap, r.Scheme); err != nil {
			return false, err
		}
		if err := r.Update(ctx, existingConfigMap); err != nil {
			return false, err
		}
	}

	existingData := existingConfigMap.Data[configurationYamlKey]
	if existingData != canonicalContent {
		log.Info("Updating generated ConfigMap content (hash annotation preserved for hot-reload)",
			"configMapName", configMapName)
		existingConfigMap.Data[configurationYamlKey] = canonicalContent
		if err := r.Update(ctx, existingConfigMap); err != nil {
			return false, err
		}
	}

	return true, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *HomeAssistantConfigurationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.ChecksumReader == nil {
		r.ChecksumReader = NewConfigChecksumReader(mgr.GetClient())
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&hav1.HomeAssistantConfiguration{}).
		Owns(&corev1.ConfigMap{}).
		Watches(
			&corev1.ConfigMap{},
			handler.EnqueueRequestsFromMapFunc(r.findHomeAssistantConfigurationForConfigMap),
		).
		Named("homeassistantconfiguration").
		Complete(r)
}

// isDeliveryChannelSwitchOnly reports whether the only reason the generated
// configuration changed this reconcile is that http: moved from configuration.yaml
// to the Home Assistant API (both sides are identical once http: is excluded).
// That is a one-time transition on upgrade, not a configuration change: the http
// settings are applied by reconcileHTTPConfig and the rest of the file is
// unchanged, so no reload — and no pod rollout — is needed. An external ConfigMap
// edit (syncedContent) is always a real change and is never treated as a switch.
func isDeliveryChannelSwitchOnly(oldHadHTTP, syncedContent bool, oldConfig, canonicalContent string) bool {
	return oldHadHTTP && !syncedContent && oldConfig == canonicalContent
}

// performHotReload waits until the generated file inside the Home Assistant
// container carries the exact ConfigMap content, validates it, and then calls
// the reload services selected by planConfigReload.
//
// Waiting for the checksum is essential: a ConfigMap volume is propagated to
// the pod asynchronously, and reloading before the file changes would make
// Home Assistant re-read the previous configuration while the operator reports
// success.
func (r *HomeAssistantConfigurationReconciler) performHotReload(
	ctx context.Context,
	ha *hav1.HomeAssistant,
	token string,
	expectedChecksum string,
	actions []configReloadAction,
) (err error) {
	telemetry.SetStage(ctx, "configuration")
	ctx, span := telemetry.StartOperation(ctx, "configuration.hot_reload", attribute.String("stage", "configuration"))
	defer func() { telemetry.EndOperation(span, false, err) }()
	log := logf.FromContext(ctx)

	start := time.Now()
	serviceRetries := 0
	attempts := 0
	defer func() {
		outcome := reloadResultFailed
		if err == nil {
			outcome = reloadResultSuccess
		}
		observeReload(reloadComponentCoreConfig, outcome, time.Since(start), attempts)
	}()

	checksumCtx, cancel := context.WithTimeout(ctx, configChecksumTimeout)
	defer cancel()
	checksumAttempts, checksumErr := r.waitForConfigChecksum(
		checksumCtx, ha, expectedChecksum, configChecksumWaitRetries, configChecksumWaitInterval)
	if checksumErr != nil {
		return checksumErr
	}
	log.V(1).Info("Configuration file checksum verified", "attempts", checksumAttempts)

	haClient := newHAClientForHA(ha, r.NewHAClient)

	// The checksum proves the mounted file is current; CheckConfig then proves
	// it is valid before any reload service is asked to apply it. Transient
	// transport failures are retried, but a configuration rejection is not.
	if cfgErr := checkConfigWithRetry(
		ctx, haClient, token, configCheckRetries, configCheckRetryInterval,
	); cfgErr != nil {
		return fmt.Errorf("configuration check failed: %w", cfgErr)
	}

	if len(actions) == 0 {
		// Defensive fallback: a hot-reload decision without a specific action
		// still applies every reloadable component rather than silently doing
		// nothing and reporting success.
		actions = []configReloadAction{{Section: "multiple", Service: homeassistantReloadAllService}}
	}

	for _, action := range actions {
		domain, service, ok := splitServiceName(action.Service)
		if !ok {
			return fmt.Errorf("invalid reload service %q", action.Service)
		}
		actionAttempts, callErr := callServiceWithRetry(
			ctx, haClient, token, domain, service,
			reloadServiceRetries, reloadServiceRetryInterval,
		)
		serviceRetries += actionAttempts - 1
		// observeReload treats attempts-1 as retries, so this records only
		// extra service requests, not checksum polls.
		attempts = serviceRetries + 1
		if callErr != nil {
			return fmt.Errorf("reload %s for %s: %w", action.Service, action.Section, callErr)
		}
		log.Info("Configuration section reloaded",
			"section", action.Section, "service", action.Service)
	}

	log.Info("Configuration hot-reload successful",
		"checksum", expectedChecksum,
		"services", len(actions),
		"waitTime", time.Since(start).Round(time.Second))
	return nil
}

// waitForConfigChecksum polls the running Home Assistant pod until its
// /config/configuration.yaml matches expected. It returns the number of
// attempts made. A nil ChecksumReader skips verification for focused unit
// tests; production always wires it through SetupWithManager.
func (r *HomeAssistantConfigurationReconciler) waitForConfigChecksum(
	ctx context.Context,
	ha *hav1.HomeAssistant,
	expected string,
	maxRetries int,
	interval time.Duration,
) (attempts int, err error) {
	telemetry.SetStage(ctx, "configuration_wait")
	ctx, span := telemetry.StartOperation(ctx, "configuration.checksum", attribute.String("stage", "configuration_wait"))
	defer func() { telemetry.EndOperation(span, false, err) }()
	log := logf.FromContext(ctx)

	if r.ChecksumReader == nil {
		log.V(1).Info("No pod checksum reader configured; skipping config sync verification")
		return 0, nil
	}

	podName := ha.Name + "-0"
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		if attempt > 1 {
			if err := waitForRetry(ctx, interval); err != nil {
				return attempt - 1, err
			}
		}

		actual, err := r.ChecksumReader(ctx, ha.Namespace, podName)
		if err != nil {
			lastErr = err
			log.V(1).Info("Configuration file not readable yet, waiting for kubelet sync",
				"attempt", attempt, "maxRetries", maxRetries, "error", err.Error())
			continue
		}
		if actual == expected {
			log.Info("Configuration file synced to pod",
				"pod", podName, "attempt", attempt, "checksum", expected)
			return attempt, nil
		}

		lastErr = fmt.Errorf("checksum mismatch: pod has %s, expected %s", actual, expected)
		log.V(1).Info("Configuration file checksum does not match yet, waiting for kubelet sync",
			"attempt", attempt, "maxRetries", maxRetries,
			"podChecksum", actual, "expectedChecksum", expected)
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("no checksum attempts were made")
	}
	log.Error(lastErr, "Timed out waiting for the generated configuration to reach the pod",
		"pod", podName, "maxRetries", maxRetries)
	return maxRetries, fmt.Errorf("timeout waiting for configuration checksum %s in pod %s: %w",
		expected, podName, lastErr)
}

// callServiceWithRetry invokes an idempotent Home Assistant service, retrying
// transient API failures a small number of times. It returns the number of
// attempts made so the caller can record service retries separately from
// checksum polling.
func callServiceWithRetry(
	ctx context.Context,
	haClient *haclient.Client,
	token, domain, service string,
	maxRetries int,
	retryInterval time.Duration,
) (int, error) {
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		if attempt > 1 {
			if err := waitForRetry(ctx, retryInterval); err != nil {
				return attempt - 1, err
			}
		}
		if err := haClient.CallService(ctx, token, domain, service); err != nil {
			lastErr = err
		} else {
			return attempt, nil
		}
	}
	return maxRetries, fmt.Errorf("failed after %d attempts: %w", maxRetries, lastErr)
}

// checkConfigWithRetry retries transient validation failures after the checksum
// matches. A configuration rejection (HTTP 4xx or a validation error parsed
// from the response body) is permanent and returns immediately.
func checkConfigWithRetry(
	ctx context.Context,
	haClient *haclient.Client,
	token string,
	maxRetries int,
	retryInterval time.Duration,
) error {
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		if attempt > 1 {
			if err := waitForRetry(ctx, retryInterval); err != nil {
				return err
			}
		}
		err := haClient.CheckConfig(ctx, token)
		if err == nil {
			return nil
		}
		if isPermanentConfigCheckError(err) {
			return err
		}
		lastErr = err
	}
	return fmt.Errorf("failed after %d attempts: %w", maxRetries, lastErr)
}

func isPermanentConfigCheckError(err error) bool {
	var haErr *haclient.Error
	if !stderrors.As(err, &haErr) {
		return false
	}
	if haErr.InvalidConfiguration {
		return true
	}
	return haErr.StatusCode >= 400 && haErr.StatusCode < 500
}

// splitServiceName splits "<domain>.<service>" into its two components.
func splitServiceName(name string) (domain, service string, ok bool) {
	for i, r := range name {
		if r == '.' {
			if i == 0 || i == len(name)-1 {
				return "", "", false
			}
			return name[:i], name[i+1:], true
		}
	}
	return "", "", false
}

// waitForRetry waits for d or returns early when the context is cancelled.
func waitForRetry(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// updateStatefulSetConfigAnnotation was removed in Faza 1 refactor.
// StatefulSet annotation updates are now handled by HomeAssistant Controller,
// which reads the hash from ConfigMap annotation and syncs to StatefulSet.
// See rozwiazanie-architektury.md for details.

// shouldReloadConfig reports whether a reload must run. A content restored by
// syncConfigMapFromCRD bypasses the same-hash guard even when the status hash
// already matches.
func shouldReloadConfig(statusHash, newHash string, reloadPending bool) bool {
	return reloadPending || statusHash != newHash
}

// applyConfigReload decides whether a reload is needed and performs it. A pure
// http delivery-channel switch is handled by reconcileHTTPConfig. Restored
// content keeps its pending marker until a reload or restart request succeeds.
func (r *HomeAssistantConfigurationReconciler) applyConfigReload(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	ha *hav1.HomeAssistant,
	configHash, oldConfig, canonicalContent string,
	reloadPending, syncedContent, oldHadHTTP bool,
) (bool, error) {
	if config.Status.ConfigHash == configHash && !reloadPending {
		return true, nil
	}
	if isDeliveryChannelSwitchOnly(oldHadHTTP, syncedContent, oldConfig, canonicalContent) {
		if reloadPending {
			if err := r.clearReloadPending(ctx, config); err != nil {
				return false, err
			}
		}
		return true, nil
	}

	applied, err := r.performConfigReload(
		ctx, config, ha, configHash, oldConfig, canonicalContent, reloadPending,
	)
	if err != nil {
		meta.SetStatusCondition(&config.Status.Conditions, metav1.Condition{
			Type:               conditionTypeReady,
			Status:             metav1.ConditionFalse,
			Reason:             "ReloadFailed",
			Message:            err.Error(),
			ObservedGeneration: config.Generation,
		})
		setReconcilingTransition(&config.Status.Conditions, false, err.Error(), config.Generation)
		_ = r.Status().Update(ctx, config)
		return false, err
	}
	if reloadPending {
		if err := r.clearReloadPending(ctx, config); err != nil {
			return false, err
		}
	}
	return applied, nil
}

// performConfigReload executes reload based on strategy
// oldConfig parameter contains configuration content captured BEFORE ConfigMap update
func (r *HomeAssistantConfigurationReconciler) performConfigReload(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	ha *hav1.HomeAssistant,
	newHash string,
	oldConfig string,
	canonicalContent string,
	reloadPending bool,
) (applied bool, err error) {
	telemetry.SetStage(ctx, "configuration")
	ctx, span := telemetry.StartOperation(ctx, "configuration.update", attribute.String("stage", "configuration"))
	defer func() { telemetry.EndOperation(span, false, err) }()
	log := logf.FromContext(ctx)

	// Check if autoReload is enabled (default: true)
	if config.Spec.AutoReload != nil && !*config.Spec.AutoReload {
		log.V(1).Info("AutoReload disabled, skipping reload")
		return false, nil
	}

	// A content change normally skips the reload when the status already holds
	// the new hash. Content restored by syncConfigMapFromCRD must bypass that
	// guard: Home Assistant may still be running the externally edited file.
	if !shouldReloadConfig(config.Status.ConfigHash, newHash, reloadPending) {
		log.V(1).Info("Configuration hash unchanged, no reload needed")
		return true, nil
	}

	// Get API token for hot-reload attempts
	token, tokenErr := getAPIToken(ctx, r.Client, ha)

	// Compare the previous file with the new one once. The resulting plan drives
	// both the restart/hot-reload decision and the exact service calls.
	transformedConfig := canonicalContent
	planAnalyzed := false
	var plan configReloadPlan
	if oldConfig != transformedConfig {
		var parseErr error
		plan, parseErr = planConfigReload(oldConfig, transformedConfig)
		planAnalyzed = true
		if parseErr != nil {
			log.Error(parseErr, "Failed to analyze config changes, defaulting to restart")
		}
	}

	// Determine effective strategy. Keep the requested strategy separate: when
	// auto selects hot-reload, a checksum or validation failure must still fall
	// back to restart in this reconcile, while an explicit hot-reload request
	// must fail instead.
	requestedStrategy := string(config.Spec.ReloadStrategy)
	strategy := requestedStrategy
	if strategy == "" || strategy == string(hav1.ConfigurationReloadStrategyAuto) {
		// Auto: decide based on config changes
		switch {
		case oldConfig == transformedConfig:
			// Retry safety: if ConfigMap was already updated in a previous reconcile
			// attempt that failed before saving status, oldConfig == newConfig and we
			// cannot determine what changed. Default to restart (safe) to avoid choosing
			// hot-reload for changes that require a full restart (e.g. adding a new
			// integration like prometheus:).
			log.Info("ConfigMap already synced (retry after partial failure), defaulting to restart")
			strategy = reloadMethodRestart
		case plan.Restart:
			log.Info("Configuration change requires restart", "reason", plan.Reason)
			strategy = reloadMethodRestart
		case tokenErr != nil:
			strategy = reloadMethodRestart
		case len(plan.Actions) == 0:
			// The file changed (e.g. comments or formatting) but no reloadable
			// section did. Nothing to apply.
			strategy = reloadMethodNone
		default:
			strategy = reloadMethodHotReload
		}
	}

	// A forced hot-reload on a change that normally needs a restart still tries
	// the broadest reload Home Assistant offers, but cannot apply critical
	// homeassistant: settings (name, time_zone, auth_providers).
	if strategy == reloadMethodHotReload && planAnalyzed && len(plan.Actions) == 0 {
		plan.Actions = []configReloadAction{{
			Section: "multiple",
			Service: homeassistantReloadAllService,
		}}
	}

	if strategy == reloadMethodNone {
		config.Status.LastReloadMethod = reloadMethodNone
		config.Status.LastError = ""
		log.Info("Configuration file changed but no reloadable section difference was detected")
		return true, nil
	}

	// Execute strategy
	now := metav1.Now()
	config.Status.LastReloadTime = &now

	if strategy == string(hav1.ConfigurationReloadStrategyRestart) || strategy == reloadMethodRestart {
		// Update ConfigMap annotation hash to trigger pod restart via HomeAssistant Controller
		if err := r.updateConfigMapHashAnnotation(ctx, config, newHash); err != nil {
			return false, fmt.Errorf("failed to update ConfigMap hash for restart: %w", err)
		}

		config.Status.LastReloadMethod = reloadMethodRestart
		config.Status.LastError = ""
		log.Info(
			"Configuration reload: restart "+
				"(updated ConfigMap hash to trigger StatefulSet rolling restart)",
			"hash", newHash)
		return false, nil
	}

	// Try hot-reload (strategy is hot-reload or auto decided to try it)
	if tokenErr != nil {
		// If user explicitly requested hot-reload strategy, fail instead of falling back
		if requestedStrategy == string(hav1.ConfigurationReloadStrategyHotReload) {
			config.Status.LastError = fmt.Sprintf("Hot-reload strategy requested but no API token available: %v", tokenErr)
			return false, fmt.Errorf("hot-reload strategy requires API token but none available: %w", tokenErr)
		}

		// Auto strategy can fallback to restart
		log.Error(tokenErr, "No API token available, falling back to restart")
		config.Status.LastError = fmt.Sprintf("No API token: %v", tokenErr)

		// Update ConfigMap annotation to trigger restart via HomeAssistant Controller
		if err := r.updateConfigMapHashAnnotation(ctx, config, newHash); err != nil {
			return false, fmt.Errorf("failed to update ConfigMap hash for restart fallback: %w", err)
		}

		config.Status.LastReloadMethod = reloadMethodRestart
		log.Info("Configuration reload: restart (fallback - no API token)", "hash", newHash)
		return false, nil
	}

	// Check if Home Assistant Service is ready before attempting hot-reload
	if !r.isHomeAssistantServiceReady(ctx, ha) {
		log.Info("Home Assistant Service not ready yet, cannot perform hot-reload")

		// If user explicitly requested hot-reload strategy, fail instead of falling back
		if requestedStrategy == string(hav1.ConfigurationReloadStrategyHotReload) {
			config.Status.LastError = "Hot-reload strategy requested but Service not ready (pod not ready)"
			return false, fmt.Errorf("hot-reload strategy requires ready Service but pod is not ready yet")
		}

		// Auto strategy can fallback to restart
		log.Info("Service not ready, falling back to restart")
		config.Status.LastError = "Service not ready - falling back to restart"

		// Update ConfigMap annotation to trigger restart via HomeAssistant Controller
		if err := r.updateConfigMapHashAnnotation(ctx, config, newHash); err != nil {
			return false, fmt.Errorf("failed to update ConfigMap hash for restart fallback: %w", err)
		}

		config.Status.LastReloadMethod = reloadMethodRestart
		log.Info("Configuration reload: restart (fallback - Service not ready)", "hash", newHash)
		return false, nil
	}

	// Attempt hot-reload
	if err := r.performHotReload(ctx, ha, token, newHash, plan.Actions); err != nil {
		// If user explicitly requested hot-reload strategy, fail instead of falling back
		if requestedStrategy == string(hav1.ConfigurationReloadStrategyHotReload) {
			config.Status.LastError = fmt.Sprintf("Hot-reload failed: %v", err)
			return false, fmt.Errorf("hot-reload strategy failed: %w", err)
		}

		// Auto strategy can fallback to restart
		log.Error(err, "Hot-reload failed, falling back to restart")
		config.Status.LastError = fmt.Sprintf("Hot-reload failed: %v", err)

		// Update ConfigMap annotation to trigger restart via HomeAssistant Controller
		if updateErr := r.updateConfigMapHashAnnotation(ctx, config, newHash); updateErr != nil {
			return false, fmt.Errorf("failed to update ConfigMap hash for restart fallback: %w", updateErr)
		}

		config.Status.LastReloadMethod = reloadMethodRestart
		log.Info("Configuration reload: restart (fallback - hot-reload failed)", "hash", newHash)
		return false, nil
	}

	// Hot-reload succeeded - do NOT update ConfigMap hash annotation
	// This prevents unnecessary pod restart
	config.Status.LastReloadMethod = reloadMethodHotReload
	config.Status.LastError = ""
	log.Info("Configuration reload: hot-reload (no pod restart)", "hash", newHash)
	return true, nil
}

// updateConfigMapHashAnnotation updates the hash annotation on ConfigMap to trigger pod restart.
// When the content hash already matches (for example after a hot reload), it writes a unique
// restart token instead so an explicit restart still starts a rollout.
// This should ONLY be called when restart strategy is used, not during hot-reload
func (r *HomeAssistantConfigurationReconciler) updateConfigMapHashAnnotation(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	newHash string,
) error {
	log := logf.FromContext(ctx)

	configMapName := config.Spec.HomeAssistantRef.Name + generatedConfigmapSuffix
	configMap := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: configMapName, Namespace: config.Namespace}, configMap); err != nil {
		return fmt.Errorf("failed to get ConfigMap for hash update: %w", err)
	}

	if configMap.Annotations == nil {
		configMap.Annotations = make(map[string]string)
	}

	oldHash := configMap.Annotations[configHashAnnotationKey]
	if oldHash == newHash {
		// A restart was explicitly requested but the content hash matches the
		// previous rollout. Hot reloads leave this annotation untouched, so an
		// early return here would leave the pod running newer content after the
		// user reverts the file. Write a unique value to force a new rollout.
		configMap.Annotations[configHashAnnotationKey] = restartAnnotationValue(newHash, time.Now())
		if err := r.Update(ctx, configMap); err != nil {
			return fmt.Errorf("failed to update ConfigMap hash annotation: %w", err)
		}
		log.Info("Updated ConfigMap hash annotation with restart token",
			"configMapName", configMapName,
			"hash", newHash)
		return nil
	}

	configMap.Annotations[configHashAnnotationKey] = newHash
	if err := r.Update(ctx, configMap); err != nil {
		return fmt.Errorf("failed to update ConfigMap hash annotation: %w", err)
	}

	log.Info("Updated ConfigMap hash annotation to trigger pod restart",
		"configMapName", configMapName,
		"oldHash", oldHash,
		"newHash", newHash)
	return nil
}

// restartAnnotationValue makes a restart request distinguishable from the
// previous rollout even when the configuration content is unchanged.
func restartAnnotationValue(hash string, now time.Time) string {
	return fmt.Sprintf("%s-restart-%d", hash, now.UnixNano())
}

// syncConfigMapFromCRD ensures ConfigMap matches CRD state (operator exclusivity).
// Returns true if the ConfigMap content was actually updated (so the caller can
// trigger a reload even when the spec hash has not changed).
func (r *HomeAssistantConfigurationReconciler) syncConfigMapFromCRD(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	canonicalContent string,
) (bool, error) {
	log := logf.FromContext(ctx)

	configMapName := config.Spec.HomeAssistantRef.Name + generatedConfigmapSuffix
	existingConfigMap := &corev1.ConfigMap{}

	err := r.Get(ctx, types.NamespacedName{
		Name:      configMapName,
		Namespace: config.Namespace,
	}, existingConfigMap)

	if err != nil {
		if errors.IsNotFound(err) {
			// ConfigMap doesn't exist yet - will be created by reconcileGeneratedConfigMap
			return false, nil
		}
		return false, err
	}

	// Check if ConfigMap is owned by this HomeAssistantConfiguration
	isOwned := false
	for _, ownerRef := range existingConfigMap.OwnerReferences {
		if ownerRef.UID == config.UID {
			isOwned = true
			break
		}
	}

	if !isOwned {
		// ConfigMap exists but is not owned by this CRD - don't touch it
		log.Info("ConfigMap exists but is not owned by this HomeAssistantConfiguration, skipping sync",
			"configMapName", configMapName)
		return false, nil
	}

	// Check if ConfigMap was modified externally (content mismatch)
	// NOTE: We only check content, NOT hash annotation.
	// Hash annotation is managed by performConfigReload() and should not be synced here.
	currentContent := existingConfigMap.Data[configurationYamlKey]

	if currentContent == canonicalContent {
		// ConfigMap content is in sync with CRD
		return false, nil
	}

	// ConfigMap was modified externally - restore from CRD
	// NOTE: We only restore the content (Data), NOT the hash annotation.
	// The hash annotation is ONLY updated during restart strategy in performConfigReload()
	// to explicitly trigger pod restart.
	log.Info("ConfigMap was modified externally, restoring from CRD state",
		"configMapName", configMapName)

	existingConfigMap.Data[configurationYamlKey] = canonicalContent
	// Persist a durable marker: the restored content has not necessarily reached
	// Home Assistant yet. A failed reload must be retried even after the
	// ConfigMap content already matches the CRD again.
	if existingConfigMap.Annotations == nil {
		existingConfigMap.Annotations = make(map[string]string)
	}
	existingConfigMap.Annotations[configReloadPendingAnnotationKey] = "true"
	// DO NOT update annotation hash here - it's managed by performConfigReload() only

	if err := r.Update(ctx, existingConfigMap); err != nil {
		log.Error(err, "Failed to restore ConfigMap from CRD state")
		return false, err
	}

	log.Info("Successfully restored ConfigMap to CRD state", "configMapName", configMapName)
	return true, nil
}

// clearReloadPending removes the durable marker once the restored content has
// been applied (hot reload or restart request). It is best-effort: a failed
// clear causes one extra idempotent reload on the next reconcile, never a stale
// running configuration.
func (r *HomeAssistantConfigurationReconciler) clearReloadPending(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
) error {
	configMapName := config.Spec.HomeAssistantRef.Name + generatedConfigmapSuffix
	configMap := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      configMapName,
		Namespace: config.Namespace,
	}, configMap); err != nil {
		if errors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if configMap.Annotations == nil ||
		configMap.Annotations[configReloadPendingAnnotationKey] == "" {
		return nil
	}
	delete(configMap.Annotations, configReloadPendingAnnotationKey)
	return r.Update(ctx, configMap)
}

// findHomeAssistantConfigurationForConfigMap finds the HomeAssistantConfiguration
// that owns a given ConfigMap
func (r *HomeAssistantConfigurationReconciler) findHomeAssistantConfigurationForConfigMap(
	ctx context.Context,
	obj client.Object,
) []reconcile.Request {
	configMap := obj.(*corev1.ConfigMap)

	// Check if this ConfigMap is owned by a HomeAssistantConfiguration
	for _, ownerRef := range configMap.OwnerReferences {
		if ownerRef.Kind == "HomeAssistantConfiguration" {
			// Reconcile the owning HomeAssistantConfiguration
			return []reconcile.Request{
				{
					NamespacedName: types.NamespacedName{
						Name:      ownerRef.Name,
						Namespace: configMap.Namespace,
					},
				},
			}
		}
	}

	return []reconcile.Request{}
}

// validateHomeAssistantRef validates that referenced HomeAssistant exists
// and sets appropriate status condition if not found
func (r *HomeAssistantConfigurationReconciler) validateHomeAssistantRef(
	ctx context.Context,
	haRef types.NamespacedName,
	config *hav1.HomeAssistantConfiguration,
) (*hav1.HomeAssistant, error) {
	log := logf.FromContext(ctx)

	ha, err := getHomeAssistant(ctx, r.Client, haRef)
	if err != nil {
		if errors.IsNotFound(err) {
			log.Error(err, "Referenced HomeAssistant not found",
				"homeAssistantName", haRef.Name)
			meta.SetStatusCondition(&config.Status.Conditions,
				metav1.Condition{
					Type:   conditionTypeReady,
					Status: metav1.ConditionFalse,
					Reason: reasonInvalidConfig,
					Message: fmt.Sprintf(
						"HomeAssistant %s not found",
						haRef.Name,
					),
					ObservedGeneration: config.Generation,
				})
			if err := r.Status().Update(ctx, config); err != nil {
				log.Error(err, "Failed to update status")
			}
			return nil, err
		}
		log.Error(err, "Failed to get HomeAssistant")
		return nil, err
	}
	return ha, nil
}

// isHomeAssistantServiceReady checks if the HomeAssistant Service has ready endpoints
// Returns true if service endpoints are available, false otherwise
// Uses the shared EndpointSlice-based helper to avoid deprecated Endpoints API
func (r *HomeAssistantConfigurationReconciler) isHomeAssistantServiceReady(
	ctx context.Context,
	ha *hav1.HomeAssistant,
) bool {
	return isServiceReadyFromEndpointSlices(ctx, r.Client, ha.Name, ha.Namespace)
}

// resolveRecorderDB returns the database URL for the recorder together with a flag
// indicating whether the value came from a K8s Secret reference (DatabaseSecretRef).
// When fromSecretRef is true the caller must store the URL in a separate K8s Secret
// (see reconcileRecorderDBSecret) instead of embedding it in the ConfigMap.
// Returns ("", false, nil) when neither Database nor DatabaseSecretRef is set.
func (r *HomeAssistantConfigurationReconciler) resolveRecorderDB(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
) (url string, fromSecretRef bool, err error) {
	rec := config.Spec.Recorder
	if rec == nil {
		return "", false, nil
	}
	if rec.DatabaseSecretRef != nil {
		secret := &corev1.Secret{}
		if err := r.Get(ctx, types.NamespacedName{
			Name:      rec.DatabaseSecretRef.Name,
			Namespace: config.Namespace,
		}, secret); err != nil {
			return "", false, fmt.Errorf("database secret %q: %w", rec.DatabaseSecretRef.Name, err)
		}
		key := rec.DatabaseSecretRef.Key
		if key == "" {
			key = "value"
		}
		val, ok := secret.Data[key]
		if !ok {
			return "", false, fmt.Errorf("database secret %q missing key %q", rec.DatabaseSecretRef.Name, key)
		}
		return string(val), true, nil
	}
	return rec.Database, false, nil
}

// reconcileRecorderDBSecret creates or updates the K8s Secret that holds the recorder
// database URL. The Secret is owned by the HAConfig CR and mounted by the HA pod at
// /config/recorder_db_url.yaml so that the URL is never embedded in the ConfigMap.
func (r *HomeAssistantConfigurationReconciler) reconcileRecorderDBSecret(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	dbURL string,
) error {
	secretName := config.Spec.HomeAssistantRef.Name + recorderDBSecretSuffix
	desired := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: config.Namespace,
			Labels: map[string]string{
				labelAppName:      "homeassistant",
				labelAppInstance:  config.Spec.HomeAssistantRef.Name,
				labelAppManagedBy: "homeassistant-operator",
			},
		},
		Data: map[string][]byte{
			"recorder_db_url.yaml": []byte(dbURL),
		},
	}
	if err := controllerutil.SetControllerReference(config, desired, r.Scheme); err != nil {
		return fmt.Errorf("set owner reference on recorder-db secret: %w", err)
	}

	existing := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{Name: secretName, Namespace: config.Namespace}, existing)
	if errors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if !metav1.IsControlledBy(existing, config) {
		return fmt.Errorf("secret %s/%s exists but is not owned by this "+
			"HomeAssistantConfiguration; refusing to overwrite", config.Namespace, secretName)
	}
	dataMatch := string(existing.Data["recorder_db_url.yaml"]) == dbURL
	labelsMatch := reflect.DeepEqual(existing.Labels, desired.Labels)
	if dataMatch && labelsMatch {
		return nil
	}
	existing.Data = desired.Data
	existing.Labels = desired.Labels
	return r.Update(ctx, existing)
}

// cleanupRecorderDBSecret deletes the recorder-db Secret if it exists and is
// owned by this HomeAssistantConfiguration. User-managed Secrets with the same
// name are left untouched.
func (r *HomeAssistantConfigurationReconciler) cleanupRecorderDBSecret(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
) error {
	secret := &corev1.Secret{}
	secretName := config.Spec.HomeAssistantRef.Name + recorderDBSecretSuffix
	err := r.Get(ctx, types.NamespacedName{Name: secretName, Namespace: config.Namespace}, secret)
	if errors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !metav1.IsControlledBy(secret, config) {
		return nil // not ours — leave it alone
	}
	return r.Delete(ctx, secret)
}

// buildConfigContent builds the final configuration.yaml content for the ConfigMap.
// It applies auto-includes, location injection, and recorder section injection.
// When spec.recorder.databaseSecretRef is set, the actual URL is stored in the
// <ha-name>-recorder-db K8s Secret (never in the ConfigMap) and the ConfigMap
// receives "!include recorder_db_url.yaml" instead.
func (r *HomeAssistantConfigurationReconciler) buildConfigContent(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	ha *hav1.HomeAssistant,
) (string, trustedProxiesOutcome, error) {
	content := buildEffectiveConfig(config.Spec.Configuration, ha)
	rec := config.Spec.Recorder
	if rec == nil || (rec.Enabled != nil && !*rec.Enabled) {
		// No recorder injection — clean up any leftover recorder-db Secret.
		if err := r.cleanupRecorderDBSecret(ctx, config); err != nil {
			logf.FromContext(ctx).Error(err, "Failed to clean up recorder-db secret (best-effort)")
		}
		return applyTrustedProxies(ha, content)
	}

	dbURL, fromSecretRef, err := r.resolveRecorderDB(ctx, config)
	if err != nil {
		return "", trustedProxiesNotExposed, err
	}

	if fromSecretRef {
		if err := r.reconcileRecorderDBSecret(ctx, config, dbURL); err != nil {
			return "", trustedProxiesNotExposed, fmt.Errorf("reconcile recorder-db secret: %w", err)
		}
	} else {
		// Plain database string or empty — remove any leftover Secret from a previous
		// databaseSecretRef configuration.
		if err := r.cleanupRecorderDBSecret(ctx, config); err != nil {
			logf.FromContext(ctx).Error(err, "Failed to clean up recorder-db secret (best-effort)")
		}
	}

	content, err = injectRecorder(content, rec, dbURL, fromSecretRef)
	if err != nil {
		return "", trustedProxiesNotExposed, err
	}
	return applyTrustedProxies(ha, content)
}

// applyTrustedProxies applies trusted-proxies injection, returning its outcome
// for the caller to persist to status.
func applyTrustedProxies(ha *hav1.HomeAssistant, content string) (string, trustedProxiesOutcome, error) {
	content, outcome, err := injectTrustedProxies(content, ha)
	if err != nil {
		return "", trustedProxiesNotExposed, err
	}
	return content, outcome, nil
}
