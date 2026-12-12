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
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

// helperEntityRefsAnnotationKey records the helper entity references that the
// operator has observed in the applied configuration. It is the durable baseline
// for pruning registry entries after a helper definition is removed, even when
// the controller restarts between applying the ConfigMap and talking to HA.
const helperEntityRefsAnnotationKey = "ha.homeassistant.io/helper-entity-refs"

// helperEntityRef identifies a registry entry by the pair Home Assistant uses to
// bind a registry entry to its YAML definition. Input helpers use their config
// key as unique_id; template entities use their (possibly block-prefixed)
// unique_id. Matching on both fields keeps the scope tight.
type helperEntityRef struct {
	Platform string `json:"platform"`
	UniqueID string `json:"unique_id"`
}

// helperYAMLPlatforms lists the domains whose YAML-defined entities are helpers
// owned by the configuration. Integration entities never use these platforms.
var helperYAMLPlatforms = map[string]bool{
	"input_boolean":  true,
	"input_number":   true,
	"input_text":     true,
	"input_select":   true,
	"input_datetime": true,
	"input_button":   true,
	"timer":          true,
	"counter":        true,
}

// templatePlatformDomains lists the entity domains supported under a template:
// block. Used to walk modern template YAML definitions.
var templatePlatformDomains = map[string]bool{
	"alarm_control_panel": true,
	"binary_sensor":       true,
	"button":              true,
	"cover":               true,
	"event":               true,
	"fan":                 true,
	"image":               true,
	"light":               true,
	"lock":                true,
	"number":              true,
	"select":              true,
	"sensor":              true,
	"switch":              true,
	"update":              true,
	"vacuum":              true,
	"weather":             true,
}

// helperEntityRefsFromYAML extracts the helper references defined by a
// configuration.yaml document. It only understands inline YAML; helper files
// loaded through !include are deliberately left alone because their contents
// cannot be resolved with certainty here.
func helperEntityRefsFromYAML(configYAML string) map[helperEntityRef]struct{} {
	refs := make(map[helperEntityRef]struct{})
	if strings.TrimSpace(configYAML) == "" {
		return refs
	}

	var root map[string]interface{}
	if err := yaml.Unmarshal([]byte(configYAML), &root); err != nil {
		return refs
	}

	for domain := range helperYAMLPlatforms {
		section, ok := root[domain]
		if !ok {
			continue
		}
		helpers, ok := yamlStringMap(section)
		if !ok {
			continue
		}
		for id := range helpers {
			if id == "" {
				continue
			}
			refs[helperEntityRef{Platform: domain, UniqueID: id}] = struct{}{}
		}
	}

	if section, ok := root["template"]; ok {
		addTemplateHelperRefs(section, refs)
	}

	return refs
}

// addTemplateHelperRefs walks modern template YAML blocks and records the
// registry unique IDs Home Assistant derives for each entity. A block-level
// unique_id prefixes every entity-level unique_id, matching the upstream
// template integration behaviour. Entities without a unique_id are not put in
// the entity registry and therefore need no cleanup.
func addTemplateHelperRefs(section interface{}, refs map[helperEntityRef]struct{}) {
	blocks, ok := yamlList(section)
	if !ok {
		return
	}

	for _, rawBlock := range blocks {
		block, ok := yamlStringMap(rawBlock)
		if !ok {
			continue
		}
		blockPrefix, _ := block["unique_id"].(string)

		for domain := range templatePlatformDomains {
			rawEntities, ok := block[domain]
			if !ok {
				continue
			}
			entities, ok := yamlList(rawEntities)
			if !ok {
				continue
			}
			for _, rawEntity := range entities {
				entity, ok := yamlStringMap(rawEntity)
				if !ok {
					continue
				}
				uniqueID, _ := entity["unique_id"].(string)
				if uniqueID == "" {
					continue
				}
				if blockPrefix != "" {
					uniqueID = blockPrefix + "-" + uniqueID
				}
				refs[helperEntityRef{Platform: "template", UniqueID: uniqueID}] = struct{}{}
			}
		}
	}
}

// yamlStringMap normalises the map representations produced by yaml.v3.
func yamlStringMap(value interface{}) (map[string]interface{}, bool) {
	switch typed := value.(type) {
	case map[string]interface{}:
		return typed, true
	case map[interface{}]interface{}:
		out := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			stringKey, ok := key.(string)
			if !ok {
				return nil, false
			}
			out[stringKey] = item
		}
		return out, true
	default:
		return nil, false
	}
}

