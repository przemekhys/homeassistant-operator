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
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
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

func TestHelperEntityRefsFromYAMLIncludesInlinePackages(t *testing.T) {
	configYAML := `
homeassistant:
  packages:
    helper_pack:
      input_boolean:
        package_flag:
      template:
        - sensor:
            - name: Package sensor
              unique_id: package_sensor
    file_pack: !include file_pack.yaml
`
	extraction := extractHelperEntityRefs(configYAML)

	for _, want := range []helperEntityRef{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "package_flag"},
		{Domain: "sensor", Platform: "template", UniqueID: "package_sensor"},
	} {
		if _, found := extraction.refs[want]; !found {
			t.Fatalf("missing package ref %v in %v", want, extraction.refs)
		}
	}
	// One unresolved package can define any helper scope; the previous
	// baseline for every helper scope must be preserved.
	for _, ref := range []helperEntityRef{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "old_flag"},
		{Domain: "sensor", Platform: "template", UniqueID: "old_template"},
	} {
		if !extraction.unresolved(ref) {
			t.Fatalf("scope for %v must be unresolved after an include package", ref)
		}
	}
}

func TestTemplateNonStringUniqueIDIsUnresolved(t *testing.T) {
	for name, configYAML := range map[string]string{
		"entity unique_id": `
template:
  - sensor:
      - name: Bad
        unique_id: 42
`,
		"block unique_id": `
template:
  - unique_id: 42
    sensor:
      - name: Bad
        unique_id: bad
`,
	} {
		t.Run(name, func(t *testing.T) {
			extraction := extractHelperEntityRefs(configYAML)
			if !extraction.unresolved(helperEntityRef{Domain: "sensor", Platform: "template"}) {
				t.Fatalf("non-string unique_id must mark template unresolved: %+v", extraction)
			}
		})
	}
}

func TestHelperEntityRefsJSONIsBounded(t *testing.T) {
	refs := make(map[helperEntityRef]struct{}, maxHelperRefsPerAnnotation+10)
	for i := 0; i < maxHelperRefsPerAnnotation+10; i++ {
		refs[helperEntityRef{
			Domain:   "input_boolean",
			Platform: "input_boolean",
			UniqueID: strings.Repeat("x", 8) + string(rune('a'+i%26)) + fmt.Sprint(i),
		}] = struct{}{}
	}

	var decoded []helperEntityRef
	if err := json.Unmarshal([]byte(helperEntityRefsJSON(refs)), &decoded); err != nil {
		t.Fatalf("decode refs: %v", err)
	}
	if len(decoded) != maxHelperRefsPerAnnotation {
		t.Fatalf("decoded refs = %d, want %d", len(decoded), maxHelperRefsPerAnnotation)
	}
}

func TestHelperRefsAnnotationValueRespectsExistingBudget(t *testing.T) {
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Annotations: map[string]string{
				strings.Repeat("x", 16): strings.Repeat("y", maxCRAnnotationsBytes),
			},
		},
	}
	refs := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest"}: {},
	}
	if _, ok := helperRefsAnnotationValue(config, helperEntityRefsAnnotationKey, refs); ok {
		t.Fatal("must skip the helper annotation when existing annotations exhaust the budget")
	}
}

