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

// Controller names are the values used by controller-runtime's .Named(...)
// registration and by the `controller` label on domain metrics. They are a
// closed set: a new reconciler must be added here, to the metric contract and
// to the operational map before it can emit series.
const (
	controllerNameHomeAssistant                    = "homeassistant"
	controllerNameHomeAssistantSecrets             = "homeassistantsecrets"
	controllerNameHomeAssistantConfiguration       = "homeassistantconfiguration"
	controllerNameHomeAssistantAutomation          = "homeassistantautomation"
	controllerNameHomeAssistantScene               = "homeassistantscene"
	controllerNameHomeAssistantScript              = "homeassistantscript"
	controllerNameHomeAssistantIntegration         = "homeassistantintegration"
	controllerNameHomeAssistantFloor               = "homeassistantfloor"
	controllerNameHomeAssistantLabel               = "homeassistantlabel"
	controllerNameHomeAssistantArea                = "homeassistantarea"
	controllerNameHomeAssistantCommunityRepository = "homeassistantcommunityrepository"
	controllerNameHomeAssistantDashboard           = "homeassistantdashboard"
	controllerNameHomeAssistantMigration           = "homeassistantmigration"
)

// Metric names published by this package. The HA API families live in
// internal/haclient and are listed here for the contract test.
const (
	reconcileTotalMetricName     = "homeassistant_operator_reconcile_total"
	reconcileDurationMetricName  = "homeassistant_operator_reconcile_duration_seconds"
	homeAssistantReadyMetricName = "homeassistant_operator_homeassistant_ready"
	integrationLoadedMetricName  = "homeassistant_operator_ha_integration_loaded"
	managedResourcesMetricName   = "homeassistant_operator_managed_resources"

	reloadTotalMetricName    = "homeassistant_reload_total"
	reloadDurationMetricName = "homeassistant_reload_duration_seconds"
	reloadRetriesMetricName  = "homeassistant_reload_retries_total"
)

// Reconcile result values match controller-runtime's classification for the
// same reconcile pass.
const (
	reconcileResultSuccess      = "success"
	reconcileResultError        = "error"
	reconcileResultRequeue      = "requeue"
	reconcileResultRequeueAfter = "requeue_after"
)

// Reload component and result values form a closed set. Only core_config is
// emitted today; the component names stay reserved for real future reloads.
const (
	reloadComponentCoreConfig = "core_config"
	reloadComponentOther      = "other"

	reloadResultSuccess = "success"
	reloadResultFailed  = "failed"
	reloadResultSkipped = "skipped"
)

var controllerMetricNames = []string{
	controllerNameHomeAssistant,
	controllerNameHomeAssistantSecrets,
	controllerNameHomeAssistantConfiguration,
	controllerNameHomeAssistantAutomation,
	controllerNameHomeAssistantScene,
	controllerNameHomeAssistantScript,
	controllerNameHomeAssistantIntegration,
	controllerNameHomeAssistantFloor,
	controllerNameHomeAssistantLabel,
	controllerNameHomeAssistantArea,
	controllerNameHomeAssistantCommunityRepository,
	controllerNameHomeAssistantDashboard,
	controllerNameHomeAssistantMigration,
}

var reconcileResultValues = []string{
	reconcileResultSuccess,
	reconcileResultError,
	reconcileResultRequeue,
	reconcileResultRequeueAfter,
}

// managedResourceKinds matches managedConditionSources and the 13 controllers
// registered in cmd/main.go.
var managedResourceKinds = []string{
	"HomeAssistant",
	"HomeAssistantConfiguration",
	"HomeAssistantSecrets",
	"HomeAssistantAutomation",
	"HomeAssistantScene",
	"HomeAssistantScript",
	"HomeAssistantIntegration",
	"HomeAssistantFloor",
	"HomeAssistantArea",
	"HomeAssistantLabel",
	"HomeAssistantCommunityRepository",
	"HomeAssistantDashboard",
	"HomeAssistantMigration",
}

// reloadComponentValue maps an arbitrary configured component name to the
// closed component label domain.
func reloadComponentValue(component string) string {
	switch component {
	case reloadComponentCoreConfig, "automation", "scene", "script":
		return component
	default:
		return reloadComponentOther
	}
}

// reloadResultValue maps an internal reload method to the closed result domain.
// "hot-reload" is the internal success marker; anything that is not an explicit
// skip is a failure.
func reloadResultValue(method string) string {
	switch method {
	case reloadMethodHotReload:
		return reloadResultSuccess
	case reloadResultSkipped:
		return reloadResultSkipped
	default:
		return reloadResultFailed
	}
}
