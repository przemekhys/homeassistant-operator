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
	"crypto/sha256"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// configReloadAction is one Home Assistant service call required to apply a
// configuration.yaml change without restarting the pod.
type configReloadAction struct {
	// Section is the top-level configuration key that requested the action.
	Section string
	// Service is the Home Assistant service in "<domain>.<service>" form.
	Service string
}

// configReloadPlan is the outcome of diffing the previous and the new
// configuration.yaml. Restart is mutually exclusive with Actions.
type configReloadPlan struct {
	Restart bool
	Reason  string
	Actions []configReloadAction
}

// sectionReloadServices maps a top-level configuration.yaml section to the
// Home Assistant service that applies changes to it at runtime. Sections not
// listed here (including new or removed integrations) cannot be applied
// without a restart, so the safe default stays a pod restart.
//
// "template" and "group" use homeassistant.reload_all: it reloads every domain
// that supports a reload action, including an already-loaded template or group
// integration, and also reloads the core configuration. Adding either section
// for the first time still requires a restart because the integration has not
// registered its reload service yet. Logger has no runtime reload service, so
// it is deliberately absent and changes restart the pod.
var sectionReloadServices = map[string]string{
	"automation":     "automation.reload",
	"script":         "script.reload",
	"scene":          "scene.reload",
	"group":          "homeassistant.reload_all",
	"template":       "homeassistant.reload_all",
	"input_boolean":  "input_boolean.reload",
	"input_button":   "input_button.reload",
	"input_number":   "input_number.reload",
	"input_select":   "input_select.reload",
	"input_text":     "input_text.reload",
	"input_datetime": "input_datetime.reload",
	"timer":          "timer.reload",
	"counter":        "counter.reload",
	"zone":           "zone.reload",
	"person":         "person.reload",
}

// homeassistantCoreReloadService applies changes to the non-critical keys of
// the top-level homeassistant: section.
const homeassistantCoreReloadService = "homeassistant.reload_core_config"

// homeassistantReloadAllService is the fallback used when the user explicitly
// forces hot-reload for a change that normally requires a restart. It reloads
// every component Home Assistant can reload, but cannot apply settings that
// genuinely need a new process (name, time zone, auth_providers, MFA modules or
// packages).
const homeassistantReloadAllService = "homeassistant.reload_all"

// planConfigReload parses the old and new configuration and returns either the
// reload services that can apply the change or a restart decision.
//
// Only sections Home Assistant can genuinely reload are applied at runtime.
// Startup-only homeassistant: keys, http: on the YAML delivery path, sections
// without a reload service, and the first appearance of template/group force a
// restart.
func planConfigReload(oldConfig, newConfig string) (configReloadPlan, error) {
	oldYAML, oldDoc, err := parseConfigDocument(oldConfig)
	if err != nil {
		return restartPlan(fmt.Sprintf("failed to parse old config: %v", err)),
			fmt.Errorf("failed to parse old config: %w", err)
	}
	newYAML, newDoc, err := parseConfigDocument(newConfig)
	if err != nil {
		return restartPlan(fmt.Sprintf("failed to parse new config: %v", err)),
			fmt.Errorf("failed to parse new config: %w", err)
	}

	return buildConfigReloadPlan(
		oldYAML, newYAML,
		canonicalConfigSections(oldDoc),
		canonicalConfigSections(newDoc),
	), nil
}

