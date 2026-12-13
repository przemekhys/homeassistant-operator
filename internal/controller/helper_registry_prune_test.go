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
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

func TestHelperEntityRefsFromYAML(t *testing.T) {
	configYAML := `
input_boolean:
  guest_mode:
  vacation:
input_number:
  target_temp:
timer:
  laundry:
counter:
  visitors:
template:
  - unique_id: climate_block
    sensor:
      - name: Outdoor average
        unique_id: outdoor_average
      - name: Without registry
    binary_sensor:
      - name: Door open
        unique_id: door_open
  - sensor:
      - name: Unprefixed
        unique_id: unprefixed
`
	refs := extractHelperEntityRefs(configYAML).refs

	expected := []helperEntityRef{
		{Domain: "counter", Platform: "counter", UniqueID: "visitors"},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "vacation"},
		{Domain: "input_number", Platform: "input_number", UniqueID: "target_temp"},
		{Domain: "binary_sensor", Platform: "template", UniqueID: "climate_block-door_open"},
		{Domain: "sensor", Platform: "template", UniqueID: "climate_block-outdoor_average"},
		{Domain: "sensor", Platform: "template", UniqueID: "unprefixed"},
		{Domain: "timer", Platform: "timer", UniqueID: "laundry"},
	}
	assertHelperRefs(t, refs, expected)
}

func TestHelperEntityRefsFromYAMLMarksUnresolvableSections(t *testing.T) {
	t.Run("include", func(t *testing.T) {
		extraction := extractHelperEntityRefs(`
input_boolean: !include helpers.yaml
template: !include templates.yaml
`)
		assertHelperRefs(t, extraction.refs, nil)
		if !extraction.unresolved(helperEntityRef{Domain: "input_boolean", Platform: "input_boolean"}) {
			t.Fatal("input_boolean include must be unresolved")
		}
		if !extraction.unresolved(helperEntityRef{Domain: "sensor", Platform: "template"}) {
			t.Fatal("template include must be unresolved")
		}
	})

	t.Run("bare section is resolved empty", func(t *testing.T) {
		extraction := extractHelperEntityRefs("input_boolean:\n")
		assertHelperRefs(t, extraction.refs, nil)
		if extraction.unresolved(helperEntityRef{Domain: "input_boolean", Platform: "input_boolean"}) {
			t.Fatal("bare input_boolean is a confirmed empty scope")
		}
	})

	t.Run("invalid yaml leaves every scope unresolved", func(t *testing.T) {
		extraction := extractHelperEntityRefs(`input_boolean: [`)
		if len(extraction.refs) != 0 {
			t.Fatalf("refs = %v, want none", extraction.refs)
		}
		if !extraction.allUnresolved {
			t.Fatal("unparseable configuration must leave every scope unresolved")
		}
	})

	t.Run("non-mapping leaves that scope unresolved", func(t *testing.T) {
		extraction := extractHelperEntityRefs("input_boolean: true\n")
		if len(extraction.refs) != 0 {
			t.Fatalf("refs = %v, want none", extraction.refs)
		}
		if !extraction.unresolved(helperEntityRef{Domain: "input_boolean", Platform: "input_boolean"}) {
			t.Fatal("non-mapping input_boolean must be unresolved")
		}
	})
}

func TestHelperEntityRefsAnnotationRoundTrip(t *testing.T) {
	refs := map[helperEntityRef]struct{}{
		{Domain: "timer", Platform: "timer", UniqueID: "laundry"}:                    {},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}: {},
		{Domain: "sensor", Platform: "template", UniqueID: "block-outdoor_average"}:  {},
	}
	annotations := map[string]string{
		helperEntityRefsAnnotationKey: helperEntityRefsJSON(refs),
	}

	restored, ok := helperEntityRefsFromAnnotation(annotations)
	if !ok {
		t.Fatal("annotation should parse")
	}
	if len(restored) != len(refs) {
		t.Fatalf("round-trip refs = %v, want %v", restored, refs)
	}
	for ref := range refs {
		if _, found := restored[ref]; !found {
			t.Fatalf("missing ref %v after round-trip", ref)
		}
	}
}

func TestHelperEntityRefsFromAnnotationRejectsMalformedValue(t *testing.T) {
	_, ok := helperEntityRefsFromAnnotation(map[string]string{
		helperEntityRefsAnnotationKey: "not-json",
	})
	if ok {
		t.Fatal("malformed annotation must be reported as absent")
	}
}

