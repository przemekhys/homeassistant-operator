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
	"time"

	"gopkg.in/yaml.v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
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

// helperPendingRefsAnnotationKey holds references that are candidates for
// removal once the configuration that dropped them has actually been applied.
// Keeping them separate from the applied baseline means a failed delivery never
// authorizes deleting a registry entry.
const helperPendingRefsAnnotationKey = "ha.homeassistant.io/helper-pending-refs"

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

// maxHelperPackageDepth bounds recursive package resolution so a malformed or
// self-referential package cannot make extraction unbounded.
const maxHelperPackageDepth = 4

// extractHelperEntityRefs extracts the helper references defined by a
// configuration.yaml document. Inline YAML and inline homeassistant.packages are
// resolved; scopes loaded through an include are marked unresolved so their
// previous references are preserved instead of being classified as removed.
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

	extractHelperRefsFromRoot(root, &result, 0)
	return result
}

func extractHelperRefsFromRoot(
	root map[string]interface{},
	result *helperConfigExtraction,
	depth int,
) {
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
		if !addTemplateHelperRefs(section, result) {
			result.unresolvedScopes["template"] = true
		}
	}

	extractPackageHelperRefs(root, result, depth)
}

// extractPackageHelperRefs resolves inline homeassistant.packages entries. An
// unresolved package may define any helper scope, so every helper scope is
// marked unresolved and the previous baseline is preserved.
func extractPackageHelperRefs(
	root map[string]interface{},
	result *helperConfigExtraction,
	depth int,
) {
	haSection, ok := root["homeassistant"]
	if !ok || haSection == nil {
		return
	}
	haMap, ok := yamlStringMap(haSection)
	if !ok {
		markHelperScopesUnresolved(result)
		return
	}

	packages, ok := haMap["packages"]
	if !ok || packages == nil {
		return
	}
	packageMap, ok := yamlStringMap(packages)
	if !ok {
		markHelperScopesUnresolved(result)
		return
	}
	if depth >= maxHelperPackageDepth {
		markHelperScopesUnresolved(result)
		return
	}

	for _, rawPackage := range packageMap {
		if rawPackage == nil {
			continue
		}
		packageRoot, ok := yamlStringMap(rawPackage)
		if !ok {
			markHelperScopesUnresolved(result)
			continue
		}
		extractHelperRefsFromRoot(packageRoot, result, depth+1)
	}
}

func markHelperScopesUnresolved(result *helperConfigExtraction) {
	for domain := range helperYAMLPlatforms {
		result.unresolvedScopes[domain] = true
	}
	result.unresolvedScopes["template"] = true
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
		blockPrefix := ""
		if rawPrefix, exists := block["unique_id"]; exists && rawPrefix != nil {
			prefix, ok := rawPrefix.(string)
			if !ok {
				return false
			}
			blockPrefix = prefix
		}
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
				rawUniqueID, exists := entity["unique_id"]
				if !exists || rawUniqueID == nil {
					continue
				}
				uniqueID, ok := rawUniqueID.(string)
				if !ok {
					return false
				}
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
	return helperEntityRefsFromAnnotationKey(annotations, helperEntityRefsAnnotationKey)
}

