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
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

func TestDeclaredIntegrationDomains(t *testing.T) {
	content := `# comment
homeassistant:
  name: Home
recorder:
automation: !include automations.yaml
supla:
  token: !secret supla_token
sensor outdoor:
  name: Outdoor
sensor indoor:
  name: Indoor
default_config: {}
Sensor: ignored-case
9bad: ignored
bad-domain: ignored
`
	got, err := declaredIntegrationDomains(content)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"automation", "default_config", "homeassistant", "recorder", "sensor", "supla"}
	if !slices.Equal(got, want) {
		t.Fatalf("declaredIntegrationDomains() = %v, want %v", got, want)
	}

	for _, empty := range []string{"", "null\n", "{}\n"} {
		got, err := declaredIntegrationDomains(empty)
		if err != nil {
			t.Fatalf("empty configuration %q: %v", empty, err)
		}
		if len(got) != 0 {
			t.Fatalf("empty configuration %q returned domains %v", empty, got)
		}
	}
	if _, err := declaredIntegrationDomains("- not\n- a\n- mapping\n"); err == nil {
		t.Fatal("a non-mapping root must be rejected")
	}
	if _, err := declaredIntegrationDomains("key: [unclosed\n"); err == nil {
		t.Fatal("invalid YAML must be rejected")
	}
}

func TestBuildIntegrationObservation(t *testing.T) {
	declared := []string{"homeassistant", "recorder", "supla"}
	observation := buildIntegrationObservation("hash", declared, []string{"homeassistant", "recorder", "http"}, 7)
	if observation.ConfigHash != "hash" || observation.ObservedGeneration != 7 {
		t.Fatalf("unexpected observation metadata: %#v", observation)
	}
	if !slices.Equal(observation.Declared, declared) {
		t.Fatalf("declared = %v, want %v", observation.Declared, declared)
	}
	if !slices.Equal(observation.Missing, []string{"supla"}) {
		t.Fatalf("missing = %v, want [supla]", observation.Missing)
	}
	caseSensitive := buildIntegrationObservation("hash", []string{"sensor"}, []string{"Sensor"}, 7)
	if !slices.Equal(caseSensitive.Missing, []string{"sensor"}) {
		t.Fatalf("component comparison must be case-sensitive: %#v", caseSensitive)
	}
}

func integrationPod(namespace, name, uid, containerID string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: types.UID(uid)},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:        homeAssistantContainerName,
			ContainerID: containerID,
			State:       corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}}},
	}
}

type integrationObservationFixture struct {
	ha        *hav1.HomeAssistant
	kube      client.Client
	server    *httptest.Server
	calls     atomic.Int32
	path      atomic.Value
	onRequest func()
}

func newIntegrationObservationFixture(
	t *testing.T, configuration string, responseStatus int, responseBody string, withToken bool,
) *integrationObservationFixture {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default", Generation: 4},
		Status: hav1.HomeAssistantStatus{
			Phase: hav1.PhaseRunning,
			Ready: true,
			Conditions: []metav1.Condition{{
				Type: conditionTypeReady, Status: metav1.ConditionTrue,
				Reason: "StatefulSetReady", ObservedGeneration: 4,
			}},
		},
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ha.Name + generatedConfigmapSuffix, Namespace: ha.Namespace},
		Data:       map[string]string{configurationYamlKey: configuration},
	}
	pod := integrationPod(ha.Namespace, ha.Name+"-0", "test-pod-uid", "test-container-id")
	objects := []client.Object{ha, configMap, pod}
	if withToken {
		objects = append(objects, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: ha.Name + "-homeassistant-api-token", Namespace: ha.Namespace},
			Data:       map[string][]byte{"token": []byte("test-token")},
		})
	}
	kube := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&hav1.HomeAssistant{}).
		WithObjects(objects...).
		Build()

	fixture := &integrationObservationFixture{ha: ha, kube: kube}
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.calls.Add(1)
		if fixture.onRequest != nil {
			fixture.onRequest()
		}
		fixture.path.Store(r.Method + " " + r.URL.Path)
		if got := r.Header.Get("Authorization"); withToken && got != "Bearer test-token" {
			t.Errorf("Authorization = %q, want Bearer test-token", got)
		}
		if responseStatus != 0 {
			w.WriteHeader(responseStatus)
		}
		_, _ = w.Write([]byte(responseBody))
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *integrationObservationFixture) reconciler() *HomeAssistantReconciler {
	return &HomeAssistantReconciler{
		Client: f.kube,
		Scheme: f.kube.Scheme(),
		NewHAClient: func(string) *haclient.Client {
			return haclient.NewClient(f.server.URL)
		},
	}
}

