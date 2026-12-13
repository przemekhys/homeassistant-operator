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
	"fmt"
	"reflect"
	"sort"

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
// that supports a reload action (including template and group), and also
// reloads the core configuration. The other entries use the narrow reload
// service for that section.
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
	"logger":         "homeassistant.reload_core_config",
}

// homeassistantCoreReloadService applies changes to the non-critical keys of
// the top-level homeassistant: section.
const homeassistantCoreReloadService = "homeassistant.reload_core_config"

// homeassistantReloadAllService is the fallback used when the user explicitly
// forces hot-reload for a change that normally requires a restart. It reloads
// every component Home Assistant can reload, but cannot apply settings that
// genuinely need a new process (name, time zone, auth_providers).
const homeassistantReloadAllService = "homeassistant.reload_all"

// planConfigReload parses the old and new configuration and returns either the
// reload services that can apply the change or a restart decision.
//
// Only the homeassistant: keys that Home Assistant cannot apply at runtime
// (name, time_zone and auth_providers) force a restart. Every other section
// with a reload service is applied through that service. A new/removed
// integration or any other section without a reload service keeps the safe
// restart fallback.
func planConfigReload(oldConfig, newConfig string) (configReloadPlan, error) {
	var oldYAML, newYAML map[string]interface{}

	if err := yaml.Unmarshal([]byte(oldConfig), &oldYAML); err != nil {
		return restartPlan(fmt.Sprintf("failed to parse old config: %v", err)),
			fmt.Errorf("failed to parse old config: %w", err)
	}
	if err := yaml.Unmarshal([]byte(newConfig), &newYAML); err != nil {
		return restartPlan(fmt.Sprintf("failed to parse new config: %v", err)),
			fmt.Errorf("failed to parse new config: %w", err)
	}

	if oldYAML == nil {
		oldYAML = make(map[string]interface{})
	}
	if newYAML == nil {
		newYAML = make(map[string]interface{})
	}

	// Collect the union of top-level keys so additions, removals and
	// modifications are all classified by the same per-section rules.
	sortedKeys := sortedConfigKeys(oldYAML, newYAML)

	// service -> section keeps the dispatch deterministic and prevents a
	// broad homeassistant.reload_all from being mixed with narrower calls.
	actions := make(map[string]string)

	for _, key := range sortedKeys {
		oldSection, oldExists := oldYAML[key]
		newSection, newExists := newYAML[key]

		switch key {
		case "homeassistant":
			if !oldExists || !newExists {
				return restartPlan("homeassistant section added or removed"), nil
			}
			changed, critical := homeassistantSectionChanged(oldSection, newSection)
			if critical {
				return restartPlan("critical homeassistant key changed"), nil
			}
			if changed {
				actions[homeassistantCoreReloadService] = key
			}
		case "http":
			// http: has per-key semantics: TLS/server settings need a restart,
			// while proxy settings are handled through the core reload path on
			// older Home Assistant. On 2026.8+ the section is delivered through
			// the API path and stripped from both sides before this comparison.
			// A missing side is treated as an empty map so that adding or
			// removing the section is classified by its keys, not wholesale.
			oldMap, oldIsMap := oldSection.(map[string]interface{})
			newMap, newIsMap := newSection.(map[string]interface{})
			if (oldExists && !oldIsMap) || (newExists && !newIsMap) {
				return restartPlan("http section has an unexpected shape"), nil
			}
			if oldMap == nil {
				oldMap = map[string]interface{}{}
			}
			if newMap == nil {
				newMap = map[string]interface{}{}
			}
			changed, critical := httpSectionChanged(oldMap, newMap)
			if critical {
				return restartPlan("critical http key changed"), nil
			}
			if changed {
				actions[homeassistantCoreReloadService] = key
			}
		default:
			if oldExists == newExists && reflect.DeepEqual(oldSection, newSection) {
				continue
			}
			service, reloadable := sectionReloadServices[key]
			if !reloadable {
				return restartPlan(fmt.Sprintf("section %q cannot be reloaded", key)), nil
			}
			actions[service] = key
		}
	}

	if len(actions) == 0 {
		return configReloadPlan{}, nil
	}

	// homeassistant.reload_all already reloads every reloadable domain, so a
	// single call is enough and avoids reloading everything twice.
	if _, ok := actions[homeassistantReloadAllService]; ok {
		return configReloadPlan{Actions: []configReloadAction{{
			Section: "multiple",
			Service: homeassistantReloadAllService,
		}}}, nil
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
	return plan, nil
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
// homeassistant: section. Only name, time_zone and auth_providers need a new
// process; everything else is applied by homeassistant.reload_core_config.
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

// httpSectionChanged classifies changes under the top-level http: section.
func httpSectionChanged(old, new interface{}) (changed bool, critical bool) {
	oldMap, oldOk := old.(map[string]interface{})
	newMap, newOk := new.(map[string]interface{})

	if !oldOk || !newOk {
		return true, true
	}

	allKeys := make(map[string]bool)
	for key := range oldMap {
		allKeys[key] = true
	}
	for key := range newMap {
		allKeys[key] = true
	}

	reloadableChanged := false
	for key := range allKeys {
		oldVal, oldHas := oldMap[key]
		newVal, newHas := newMap[key]
		if oldHas == newHas && reflect.DeepEqual(oldVal, newVal) {
			continue
		}

		switch {
		case criticalHttpKeys[key]:
			return true, true
		case reloadableHttpKeys[key]:
			reloadableChanged = true
		default:
			// A key outside both classifications changed (added, removed, or
			// modified) — this project has no hot-reload rule for it, so the
			// safe default is to require a restart rather than silently
			// ignoring the change or assuming hot-reload applies.
			return true, true
		}
	}

	return reloadableChanged, false
}