func helperEntityRefsFromAnnotationKey(
	annotations map[string]string,
	key string,
) (map[helperEntityRef]struct{}, bool) {
	raw, ok := annotations[key]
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

// maxHelperRefsPerAnnotation is a secondary count bound; the serialized-byte
// budget below is what actually protects the Kubernetes annotation limit.
const maxHelperRefsPerAnnotation = 1024

const (
	maxCRAnnotationsBytes  = 256 * 1024
	helperAnnotationMargin = 8 * 1024
)

func helperEntityRefsJSON(refs map[helperEntityRef]struct{}) string {
	value, _ := helperEntityRefsJSONWithBudgetComplete(refs, maxCRAnnotationsBytes)
	return value
}

func helperEntityRefsJSONWithBudgetComplete(
	refs map[helperEntityRef]struct{},
	budget int,
) (string, bool) {
	ordered := sortedHelperRefs(refs)
	complete := true
	if len(ordered) > maxHelperRefsPerAnnotation {
		ordered = ordered[:maxHelperRefsPerAnnotation]
		complete = false
	}
	if len(ordered) == 0 {
		return "[]", complete
	}
	if budget <= len("[]") {
		return "[]", false
	}

	low, high := 0, len(ordered)
	for low < high {
		mid := (low + high + 1) / 2
		encoded, err := json.Marshal(ordered[:mid])
		if err != nil || len(encoded) > budget {
			high = mid - 1
			continue
		}
		low = mid
	}
	if low < len(ordered) {
		complete = false
	}
	encoded, err := json.Marshal(ordered[:low])
	if err != nil || len(encoded) > budget {
		return "[]", false
	}
	return string(encoded), complete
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

// errHelperPruneWaiting means the configuration that drops a helper has not
// been applied yet. Deletion stays deferred until a later confirmed apply.
var errHelperPruneWaiting = errors.New("helper prune waiting for apply")

// errHelperConfigGenerationChanged means a concurrent spec update advanced the
// resource generation while the helper baseline was being patched.
var errHelperConfigGenerationChanged = errors.New("configuration generation changed during helper registry update")

// errHelperRefsAnnotationIncomplete means the annotation budget could not store
// every reference. The previous annotation is kept intact so overflow history
// remains durable and the caller can retry or surface the problem.
var errHelperRefsAnnotationIncomplete = errors.New("helper reference annotation cannot persist every reference")

// helperPruneRemovalBudget bounds one pruning pass as a whole. Individual
// removals inherit this deadline instead of each starting a fresh client
// timeout, so a large orphan set cannot occupy the reconcile indefinitely.
const helperPruneRemovalBudget = 30 * time.Second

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
	case errors.Is(pruneErr, errHelperPruneWaiting):
		condition.Status = metav1.ConditionFalse
		condition.Reason = reasonHelperPruneWaiting
		condition.Message = "Waiting for Home Assistant to apply the configuration before pruning helpers"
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

// helperRegistryPlan is the decision made before the ConfigMap is replaced.
// Pending references are persisted separately from the applied baseline so a
// failed delivery cannot authorize deletion.
type helperRegistryPlan struct {
	previous  map[helperEntityRef]struct{}
	current   map[helperEntityRef]struct{}
	preserved map[helperEntityRef]struct{}
	removed   map[helperEntityRef]struct{}
	pending   map[helperEntityRef]struct{}
}

// prepareHelperRegistry stages removal candidates before the new configuration
// overwrites the old one. The applied baseline is not advanced here: only a
// confirmed reload/apply moves it forward.
func (r *HomeAssistantConfigurationReconciler) prepareHelperRegistry(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	canonicalContent, oldConfig string,
) (*helperRegistryPlan, error) {
	previous, hasApplied := helperEntityRefsFromAnnotationKey(
		config.Annotations, helperEntityRefsAnnotationKey,
	)
	if !hasApplied {
		previous = extractHelperEntityRefs(oldConfig).refs
	}
	pending, _ := helperEntityRefsFromAnnotationKey(
		config.Annotations, helperPendingRefsAnnotationKey,
	)

	currentExtraction := extractHelperEntityRefs(canonicalContent)
	current := currentExtraction.refs
	preserved := currentExtraction.preservedRefs(previous)

	removed := differenceHelperRefs(previous, current)
	for ref := range preserved {
		delete(removed, ref)
	}
	pending = unionHelperRefs(pending, removed)

	plan := &helperRegistryPlan{
		previous:  previous,
		current:   current,
		preserved: preserved,
		removed:   removed,
		pending:   pending,
	}

	// Persist staged candidates before the ConfigMap loses the previous YAML.
	// A later failure leaves them available for the next reconcile.
	if len(removed) > 0 {
		if err := r.setHelperRefsAnnotation(
			ctx, config, helperPendingRefsAnnotationKey, pending,
		); err != nil {
			return nil, err
		}
	}

	return plan, nil
}

// finalizeHelperRegistry prunes staged references once the configuration has
// been applied. A skipped reload or a requested rollout leaves the applied
// baseline and pending references untouched.
func (r *HomeAssistantConfigurationReconciler) finalizeHelperRegistry(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	ha *hav1.HomeAssistant,
	plan *helperRegistryPlan,
	applied bool,
) error {
	if plan == nil {
		return nil
	}
	if !applied {
		if len(plan.pending) > 0 {
			return errHelperPruneWaiting
		}
		return nil
	}

	refreshed, err := r.refreshedHelperExtraction(ctx, config)
	if err != nil {
		return err
	}

	keepApplied := unionHelperRefs(plan.current, plan.preserved)
	retained := make(map[helperEntityRef]struct{})
	candidates := make(map[helperEntityRef]struct{})
	for ref := range plan.pending {
		if refreshed.unresolved(ref) {
			retained[ref] = struct{}{}
			continue
		}
		if _, still := refreshed.refs[ref]; still {
			// The refreshed spec re-added the helper. Do not delete it now,
			// but keep it pending so removing it again can retry cleanup.
			retained[ref] = struct{}{}
			continue
		}
		candidates[ref] = struct{}{}
	}
	keepApplied = unionHelperRefs(keepApplied, retained)

	if !helperPruneEnabled(config) {
		if err := r.setHelperRefsAnnotation(
			ctx, config, helperPendingRefsAnnotationKey, unionHelperRefs(candidates, retained),
		); err != nil {
			return err
		}
		return r.setHelperRefsAnnotation(
			ctx, config, helperEntityRefsAnnotationKey, keepApplied,
		)
	}

	if len(candidates) == 0 {
		if err := r.setHelperRefsAnnotation(
			ctx, config, helperPendingRefsAnnotationKey, retained,
		); err != nil {
			return err
		}
		return r.setHelperRefsAnnotation(
			ctx, config, helperEntityRefsAnnotationKey, keepApplied,
		)
	}

	token, err := getAPIToken(ctx, r.Client, ha)
	if err != nil {
		return fmt.Errorf("helper prune requires an API token: %w", err)
	}

	remaining, pruneErr := r.removeHelperRegistryEntries(ctx, ha, token, candidates)
	if pruneErr != nil {
		// Pending references were persisted before the ConfigMap was replaced.
		return pruneErr
	}

	newPending := unionHelperRefs(retained, remaining)
	if err := r.setHelperRefsAnnotation(
		ctx, config, helperPendingRefsAnnotationKey, newPending,
	); err != nil {
		return err
	}
	if err := r.setHelperRefsAnnotation(
		ctx, config, helperEntityRefsAnnotationKey, keepApplied,
	); err != nil {
		return err
	}
	if len(remaining) > 0 {
		return errHelperPrunePending
	}
	return nil
}

func (r *HomeAssistantConfigurationReconciler) refreshedHelperExtraction(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
) (helperConfigExtraction, error) {
	latest := &hav1.HomeAssistantConfiguration{}
	err := r.Get(
		ctx,
		types.NamespacedName{Name: config.Name, Namespace: config.Namespace},
		latest,
	)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// The resource disappeared mid-reconcile: do not treat that as
			// evidence that any helper was removed.
			return helperConfigExtraction{allUnresolved: true}, nil
		}
		return helperConfigExtraction{}, err
	}
	return extractHelperEntityRefs(latest.Spec.Configuration), nil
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
	var transientErr error
	var lastErr error
	removeCtx, cancel := context.WithTimeout(ctx, helperPruneRemovalBudget)
	defer cancel()

	for _, ref := range sortedHelperRefs(removed) {
		if !helperRegistryEntrySupported(ref.Platform) {
			continue
		}
		if removeCtx.Err() != nil {
			// Budget exhausted: retain anything not attempted for a later pass.
			remaining[ref] = struct{}{}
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
			if removeCtx.Err() != nil {
				remaining[ref] = struct{}{}
				continue
			}

			if err := haClient.RemoveEntityRegistryEntry(removeCtx, token, entry.EntityID); err != nil {
				log.Error(err, "Failed to remove helper entity registry entry",
					"entityID", entry.EntityID, "platform", entry.Platform)
				remaining[ref] = struct{}{}
				lastErr = err
				if !errors.Is(err, haclient.ErrEntityRegistryUnsupported) {
					transientErr = err
				}
				continue
			}
			log.Info("Removed orphaned helper entity registry entry",
				"entityID", entry.EntityID, "platform", entry.Platform)
		}
	}

	if transientErr != nil {
		return remaining, fmt.Errorf("failed to remove orphaned helper registry entries: %w", transientErr)
	}
	if lastErr != nil {
		return remaining, fmt.Errorf("failed to remove orphaned helper registry entries: %w", lastErr)
	}
	return remaining, nil
}

