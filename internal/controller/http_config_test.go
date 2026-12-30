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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

// --- pure merge / compare ---------------------------------------------------

// haDefaults is the shape Home Assistant reports in the `default` field of
// http/config — i.e. with its own schema defaults filled in.
func haDefaults() haclient.HTTPConfigData {
	return haclient.HTTPConfigData{
		"cors_allowed_origins":     []interface{}{"https://cast.home-assistant.io"},
		"login_attempts_threshold": float64(-1),
		"ip_ban_enabled":           true,
		"ssl_profile":              "modern",
		"use_x_frame_options":      true,
		"server_port":              float64(8123),
	}
}

// haStable is `stable` as HA returns it: defaults filled in, plus metadata.
func haStable(extra haclient.HTTPConfigData) haclient.HTTPConfigData {
	s := haDefaults()
	s["created_at"] = "2026-08-01T00:00:00+00:00"
	s["error"] = nil
	s["error_message"] = nil
	for k, v := range extra {
		s[k] = v
	}
	return s
}

func TestDesiredHTTPConfig_NoResourceHTTP_EqualsStable(t *testing.T) {
	resp := &haclient.HTTPConfigResponse{Default: haDefaults(), Stable: haStable(nil)}
	desired := desiredHTTPConfig(resp, nil)
	if !httpConfigEqual(desired, resp.Stable) {
		t.Fatalf("desired should equal stable when the resource has no http:\n desired=%#v", desired)
	}
}

func TestDesiredHTTPConfig_PassesThroughUnknownKeys(t *testing.T) {
	resp := &haclient.HTTPConfigResponse{
		Default: haDefaults(),
		Stable:  haStable(haclient.HTTPConfigData{"some_future_option": "keepme"}),
	}
	desired := desiredHTTPConfig(resp, haclient.HTTPConfigData{"cors_allowed_origins": []interface{}{"https://x"}})
	if desired["some_future_option"] != "keepme" {
		t.Fatalf("unknown key not passed through: %#v", desired)
	}
	if !httpConfigEqual(desired, haStable(haclient.HTTPConfigData{
		"some_future_option":   "keepme",
		"cors_allowed_origins": []interface{}{"https://x"},
	})) {
		t.Fatalf("desired mismatch: %#v", desired)
	}
}

func TestDesiredHTTPConfig_ResourceWins(t *testing.T) {
	resp := &haclient.HTTPConfigResponse{Default: haDefaults(), Stable: haStable(nil)}
	desired := desiredHTTPConfig(resp, haclient.HTTPConfigData{"ip_ban_enabled": false})
	if desired["ip_ban_enabled"] != false {
		t.Fatalf("resource value did not win: %#v", desired)
	}
}

// The operator must not change the port. server_port is a known key; when the
// resource is silent it falls to HA's own default (8123) — no divergence.
func TestDesiredHTTPConfig_DoesNotChangePortWhenSilent(t *testing.T) {
	resp := &haclient.HTTPConfigResponse{
		Default: haDefaults(),
		Stable:  haStable(haclient.HTTPConfigData{"server_port": float64(8123)}),
	}
	desired := desiredHTTPConfig(resp, haclient.HTTPConfigData{"use_x_forwarded_for": true})
	if !httpConfigEqual(desired, haStable(haclient.HTTPConfigData{"use_x_forwarded_for": true})) {
		t.Fatalf("port drifted: %#v", desired)
	}
}

func TestHTTPConfigEqual_CanonicalisesTrustedProxies(t *testing.T) {
	x := haclient.HTTPConfigData{"trusted_proxies": []interface{}{"10.0.0.5"}}
	y := haclient.HTTPConfigData{"trusted_proxies": []interface{}{"10.0.0.5/32"}}
	if !httpConfigEqual(x, y) {
		t.Fatalf("canonicalisation not applied in compare")
	}
	a := haclient.HTTPConfigData{"trusted_proxies": []interface{}{"192.168.1.0/24"}}
	if httpConfigEqual(a, haclient.HTTPConfigData{"trusted_proxies": []interface{}{"10.0.0.0/8"}}) {
		t.Fatalf("different proxies compared equal")
	}
}

