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
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

// helperEntityRefsAnnotationKey records the helper entity references that the
// operator has observed in the applied configuration. It is the durable baseline
// for pruning registry entries after a helper definition is removed, even when
// the controller restarts between applying the ConfigMap and talking to HA.
const helperEntityRefsAnnotationKey = "ha.homeassistant.io/helper-entity-refs"

// helperEntityRef identifies a registry entry by the triple Home Assistant uses
// to bind a registry entry to its YAML definition. Input helpers use their config
// key as unique_id; template entities use their (possibly block-prefixed)
// unique_id. The entity domain is part of the key because two template domains
// may legitimately share a platform and unique_id.
type helperEntityRef struct {
	Domain   string `json:"domain,omitempty"`
	Platform string `json:"platform"`
	UniqueID string `json:"unique_id"`
}

// helperConfigExtraction separates references that are confirmed by the YAML
// from scopes the operator cannot resolve, such as an !include. Previous
// references in unresolved scopes must survive: an include may still define
// them, so treating them as removed would delete a live registry entry.
type helperConfigExtraction struct {
	refs             map[helperEntityRef]struct{}
	unresolvedScopes map[string]bool
	allUnresolved    bool
}

func (e helperConfigExtraction) unresolved(ref helperEntityRef) bool {
	if e.allUnresolved {
		return true
	}
	if ref.Platform == "template" {
		return e.unresolvedScopes["template"]
	}
	return e.unresolvedScopes[ref.Platform]
}

