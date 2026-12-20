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
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/go-logr/logr"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

const (
	conditionTypeIntegrationsReady = "IntegrationsReady"

	reasonIntegrationsLoaded                = "IntegrationsLoaded"
	reasonNoIntegrationsDeclared            = "NoIntegrationsDeclared"
	reasonDeclaredIntegrationNotRunning     = "DeclaredIntegrationNotRunning"
	reasonIntegrationObservationUnavailable = "ObservationUnavailable"

	integrationObservationTimeout       = 10 * time.Second
	maxIntegrationConditionMessageBytes = 2048
	maxDeclaredIntegrationDomains       = 64
	maxIntegrationDomainNameBytes       = 64
)

var integrationDomainPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

const homeAssistantContainerName = "home-assistant"

// homeAssistantContainerIdentity returns the unique identity of the running
// Home Assistant process container. A liveness restart keeps the pod UID but
// changes the container ID.
func homeAssistantContainerIdentity(pod *corev1.Pod) (string, bool) {
	if pod == nil {
		return "", false
	}
	for i := range pod.Status.ContainerStatuses {
		status := &pod.Status.ContainerStatuses[i]
		if status.Name != homeAssistantContainerName {
			continue
		}
		if status.State.Running == nil || status.ContainerID == "" {
			return "", false
		}
		return status.ContainerID, true
	}
	return "", false
}

// declaredIntegrationDomains returns the sorted top-level YAML keys that can
// name Home Assistant integration domains. It reads only the generated
// configuration.yaml mapping; includes and packages are intentionally not
// expanded.
func declaredIntegrationDomains(configurationYAML string) ([]string, error) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(configurationYAML), &document); err != nil {
		return nil, fmt.Errorf("parse configuration.yaml: %w", err)
	}
	if len(document.Content) == 0 {
		return nil, nil
	}
	root := document.Content[0]
	if root.Kind == yaml.ScalarNode && (root.Tag == "!!null" || strings.TrimSpace(root.Value) == "") {
		return nil, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("configuration.yaml root is not a mapping")
	}

	domains := map[string]struct{}{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			continue
		}
		fields := strings.Fields(key.Value)
		if len(fields) == 0 || !integrationDomainPattern.MatchString(fields[0]) {
			continue
		}
		domain := fields[0]
		if len(domain) > maxIntegrationDomainNameBytes {
			return nil, fmt.Errorf("integration domain name exceeds %d bytes", maxIntegrationDomainNameBytes)
		}
		domains[domain] = struct{}{}
		if len(domains) > maxDeclaredIntegrationDomains {
			return nil, fmt.Errorf("configuration declares more than %d integration domains", maxDeclaredIntegrationDomains)
		}
	}
	if len(domains) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(domains))
	for domain := range domains {
		out = append(out, domain)
	}
	sort.Strings(out)
	return out, nil
}

// buildIntegrationObservation compares sorted declared domains with the
// components reported by the running Home Assistant instance.
func buildIntegrationObservation(
	configHash string,
	declared []string,
	components []string,
	observedGeneration int64,
) *hav1.IntegrationObservation {
	loaded := make(map[string]struct{}, len(components))
	for _, component := range components {
		loaded[component] = struct{}{}
	}
	declaredCopy := slices.Clone(declared)
	sort.Strings(declaredCopy)
	var missing []string
	for _, domain := range declaredCopy {
		if _, ok := loaded[domain]; !ok {
			missing = append(missing, domain)
		}
	}
	sort.Strings(missing)
	return &hav1.IntegrationObservation{
		ConfigHash:         configHash,
		Declared:           declaredCopy,
		Missing:            missing,
		ObservedGeneration: observedGeneration,
	}
}