// yamlList accepts either a YAML sequence or a single mapping (the latter is
// used by some legacy-style template definitions).
func yamlList(value interface{}) ([]interface{}, bool) {
	if items, ok := value.([]interface{}); ok {
		return items, true
	}
	if _, ok := yamlStringMap(value); ok {
		return []interface{}{value}, true
	}
	return nil, false
}

// helperEntityRefsFromAnnotation parses the durable baseline recorded on the
// HomeAssistantConfiguration. A missing or malformed annotation is reported as
// absent so the caller can fall back to the previously applied ConfigMap.
func helperEntityRefsFromAnnotation(
	annotations map[string]string,
) (map[helperEntityRef]struct{}, bool) {
	raw, ok := annotations[helperEntityRefsAnnotationKey]
	if !ok {
		return nil, false
	}
	var refs []helperEntityRef
	if err := json.Unmarshal([]byte(raw), &refs); err != nil {
		return nil, false
	}
	out := make(map[helperEntityRef]struct{}, len(refs))
	for _, ref := range refs {
		if ref.Platform == "" || ref.UniqueID == "" {
			continue
		}
		out[ref] = struct{}{}
	}
	return out, true
}

func helperEntityRefsJSON(refs map[helperEntityRef]struct{}) string {
	ordered := make([]helperEntityRef, 0, len(refs))
	for ref := range refs {
		ordered = append(ordered, ref)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Platform == ordered[j].Platform {
			return ordered[i].UniqueID < ordered[j].UniqueID
		}
		return ordered[i].Platform < ordered[j].Platform
	})
	encoded, err := json.Marshal(ordered)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

func differenceHelperRefs(
	left, right map[helperEntityRef]struct{},
) map[helperEntityRef]struct{} {
	out := make(map[helperEntityRef]struct{})
	for ref := range left {
		if _, found := right[ref]; !found {
			out[ref] = struct{}{}
		}
	}
	return out
}

func unionHelperRefs(
	left, right map[helperEntityRef]struct{},
) map[helperEntityRef]struct{} {
	out := make(map[helperEntityRef]struct{}, len(left)+len(right))
	for ref := range left {
		out[ref] = struct{}{}
	}
	for ref := range right {
		out[ref] = struct{}{}
	}
	return out
}

func helperPruneEnabled(config *hav1.HomeAssistantConfiguration) bool {
	return config.Spec.PruneOrphanedHelpers != nil && *config.Spec.PruneOrphanedHelpers
}

// helperRegistryEntrySupported keeps the prune scope limited to helper
// platforms even if the durable annotation is edited or corrupted.
func helperRegistryEntrySupported(platform string) bool {
	return helperYAMLPlatforms[platform] || platform == "template"
}

// setHelperPruneCondition surfaces the outcome of the auxiliary registry
// cleanup without making it a precondition for the configuration itself.
func setHelperPruneCondition(config *hav1.HomeAssistantConfiguration, pruneErr error) {
	if !helperPruneEnabled(config) {
		meta.RemoveStatusCondition(&config.Status.Conditions, conditionHelperPruneReady)
		return
	}

	condition := metav1.Condition{
		Type:               conditionHelperPruneReady,
		Status:             metav1.ConditionTrue,
		Reason:             reasonHelperPruneComplete,
		Message:            "Helper entity registry is in sync with the configuration",
		ObservedGeneration: config.Generation,
	}
	if pruneErr != nil {
		condition.Status = metav1.ConditionFalse
		condition.Reason = reasonHelperPruneFailed
		condition.Message = "Failed to prune orphaned helper entities; the operator will retry"
	}
	meta.SetStatusCondition(&config.Status.Conditions, condition)
}