func (e helperConfigExtraction) preservedRefs(
	previous map[helperEntityRef]struct{},
) map[helperEntityRef]struct{} {
	preserved := make(map[helperEntityRef]struct{})
	for ref := range previous {
		if e.unresolved(ref) {
			preserved[ref] = struct{}{}
		}
	}
	return preserved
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

// extractHelperEntityRefs extracts the helper references defined by a
// configuration.yaml document. It only understands inline YAML; scopes loaded
// through !include are marked unresolved so their previous references are
// preserved instead of being classified as removed.
func extractHelperEntityRefs(configYAML string) helperConfigExtraction {
	result := helperConfigExtraction{
		refs:             make(map[helperEntityRef]struct{}),
		unresolvedScopes: make(map[string]bool),
	}
	if strings.TrimSpace(configYAML) == "" {
		return result
	}

	var root map[string]interface{}
	if err := yaml.Unmarshal([]byte(configYAML), &root); err != nil {
		// A document that cannot be parsed is not evidence that helpers were
		// removed. Preserve the whole previous baseline.
		result.allUnresolved = true
		return result
	}

	for domain := range helperYAMLPlatforms {
		section, ok := root[domain]
		if !ok {
			continue
		}
		if section == nil {
			// A bare section is a confirmed empty scope.
			continue
		}
		helpers, ok := yamlStringMap(section)
		if !ok {
			result.unresolvedScopes[domain] = true
			continue
		}
		for id := range helpers {
			if id == "" {
				continue
			}
			result.refs[helperEntityRef{Domain: domain, Platform: domain, UniqueID: id}] = struct{}{}
		}
	}

	if section, ok := root["template"]; ok && section != nil {
		if !addTemplateHelperRefs(section, &result) {
			result.unresolvedScopes["template"] = true
		}
	}

	return result
}

// addTemplateHelperRefs walks modern template YAML blocks and records the
// registry unique IDs Home Assistant derives for each entity. A block-level
// unique_id prefixes every entity-level unique_id, matching the upstream
// template integration behaviour. Entities without a unique_id are not put in
// the entity registry and therefore need no cleanup. It returns false when the
// section cannot be fully interpreted, which makes the template scope unresolved.
func addTemplateHelperRefs(section interface{}, result *helperConfigExtraction) bool {
	blocks, ok := yamlList(section)
	if !ok {
		return false
	}

	for _, rawBlock := range blocks {
		block, ok := yamlStringMap(rawBlock)
		if !ok {
			return false
		}
		blockPrefix, _ := block["unique_id"].(string)
		recognized := false

		for domain := range templatePlatformDomains {
			rawEntities, ok := block[domain]
			if !ok {
				continue
			}
			recognized = true
			entities, ok := yamlList(rawEntities)
			if !ok {
				return false
			}
			for _, rawEntity := range entities {
				entity, ok := yamlStringMap(rawEntity)
				if !ok {
					return false
				}
				uniqueID, _ := entity["unique_id"].(string)
				if uniqueID == "" {
					continue
				}
				if blockPrefix != "" {
					uniqueID = blockPrefix + "-" + uniqueID
				}
				result.refs[helperEntityRef{
					Domain:   domain,
					Platform: "template",
					UniqueID: uniqueID,
				}] = struct{}{}
			}
		}
		if !recognized {
			return false
		}
	}
	return true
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
		if ordered[i].Domain != ordered[j].Domain {
			return ordered[i].Domain < ordered[j].Domain
		}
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

// errHelperPrunePending means some references were retained because their
// entities are still live (or have no recorded state yet). The controller
// schedules another reconcile instead of forgetting them.
var errHelperPrunePending = errors.New("helper prune pending")

// helperPruneRetryable reports whether a helper-registry failure can be retried.
// An unsupported entity registry API is a capability limitation, not a transient
// error, so it must not produce an endless 30-second requeue.
func helperPruneRetryable(err error) bool {
	return !errors.Is(err, haclient.ErrEntityRegistryUnsupported)
}

// helperRegistryEntrySupported keeps the prune scope limited to helper
// platforms even if the durable annotation is edited or corrupted.
func helperRegistryEntrySupported(platform string) bool {
	return helperYAMLPlatforms[platform] || platform == "template"
}

// helperRefMatchesEntry compares a reference with a registry entry. Domain is
// derived from entity_id because Home Assistant's registry list does not expose
// the domain separately.
func helperRefMatchesEntry(ref helperEntityRef, entry haclient.EntityRegistryEntry) bool {
	if entry.Platform != ref.Platform || entry.UniqueID != ref.UniqueID {
		return false
	}
	if ref.Domain == "" {
		return true
	}
	return entityIDDomain(entry.EntityID) == ref.Domain
}

func entityIDDomain(entityID string) string {
	if index := strings.IndexByte(entityID, '.'); index > 0 {
		return entityID[:index]
	}
	return ""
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
	switch {
	case errors.Is(pruneErr, haclient.ErrEntityRegistryUnsupported):
		condition.Status = metav1.ConditionFalse
		condition.Reason = reasonHelperPruneUnsupported
		condition.Message = "Home Assistant does not expose the entity registry API; pending references are retained"
	case errors.Is(pruneErr, errHelperPrunePending):
		condition.Status = metav1.ConditionFalse
		condition.Reason = reasonHelperPrunePending
		condition.Message = "Orphaned helper entities are still live; the operator will retry"
	case pruneErr != nil:
		condition.Status = metav1.ConditionFalse
		condition.Reason = reasonHelperPruneFailed
		condition.Message = "Failed to prune orphaned helper entities; the operator will retry"
	}
	meta.SetStatusCondition(&config.Status.Conditions, condition)
}

// helperRegistryPlan is the durable decision made before the ConfigMap is
// replaced. Prepare persists the union of previous and current references first,
// so a failed reload, missing token or failed removal cannot lose the evidence
// needed to retry.
type helperRegistryPlan struct {
	previous  map[helperEntityRef]struct{}
	current   map[helperEntityRef]struct{}
	preserved map[helperEntityRef]struct{}
	removed   map[helperEntityRef]struct{}
}

// prepareHelperRegistry records the baseline before the new configuration
// overwrites the old one. References in unresolved scopes are kept out of the
// removal set.
func (r *HomeAssistantConfigurationReconciler) prepareHelperRegistry(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	canonicalContent, oldConfig string,
) (*helperRegistryPlan, error) {
	previous, hasAnnotation := helperEntityRefsFromAnnotation(config.Annotations)
	if !hasAnnotation {
		previous = extractHelperEntityRefs(oldConfig).refs
	}

	currentExtraction := extractHelperEntityRefs(canonicalContent)
	current := currentExtraction.refs
	preserved := currentExtraction.preservedRefs(previous)

	removed := differenceHelperRefs(previous, current)
	for ref := range preserved {
		delete(removed, ref)
	}

	plan := &helperRegistryPlan{
		previous:  previous,
		current:   current,
		preserved: preserved,
		removed:   removed,
	}

	// Persist the union before the ConfigMap loses the previous YAML. On any
	// later failure the annotation still contains the references to remove.
	if len(differenceHelperRefs(previous, current)) > 0 {
		if err := r.setHelperEntityRefsAnnotation(
			ctx, config, unionHelperRefs(previous, current),
		); err != nil {
			return nil, err
		}
	}

	return plan, nil
}

// finalizeHelperRegistry removes the planned references and resolves the
// durable baseline. When a helper remains live it is kept in the baseline and
// errHelperPrunePending tells the controller to reconcile again later.
func (r *HomeAssistantConfigurationReconciler) finalizeHelperRegistry(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	ha *hav1.HomeAssistant,
	plan *helperRegistryPlan,
) error {
	if plan == nil {
		return nil
	}

	if !helperPruneEnabled(config) {
		return r.setHelperEntityRefsAnnotation(
			ctx, config, unionHelperRefs(plan.previous, plan.current),
		)
	}

	keep := unionHelperRefs(plan.current, plan.preserved)
	if len(plan.removed) == 0 {
		return r.setHelperEntityRefsAnnotation(ctx, config, keep)
	}

	token, err := getAPIToken(ctx, r.Client, ha)
	if err != nil {
		// The union was persisted by prepareHelperRegistry.
		return fmt.Errorf("helper prune requires an API token: %w", err)
	}

	remaining, pruneErr := r.removeHelperRegistryEntries(ctx, ha, token, plan.removed)
	keep = unionHelperRefs(keep, remaining)
	if pruneErr != nil {
		// Keep the union persisted by prepareHelperRegistry so the next
		// reconcile detects the same references.
		return pruneErr
	}
	if err := r.setHelperEntityRefsAnnotation(ctx, config, keep); err != nil {
		return err
	}
	if len(remaining) > 0 {
		return errHelperPrunePending
	}
	return nil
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
			if !helperRefMatchesEntry(ref, entry) {
				continue
			}
			// Config-entry-backed entities belong to an integration or a UI
			// helper, not to this YAML-defined helper.
			if entry.ConfigEntryID != "" {
				continue
			}
			state, found := stateByEntityID[entry.EntityID]
			if !found || (state != "unavailable" && state != "unknown") {
				// Without a present unavailable/unknown state there is no
				// evidence that the definition is gone. Retain the reference
				// so a later reconcile can check it again.
				log.V(1).Info("Keeping helper registry entry until its state confirms removal",
					"entityID", entry.EntityID, "platform", entry.Platform, "state", state, "stateFound", found)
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
	return nil
}