func (f *integrationObservationFixture) stored(t *testing.T) *hav1.HomeAssistant {
	t.Helper()
	out := &hav1.HomeAssistant{}
	if err := f.kube.Get(context.Background(), client.ObjectKeyFromObject(f.ha), out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestObserveDeclaredIntegrations(t *testing.T) {
	const configuration = "homeassistant:\n  name: Home\nrecorder:\nsupla:\n"
	tests := []struct {
		name           string
		ready          bool
		configuration  string
		withToken      bool
		responseStatus int
		responseBody   string
		wantStatus     metav1.ConditionStatus
		wantReason     string
		wantMissing    []string
		wantHTTPCalls  int32
	}{
		{
			name: "all declared integrations loaded", ready: true, configuration: configuration, withToken: true,
			responseStatus: http.StatusOK,
			responseBody:   `{"state":"RUNNING","components":["homeassistant","recorder","supla","http"]}`,
			wantStatus:     metav1.ConditionTrue, wantReason: reasonIntegrationsLoaded, wantHTTPCalls: 1,
		},
		{
			name: "missing declared integration", ready: true, configuration: configuration, withToken: true,
			responseStatus: http.StatusOK,
			responseBody:   `{"state":"RUNNING","components":["homeassistant","recorder","http"]}`,
			wantStatus:     metav1.ConditionFalse, wantReason: reasonDeclaredIntegrationNotRunning,
			wantMissing: []string{"supla"}, wantHTTPCalls: 1,
		},
		{
			name: "no top-level integrations declared", ready: true, configuration: "{}\n", withToken: true,
			responseStatus: http.StatusOK,
			responseBody:   `{"state":"RUNNING","components":["homeassistant"]}`,
			wantStatus:     metav1.ConditionTrue, wantReason: reasonNoIntegrationsDeclared, wantHTTPCalls: 1,
		},
		{
			name: "api unavailable", ready: true, configuration: configuration, withToken: true,
			responseStatus: http.StatusServiceUnavailable, responseBody: `unavailable`,
			wantStatus: metav1.ConditionUnknown, wantReason: reasonIntegrationObservationUnavailable, wantHTTPCalls: 1,
		},
		{
			name: "home assistant still starting", ready: true, configuration: configuration, withToken: true,
			responseStatus: http.StatusOK,
			responseBody:   `{"state":"STARTING","components":["homeassistant"]}`,
			wantStatus:     metav1.ConditionUnknown, wantReason: reasonIntegrationObservationUnavailable, wantHTTPCalls: 1,
		},
		{
			name: "token unavailable", ready: true, configuration: configuration, withToken: false,
			wantStatus: metav1.ConditionUnknown, wantReason: reasonTokenNotAvailable, wantHTTPCalls: 0,
		},
		{
			name: "configuration cannot be parsed", ready: true, configuration: "- not a mapping\n", withToken: true,
			wantStatus: metav1.ConditionUnknown, wantReason: reasonIntegrationObservationUnavailable, wantHTTPCalls: 0,
		},
		{
			name: "instance not ready", ready: false, configuration: configuration, withToken: true,
			wantStatus: metav1.ConditionUnknown, wantReason: reasonIntegrationObservationUnavailable, wantHTTPCalls: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newIntegrationObservationFixture(t, tt.configuration, tt.responseStatus, tt.responseBody, tt.withToken)
			fixture.ha.Status.Ready = tt.ready
			// Store an old observation to verify unavailable states clear it.
			fixture.ha.Status.IntegrationObservation = &hav1.IntegrationObservation{
				ConfigHash: "old", Declared: []string{"supla"}, Missing: []string{"supla"}, ObservedGeneration: 4,
			}
			if err := fixture.kube.Status().Update(context.Background(), fixture.ha); err != nil {
				t.Fatal(err)
			}

			if err := fixture.reconciler().observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
				t.Fatal(err)
			}
			if got := fixture.calls.Load(); got != tt.wantHTTPCalls {
				t.Fatalf("HTTP calls = %d, want %d", got, tt.wantHTTPCalls)
			}
			if tt.wantHTTPCalls > 0 {
				if got, _ := fixture.path.Load().(string); got != "GET /api/config" {
					t.Fatalf("request = %q, want GET /api/config", got)
				}
			}

			stored := fixture.stored(t)
			condition := meta.FindStatusCondition(stored.Status.Conditions, conditionTypeIntegrationsReady)
			if condition == nil {
				t.Fatal("IntegrationsReady condition missing")
			}
			if condition.Status != tt.wantStatus || condition.Reason != tt.wantReason {
				t.Fatalf("condition = %#v, want status=%s reason=%s", condition, tt.wantStatus, tt.wantReason)
			}
			if condition.ObservedGeneration != 4 {
				t.Fatalf("condition observedGeneration = %d, want 4", condition.ObservedGeneration)
			}

			if tt.wantStatus != metav1.ConditionTrue && tt.wantStatus != metav1.ConditionFalse {
				if stored.Status.IntegrationObservation != nil {
					t.Fatalf("unavailable observation must be cleared: %#v", stored.Status.IntegrationObservation)
				}
				return
			}
			observation := stored.Status.IntegrationObservation
			if observation == nil {
				t.Fatal("successful observation is missing from status")
			}
			if tt.wantStatus == metav1.ConditionTrue && tt.wantReason == reasonNoIntegrationsDeclared {
				if len(observation.Declared) != 0 || len(observation.Missing) != 0 {
					t.Fatalf("unexpected observation for empty declaration: %#v", observation)
				}
				return
			}
			if observation.ConfigHash != calculateConfigHash(tt.configuration) {
				t.Fatalf("configHash = %q, want %q", observation.ConfigHash, calculateConfigHash(tt.configuration))
			}
			if observation.PodUID != "test-pod-uid" {
				t.Fatalf("podUID = %q, want test-pod-uid", observation.PodUID)
			}
			if observation.ContainerID != "test-container-id" {
				t.Fatalf("containerID = %q, want test-container-id", observation.ContainerID)
			}
			if !slices.Equal(observation.Declared, []string{"homeassistant", "recorder", "supla"}) {
				t.Fatalf("declared = %v", observation.Declared)
			}
			if !slices.Equal(observation.Missing, tt.wantMissing) {
				t.Fatalf("missing = %v, want %v", observation.Missing, tt.wantMissing)
			}
			if len(tt.wantMissing) > 0 && !strings.Contains(condition.Message, "supla") {
				t.Fatalf("condition message does not list missing domain: %q", condition.Message)
			}
		})
	}
}