// --- reconcileHTTPConfig with a mock Home Assistant ------------------------

type wsCall struct {
	typ    string
	config interface{}
}

// mockHA is a Home Assistant WebSocket stub for the http config commands.
type mockHA struct {
	mu      sync.Mutex
	stable  haclient.HTTPConfigData
	pending haclient.HTTPConfigData
	restart bool
	noAPI   bool // behaves like Home Assistant older than 2026.8
	calls   []wsCall
	srv     *httptest.Server
}

func newMockHA(t *testing.T, stable haclient.HTTPConfigData) *mockHA {
	t.Helper()
	m := &mockHA{stable: stable}
	up := websocket.Upgrader{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]interface{}{"type": "auth_required"})
		var a map[string]interface{}
		_ = conn.ReadJSON(&a)
		_ = conn.WriteJSON(map[string]interface{}{"type": "auth_ok"})
		for {
			var cmd map[string]interface{}
			if err := conn.ReadJSON(&cmd); err != nil {
				return
			}
			_ = conn.WriteJSON(m.handle(cmd))
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockHA) url() string { return "ws" + strings.TrimPrefix(m.srv.URL, "http") }

func (m *mockHA) newClient(string) *haclient.Client { return haclient.NewClient(m.url()) }

func (m *mockHA) handle(cmd map[string]interface{}) map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := cmd["id"]
	if m.noAPI {
		return map[string]interface{}{"id": id, "type": "result", "success": false,
			"error": map[string]interface{}{"code": "unknown_command", "message": "Unknown command."}}
	}
	switch cmd["type"] {
	case "http/config":
		m.calls = append(m.calls, wsCall{typ: "http/config"})
		return map[string]interface{}{"id": id, "type": "result", "success": true, "result": map[string]interface{}{
			"stable": m.stable, "pending": m.pending, "revert_at": nil,
			"active_config_type": "stable", "default": haDefaults(),
		}}
	case "http/config/configure":
		m.calls = append(m.calls, wsCall{typ: "http/config/configure", config: cmd["config"]})
		if cmd["config"] == nil {
			m.pending = nil
		} else {
			mc, _ := cmd["config"].(map[string]interface{})
			m.pending = haclient.HTTPConfigData(mc)
		}
		return map[string]interface{}{"id": id, "type": "result", "success": true,
			"result": map[string]interface{}{"restart": m.restart}}
	case "http/config/promote":
		m.calls = append(m.calls, wsCall{typ: "http/config/promote"})
		if m.pending != nil {
			m.stable = m.pending
			m.pending = nil
		}
		return map[string]interface{}{"id": id, "type": "result", "success": true, "result": nil}
	}
	return map[string]interface{}{"id": id, "type": "result", "success": false,
		"error": map[string]interface{}{"code": "unknown_command", "message": "unknown"}}
}

func (m *mockHA) countConfigure() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.calls {
		if c.typ == "http/config/configure" {
			n++
		}
	}
	return n
}

func newHTTPConfigTestReconciler(m *mockHA) (
	*HomeAssistantConfigurationReconciler, *events.FakeRecorder, *hav1.HomeAssistantConfiguration,
) {
	scheme := runtime.NewScheme()
	_ = hav1.AddToScheme(scheme)
	cfg := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "cfg", Namespace: "default"},
		Spec:       hav1.HomeAssistantConfigurationSpec{HomeAssistantRef: hav1.HomeAssistantReference{Name: "ha"}},
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(cfg).WithStatusSubresource(&hav1.HomeAssistantConfiguration{}).Build()
	rec := events.NewFakeRecorder(16)
	r := &HomeAssistantConfigurationReconciler{Client: cl, Scheme: scheme, Recorder: rec}
	if m != nil {
		r.NewHAClient = m.newClient
	}
	return r, rec, cfg
}

func haObj() *hav1.HomeAssistant {
	return &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "ha", Namespace: "default"}}
}