func TestSetHelperRefsAnnotationRejectsTruncation(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	bigValue := strings.Repeat("y", maxCRAnnotationsBytes-helperAnnotationMargin-200)
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "config",
			Namespace: "default",
			Annotations: map[string]string{
				"big":                          bigValue,
				helperPendingRefsAnnotationKey: "old",
			},
		},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(config).Build(),
	}
	refs := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: strings.Repeat("a", 200)}: {},
	}

	err := reconciler.setHelperRefsAnnotation(
		context.Background(), config, helperPendingRefsAnnotationKey, refs,
	)
	if !errors.Is(err, errHelperRefsAnnotationIncomplete) {
		t.Fatalf("setHelperRefsAnnotation = %v, want errHelperRefsAnnotationIncomplete", err)
	}

	fresh := &hav1.HomeAssistantConfiguration{}
	if err := reconciler.Get(
		context.Background(),
		types.NamespacedName{Name: config.Name, Namespace: config.Namespace},
		fresh,
	); err != nil {
		t.Fatalf("get fresh config: %v", err)
	}
	if got := fresh.Annotations[helperPendingRefsAnnotationKey]; got != "old" {
		t.Fatalf("incomplete persistence must keep the previous annotation, got %q", got)
	}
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

	recorder := &helperRemovalRecorder{}
	server := newHelperRegistryHAServer(t, entries, states, recorder.record)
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

	removed := recorder.snapshot()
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

func TestRemoveHelperRegistryEntriesKeepsTransientRetry(t *testing.T) {
	entries := []haclient.EntityRegistryEntry{
		{EntityID: "input_boolean.transient", Platform: "input_boolean", UniqueID: "transient"},
		{EntityID: "input_boolean.unsupported", Platform: "input_boolean", UniqueID: "unsupported"},
		{EntityID: "input_boolean.ok", Platform: "input_boolean", UniqueID: "ok"},
	}
	states := []haclient.EntityState{
		{EntityID: "input_boolean.transient", State: "unavailable"},
		{EntityID: "input_boolean.unsupported", State: "unavailable"},
		{EntityID: "input_boolean.ok", State: "unavailable"},
	}
	server := newHelperRegistryHAServerWithErrors(t, entries, states, nil, map[string]string{
		"input_boolean.transient":   "unknown_error",
		"input_boolean.unsupported": "unknown_command",
	})
	defer server.Close()

	reconciler := &HomeAssistantConfigurationReconciler{
		NewHAClient: func(string) *haclient.Client { return haclient.NewClient(server.URL) },
	}
	refs := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "transient"}:   {},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "unsupported"}: {},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "ok"}:          {},
	}

	remaining, err := reconciler.removeHelperRegistryEntries(
		context.Background(), &hav1.HomeAssistant{}, "token", refs,
	)
	if err == nil {
		t.Fatal("a transient removal failure must be reported")
	}
	if errors.Is(err, haclient.ErrEntityRegistryUnsupported) {
		t.Fatalf("transient failure must not be hidden by a later unsupported error: %v", err)
	}
	if !helperPruneRetryable(err) {
		t.Fatalf("transient failure must remain retryable: %v", err)
	}
	for _, want := range []helperEntityRef{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "transient"},
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "unsupported"},
	} {
		if _, found := remaining[want]; !found {
			t.Fatalf("%v must be retained for retry: %v", want, remaining)
		}
	}
	if _, found := remaining[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "ok"}]; found {
		t.Fatalf("independent entry should have been removed: %v", remaining)
	}
}