func TestObserveDeclaredIntegrationsIsIdempotent(t *testing.T) {
	fixture := newIntegrationObservationFixture(t,
		"homeassistant:\nsupla:\n", http.StatusOK,
		`{"state":"running","components":["homeassistant"]}`, true)
	reconciler := fixture.reconciler()
	if err := reconciler.observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
		t.Fatal(err)
	}
	first := fixture.stored(t)
	firstTransition := meta.FindStatusCondition(first.Status.Conditions, conditionTypeIntegrationsReady).LastTransitionTime
	time.Sleep(5 * time.Millisecond)

	if err := reconciler.observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
		t.Fatal(err)
	}
	second := fixture.stored(t)
	secondCondition := meta.FindStatusCondition(second.Status.Conditions, conditionTypeIntegrationsReady)
	if !secondCondition.LastTransitionTime.Equal(&firstTransition) {
		t.Fatal("identical observation rewrote lastTransitionTime")
	}
	if second.ResourceVersion != first.ResourceVersion {
		t.Fatalf("identical observation rewrote status: %s -> %s", first.ResourceVersion, second.ResourceVersion)
	}
}

func TestObserveDeclaredIntegrationsSkipsBeforeBootstrapCompletes(t *testing.T) {
	fixture := newIntegrationObservationFixture(t, "supla:\n", http.StatusOK,
		`{"state":"running","components":[]}`, true)
	fixture.ha.Spec.Bootstrap = &hav1.BootstrapSpec{Enabled: true}
	fixture.ha.Status.Bootstrap = &hav1.BootstrapStatus{Completed: false}

	if err := fixture.reconciler().observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
		t.Fatal(err)
	}
	if fixture.calls.Load() != 0 {
		t.Fatalf("observation must not call HA before bootstrap completes, calls=%d", fixture.calls.Load())
	}
	if len(fixture.stored(t).Status.Conditions) != 1 {
		t.Fatal("observation must not add conditions before bootstrap completes")
	}
}