func TestDifferenceHelperRefsKeepsDomainsDistinct(t *testing.T) {
	previous := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "removed"}: {},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "kept"}:    {},
		{Domain: "sensor", Platform: "template", UniqueID: "shared"}:              {},
		{Domain: "binary_sensor", Platform: "template", UniqueID: "shared"}:       {},
	}
	current := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "kept"}: {},
		{Domain: "sensor", Platform: "template", UniqueID: "shared"}:           {},
		{Domain: "timer", Platform: "timer", UniqueID: "new"}:                  {},
	}

	removed := differenceHelperRefs(previous, current)
	if len(removed) != 2 {
		t.Fatalf("removed = %v, want the deleted boolean and binary_sensor template", removed)
	}
	for _, want := range []helperEntityRef{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "removed"},
		{Domain: "binary_sensor", Platform: "template", UniqueID: "shared"},
	} {
		if _, found := removed[want]; !found {
			t.Fatalf("missing %v in %v", want, removed)
		}
	}
	if _, found := removed[helperEntityRef{Domain: "sensor", Platform: "template", UniqueID: "shared"}]; found {
		t.Fatalf("sensor ref must not be removed when only binary_sensor disappeared: %v", removed)
	}
}

func TestRemoveHelperRegistryEntriesScopesAndSafety(t *testing.T) {
	entries := []haclient.EntityRegistryEntry{
		{EntityID: "input_boolean.orphan", Platform: "input_boolean", UniqueID: "orphan"},
		{EntityID: "input_boolean.live", Platform: "input_boolean", UniqueID: "live"},
		{EntityID: "input_boolean.no_state", Platform: "input_boolean", UniqueID: "no_state"},
		{EntityID: "sensor.template_orphan", Platform: "template", UniqueID: "template-orphan"},
		{EntityID: "sensor.template_ui", Platform: "template", UniqueID: "template-ui", ConfigEntryID: "entry"},
		{EntityID: "sensor.template_same", Platform: "template", UniqueID: "shared"},
		{EntityID: "binary_sensor.template_same", Platform: "template", UniqueID: "shared"},
		{EntityID: "sensor.mqtt_temperature", Platform: "mqtt", UniqueID: "mqtt-temp", ConfigEntryID: "entry"},
	}
	states := []haclient.EntityState{
		{EntityID: "input_boolean.orphan", State: "unavailable"},
		{EntityID: "input_boolean.live", State: "off"},
		{EntityID: "sensor.template_orphan", State: "unavailable"},
		{EntityID: "sensor.template_ui", State: "unavailable"},
		{EntityID: "sensor.template_same", State: "unavailable"},
		{EntityID: "binary_sensor.template_same", State: "unavailable"},
		{EntityID: "sensor.mqtt_temperature", State: "unavailable"},
	}

	var removed []string
	server := newHelperRegistryHAServer(t, entries, states, func(entityID string) {
		removed = append(removed, entityID)
	})
	defer server.Close()

	reconciler := &HomeAssistantConfigurationReconciler{
		NewHAClient: func(string) *haclient.Client { return haclient.NewClient(server.URL) },
	}
	refs := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "orphan"}:        {},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "live"}:          {},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "no_state"}:      {},
		{Domain: "sensor", Platform: "template", UniqueID: "template-orphan"}:           {},
		{Domain: "sensor", Platform: "template", UniqueID: "template-ui"}:               {},
		{Domain: "binary_sensor", Platform: "template", UniqueID: "shared"}:             {},
		{Domain: "sensor", Platform: "mqtt", UniqueID: "mqtt-temp"}:                     {},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "never-existed"}: {},
	}

	remaining, err := reconciler.removeHelperRegistryEntries(
		context.Background(), &hav1.HomeAssistant{}, "token", refs,
	)
	if err != nil {
		t.Fatalf("removeHelperRegistryEntries: %v", err)
	}

	sort.Strings(removed)
	wantRemoved := []string{
		"binary_sensor.template_same",
		"input_boolean.orphan",
		"sensor.template_orphan",
	}
	if strings.Join(removed, ",") != strings.Join(wantRemoved, ",") {
		t.Fatalf("removed = %v, want %v", removed, wantRemoved)
	}

	for _, want := range []helperEntityRef{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "live"},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "no_state"},
	} {
		if _, found := remaining[want]; !found {
			t.Fatalf("%v must be retained for a later retry: %v", want, remaining)
		}
	}
	if len(remaining) != 2 {
		t.Fatalf("remaining = %v, want only live and no-state helpers", remaining)
	}
}