// integrationNotRunningMessage bounds the human-readable condition message
// independently of the structured observation lists.
func integrationNotRunningMessage(missing []string) string {
	const prefix = "Declared integrations not present in the running instance: "
	const truncated = ", ..."
	buf := make([]byte, 0, maxIntegrationConditionMessageBytes)
	buf = append(buf, prefix...)
	wasTruncated := false
	for i, domain := range missing {
		separator := ""
		if i > 0 {
			separator = ", "
		}
		if len(buf)+len(separator)+len(domain) > maxIntegrationConditionMessageBytes {
			wasTruncated = true
			break
		}
		buf = append(buf, separator...)
		buf = append(buf, domain...)
	}
	if wasTruncated {
		if limit := maxIntegrationConditionMessageBytes - len(truncated); len(buf) > limit {
			buf = buf[:limit]
		}
		buf = append(buf, truncated...)
	}
	return string(buf)
}

// observeDeclaredIntegrations reads the generated configuration.yaml and, only
// when Home Assistant reports the running state, compares its top-level YAML
// domains with GET /api/config components. Any unavailable or uncertain state
// clears the stored observation so the metrics pipeline withholds all series
// instead of publishing a misleading zero.

// logIntegrationObservationError writes only classified fields for a failed HA
// call; workload-controlled response or error text is never forwarded.
func logIntegrationObservationError(log logr.Logger, err error) {
	log.V(1).Info("Home Assistant config API unavailable for integration observation",
		integrationObservationLogFields(err)...)
}

// integrationObservationLogFields classifies a failed HA call without copying
// workload-controlled error text into shared operator logs.
func integrationObservationLogFields(err error) []any {
	var apiErr *haclient.Error
	if errors.As(err, &apiErr) {
		return []any{"errorType", string(apiErr.Type), "statusCode", apiErr.StatusCode}
	}
	return []any{"errorType", fmt.Sprintf("%T", err)}
}