func condOf(cfg *hav1.HomeAssistantConfiguration) *metav1.Condition {
	return meta.FindStatusCondition(cfg.Status.Conditions, conditionHTTPConfigReady)
}

// A realistic stable (HA defaults filled in, plus metadata) with no http: in
// the resource: the operator must NOT send a single configure, however many
// times it runs. This is exactly the case the earlier attempt looped on.
func TestReconcileHTTPConfig_NoWriteWhenNoChange(t *testing.T) {
	m := newMockHA(t, haStable(nil))
	r, _, cfg := newHTTPConfigTestReconciler(m)
	dec := httpConfigDecision{path: httpPathAPI, token: "tok",
		resp: &haclient.HTTPConfigResponse{Default: haDefaults(), Stable: haStable(nil)}}

	for i := 0; i < 10; i++ {
		r.reconcileHTTPConfig(context.Background(), cfg, haObj(), dec, nil, true)
	}
	if n := m.countConfigure(); n != 0 {
		t.Fatalf("expected zero configure calls, got %d", n)
	}
	if c := condOf(cfg); c == nil || c.Status != metav1.ConditionTrue || c.Reason != reasonHTTPConfigApplied {
		t.Fatalf("condition = %+v", c)
	}
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceAPI {
		t.Fatalf("source = %q", cfg.Status.HTTPConfigSource)
	}
}

// A diff is sent, then confirmed (promoted) on the next reconcile.
func TestReconcileHTTPConfig_ConfigureThenPromote(t *testing.T) {
	m := newMockHA(t, haStable(nil))
	r, _, cfg := newHTTPConfigTestReconciler(m)
	want := haclient.HTTPConfigData{"use_x_forwarded_for": true, "trusted_proxies": []interface{}{"10.0.0.0/8"}}
	mkDec := func() httpConfigDecision {
		resp, _ := m.newClient("").GetHTTPConfig(context.Background(), "tok")
		return httpConfigDecision{path: httpPathAPI, token: "tok", resp: resp}
	}

	r.reconcileHTTPConfig(context.Background(), cfg, haObj(), mkDec(), want, true)
	if m.countConfigure() != 1 {
		t.Fatalf("expected 1 configure, got %d", m.countConfigure())
	}
	// next reconcile: pending now matches → promote
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(), mkDec(), want, true)
	promoted := false
	for _, c := range m.calls {
		if c.typ == "http/config/promote" {
			promoted = true
		}
	}
	if !promoted {
		t.Fatalf("expected a promote call; calls=%+v", m.calls)
	}
	// steady state: no further configure
	before := m.countConfigure()
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(), mkDec(), want, true)
	if m.countConfigure() != before {
		t.Fatalf("configure sent again in steady state")
	}
	if c := condOf(cfg); c == nil || c.Reason != reasonHTTPConfigApplied {
		t.Fatalf("condition = %+v", c)
	}
}

// No API support -> YAML path, zero writes to Home Assistant.
func TestReconcileHTTPConfig_YAMLPath(t *testing.T) {
	r, _, cfg := newHTTPConfigTestReconciler(nil)
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(),
		httpConfigDecision{path: httpPathYAML, token: "tok"}, nil, true)
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceYAML {
		t.Fatalf("source = %q", cfg.Status.HTTPConfigSource)
	}
	if c := condOf(cfg); c == nil || c.Status != metav1.ConditionTrue || c.Reason != reasonHTTPConfigManagedInYAML {
		t.Fatalf("condition = %+v", c)
	}
}