func TestReconcileHelperRegistryDisabledPreservesRemovedRefs(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "config", Namespace: "default"},
	}
	config.Annotations = map[string]string{
		helperEntityRefsAnnotationKey: helperEntityRefsJSON(map[helperEntityRef]struct{}{
			{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "removed_earlier"}: {},
		}),
	}

	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(config).Build(),
	}
	plan, err := reconciler.prepareHelperRegistry(
		context.Background(),
		config,
		"input_boolean:\n  added_now:\n",
		"",
	)
	if err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}
	if err := reconciler.finalizeHelperRegistry(
		context.Background(), config, &hav1.HomeAssistant{}, plan,
	); err != nil {
		t.Fatalf("finalizeHelperRegistry: %v", err)
	}

	refs, ok := helperEntityRefsFromAnnotation(config.Annotations)
	if !ok {
		t.Fatal("annotation missing after disabled reconcile")
	}
	for _, ref := range []helperEntityRef{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "removed_earlier"},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "added_now"},
	} {
		if _, found := refs[ref]; !found {
			t.Fatalf("missing %v in %v", ref, refs)
		}
	}
}

func TestReconcileHelperRegistryPrunesAndUpdatesBaseline(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	previous := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}: {},
	}
	enabled := true
	ha := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default"}}
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "config",
			Namespace: "default",
			Annotations: map[string]string{
				helperEntityRefsAnnotationKey: helperEntityRefsJSON(previous),
			},
		},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef:     hav1.HomeAssistantReference{Name: "home"},
			PruneOrphanedHelpers: &enabled,
		},
	}
	tokenSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "home-homeassistant-api-token", Namespace: "default"},
		Data:       map[string][]byte{"token": []byte("token")},
	}

	var removed []string
	server := newHelperRegistryHAServer(t,
		[]haclient.EntityRegistryEntry{
			{EntityID: "input_boolean.guest_mode", Platform: "input_boolean", UniqueID: "guest_mode"},
		},
		[]haclient.EntityState{
			{EntityID: "input_boolean.guest_mode", State: "unavailable"},
		},
		func(entityID string) { removed = append(removed, entityID) },
	)
	defer server.Close()

	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(config, ha, tokenSecret).
			Build(),
		NewHAClient: func(string) *haclient.Client { return haclient.NewClient(server.URL) },
	}

	plan, err := reconciler.prepareHelperRegistry(
		context.Background(),
		config,
		"homeassistant:\n  name: Home\n",
		"",
	)
	if err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}
	if err := reconciler.finalizeHelperRegistry(
		context.Background(), config, ha, plan,
	); err != nil {
		t.Fatalf("finalizeHelperRegistry: %v", err)
	}

	if len(removed) != 1 || removed[0] != "input_boolean.guest_mode" {
		t.Fatalf("removed = %v", removed)
	}
	refs, ok := helperEntityRefsFromAnnotation(config.Annotations)
	if !ok {
		t.Fatal("annotation missing after prune")
	}
	if len(refs) != 0 {
		t.Fatalf("pruned ref must be dropped from the baseline: %v", refs)
	}
}

func TestReconcileHelperRegistryKeepsLiveEntryForRetry(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	previous := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}: {},
	}
	enabled := true
	ha := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default"}}
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "config",
			Namespace: "default",
			Annotations: map[string]string{
				helperEntityRefsAnnotationKey: helperEntityRefsJSON(previous),
			},
		},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef:     hav1.HomeAssistantReference{Name: "home"},
			PruneOrphanedHelpers: &enabled,
		},
	}
	tokenSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "home-homeassistant-api-token", Namespace: "default"},
		Data:       map[string][]byte{"token": []byte("token")},
	}

	var removed []string
	server := newHelperRegistryHAServer(t,
		[]haclient.EntityRegistryEntry{
			{EntityID: "input_boolean.guest_mode", Platform: "input_boolean", UniqueID: "guest_mode"},
		},
		[]haclient.EntityState{
			{EntityID: "input_boolean.guest_mode", State: "off"},
		},
		func(entityID string) { removed = append(removed, entityID) },
	)
	defer server.Close()

	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(config, ha, tokenSecret).
			Build(),
		NewHAClient: func(string) *haclient.Client { return haclient.NewClient(server.URL) },
	}

	plan, err := reconciler.prepareHelperRegistry(
		context.Background(),
		config,
		"homeassistant:\n  name: Home\n",
		"",
	)
	if err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}
	err = reconciler.finalizeHelperRegistry(context.Background(), config, ha, plan)
	if !errors.Is(err, errHelperPrunePending) {
		t.Fatalf("finalizeHelperRegistry = %v, want errHelperPrunePending", err)
	}

	if len(removed) != 0 {
		t.Fatalf("live entry must not be removed: %v", removed)
	}
	refs, ok := helperEntityRefsFromAnnotation(config.Annotations)
	if !ok {
		t.Fatal("annotation missing after deferred prune")
	}
	if _, found := refs[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("live ref must stay in the baseline for retry: %v", refs)
	}
}