func TestObserveDeclaredIntegrationsDiscardsPodReplacementDuringRequest(t *testing.T) {
	fixture := newIntegrationObservationFixture(t,
		"homeassistant:\nsupla:\n", http.StatusOK,
		`{"state":"RUNNING","components":["homeassistant","supla"]}`, true)
	fixture.onRequest = func() {
		pod := &corev1.Pod{}
		if err := fixture.kube.Get(context.Background(), client.ObjectKey{
			Namespace: fixture.ha.Namespace, Name: fixture.ha.Name + "-0",
		}, pod); err != nil {
			t.Errorf("get pod during request: %v", err)
			return
		}
		pod.UID = "replacement-pod-uid"
		if err := fixture.kube.Update(context.Background(), pod); err != nil {
			t.Errorf("replace pod during request: %v", err)
		}
	}

	if err := fixture.reconciler().observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
		t.Fatal(err)
	}
	stored := fixture.stored(t)
	if stored.Status.IntegrationObservation != nil {
		t.Fatalf("observation from a replaced pod must be discarded: %#v", stored.Status.IntegrationObservation)
	}
	condition := meta.FindStatusCondition(stored.Status.Conditions, conditionTypeIntegrationsReady)
	if condition == nil || condition.Status != metav1.ConditionUnknown ||
		condition.Reason != reasonIntegrationObservationUnavailable {
		t.Fatalf("pod replacement during request must mark observation unavailable: %#v", condition)
	}
}

func TestObserveDeclaredIntegrationsDiscardsContainerRestartDuringRequest(t *testing.T) {
	fixture := newIntegrationObservationFixture(t,
		"homeassistant:\nsupla:\n", http.StatusOK,
		`{"state":"RUNNING","components":["homeassistant","supla"]}`, true)
	fixture.onRequest = func() {
		pod := &corev1.Pod{}
		if err := fixture.kube.Get(context.Background(), client.ObjectKey{
			Namespace: fixture.ha.Namespace, Name: fixture.ha.Name + "-0",
		}, pod); err != nil {
			t.Errorf("get pod during request: %v", err)
			return
		}
		pod.Status.ContainerStatuses[0].ContainerID = "replacement-container-id"
		if err := fixture.kube.Status().Update(context.Background(), pod); err != nil {
			t.Errorf("restart container during request: %v", err)
		}
	}

	if err := fixture.reconciler().observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
		t.Fatal(err)
	}
	stored := fixture.stored(t)
	if stored.Status.IntegrationObservation != nil {
		t.Fatalf("observation from a restarted container must be discarded: %#v", stored.Status.IntegrationObservation)
	}
	condition := meta.FindStatusCondition(stored.Status.Conditions, conditionTypeIntegrationsReady)
	if condition == nil || condition.Status != metav1.ConditionUnknown ||
		condition.Reason != reasonIntegrationObservationUnavailable {
		t.Fatalf("container restart during request must mark observation unavailable: %#v", condition)
	}
}