func (r *HomeAssistantReconciler) observeDeclaredIntegrations(
	ctx context.Context, ha *hav1.HomeAssistant,
) error {
	log := logf.FromContext(ctx)
	if ha.Spec.Bootstrap != nil && ha.Spec.Bootstrap.Enabled &&
		(ha.Status.Bootstrap == nil || !ha.Status.Bootstrap.Completed) {
		return nil
	}

	setUnavailable := func(reason, message string) error {
		return r.updateIntegrationObservation(ctx, ha, nil, metav1.ConditionUnknown, reason, message)
	}
	if !ha.Status.Ready {
		return setUnavailable(reasonIntegrationObservationUnavailable, "Home Assistant is not ready")
	}

	configMap := &corev1.ConfigMap{}
	configMapKey := types.NamespacedName{Name: ha.Name + generatedConfigmapSuffix, Namespace: ha.Namespace}
	if err := r.Get(ctx, configMapKey, configMap); err != nil {
		if !apierrors.IsNotFound(err) {
			log.V(1).Info("Cannot read generated configuration for integration observation", "error", err)
		}
		return setUnavailable(reasonIntegrationObservationUnavailable, "generated configuration.yaml is unavailable")
	}
	configurationYAML, ok := configMap.Data[configurationYamlKey]
	if !ok {
		return setUnavailable(reasonIntegrationObservationUnavailable, "generated configuration.yaml is unavailable")
	}
	declared, err := declaredIntegrationDomains(configurationYAML)
	if err != nil {
		log.V(1).Info("Cannot parse generated configuration for integration observation", "error", err)
		return setUnavailable(reasonIntegrationObservationUnavailable, "generated configuration.yaml cannot be parsed")
	}
	podKey := types.NamespacedName{Name: ha.Name + "-0", Namespace: ha.Namespace}
	pod := &corev1.Pod{}
	if err := r.Get(ctx, podKey, pod); err != nil {
		if !apierrors.IsNotFound(err) {
			log.V(1).Info("Cannot read serving Home Assistant pod for integration observation", "error", err)
		}
		return setUnavailable(reasonIntegrationObservationUnavailable, "serving Home Assistant pod is unavailable")
	}
	if pod.UID == "" || pod.DeletionTimestamp != nil {
		return setUnavailable(reasonIntegrationObservationUnavailable, "serving Home Assistant pod is unavailable")
	}
	podUID := pod.UID
	containerID, ok := homeAssistantContainerIdentity(pod)
	if !ok {
		return setUnavailable(reasonIntegrationObservationUnavailable, "serving Home Assistant container is unavailable")
	}

	token, err := getAPIToken(ctx, r.Client, ha)
	if err != nil {
		log.V(1).Info("API token unavailable for integration observation", "error", err)
		return setUnavailable(reasonTokenNotAvailable, "Home Assistant API token is not available")
	}
	haClient := newHAClientForHA(ha, r.NewHAClient).WithTimeout(integrationObservationTimeout)
	config, err := haClient.GetConfig(ctx, token)
	if err != nil {
		logIntegrationObservationError(log, err)
		return setUnavailable(reasonIntegrationObservationUnavailable, "Home Assistant config API is unavailable")
	}
	if !strings.EqualFold(config.State, "running") {
		return setUnavailable(reasonIntegrationObservationUnavailable, "Home Assistant is not running")
	}
	servingPod := &corev1.Pod{}
	if err := r.Get(ctx, podKey, servingPod); err != nil || servingPod.UID != podUID ||
		servingPod.DeletionTimestamp != nil {
		return setUnavailable(reasonIntegrationObservationUnavailable, "serving Home Assistant pod changed during observation")
	}
	servingContainerID, ok := homeAssistantContainerIdentity(servingPod)
	if !ok || servingContainerID != containerID {
		return setUnavailable(reasonIntegrationObservationUnavailable, "serving Home Assistant container changed during observation")
	}

	observation := buildIntegrationObservation(
		calculateConfigHash(configurationYAML), declared, config.Components, ha.Generation,
	)
	observation.PodUID = string(podUID)
	observation.ContainerID = containerID
	switch {
	case len(observation.Declared) == 0:
		return r.updateIntegrationObservation(ctx, ha, observation,
			metav1.ConditionTrue, reasonNoIntegrationsDeclared,
			"No top-level integrations are declared in configuration.yaml")
	case len(observation.Missing) == 0:
		return r.updateIntegrationObservation(ctx, ha, observation,
			metav1.ConditionTrue, reasonIntegrationsLoaded,
			fmt.Sprintf("All declared integrations are present in the running instance (%d)", len(observation.Declared)))
	default:
		return r.updateIntegrationObservation(ctx, ha, observation,
			metav1.ConditionFalse, reasonDeclaredIntegrationNotRunning,
			integrationNotRunningMessage(observation.Missing))
	}
}

// invalidateIntegrationObservationStatus clears stored evidence and marks the
// condition unknown before a pod replacement such as ban recovery.
func invalidateIntegrationObservationStatus(ha *hav1.HomeAssistant, message string) {
	ha.Status.IntegrationObservation = nil
	meta.SetStatusCondition(&ha.Status.Conditions, metav1.Condition{
		Type:               conditionTypeIntegrationsReady,
		Status:             metav1.ConditionUnknown,
		Reason:             reasonIntegrationObservationUnavailable,
		Message:            message,
		ObservedGeneration: ha.Generation,
	})
}

func (r *HomeAssistantReconciler) updateIntegrationObservation(
	ctx context.Context,
	ha *hav1.HomeAssistant,
	observation *hav1.IntegrationObservation,
	status metav1.ConditionStatus,
	reason, message string,
) error {
	evaluatedGeneration := ha.Generation
	return r.updateHAStatusWithRetry(ctx, ha, func(h *hav1.HomeAssistant) bool {
		if h.Generation != evaluatedGeneration {
			return false
		}
		changed := !equality.Semantic.DeepEqual(h.Status.IntegrationObservation, observation)
		if changed {
			h.Status.IntegrationObservation = observation
		}
		if meta.SetStatusCondition(&h.Status.Conditions, metav1.Condition{
			Type:               conditionTypeIntegrationsReady,
			Status:             status,
			Reason:             reason,
			Message:            message,
			ObservedGeneration: evaluatedGeneration,
		}) {
			changed = true
		}
		return changed
	})
}