// Every answered probe decides the path on its own, whatever came before, so
// a Home Assistant that gains the API (2026.8 upgrade) — or loses it (rollback)
// — is followed without any operator restart or leftover state.
func TestReconcileHTTPConfig_PathSwitchIsStateless(t *testing.T) {
	m := newMockHA(t, haStable(nil))
	r, _, cfg := newHTTPConfigTestReconciler(m)
	apiDec := func() httpConfigDecision {
		resp, _ := m.newClient("").GetHTTPConfig(context.Background(), "tok")
		return httpConfigDecision{path: httpPathAPI, token: "tok", resp: resp}
	}
	yamlDec := httpConfigDecision{path: httpPathYAML, token: "tok"}

	// old HA -> new HA -> old HA again
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(), yamlDec, nil, true)
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceYAML {
		t.Fatalf("step 1 source = %q", cfg.Status.HTTPConfigSource)
	}
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(), apiDec(), nil, true)
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceAPI {
		t.Fatalf("step 2 source = %q", cfg.Status.HTTPConfigSource)
	}
	if c := condOf(cfg); c == nil || c.Reason != reasonHTTPConfigApplied {
		t.Fatalf("step 2 condition = %+v", c)
	}
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(), yamlDec, nil, true)
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceYAML {
		t.Fatalf("step 3 source = %q", cfg.Status.HTTPConfigSource)
	}
	if c := condOf(cfg); c == nil || c.Reason != reasonHTTPConfigManagedInYAML {
		t.Fatalf("step 3 condition = %+v", c)
	}
	if m.countConfigure() != 0 {
		t.Fatalf("YAML steps must not write to HA")
	}
}

// An unreadable http: include is reported as not applied — it stays in
// configuration.yaml where a 2026.8+ Home Assistant ignores it.
func TestReconcileHTTPConfig_UnreadableSection(t *testing.T) {
	m := newMockHA(t, haStable(nil))
	r, _, cfg := newHTTPConfigTestReconciler(m)
	resp, _ := m.newClient("").GetHTTPConfig(context.Background(), "tok")
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(),
		httpConfigDecision{path: httpPathAPI, token: "tok", resp: resp}, nil, false)
	if c := condOf(cfg); c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonHTTPConfigUnreadable {
		t.Fatalf("condition = %+v", c)
	}
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceYAML {
		t.Fatalf("source = %q (unreadable section stays in YAML)", cfg.Status.HTTPConfigSource)
	}
	if m.countConfigure() != 0 {
		t.Fatalf("must not configure an unreadable section")
	}
}

// Cannot probe yet -> Unknown condition, requeue, no source set.
func TestReconcileHTTPConfig_Undetermined(t *testing.T) {
	r, _, cfg := newHTTPConfigTestReconciler(nil)
	res := r.reconcileHTTPConfig(context.Background(), cfg, haObj(),
		httpConfigDecision{path: httpPathUndetermined}, nil, true)
	if res.RequeueAfter == 0 {
		t.Fatalf("expected a requeue")
	}
	if c := condOf(cfg); c == nil || c.Status != metav1.ConditionUnknown || c.Reason != reasonHTTPConfigWaiting {
		t.Fatalf("condition = %+v", c)
	}
}

// A pending change the operator did not send is not promoted.
func TestReconcileHTTPConfig_ForeignPending(t *testing.T) {
	m := newMockHA(t, haStable(nil))
	m.pending = haStable(haclient.HTTPConfigData{"cors_allowed_origins": []interface{}{"https://someone-elses-ui"}})
	r, rec, cfg := newHTTPConfigTestReconciler(m)
	resp, _ := m.newClient("").GetHTTPConfig(context.Background(), "tok")
	dec := httpConfigDecision{path: httpPathAPI, token: "tok", resp: resp}

	r.reconcileHTTPConfig(context.Background(), cfg, haObj(), dec, nil, true)
	for _, c := range m.calls {
		if c.typ == "http/config/promote" {
			t.Fatalf("operator promoted a foreign pending change")
		}
	}
	if c := condOf(cfg); c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonHTTPConfigForeign {
		t.Fatalf("condition = %+v", c)
	}
	if !drainHasEvent(rec, eventHTTPConfigForeignChange) {
		t.Fatalf("expected %s event", eventHTTPConfigForeignChange)
	}
}