func TestIntegrationNotRunningMessageIsBounded(t *testing.T) {
	short := []string{"supla", "recorder"}
	if got := integrationNotRunningMessage(short); got != "Declared integrations not present in the running instance: supla, recorder" {
		t.Fatalf("unexpected short message: %q", got)
	}
	many := make([]string, 400)
	for i := range many {
		many[i] = fmt.Sprintf("integration_%03d_%s", i, strings.Repeat("x", 24))
	}
	got := integrationNotRunningMessage(many)
	if len(got) > maxIntegrationConditionMessageBytes {
		t.Fatalf("message length = %d, want <= %d", len(got), maxIntegrationConditionMessageBytes)
	}
	if !strings.HasPrefix(got, "Declared integrations not present in the running instance: ") ||
		!strings.HasSuffix(got, ", ...") {
		t.Fatalf("unexpected bounded message shape: %q", got)
	}
	huge := []string{strings.Repeat("a", maxIntegrationConditionMessageBytes*4)}
	got = integrationNotRunningMessage(huge)
	if len(got) > maxIntegrationConditionMessageBytes {
		t.Fatalf("single huge domain message length = %d, want <= %d", len(got), maxIntegrationConditionMessageBytes)
	}
}

func TestObserveDeclaredIntegrationsBoundsConditionMessageButKeepsStructuredResult(t *testing.T) {
	var config strings.Builder
	const count = maxDeclaredIntegrationDomains
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("integration_%03d_%s", i, strings.Repeat("x", 44))
		if len(name) > maxIntegrationDomainNameBytes {
			t.Fatalf("test domain %q exceeds %d bytes", name, maxIntegrationDomainNameBytes)
		}
		fmt.Fprintf(&config, "%s:\n", name)
	}
	fixture := newIntegrationObservationFixture(t, config.String(), http.StatusOK,
		`{"state":"RUNNING","components":[]}`, true)
	if err := fixture.reconciler().observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
		t.Fatal(err)
	}
	stored := fixture.stored(t)
	condition := meta.FindStatusCondition(stored.Status.Conditions, conditionTypeIntegrationsReady)
	if condition == nil || condition.Status != metav1.ConditionFalse ||
		condition.Reason != reasonDeclaredIntegrationNotRunning {
		t.Fatalf("unexpected IntegrationsReady condition: %#v", condition)
	}
	if len(condition.Message) > maxIntegrationConditionMessageBytes {
		t.Fatalf("condition message length = %d, want <= %d", len(condition.Message), maxIntegrationConditionMessageBytes)
	}
	observation := stored.Status.IntegrationObservation
	if observation == nil || len(observation.Missing) != count {
		t.Fatalf("structured observation lost entries: %#v", observation)
	}
}

func TestFindHomeAssistantForPod(t *testing.T) {
	r := &HomeAssistantReconciler{}
	pod := integrationPod("default", "home-0", "pod-uid", "container-id")
	pod.Labels = map[string]string{
		labelAppManagedBy: "homeassistant-operator",
		labelAppName:      "homeassistant",
		labelAppInstance:  "home",
	}
	requests := r.findHomeAssistantForPod(context.Background(), pod)
	if len(requests) != 1 || requests[0].Name != "home" || requests[0].Namespace != "default" {
		t.Fatalf("unexpected pod mapping: %#v", requests)
	}
	foreign := integrationPod("default", "other-0", "pod-uid", "container-id")
	if got := r.findHomeAssistantForPod(context.Background(), foreign); len(got) != 0 {
		t.Fatalf("foreign pod must not map to HomeAssistant: %#v", got)
	}
}

func TestDeclaredIntegrationDomainsBudget(t *testing.T) {
	var tooMany strings.Builder
	for i := 0; i <= maxDeclaredIntegrationDomains; i++ {
		fmt.Fprintf(&tooMany, "domain_%03d:\n", i)
	}
	if _, err := declaredIntegrationDomains(tooMany.String()); err == nil {
		t.Fatal("configuration exceeding the declared-domain count budget must be rejected")
	}
	tooLong := strings.Repeat("a", maxIntegrationDomainNameBytes+1) + ":\n"
	if _, err := declaredIntegrationDomains(tooLong); err == nil {
		t.Fatal("domain name exceeding the length budget must be rejected")
	}
}