func TestRemoveHelperRegistryEntriesUnsupportedIsNotRetryable(t *testing.T) {
	entries := []haclient.EntityRegistryEntry{
		{EntityID: "input_boolean.unsupported", Platform: "input_boolean", UniqueID: "unsupported"},
	}
	states := []haclient.EntityState{
		{EntityID: "input_boolean.unsupported", State: "unavailable"},
	}
	server := newHelperRegistryHAServerWithErrors(t, entries, states, nil, map[string]string{
		"input_boolean.unsupported": "unknown_command",
	})
	defer server.Close()

	reconciler := &HomeAssistantConfigurationReconciler{
		NewHAClient: func(string) *haclient.Client { return haclient.NewClient(server.URL) },
	}
	refs := map[helperEntityRef]struct{}{
		{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "unsupported"}: {},
	}

	_, err := reconciler.removeHelperRegistryEntries(
		context.Background(), &hav1.HomeAssistant{}, "token", refs,
	)
	if !errors.Is(err, haclient.ErrEntityRegistryUnsupported) {
		t.Fatalf("expected unsupported error, got %v", err)
	}
	if helperPruneRetryable(err) {
		t.Fatalf("unsupported capability must not be retried: %v", err)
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
		context.Background(), config, &hav1.HomeAssistant{}, plan, true,
	); err != nil {
		t.Fatalf("finalizeHelperRegistry: %v", err)
	}

	applied, ok := helperEntityRefsFromAnnotationKey(
		config.Annotations, helperEntityRefsAnnotationKey,
	)
	if !ok {
		t.Fatal("applied annotation missing after disabled reconcile")
	}
	if _, found := applied[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "added_now"}]; !found {
		t.Fatalf("applied baseline must reflect the confirmed config: %v", applied)
	}
	pending, ok := helperEntityRefsFromAnnotationKey(
		config.Annotations, helperPendingRefsAnnotationKey,
	)
	if !ok {
		t.Fatal("pending annotation missing after disabled reconcile")
	}
	if _, found := pending[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "removed_earlier"}]; !found {
		t.Fatalf("removed ref must be staged for a future opt-in: %v", pending)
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

	recorder := &helperRemovalRecorder{}
	server := newHelperRegistryHAServer(t,
		[]haclient.EntityRegistryEntry{
			{EntityID: "input_boolean.guest_mode", Platform: "input_boolean", UniqueID: "guest_mode"},
		},
		[]haclient.EntityState{
			{EntityID: "input_boolean.guest_mode", State: "unavailable"},
		},
		recorder.record,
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
		context.Background(), config, ha, plan, true,
	); err != nil {
		t.Fatalf("finalizeHelperRegistry: %v", err)
	}

	if got := recorder.snapshot(); len(got) != 1 || got[0] != "input_boolean.guest_mode" {
		t.Fatalf("removed = %v", got)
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

	recorder := &helperRemovalRecorder{}
	server := newHelperRegistryHAServer(t,
		[]haclient.EntityRegistryEntry{
			{EntityID: "input_boolean.guest_mode", Platform: "input_boolean", UniqueID: "guest_mode"},
		},
		[]haclient.EntityState{
			{EntityID: "input_boolean.guest_mode", State: "off"},
		},
		recorder.record,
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
	err = reconciler.finalizeHelperRegistry(context.Background(), config, ha, plan, true)
	if !errors.Is(err, errHelperPrunePending) {
		t.Fatalf("finalizeHelperRegistry = %v, want errHelperPrunePending", err)
	}

	if got := recorder.snapshot(); len(got) != 0 {
		t.Fatalf("live entry must not be removed: %v", got)
	}
	refs, ok := helperEntityRefsFromAnnotationKey(
		config.Annotations, helperPendingRefsAnnotationKey,
	)
	if !ok {
		t.Fatal("pending annotation missing after deferred prune")
	}
	if _, found := refs[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("live ref must stay in the pending set for retry: %v", refs)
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
		context.Background(), config, &hav1.HomeAssistant{}, plan, true,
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

	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "config",
			Namespace: "default",
		},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"},
		},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(config).Build(),
	}

	// A later ConfigMap/reload failure would leave only this durable pending set.
	if _, err := reconciler.prepareHelperRegistry(
		context.Background(),
		config,
		"homeassistant:\n  name: Home\n",
		"input_boolean:\n  guest_mode:\n",
	); err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}

	fresh := &hav1.HomeAssistantConfiguration{}
	if err := reconciler.Get(
		context.Background(),
		types.NamespacedName{Name: config.Name, Namespace: config.Namespace},
		fresh,
	); err != nil {
		t.Fatalf("get fresh config: %v", err)
	}
	refs, ok := helperEntityRefsFromAnnotationKey(
		fresh.Annotations, helperPendingRefsAnnotationKey,
	)
	if !ok {
		t.Fatal("pending annotation missing from the persisted object")
	}
	if _, found := refs[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("removed ref must survive a later failure: %v", refs)
	}
}