func buildConfigReloadPlan(
	oldYAML, newYAML map[string]interface{},
	oldSections, newSections map[string]string,
) configReloadPlan {
	// service -> section keeps the dispatch deterministic and prevents a
	// broad homeassistant.reload_all from being mixed with narrower calls.
	actions := make(map[string]string)

	for _, key := range sortedConfigKeys(oldYAML, newYAML) {
		if !configSectionChanged(oldSections, newSections, key) {
			continue
		}
		oldSection, oldExists := oldYAML[key]
		newSection, newExists := newYAML[key]
		service, restart, reason := classifyChangedSection(
			key, oldSection, newSection, oldExists, newExists)
		if restart {
			return restartPlan(reason)
		}
		if service != "" {
			actions[service] = key
		}
	}

	if len(actions) == 0 {
		return configReloadPlan{}
	}

	// homeassistant.reload_all already reloads every reloadable domain, so a
	// single call is enough and avoids reloading everything twice.
	if _, ok := actions[homeassistantReloadAllService]; ok {
		return configReloadPlan{Actions: []configReloadAction{{
			Section: "multiple",
			Service: homeassistantReloadAllService,
		}}}
	}

	services := make([]string, 0, len(actions))
	for service := range actions {
		services = append(services, service)
	}
	sort.Strings(services)

	plan := configReloadPlan{Actions: make([]configReloadAction, 0, len(services))}
	for _, service := range services {
		plan.Actions = append(plan.Actions, configReloadAction{
			Section: actions[service],
			Service: service,
		})
	}
	return plan
}

// classifyChangedSection maps one canonically changed top-level section to a
// reload service or a restart decision.
func classifyChangedSection(
	key string,
	oldSection, newSection interface{},
	oldExists, newExists bool,
) (service string, restart bool, reason string) {
	switch key {
	case "homeassistant":
		if !oldExists || !newExists {
			return "", true, "homeassistant section added or removed"
		}
		_, critical := homeassistantSectionChanged(oldSection, newSection)
		if critical {
			return "", true, "critical homeassistant key changed"
		}
		// A canonical difference with equal decoded maps is a tag-only change
		// (for example switching a value to !secret). The decoded map cannot
		// see it, but the running process still needs to apply the new file.
		return homeassistantCoreReloadService, false, ""
	case "http":
		// homeassistant.reload_core_config processes only the homeassistant:
		// section and does not reinitialize the HTTP server. On the API path
		// http: is stripped before planning, so every change reaching this
		// branch is a YAML-path change that needs a restart.
		return "", true, "http configuration changed on the YAML delivery path"
	default:
		service, reloadable := sectionReloadServices[key]
		if !reloadable {
			return "", true, fmt.Sprintf("section %q cannot be reloaded", key)
		}
		if service == homeassistantReloadAllService && yamlSectionMissingOrEmpty(oldSection, oldExists) {
			return "", true, fmt.Sprintf("first %q section requires restart", key)
		}
		return service, false, ""
	}
}

// parseConfigDocument decodes content into both a map (for per-key
// classification) and the original yaml.Node tree (for tag-aware comparison).
func parseConfigDocument(content string) (map[string]interface{}, *yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, nil, err
	}
	if doc.Kind == 0 {
		doc = yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode}},
		}
	}

	var decoded map[string]interface{}
	if err := doc.Decode(&decoded); err != nil {
		return nil, nil, err
	}
	if decoded == nil {
		decoded = make(map[string]interface{})
	}
	return decoded, &doc, nil
}

// canonicalConfigSections returns a tag-aware canonical representation of each
// top-level section. It ignores comments, formatting and mapping order while
// preserving YAML tags such as !secret and !include, which map decoding drops.
func canonicalConfigSections(doc *yaml.Node) map[string]string {
	sections := make(map[string]string)
	if doc == nil || len(doc.Content) == 0 {
		return sections
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return sections
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		sections[root.Content[i].Value] = canonicalYAMLNode(root.Content[i+1])
	}
	return sections
}