// reconcileHelperRegistry records the helper references defined by the applied
// configuration and, when explicitly opted in, removes registry entries for
// helpers that no longer have a YAML definition.
//
// The baseline comes from the annotation when present; otherwise the previous
// ConfigMap content is used so an operator upgrade starts from the configuration
// that Home Assistant was actually running. A prune failure leaves the baseline
// untouched, so the next reconcile retries the removal.
//
// It returns nil when no HA call is needed. A returned error means the baseline
// or registry could not be reconciled and the caller should retry.
func (r *HomeAssistantConfigurationReconciler) reconcileHelperRegistry(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	ha *hav1.HomeAssistant,
	canonicalContent, oldConfig string,
) error {
	log := logf.FromContext(ctx)

	current := helperEntityRefsFromYAML(canonicalContent)
	previous, hasAnnotation := helperEntityRefsFromAnnotation(config.Annotations)
	if !hasAnnotation {
		previous = helperEntityRefsFromYAML(oldConfig)
	}

	// Without the opt-in, keep tracking every helper ever observed so enabling
	// the feature later can still clean entries removed while it was disabled.
	keep := unionHelperRefs(previous, current)

	if helperPruneEnabled(config) {
		removed := differenceHelperRefs(previous, current)
		if len(removed) > 0 {
			token, err := getAPIToken(ctx, r.Client, ha)
			if err != nil {
				return fmt.Errorf("helper prune requires an API token: %w", err)
			}

			remaining, pruneErr := r.removeHelperRegistryEntries(ctx, ha, token, removed)
			keep = unionHelperRefs(current, remaining)
			if pruneErr != nil {
				return pruneErr
			}
		}
	}

	return r.setHelperEntityRefsAnnotation(ctx, config, keep, log.V(1).Info)
}

// removeHelperRegistryEntries removes matching registry entries whose entities
// are no longer available. Entries that still report a live state are kept in
// the returned set so a later reconcile can retry after Home Assistant reloads.
func (r *HomeAssistantConfigurationReconciler) removeHelperRegistryEntries(
	ctx context.Context,
	ha *hav1.HomeAssistant,
	token string,
	removed map[helperEntityRef]struct{},
) (map[helperEntityRef]struct{}, error) {
	log := logf.FromContext(ctx)
	haClient := r.haClientFor(ha)

	entries, err := haClient.ListEntityRegistry(ctx, token)
	if err != nil {
		return removed, fmt.Errorf("failed to list entity registry: %w", err)
	}
	states, err := haClient.ListStates(ctx, token)
	if err != nil {
		return removed, fmt.Errorf("failed to list entity states: %w", err)
	}
	stateByEntityID := make(map[string]string, len(states))
	for _, state := range states {
		stateByEntityID[state.EntityID] = state.State
	}

	remaining := make(map[helperEntityRef]struct{})
	var lastErr error
	for ref := range removed {
		if !helperRegistryEntrySupported(ref.Platform) {
			continue
		}
		for _, entry := range entries {
			if entry.Platform != ref.Platform || entry.UniqueID != ref.UniqueID {
				continue
			}
			// Config-entry-backed entities belong to an integration or a UI
			// helper, not to this YAML-defined helper.
			if entry.ConfigEntryID != "" {
				continue
			}
			if state, found := stateByEntityID[entry.EntityID]; found &&
				state != "unavailable" && state != "unknown" {
				log.V(1).Info("Keeping helper registry entry because the entity is still live",
					"entityID", entry.EntityID, "platform", entry.Platform, "state", state)
				remaining[ref] = struct{}{}
				continue
			}

			if err := haClient.RemoveEntityRegistryEntry(ctx, token, entry.EntityID); err != nil {
				log.Error(err, "Failed to remove helper entity registry entry",
					"entityID", entry.EntityID, "platform", entry.Platform)
				remaining[ref] = struct{}{}
				lastErr = err
				continue
			}
			log.Info("Removed orphaned helper entity registry entry",
				"entityID", entry.EntityID, "platform", entry.Platform)
		}
	}

	if lastErr != nil {
		return remaining, fmt.Errorf("failed to remove orphaned helper registry entries: %w", lastErr)
	}
	return remaining, nil
}

func (r *HomeAssistantConfigurationReconciler) setHelperEntityRefsAnnotation(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	refs map[helperEntityRef]struct{},
	logInfo func(string, ...interface{}),
) error {
	desired := helperEntityRefsJSON(refs)
	if current, ok := config.Annotations[helperEntityRefsAnnotationKey]; ok && current == desired {
		return nil
	}

	base := config.DeepCopy()
	if config.Annotations == nil {
		config.Annotations = make(map[string]string)
	}
	config.Annotations[helperEntityRefsAnnotationKey] = desired
	if err := r.Patch(ctx, config, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("failed to record helper entity references: %w", err)
	}
	if logInfo != nil {
		logInfo("Recorded helper entity references", "refs", desired)
	}
	return nil
}