func TestObserveDeclaredIntegrationsRejectsOversizedDomainSet(t *testing.T) {
	var config strings.Builder
	for i := 0; i <= maxDeclaredIntegrationDomains; i++ {
		fmt.Fprintf(&config, "domain_%03d:\n", i)
	}
	fixture := newIntegrationObservationFixture(t, config.String(), http.StatusOK,
		`{"state":"RUNNING","components":[]}`, true)
	if err := fixture.reconciler().observeDeclaredIntegrations(context.Background(), fixture.ha); err != nil {
		t.Fatal(err)
	}
	stored := fixture.stored(t)
	if stored.Status.IntegrationObservation != nil {
		t.Fatalf("oversized domain set must not be stored: %#v", stored.Status.IntegrationObservation)
	}
	condition := meta.FindStatusCondition(stored.Status.Conditions, conditionTypeIntegrationsReady)
	if condition == nil || condition.Status != metav1.ConditionUnknown ||
		condition.Reason != reasonIntegrationObservationUnavailable ||
		strings.Contains(condition.Message, "domain_064") {
		t.Fatalf("unexpected condition for oversized domain set: %#v", condition)
	}
}

func TestObserveDeclaredIntegrationsDoesNotLogConfigErrorBody(t *testing.T) {
	const sentinel = "workload-controlled-secret-body"
	fixture := newIntegrationObservationFixture(t, "homeassistant:\nsupla:\n", http.StatusInternalServerError, sentinel, true)
	var logs bytes.Buffer
	ctx := logf.IntoContext(context.Background(),
		zap.New(zap.WriteTo(&logs), zap.Level(zapcore.DebugLevel)))
	if err := fixture.reconciler().observeDeclaredIntegrations(ctx, fixture.ha); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), sentinel) {
		t.Fatalf("workload response body leaked into operator log: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "Home Assistant config API unavailable for integration observation") ||
		!strings.Contains(logs.String(), "errorType") || !strings.Contains(logs.String(), "statusCode") {
		t.Fatalf("classified log entry missing: %s", logs.String())
	}
	stored := fixture.stored(t)
	condition := meta.FindStatusCondition(stored.Status.Conditions, conditionTypeIntegrationsReady)
	if condition == nil || strings.Contains(condition.Message, sentinel) {
		t.Fatalf("condition leaked workload body: %#v", condition)
	}
}

func TestIntegrationObservationLogOmitsWorkloadErrorText(t *testing.T) {
	const sentinel = "workload-controlled-secret-body"
	err := &haclient.Error{
		Type: haclient.ErrorTypeHTTP, StatusCode: http.StatusInternalServerError,
		Message: sentinel, Err: errors.New(sentinel),
	}
	fields := integrationObservationLogFields(err)
	if fields[1] != string(haclient.ErrorTypeHTTP) || fields[3] != http.StatusInternalServerError {
		t.Fatalf("unexpected classified fields: %v", fields)
	}
	var logs bytes.Buffer
	logIntegrationObservationError(zap.New(zap.WriteTo(&logs), zap.Level(zapcore.DebugLevel)), err)
	out := logs.String()
	if !strings.Contains(out, "Home Assistant config API unavailable for integration observation") ||
		!strings.Contains(out, "errorType") || !strings.Contains(out, "statusCode") {
		t.Fatalf("classified log entry missing: %s", out)
	}
	if strings.Contains(out, sentinel) {
		t.Fatalf("classified log leaked workload error text: %s", out)
	}
	generic := integrationObservationLogFields(errors.New(sentinel))
	if rendered := fmt.Sprint(generic); strings.Contains(rendered, sentinel) || len(generic) != 2 {
		t.Fatalf("generic error classification leaked text: %v", generic)
	}
}