// A rejected pending is cleared and reported, then a corrected configuration
// can go through.
func TestReconcileHTTPConfig_RejectedThenRecovers(t *testing.T) {
	m := newMockHA(t, haStable(nil))
	m.pending = haStable(haclient.HTTPConfigData{"error": "invalid", "error_message": "bad ssl path"})
	r, rec, cfg := newHTTPConfigTestReconciler(m)
	resp, _ := m.newClient("").GetHTTPConfig(context.Background(), "tok")

	r.reconcileHTTPConfig(context.Background(), cfg, haObj(),
		httpConfigDecision{path: httpPathAPI, token: "tok", resp: resp}, nil, true)
	if c := condOf(cfg); c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonHTTPConfigRejected {
		t.Fatalf("condition = %+v", c)
	}
	if !drainHasEvent(rec, eventHTTPConfigRejected) {
		t.Fatalf("expected %s event", eventHTTPConfigRejected)
	}
	cleared := false
	for _, c := range m.calls {
		if c.typ == "http/config/configure" && c.config == nil {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("rejected pending was not cleared")
	}
}

// When stable diverges from a value the resource sets, the operator sends the
// resource value back, reverting the outside change.
func TestReconcileHTTPConfig_RevertsExternalChange(t *testing.T) {
	m := newMockHA(t, haStable(haclient.HTTPConfigData{"ip_ban_enabled": false}))
	r, _, cfg := newHTTPConfigTestReconciler(m)
	resp, _ := m.newClient("").GetHTTPConfig(context.Background(), "tok")
	// resource says ip_ban_enabled: true (HA default), stable drifted to false
	r.reconcileHTTPConfig(context.Background(), cfg, haObj(),
		httpConfigDecision{path: httpPathAPI, token: "tok", resp: resp},
		haclient.HTTPConfigData{"ip_ban_enabled": true}, true)
	if m.countConfigure() != 1 {
		t.Fatalf("expected the external change to be reverted via configure, got %d calls", m.countConfigure())
	}
	sent, _ := m.calls[len(m.calls)-1].config.(map[string]interface{})
	if v, _ := sent["ip_ban_enabled"].(bool); v != true {
		t.Fatalf("configure did not carry the resource value: %#v", sent)
	}
}

func drainHasEvent(rec *events.FakeRecorder, reason string) bool {
	for {
		select {
		case e := <-rec.Events:
			if strings.Contains(e, reason) {
				return true
			}
		default:
			return false
		}
	}
}

// --- full reconcile while Home Assistant goes down and comes back -----------

const inlineHTTPConfig = "logger:\n  default: info\nhttp:\n  ip_ban_enabled: true\n"

// httpOutageEnv drives the whole Reconcile against a Home Assistant whose
// readiness the test controls.
type httpOutageEnv struct {
	t *testing.T
	r *HomeAssistantConfigurationReconciler
	m *mockHA
}

func newHTTPOutageEnv(t *testing.T) *httpOutageEnv {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		hav1.AddToScheme, corev1.AddToScheme, discoveryv1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "cfg", Namespace: "default", UID: "cfg-uid"},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "ha"},
			Configuration:    inlineHTTPConfig,
		},
	}
	token := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "ha-homeassistant-api-token", Namespace: "default"},
		Data:       map[string][]byte{"token": []byte("tok")},
	}
	slice := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ha", Namespace: "default",
			Labels: map[string]string{discoveryv1.LabelServiceName: "ha"},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
		Endpoints: []discoveryv1.Endpoint{{
			Addresses:  []string{"10.0.0.1"},
			Conditions: discoveryv1.EndpointConditions{Ready: boolPtr(false)},
		}},
	}
	m := newMockHA(t, haStable(nil))
	cl := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(cfg, haObj(), token, slice).
		WithStatusSubresource(&hav1.HomeAssistantConfiguration{}).Build()
	return &httpOutageEnv{t: t, m: m, r: &HomeAssistantConfigurationReconciler{
		Client: cl, Scheme: scheme, Recorder: events.NewFakeRecorder(16), NewHAClient: m.newClient,
	}}
}