func TestFinalizeHelperRegistrySkipsPruneUntilApplied(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	enabled := true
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
			HomeAssistantRef:     hav1.HomeAssistantReference{Name: "home"},
			PruneOrphanedHelpers: &enabled,
		},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(config).Build(),
	}

	plan, err := reconciler.prepareHelperRegistry(
		context.Background(), config, "homeassistant:\n  name: Home\n", "",
	)
	if err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}
	if err := reconciler.finalizeHelperRegistry(
		context.Background(), config, &hav1.HomeAssistant{}, plan, false,
	); !errors.Is(err, errHelperPruneWaiting) {
		t.Fatalf("finalizeHelperRegistry = %v, want errHelperPruneWaiting", err)
	}

	applied, _ := helperEntityRefsFromAnnotationKey(config.Annotations, helperEntityRefsAnnotationKey)
	if _, found := applied[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("applied baseline must not advance before delivery: %v", applied)
	}
	pending, _ := helperEntityRefsFromAnnotationKey(config.Annotations, helperPendingRefsAnnotationKey)
	if _, found := pending[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("pending ref must survive an unapplied config: %v", pending)
	}
}

func TestFinalizeHelperRegistrySkipsRefsStillInRefreshedSpec(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	enabled := true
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
			HomeAssistantRef:     hav1.HomeAssistantReference{Name: "home"},
			PruneOrphanedHelpers: &enabled,
			Configuration:        "input_boolean:\n  guest_mode:\n",
		},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(config).Build(),
	}

	plan, err := reconciler.prepareHelperRegistry(
		context.Background(), config, "homeassistant:\n  name: Home\n", "",
	)
	if err != nil {
		t.Fatalf("prepareHelperRegistry: %v", err)
	}
	if err := reconciler.finalizeHelperRegistry(
		context.Background(), config, &hav1.HomeAssistant{}, plan, true,
	); err != nil {
		t.Fatalf("finalizeHelperRegistry: %v", err)
	}

	applied, _ := helperEntityRefsFromAnnotationKey(config.Annotations, helperEntityRefsAnnotationKey)
	if _, found := applied[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("applied baseline must include the refreshed, still-present ref: %v", applied)
	}
	pending, _ := helperEntityRefsFromAnnotationKey(config.Annotations, helperPendingRefsAnnotationKey)
	if _, found := pending[helperEntityRef{Domain: "input_boolean", Platform: "input_boolean", UniqueID: "guest_mode"}]; !found {
		t.Fatalf("ref still present in the refreshed spec must stay pending: %v", pending)
	}
}

func TestHelperPruneRetryable(t *testing.T) {
	if helperPruneRetryable(haclient.ErrEntityRegistryUnsupported) {
		t.Fatal("unsupported entity registry must not be retried on a timer")
	}
	if !helperPruneRetryable(errHelperPrunePending) {
		t.Fatal("pending live entries must be retried")
	}
	if !helperPruneRetryable(errHelperPruneWaiting) {
		t.Fatal("waiting for apply must be retried after confirmation")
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
	return newHelperRegistryHAServerWithErrors(t, entries, states, onRemove, nil)
}

func newHelperRegistryHAServerWithErrors(
	t *testing.T,
	entries []haclient.EntityRegistryEntry,
	states []haclient.EntityState,
	onRemove func(entityID string),
	removeErrors map[string]string,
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
				if code := removeErrors[entityID]; code != "" {
					response["success"] = false
					response["error"] = map[string]interface{}{
						"code":    code,
						"message": code,
					}
				} else {
					response["result"] = nil
				}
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

type helperRemovalRecorder struct {
	mu  sync.Mutex
	ids []string
}

func (r *helperRemovalRecorder) record(entityID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, entityID)
}

func (r *helperRemovalRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ids...)
}
