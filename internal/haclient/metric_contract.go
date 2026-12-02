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

package haclient

import (
	"context"
	"strings"
)

// Metric label names and the closed operation/result/status-class domains are
// the public observability contract. They are defined once here and asserted by
// internal/haclient/metrics_test.go.
const (
	metricLabelController  = "controller"
	metricLabelOperation   = "operation"
	metricLabelResult      = "result"
	metricLabelStatusClass = "status_class"
)

const (
	operationHealth         = "health"
	operationAuth           = "auth"
	operationBootstrap      = "bootstrap"
	operationConfigRead     = "config_read"
	operationConfigWrite    = "config_write"
	operationConfigDelete   = "config_delete"
	operationConfigValidate = "config_validate"
	operationConfigFlow     = "config_flow"
	operationReload         = "reload"
	operationBackup         = "backup"
	operationFileUpload     = "file_upload"
	operationWebSocket      = "websocket"
	operationRegistry       = "registry"
	operationMigration      = "migration"
	operationServiceCall    = "service_call"
	operationOther          = "other"
)

const (
	resultSuccess  = "success"
	resultFailure  = "failure"
	resultCanceled = "canceled"
)

const (
	statusClass2xx     = "2xx"
	statusClass3xx     = "3xx"
	statusClass4xx     = "4xx"
	statusClass5xx     = "5xx"
	statusClassNetwork = "network"
	statusClassTimeout = "timeout"
	statusClassOther   = "other"
)

const unknownController = "unknown"

var operationValues = []string{
	operationHealth,
	operationAuth,
	operationBootstrap,
	operationConfigRead,
	operationConfigWrite,
	operationConfigDelete,
	operationConfigValidate,
	operationConfigFlow,
	operationReload,
	operationBackup,
	operationFileUpload,
	operationWebSocket,
	operationRegistry,
	operationMigration,
	operationServiceCall,
	operationOther,
}

var resultValues = []string{resultSuccess, resultFailure, resultCanceled}

var statusClassValues = []string{
	statusClass2xx,
	statusClass3xx,
	statusClass4xx,
	statusClass5xx,
	statusClassNetwork,
	statusClassTimeout,
	statusClassOther,
}

// knownControllers matches the 13 controllers registered in cmd/main.go.
var knownControllers = map[string]struct{}{
	"homeassistant":                    {},
	"homeassistantsecrets":             {},
	"homeassistantconfiguration":       {},
	"homeassistantautomation":          {},
	"homeassistantscene":               {},
	"homeassistantscript":              {},
	"homeassistantintegration":         {},
	"homeassistantfloor":               {},
	"homeassistantlabel":               {},
	"homeassistantarea":                {},
	"homeassistantcommunityrepository": {},
	"homeassistantdashboard":           {},
	"homeassistantmigration":           {},
}

type controllerContextKey struct{}

// WithController records the reconciler that owns a Home Assistant call. The
// value is normalized to the closed controller label domain so a stray casing
// cannot create a new series.
func WithController(ctx context.Context, controller string) context.Context {
	normalized := strings.ToLower(strings.TrimSpace(controller))
	if _, ok := knownControllers[normalized]; !ok {
		normalized = unknownController
	}
	return context.WithValue(ctx, controllerContextKey{}, normalized)
}

// ControllerFromContext returns the reconciler that owns the call, or
// "unknown" for tests, diagnostic calls and callers that forgot to set it.
func ControllerFromContext(ctx context.Context) string {
	if ctx == nil {
		return unknownController
	}
	controller, ok := ctx.Value(controllerContextKey{}).(string)
	if !ok || controller == "" {
		return unknownController
	}
	return controller
}