func (e *httpOutageEnv) get(name string, obj client.Object) {
	e.t.Helper()
	if err := e.r.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: name}, obj); err != nil {
		e.t.Fatal(err)
	}
}

func (e *httpOutageEnv) update(obj client.Object) {
	e.t.Helper()
	if err := e.r.Update(context.Background(), obj); err != nil {
		e.t.Fatal(err)
	}
}

func (e *httpOutageEnv) setReady(ready bool) {
	e.t.Helper()
	slice := &discoveryv1.EndpointSlice{}
	e.get("ha", slice)
	slice.Endpoints[0].Conditions.Ready = boolPtr(ready)
	e.update(slice)
}

func (e *httpOutageEnv) setConfiguration(configuration string) {
	e.t.Helper()
	cfg := &hav1.HomeAssistantConfiguration{}
	e.get("cfg", cfg)
	cfg.Spec.Configuration = configuration
	e.update(cfg)
}

// reconcile runs one reconcile and returns the generated file, the hash whose
// change rolls the pod, and the resulting resource.
func (e *httpOutageEnv) reconcile() (file, restartHash string, cfg *hav1.HomeAssistantConfiguration) {
	e.t.Helper()
	req := ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "default", Name: "cfg"}}
	if _, err := e.r.Reconcile(context.Background(), req); err != nil {
		e.t.Fatal(err)
	}
	cm := &corev1.ConfigMap{}
	e.get("ha-configuration", cm)
	cfg = &hav1.HomeAssistantConfiguration{}
	e.get("cfg", cfg)
	return cm.Data[configurationYamlKey], cm.Annotations[configHashAnnotationKey], cfg
}

// deliverThroughAPI brings the environment to the state every outage test
// starts from: http: delivered through the API and absent from the file.
func (e *httpOutageEnv) deliverThroughAPI() (file, restartHash string) {
	e.t.Helper()
	e.setReady(true)
	file, restartHash, cfg := e.reconcile()
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceAPI || strings.Contains(file, "http:") {
		e.t.Fatalf("setup: source = %q, file:\n%s", cfg.Status.HTTPConfigSource, file)
	}
	return file, restartHash
}

// A reconcile while Home Assistant is down must not put http: back into the
// file: that would change the hash and roll the pod once more.
func TestReconcile_HTTPStaysOnAPIPathWhileDown(t *testing.T) {
	e := newHTTPOutageEnv(t)
	wantFile, wantHash := e.deliverThroughAPI()

	e.setReady(false)
	e.reconcile()
	file, hash, cfg := e.reconcile() // twice: every retry while down must be a no-op
	if file != wantFile {
		t.Errorf("generated file changed while Home Assistant was down:\n%s", file)
	}
	if hash != wantHash {
		t.Errorf("restart requested while Home Assistant was down: hash %q -> %q", wantHash, hash)
	}
	if c := condOf(cfg); c == nil || c.Status != metav1.ConditionUnknown || c.Reason != reasonHTTPConfigWaiting {
		t.Errorf("condition while down = %+v", c)
	}

	e.setReady(true)
	file, hash, cfg = e.reconcile()
	if file != wantFile || hash != wantHash {
		t.Errorf("recovery changed the file or requested a restart: hash %q -> %q\n%s", wantHash, hash, file)
	}
	if c := condOf(cfg); c == nil || c.Reason != reasonHTTPConfigApplied {
		t.Errorf("condition after recovery = %+v", c)
	}
}

// With no channel known yet, http: stays in the file so Home Assistant can read
// it on its first start.
func TestReconcile_HTTPStaysInFileOnFirstInstall(t *testing.T) {
	e := newHTTPOutageEnv(t)
	file, _, cfg := e.reconcile()
	if !strings.Contains(file, "ip_ban_enabled: true") {
		t.Fatalf("http: missing before the first probe:\n%s", file)
	}
	if cfg.Status.HTTPConfigSource != "" {
		t.Fatalf("source = %q before the first probe", cfg.Status.HTTPConfigSource)
	}
}