func sortedHelperRefs(refs map[helperEntityRef]struct{}) []helperEntityRef {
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
	return ordered
}

func (r *HomeAssistantConfigurationReconciler) setHelperRefsAnnotation(
	ctx context.Context,
	config *hav1.HomeAssistantConfiguration,
	annotationKey string,
	refs map[helperEntityRef]struct{},
) error {
	desired, complete := helperRefsAnnotationValue(config, annotationKey, refs)
	if !complete {
		return fmt.Errorf("%w: %s", errHelperRefsAnnotationIncomplete, annotationKey)
	}
	if current, ok := config.Annotations[annotationKey]; ok && current == desired {
		return nil
	}

	// Patch a metadata-only object. Patching config directly would replace the
	// object with the server response and could overwrite reload status computed
	// locally in this reconcile.
	patchTarget := &hav1.HomeAssistantConfiguration{
		ObjectMeta: *config.ObjectMeta.DeepCopy(),
	}
	base := patchTarget.DeepCopy()
	if patchTarget.Annotations == nil {
		patchTarget.Annotations = make(map[string]string)
	}
	patchTarget.Annotations[annotationKey] = desired
	if err := r.Patch(ctx, patchTarget, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("failed to record helper entity references: %w", err)
	}
	if patchTarget.Generation != config.Generation {
		// A concurrent spec update landed while patching. Do not adopt the newer
		// generation or let this reconcile save the older Configuration hash.
		return errHelperConfigGenerationChanged
	}
	config.ObjectMeta = *patchTarget.ObjectMeta.DeepCopy()
	return nil
}

// helperRefsAnnotationValue keeps both helper annotations within the
// Kubernetes total-annotation budget, leaving room for pre-existing metadata.
// It reports false when every reference cannot be persisted; the caller must
// keep the previous annotation instead of replacing it with a truncated value.
func helperRefsAnnotationValue(
	config *hav1.HomeAssistantConfiguration,
	annotationKey string,
	refs map[helperEntityRef]struct{},
) (string, bool) {
	used := 0
	for key, value := range config.Annotations {
		if key == annotationKey {
			continue
		}
		used += len(key) + len(value)
	}
	available := maxCRAnnotationsBytes - helperAnnotationMargin - used
	budget := (available - len(annotationKey)) / 2
	if budget < len("[]") {
		return "", false
	}
	value, complete := helperEntityRefsJSONWithBudgetComplete(refs, budget)
	if !complete {
		return "", false
	}
	if len(annotationKey)+len(value) > available {
		return "", false
	}
	return value, true
}