func canonicalYAMLNode(node *yaml.Node) string {
	if node == nil {
		return "null"
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return "doc:empty"
		}
		return "doc:" + canonicalYAMLNode(node.Content[0])
	case yaml.MappingNode:
		entries := make([]string, 0, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			entries = append(entries, canonicalYAMLNode(node.Content[i])+
				"="+canonicalYAMLNode(node.Content[i+1]))
		}
		sort.Strings(entries)
		return "map:" + canonicalDigest(strings.Join(entries, "\x00"))
	case yaml.SequenceNode:
		entries := make([]string, len(node.Content))
		for i, child := range node.Content {
			entries[i] = canonicalYAMLNode(child)
		}
		return "seq:" + canonicalDigest(strings.Join(entries, "\x00"))
	case yaml.AliasNode:
		return "alias:" + canonicalYAMLNode(node.Alias)
	case yaml.ScalarNode:
		return "scalar:" + canonicalDigest(node.Tag+"\x00"+node.Value)
	default:
		return fmt.Sprintf("node:%d:%s", node.Kind,
			canonicalDigest(node.Tag+"\x00"+node.Value))
	}
}

// canonicalDigest bounds every node fingerprint to a fixed size, so a deeply
// nested value cannot grow the parent representation exponentially.
func canonicalDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return fmt.Sprintf("%x", sum)
}

// configSectionChanged reports whether a top-level section changed without
// relying on decoded maps, which lose custom YAML tags.
func configSectionChanged(oldSections, newSections map[string]string, key string) bool {
	oldFingerprint, oldExists := oldSections[key]
	newFingerprint, newExists := newSections[key]
	return oldExists != newExists || oldFingerprint != newFingerprint
}

// yamlSectionMissingOrEmpty reports whether a section was absent, null or an
// empty mapping/sequence/string. Such a section cannot have registered its
// integration reload service yet.
func yamlSectionMissingOrEmpty(section interface{}, exists bool) bool {
	if !exists || section == nil {
		return true
	}
	switch value := section.(type) {
	case map[string]interface{}:
		return len(value) == 0
	case []interface{}:
		return len(value) == 0
	case string:
		return strings.TrimSpace(value) == ""
	default:
		return false
	}
}

// sortedConfigKeys returns the sorted union of top-level keys from the old and
// new configuration. Parsed YAML is untrusted input, so the map is sized by the
// larger input rather than by the sum of both lengths: adding the two sizes
// could overflow int during allocation (CWE-190). The map grows as needed if
// both inputs contribute distinct keys.
func sortedConfigKeys(oldYAML, newYAML map[string]interface{}) []string {
	capacity := len(oldYAML)
	if len(newYAML) > capacity {
		capacity = len(newYAML)
	}

	keys := make(map[string]struct{}, capacity)
	for key := range oldYAML {
		keys[key] = struct{}{}
	}
	for key := range newYAML {
		keys[key] = struct{}{}
	}

	sortedKeys := make([]string, 0, len(keys))
	for key := range keys {
		sortedKeys = append(sortedKeys, key)
	}
	sort.Strings(sortedKeys)
	return sortedKeys
}

func restartPlan(reason string) configReloadPlan {
	return configReloadPlan{Restart: true, Reason: reason}
}

// needsRestart reports whether applying newConfig requires a pod restart.
// Kept as a small wrapper so existing callers and tests keep a clear boolean
// view of the plan.
func needsRestart(oldConfig, newConfig string) (bool, error) {
	plan, err := planConfigReload(oldConfig, newConfig)
	return plan.Restart, err
}

// homeassistantSectionChanged classifies changes under the top-level
// homeassistant: section. name, time_zone, auth_providers, auth_mfa_modules and
// packages need a new process; everything else is applied by
// homeassistant.reload_core_config.
func homeassistantSectionChanged(old, new interface{}) (changed bool, critical bool) {
	oldMap, oldOk := old.(map[string]interface{})
	newMap, newOk := new.(map[string]interface{})

	if !oldOk || !newOk {
		return true, true
	}

	for key := range criticalHomeAssistantKeys {
		oldVal, oldHas := oldMap[key]
		newVal, newHas := newMap[key]
		if oldHas != newHas || !reflect.DeepEqual(oldVal, newVal) {
			return true, true
		}
	}

	if !reflect.DeepEqual(oldMap, newMap) {
		return true, false
	}
	return false, false
}