// A downgrade to a Home Assistant without the API gets http: back, with the
// restart it needs, as soon as the probe answers.
func TestReconcile_HTTPReturnsToFileAfterDowngrade(t *testing.T) {
	e := newHTTPOutageEnv(t)
	_, apiHash := e.deliverThroughAPI()

	e.setReady(false)
	e.reconcile()
	e.m.noAPI = true
	e.setReady(true)

	file, hash, cfg := e.reconcile()
	if !strings.Contains(file, "ip_ban_enabled: true") {
		t.Errorf("http: not restored after the downgrade:\n%s", file)
	}
	if hash == apiHash {
		t.Errorf("no restart requested, so the restored http: would not take effect")
	}
	if cfg.Status.HTTPConfigSource != hav1.HTTPConfigSourceYAML {
		t.Errorf("source = %q", cfg.Status.HTTPConfigSource)
	}
}

// An include cannot be delivered through the API, so it goes into the file even
// when the API was the last known channel.
func TestReconcile_HTTPIncludeWrittenWhileDown(t *testing.T) {
	e := newHTTPOutageEnv(t)
	e.deliverThroughAPI()

	e.setReady(false)
	e.setConfiguration("logger:\n  default: info\nhttp: !include http.yaml\n")
	if file, _, _ := e.reconcile(); !strings.Contains(file, "http: !include http.yaml") {
		t.Fatalf("include missing from the file:\n%s", file)
	}
}

// An external edit made while Home Assistant is down is reverted without http:,
// and still restarts: Home Assistant may start with the edited file.
func TestReconcile_ExternalEditRevertedWhileDown(t *testing.T) {
	for name, edit := range map[string]string{
		"http added":            "http:\n  ip_ban_enabled: false\n",
		"other section changed": "recorder:\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newHTTPOutageEnv(t)
			wantFile, _ := e.deliverThroughAPI()

			e.setReady(false)
			cm := &corev1.ConfigMap{}
			e.get("ha-configuration", cm)
			cm.Data[configurationYamlKey] += edit
			delete(cm.Annotations, configHashAnnotationKey)
			e.update(cm)

			file, hash, _ := e.reconcile()
			if file != wantFile {
				t.Errorf("external edit not reverted:\n%s", file)
			}
			if hash == "" {
				t.Errorf("no restart requested after reverting the edit")
			}
		})
	}
}

// Keeping http: out of the file must not hide a change elsewhere in it.
func TestReconcile_OtherChangeWhileDownStillRestarts(t *testing.T) {
	e := newHTTPOutageEnv(t)
	_, apiHash := e.deliverThroughAPI()

	e.setReady(false)
	e.setConfiguration(inlineHTTPConfig + "prometheus:\n")
	file, hash, _ := e.reconcile()
	if !strings.Contains(file, "prometheus:") || strings.Contains(file, "http:") {
		t.Errorf("unexpected file:\n%s", file)
	}
	if hash == apiHash {
		t.Errorf("restart for the new section was not requested")
	}
}

// Upgrading the operator while a previous version's http: is in the file of a
// Home Assistant on the API removes it without another restart.
func TestReconcile_LeftoverHTTPRemovedWhileDownWithoutRestart(t *testing.T) {
	e := newHTTPOutageEnv(t)
	wantFile, wantHash := e.deliverThroughAPI()

	e.setReady(false)
	cm := &corev1.ConfigMap{}
	e.get("ha-configuration", cm)
	cm.Data[configurationYamlKey] = "http:\n  ip_ban_enabled: true\n" + wantFile
	e.update(cm)
	cfg := &hav1.HomeAssistantConfiguration{}
	e.get("cfg", cfg)
	cfg.Status.ConfigHash = "hash-of-the-file-with-http"
	if err := e.r.Status().Update(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}

	file, hash, _ := e.reconcile()
	if file != wantFile {
		t.Errorf("leftover http: not removed:\n%s", file)
	}
	if hash != wantHash {
		t.Errorf("removing the leftover requested a restart: hash %q -> %q", wantHash, hash)
	}
}