func TestPrepareHelperRegistryKeepsRefsFromUnresolvedInclude(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	enabled := true
	previous := map[helperEntityRef]struct{}{
		{Domain: "sensor", Platform: "template", UniqueID: "block-outdoor"}: {},
	}
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "config",
			Namespace: "default",
			Annotations: map[string]string{
				helperEntityRefsAnnotationKey: helperEntityRefsJSON(previous),
			},
		},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef:     hav1.HomeAssistantReference{Name: "home"},
			PruneOrphanedHelpers: &enabled,
		},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(config).Build(),
	}

	plan, err := reconciler.prepareHelperRegistry(
		context.Background(), config, "template: !include templates.yaml\n", "",
	)
	if err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}
	if len(plan.removed) != 0 {
		t.Fatalf("unresolved include must not schedule removals: %v", plan.removed)
	}
	if err := reconciler.finalizeHelperRegistry(
		context.Background(), config, &hav1.HomeAssistant{}, plan,
	); err != nil {
		t.Fatalf("finalizeHelperRegistry: %v", err)
	}

	refs, ok := helperEntityRefsFromAnnotation(config.Annotations)
	if !ok {
		t.Fatal("annotation missing after unresolved include")
	}
	if _, found := refs[helperEntityRef{Domain: "sensor", Platform: "template", UniqueID: "block-outdoor"}]; !found {
		t.Fatalf("ref behind an unresolved include must be preserved: %v", refs)
	}
}

func TestPrepareHelperRegistryPersistsBaselineBeforeConfigOverwrite(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	previous := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}: {},
	}
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "config",
			Namespace: "default",
			Annotations: map[string]string{
				helperEntityRefsAnnotationKey: helperEntityRefsJSON(previous),
			},
		},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"},
		},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(config).Build(),
	}

	// A later ConfigMap/reload failure would leave only this durable baseline.
	if _, err := reconciler.prepareHelperRegistry(
		context.Background(), config, "homeassistant:\n  name: Home\n", "",
	); err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}

	refs, ok := helperEntityRefsFromAnnotation(config.Annotations)
	if !ok {
		t.Fatal("baseline annotation missing")
	}
	if _, found := refs[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("removed ref must survive a later failure: %v", refs)
	}
}

func TestHelperPruneRetryable(t *testing.T) {
	if helperPruneRetryable(haclient.ErrEntityRegistryUnsupported) {
		t.Fatal("unsupported entity registry must not be retried on a timer")
	}
	if !helperPruneRetryable(errHelperPrunePending) {
		t.Fatal("pending live entries must be retried")
	}
	if !helperPruneRetryable(errors.New("transient failure")) {
		t.Fatal("transient failures must be retried")
	}
}

func assertHelperRefs(t *testing.T, got map[helperEntityRef]struct{}, want []helperEntityRef) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("refs = %v, want %v", got, want)
	}
	for _, ref := range want {
		if _, found := got[ref]; !found {
			t.Fatalf("missing ref %v in %v", ref, got)
		}
	}
}

// newHelperRegistryHAServer starts a mock Home Assistant endpoint serving both
// the WebSocket registry commands and GET /api/states.
func newHelperRegistryHAServer(
	t *testing.T,
	entries []haclient.EntityRegistryEntry,
	states []haclient.EntityState,
	onRemove func(entityID string),
) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/states" {
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(states); err != nil {
				t.Errorf("encode states: %v", err)
			}
			return
		}
		if r.URL.Path != "/api/websocket" {
			http.NotFound(w, r)
			return
		}

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]interface{}{"type": "auth_required"})
		var auth map[string]interface{}
		_ = conn.ReadJSON(&auth)
		_ = conn.WriteJSON(map[string]interface{}{"type": "auth_ok"})

		for {
			var command map[string]interface{}
			if err := conn.ReadJSON(&command); err != nil {
				return
			}

			response := map[string]interface{}{
				"id":      command["id"],
				"type":    "result",
				"success": true,
			}
			switch command["type"] {
			case "config/entity_registry/list":
				response["result"] = entries
			case "config/entity_registry/remove":
				entityID, _ := command["entity_id"].(string)
				if onRemove != nil {
					onRemove(entityID)
				}
				response["result"] = nil
			default:
				response["success"] = false
				response["error"] = map[string]interface{}{
					"code":    "unknown_command",
					"message": "unknown command",
				}
			}
			if err := conn.WriteJSON(response); err != nil {
				return
			}
		}
	}))

	return server
}
