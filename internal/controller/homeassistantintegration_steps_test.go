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
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

type flowReply map[string]interface{}

// flowSubmission is one answer the fake Home Assistant received for a step.
type flowSubmission struct {
	step string
	body map[string]interface{}
}

// fakeFlowHA is a Home Assistant that holds config entries and runs a scripted Config Flow.
type fakeFlowHA struct {
	sync.Mutex
	*httptest.Server
	// entries are reported as loaded unless they have another state.
	entries []haclient.ConfigEntry
	first   flowReply
	// reconfigure answers the start of a reconfigure flow and onReconfigure its steps.
	// Created entries support reconfigure if it is set.
	reconfigure   flowReply
	onReconfigure func(w http.ResponseWriter, step string, body map[string]interface{}) flowReply
	// reconfigured holds the entry ID of every reconfigure flow that was started.
	reconfigured []string
	// flowOpen tells whether a flow was neither finished nor aborted.
	flowOpen      bool
	reconfiguring bool
	// intercept sees every request first. It returns true if it answered the request itself.
	intercept   func(w http.ResponseWriter, r *http.Request) bool
	onStart     func()
	onSubmit    func(w http.ResponseWriter, step string, body map[string]interface{}) flowReply
	currentStep string
	starts      int
	submissions []flowSubmission
	aborts      int
	removed     []string
	uploads     int
	// deletedFiles holds the IDs of the uploaded files the operator removed.
	deletedFiles []string
}

func newFakeFlowHA() *fakeFlowHA {
	ha := &fakeFlowHA{}
	ha.Server = httptest.NewServer(http.HandlerFunc(ha.serve))
	return ha
}

func (f *fakeFlowHA) serve(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	const entryPath, flowPath = "/api/config/config_entries/entry", "/api/config/config_entries/flow"
	w.Header().Set("Content-Type", "application/json")
	reply := func(response flowReply) {
		if response == nil {
			return // onSubmit answered by itself
		}
		f.currentStep, _ = response["step_id"].(string)
		response["flow_id"] = "flow-1"
		f.flowOpen = response["type"] != "create_entry" && response["type"] != "abort"
		if result, ok := response["result"].(map[string]string); ok && response["type"] == "create_entry" {
			f.entries = append(f.entries, haclient.ConfigEntry{
				EntryID: result["entry_id"], Domain: "omnik_inverter", Source: "user", SupportsReconfigure: f.reconfigure != nil,
			})
		}
		_ = json.NewEncoder(w).Encode(response)
	}
	if f.intercept != nil && f.intercept(w, r) {
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == entryPath:
		listed := slices.Clone(f.entries)
		for i := range listed {
			listed[i].State = cmp.Or(listed[i].State, "loaded")
		}
		_ = json.NewEncoder(w).Encode(listed)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, entryPath+"/"):
		id := strings.TrimPrefix(r.URL.Path, entryPath+"/")
		f.removed = append(f.removed, id)
		f.drop(id)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, flowPath+"/"):
		f.aborts++
		f.flowOpen = false
	case r.Method == http.MethodPost && r.URL.Path == flowPath:
		start := map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&start)
		if start["entry_id"] != "" {
			f.reconfigured = append(f.reconfigured, start["entry_id"])
			f.reconfiguring = true
			reply(f.reconfigure)
			return
		}
		f.reconfiguring = false
		f.starts++
		if f.onStart != nil {
			f.onStart()
		}
		reply(f.first)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, flowPath+"/"):
		body := map[string]interface{}{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		step := f.currentStep
		f.submissions = append(f.submissions, flowSubmission{step, body})
		if f.reconfiguring {
			reply(f.onReconfigure(w, step, body))
			return
		}
		reply(f.onSubmit(w, step, body))
	case r.Method == http.MethodPost && r.URL.Path == "/api/file_upload":
		f.uploads++
		_ = json.NewEncoder(w).Encode(map[string]string{"file_id": fmt.Sprintf("file-%d", f.uploads)})
	case r.Method == http.MethodDelete && r.URL.Path == "/api/file_upload":
		body := map[string]string{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.deletedFiles = append(f.deletedFiles, body["file_id"])
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeFlowHA) drop(entryID string) {
	kept := []haclient.ConfigEntry{}
	for _, entry := range f.entries {
		if entry.EntryID != entryID {
			kept = append(kept, entry)
		}
	}
	f.entries = kept
}

// goAway answers the current request and refuses every later connection.
func (f *fakeFlowHA) goAway() {
	f.Config.SetKeepAlivesEnabled(false)
	_ = f.Listener.Close()
}

// comeBack accepts connections again, on another address.
func (f *fakeFlowHA) comeBack() {
	f.Close()
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
}

func (f *fakeFlowHA) submittedSteps() []string {
	steps := make([]string, 0, len(f.submissions))
	for _, submission := range f.submissions {
		steps = append(steps, submission.step)
	}
	return steps
}

func formStep(stepID string) flowReply { return flowReply{"type": "form", "step_id": stepID} }

func rejectedForm(stepID string, formErrors map[string]interface{}) flowReply {
	return flowReply{"type": "form", "step_id": stepID, "errors": formErrors}
}

func createdEntry(entryID string) flowReply {
	return flowReply{"type": "create_entry", "result": map[string]string{"entry_id": entryID}}
}

// dropConnection ends the request without an answer.
func dropConnection(w http.ResponseWriter) flowReply {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
	return nil
}

type requestHook = func(w http.ResponseWriter, r *http.Request) bool

// on limits a hook to one kind of request.
func on(method, path string, hook requestHook) requestHook {
	return func(w http.ResponseWriter, r *http.Request) bool {
		return r.Method == method && r.URL.Path == path && hook(w, r)
	}
}

func answerStatus(status int) requestHook {
	return func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(status)
		return true
	}
}

// hang does not answer until the operator gives up.
func hang(_ http.ResponseWriter, r *http.Request) bool {
	_, _ = io.Copy(io.Discard, r.Body)
	<-r.Context().Done()
	return true
}

// failingLister fails to list integrations once it has done so the given number of times.
type failingLister struct {
	client.Client
	successes int
}

func (c *failingLister) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*hav1.HomeAssistantIntegrationList); ok {
		if c.successes == 0 {
			return errors.New("API server unavailable")
		}
		c.successes--
	}
	return c.Client.List(ctx, list, opts...)
}

// staleReader returns an outdated integration, like a cache that has not caught up.
type staleReader struct {
	client.Client
	stale *hav1.HomeAssistantIntegration
}

func (c staleReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if integration, ok := obj.(*hav1.HomeAssistantIntegration); ok {
		c.stale.DeepCopyInto(integration)
		return nil
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

// staleLister lists no integrations, like a cache that has not caught up.
type staleLister struct{ client.Client }

func (c staleLister) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*hav1.HomeAssistantIntegrationList); ok {
		return nil
	}
	return c.Client.List(ctx, list, opts...)
}

var _ = Describe("HomeAssistantIntegration with spec.steps", func() {
	const (
		haName     = "test-ha-steps"
		namespace  = "default"
		name       = "int-steps"
		domain     = "omnik_inverter"
		secretName = "steps-credentials"

		entriesPath = "/api/config/config_entries/entry"
		startPath   = "/api/config/config_entries/flow"
		submitPath  = startPath + "/flow-1"
	)

	var (
		fake      *fakeFlowHA
		recorder  *events.FakeRecorder
		apiReader client.Reader
		haTimeout time.Duration
	)

	key := types.NamespacedName{Name: name, Namespace: namespace}

	value := func(v string) hav1.IntegrationValue { return hav1.IntegrationValue{Value: ptr.To(v)} }
	jsonValue := func(v string) hav1.IntegrationValue { return hav1.IntegrationValue{JSONValue: ptr.To(v)} }
	secretValue := func() hav1.IntegrationValue {
		return hav1.IntegrationValue{SecretKeyRef: &hav1.IntegrationSecretKeyRef{Name: secretName, Key: "password"}}
	}
	form := func(stepID string, configuration map[string]hav1.IntegrationValue) hav1.IntegrationFlowStep {
		return hav1.IntegrationFlowStep{StepID: stepID, Configuration: configuration}
	}
	twoForms := func(host string) []hav1.IntegrationFlowStep {
		return []hav1.IntegrationFlowStep{
			form("user", map[string]hav1.IntegrationValue{"type": value("TCP")}),
			form("setup_tcp", map[string]hav1.IntegrationValue{"host": value(host), "serial": jsonValue("1234")}),
		}
	}
	newIntegration := func(resourceName string, steps ...hav1.IntegrationFlowStep) *hav1.HomeAssistantIntegration {
		return &hav1.HomeAssistantIntegration{
			ObjectMeta: metav1.ObjectMeta{Name: resourceName, Namespace: namespace, Finalizers: []string{integrationFinalizerName}},
			Spec: hav1.HomeAssistantIntegrationSpec{
				HomeAssistantRef: hav1.HomeAssistantReference{Name: haName}, Domain: domain, Steps: steps,
			},
		}
	}
	create := func(steps ...hav1.IntegrationFlowStep) {
		GinkgoHelper()
		Expect(k8sClient.Create(ctx, newIntegration(name, steps...))).To(Succeed())
	}
	get := func() *hav1.HomeAssistantIntegration {
		GinkgoHelper()
		integration := &hav1.HomeAssistantIntegration{}
		Expect(k8sClient.Get(ctx, key, integration)).To(Succeed())
		return integration
	}
	ready := func() *metav1.Condition {
		GinkgoHelper()
		condition := meta.FindStatusCondition(get().Status.Conditions, conditionTypeReady)
		Expect(condition).NotTo(BeNil())
		return condition
	}
	updateSpec := func(change func(*hav1.HomeAssistantIntegrationSpec)) {
		GinkgoHelper()
		integration := get()
		change(&integration.Spec)
		Expect(k8sClient.Update(ctx, integration)).To(Succeed())
	}
	updateStatus := func(change func(*hav1.HomeAssistantIntegrationStatus)) {
		GinkgoHelper()
		integration := get()
		change(&integration.Status)
		Expect(k8sClient.Status().Update(ctx, integration)).To(Succeed())
	}
	// Every reconcile uses a new reconciler, so nothing can depend on process memory.
	reconcileWith := func(reconcileCtx context.Context, c client.Client) (reconcile.Result, error) {
		r := &HomeAssistantIntegrationReconciler{
			Client: c, APIReader: apiReader, Scheme: k8sClient.Scheme(), Recorder: recorder,
			NewHAClient: func(string) *haclient.Client { return haclient.NewClient(fake.URL).WithTimeout(haTimeout) },
		}
		return r.Reconcile(reconcileCtx, reconcile.Request{NamespacedName: key})
	}
	run := func() reconcile.Result {
		GinkgoHelper()
		result, err := reconcileWith(ctx, k8sClient)
		Expect(err).NotTo(HaveOccurred())
		return result
	}
	expireBackoff := func() {
		GinkgoHelper()
		updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) {
			Expect(status.FlowAttempt).NotTo(BeNil())
			status.FlowAttempt.NextAttemptTime = ptr.To(metav1.NewTime(time.Now().Add(-time.Second)))
		})
	}
	drainEvents := func() string {
		var all []string
		for {
			select {
			case event := <-recorder.Events:
				all = append(all, event)
			default:
				return strings.Join(all, "\n")
			}
		}
	}
	// published returns everything a user can read about the resource.
	published := func() string {
		GinkgoHelper()
		status, err := json.Marshal(get().Status)
		Expect(err).NotTo(HaveOccurred())
		return string(status) + drainEvents()
	}

	BeforeEach(func() {
		fake = newFakeFlowHA()
		recorder = events.NewFakeRecorder(200)
		apiReader, haTimeout = k8sClient, 30*time.Second
		fake.first = formStep("user")
		entryIDs := []string{"entry-1", "entry-2", "entry-3"}
		fake.onSubmit = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
			if step == "user" {
				return formStep("setup_tcp")
			}
			id := entryIDs[0]
			entryIDs = entryIDs[1:]
			return createdEntry(id)
		}

		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: haName + "-api-token", Namespace: namespace},
			Data:       map[string][]byte{"token": []byte("test-token")},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: namespace},
			Data:       map[string][]byte{"password": []byte("Hunter-2!"), "other": []byte("x")},
		})).To(Succeed())
		ha := &hav1.HomeAssistant{
			ObjectMeta: metav1.ObjectMeta{Name: haName, Namespace: namespace},
			Spec:       hav1.HomeAssistantSpec{Version: "stable"},
		}
		Expect(k8sClient.Create(ctx, ha)).To(Succeed())
		ha.Status.Bootstrap = &hav1.BootstrapStatus{APITokenSecretName: haName + "-api-token"}
		Expect(k8sClient.Status().Update(ctx, ha)).To(Succeed())
	})

	AfterEach(func() {
		list := &hav1.HomeAssistantIntegrationList{}
		Expect(k8sClient.List(ctx, list)).To(Succeed())
		for i := range list.Items {
			list.Items[i].Finalizers = nil
			_ = k8sClient.Update(ctx, &list.Items[i])
			_ = k8sClient.Delete(ctx, &list.Items[i])
		}
		for _, secret := range []string{haName + "-api-token", secretName} {
			_ = k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secret, Namespace: namespace}})
		}
		_ = k8sClient.Delete(ctx, &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: haName, Namespace: namespace}})
		fake.Close()
	})

	Context("answering steps", func() {
		It("submits several forms in the order Home Assistant asks for them", func() {
			create(twoForms("192.0.2.10")...)
			Expect(run().RequeueAfter).To(BeZero())

			Expect(fake.submissions).To(Equal([]flowSubmission{
				{"user", map[string]interface{}{"type": "TCP"}},
				{"setup_tcp", map[string]interface{}{"host": "192.0.2.10", "serial": float64(1234)}},
			}))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
			status := get().Status
			Expect(status.EntryID).To(Equal("entry-1"))
			Expect(status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
			Expect(status.FlowAttempt).To(BeNil())

			run()
			Expect(fake.starts).To(Equal(1), "a configured integration must not start another flow")
		})

		It("chooses a menu option and then fills in the form with a Secret", func() {
			fake.first = flowReply{"type": "menu", "step_id": "user", "menu_options": []string{"full", "api_key"}}
			fake.onSubmit = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
				if step == "user" {
					return formStep("full")
				}
				return createdEntry("entry-1")
			}
			create(
				hav1.IntegrationFlowStep{StepID: "user", MenuOption: ptr.To("full")},
				form("full", map[string]hav1.IntegrationValue{"password": secretValue()}),
			)
			run()
			Expect(fake.submissions).To(Equal([]flowSubmission{
				{"user", map[string]interface{}{"next_step_id": "full"}},
				{"full", map[string]interface{}{"password": "Hunter-2!"}},
			}))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("lets spec.configuration answer the first step and steps the rest", func() {
			integration := newIntegration(name, twoForms("192.0.2.10")[1])
			integration.Spec.Configuration = map[string]hav1.IntegrationValue{"type": value("TCP")}
			Expect(k8sClient.Create(ctx, integration)).To(Succeed())
			run()
			Expect(fake.submittedSteps()).To(Equal([]string{"user", "setup_tcp"}))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("fails when both fields answer a first step that is not called user", func() {
			fake.first = formStep("pick_type")
			integration := newIntegration(name, form("pick_type", map[string]hav1.IntegrationValue{"type": value("TCP")}))
			integration.Spec.Configuration = map[string]hav1.IntegrationValue{"type": value("HTML")}
			Expect(k8sClient.Create(ctx, integration)).To(Succeed())
			Expect(run().RequeueAfter).To(Equal(flowRetryMin))
			Expect(fake.submissions).To(BeEmpty())
			Expect(fake.aborts).To(Equal(1))
			Expect(ready().Reason).To(Equal(reasonConfigFlowFailed))
			Expect(ready().Message).To(ContainSubstring(`both answer the first config flow step "pick_type"`))
		})

		It("names an unexpected step and aborts the flow", func() {
			create(twoForms("192.0.2.10")[0])
			run()
			Expect(fake.submittedSteps()).To(Equal([]string{"user"}))
			Expect(fake.aborts).To(Equal(1))
			Expect(ready().Status).To(Equal(metav1.ConditionFalse))
			Expect(ready().Message).To(ContainSubstring(`"setup_tcp" is a form without a matching spec.steps entry`))
		})

		It("lists the options of a menu it has no answer for", func() {
			fake.first = flowReply{"type": "menu", "step_id": "user", "menu_options": map[string]string{"full": "Full", "api_key": "Key"}}
			create(form("user", map[string]hav1.IntegrationValue{"type": value("TCP")}))
			run()
			Expect(fake.submissions).To(BeEmpty())
			Expect(ready().Message).To(ContainSubstring(`"user" is a menu and needs a spec.steps entry with menuOption (options: api_key, full)`))
		})

		It("does not submit a menu option Home Assistant does not offer", func() {
			fake.first = flowReply{"type": "menu", "step_id": "user", "menu_options": []string{"full"}}
			create(hav1.IntegrationFlowStep{StepID: "user", MenuOption: ptr.To("fulll")})
			run()
			Expect(fake.submissions).To(BeEmpty())
			Expect(ready().Message).To(ContainSubstring("does not offer the configured menuOption (options: full)"))
		})

		It("still confirms the Generic Camera preview by itself", func() {
			fake.onSubmit = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
				if step == "user" {
					confirm := formStep("user_confirm")
					confirm["data_schema"] = []haclient.FlowField{{Name: "confirmed_ok", Required: true, Type: "boolean"}}
					return confirm
				}
				return createdEntry("entry-1")
			}
			integration := newIntegration(name, form("user", map[string]hav1.IntegrationValue{"stream_source": value("rtsp://camera")}))
			integration.Spec.Domain = "generic"
			Expect(k8sClient.Create(ctx, integration)).To(Succeed())
			run()
			Expect(fake.submissions[1]).To(Equal(flowSubmission{"user_confirm", map[string]interface{}{"confirmed_ok": true}}))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("uploads a file for a later step", func() {
			fake.onSubmit = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
				if step == "user" {
					upload := formStep("certificate")
					upload["data_schema"] = []haclient.FlowField{{Name: "ca", Selector: map[string]any{"file": map[string]any{}}}}
					return upload
				}
				return createdEntry("entry-1")
			}
			create(twoForms("192.0.2.10")[0], form("certificate", map[string]hav1.IntegrationValue{
				"ca": {FileSecretKeyRef: &hav1.IntegrationFileSecretKeyRef{Name: secretName, Key: "other"}},
			}))
			run()
			Expect(fake.submissions[1]).To(Equal(flowSubmission{"certificate", map[string]interface{}{"ca": "file-1"}}))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		DescribeTable("aborts the flow at a step it cannot answer",
			func(first flowReply, wantMessage string) {
				fake.first = first
				create(hav1.IntegrationFlowStep{StepID: "user", MenuOption: ptr.To("full")})
				Expect(run().RequeueAfter).To(Equal(flowRetryMin))
				Expect(fake.submissions).To(BeEmpty())
				Expect(fake.aborts).To(Equal(1))
				Expect(ready().Reason).To(Equal(reasonConfigFlowFailed))
				Expect(ready().Message).To(ContainSubstring(wantMessage))
			},
			Entry("menuOption for a form", formStep("user"), `"user" is a form, but its spec.steps entry sets menuOption`),
			Entry("external", flowReply{"type": "external", "step_id": "authorize"}, `"authorize" has unsupported type external`),
			Entry("progress", flowReply{"type": "progress", "step_id": "user"}, `"user" has unsupported type progress`),
		)

		// The first file belongs to a step that was answered, the other two to the step that fails.
		DescribeTable("fails and cleans up when a later file cannot be uploaded",
			func(keysAreFiles bool, intercept requestHook, wantFailures int, wantReason, wantMessage string, wantDeleted ...string) {
				fileForm := func(stepID string, isFile bool, fields ...string) flowReply {
					schema := make([]haclient.FlowField, 0, len(fields))
					for _, field := range fields {
						selector := map[string]any{"text": map[string]any{}}
						if isFile {
							selector = map[string]any{"file": map[string]any{}}
						}
						schema = append(schema, haclient.FlowField{Name: field, Selector: selector})
					}
					reply := formStep(stepID)
					reply["data_schema"] = schema
					return reply
				}
				fake.first = fileForm("user", true, "ca")
				fake.onSubmit = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
					return fileForm("keys", keysAreFiles, "cert", "key")
				}
				fake.intercept = intercept
				file := hav1.IntegrationValue{FileSecretKeyRef: &hav1.IntegrationFileSecretKeyRef{Name: secretName, Key: "other"}}
				create(form("user", map[string]hav1.IntegrationValue{"ca": file}),
					form("keys", map[string]hav1.IntegrationValue{"cert": file, "key": file}))
				Expect(run().RequeueAfter).To(Equal(flowRetryMin))
				Expect(fake.submittedSteps()).To(Equal([]string{"user"}))
				Expect(fake.deletedFiles).To(HaveExactElements(wantDeleted))
				Expect(fake.aborts).To(Equal(wantFailures), "the flow is aborted unless Home Assistant is down")
				Expect(get().Status.FlowAttempt.Failures).To(BeEquivalentTo(wantFailures))
				Expect(ready().Reason).To(Equal(wantReason))
				Expect(ready().Message).To(And(ContainSubstring(`step "keys"`), ContainSubstring(wantMessage)))
			},
			Entry("upload refused", true, on(http.MethodPost, "/api/file_upload", func(w http.ResponseWriter, r *http.Request) bool {
				return fake.uploads == 2 && answerStatus(http.StatusRequestEntityTooLarge)(w, r)
			}), 1, reasonFileUploadFailed, "HTTP 413", "file-1", "file-2"),
			Entry("not a file field", false, nil, 1, reasonFileFieldInvalid, "does not accept a file", "file-1"),
			Entry("Home Assistant is down", true, on(http.MethodPost, submitPath, func(http.ResponseWriter, *http.Request) bool {
				fake.goAway()
				return false
			}), 0, reasonFileUploadFailed, "failed to upload file"),
		)

		DescribeTable("submits a step once when Home Assistant returns it again",
			func(again flowReply, wantMessage string) {
				fake.onSubmit = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
					if step == "user" {
						return formStep("setup_tcp")
					}
					return again
				}
				create(twoForms("192.0.2.10")...)
				run()
				Expect(fake.submittedSteps()).To(Equal([]string{"user", "setup_tcp"}))
				Expect(fake.aborts).To(Equal(1))
				Expect(ready().Reason).To(Equal(reasonConfigFlowFailed))
				Expect(ready().Message).To(ContainSubstring(wantMessage))
			},
			Entry("with errors", rejectedForm("setup_tcp", map[string]interface{}{"base": "cannot_connect"}),
				`Home Assistant rejected config flow step "setup_tcp": base=cannot_connect`),
			Entry("without errors", formStep("setup_tcp"), `returned to a step it had already been given an answer for, step "setup_tcp"`),
			Entry("after another step", formStep("user"), `returned to a step it had already been given an answer for, step "user"`),
		)
	})

	Context("backing off between flows", func() {
		BeforeEach(func() {
			fake.onSubmit = func(_ http.ResponseWriter, _ string, _ map[string]interface{}) flowReply {
				return rejectedForm("user", map[string]interface{}{"base": "invalid_auth"})
			}
		})

		It("waits longer after every failure, up to an hour", func() {
			create(twoForms("192.0.2.10")...)
			for i, want := range []time.Duration{
				30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
				16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour,
			} {
				Expect(run().RequeueAfter).To(Equal(want))
				Expect(fake.starts).To(Equal(i + 1))
				expireBackoff()
			}
		})

		It("does not start a flow early when another event triggers a reconcile", func() {
			create(twoForms("192.0.2.10")...)
			run()
			expected := get()
			result := run()
			Expect(result.RequeueAfter).To(And(BeNumerically(">", 0), BeNumerically("<=", flowRetryMin)))
			Expect(fake.starts).To(Equal(1))
			Expect(get().ResourceVersion).To(Equal(expected.ResourceVersion), "waiting must not write the status and trigger itself")
		})

		It("tries again at once and starts over after a spec change", func() {
			create(twoForms("192.0.2.10")...)
			run()
			expireBackoff()
			Expect(run().RequeueAfter).To(Equal(time.Minute))
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.11") })
			Expect(run().RequeueAfter).To(Equal(flowRetryMin))
			Expect(fake.starts).To(Equal(3))
		})

		It("tries again at once and starts over after a Secret change", func() {
			create(form("user", map[string]hav1.IntegrationValue{"password": secretValue()}))
			run()
			expireBackoff()
			Expect(run().RequeueAfter).To(Equal(time.Minute))
			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: secretName, Namespace: namespace}, secret)).To(Succeed())
			secret.Data["password"] = []byte("Rotated-3!")
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			Expect(run().RequeueAfter).To(Equal(flowRetryMin))
			Expect(fake.starts).To(Equal(3))
		})

		DescribeTable("a request that fails during a flow",
			func(intercept func() requestHook, lengthens bool, wantMessage string, wantSubmitted ...string) {
				haTimeout = time.Second
				fake.onSubmit = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
					if step == "user" {
						return formStep("setup_tcp")
					}
					return createdEntry("entry-1")
				}
				create(twoForms("192.0.2.10")...)
				for i := range 3 {
					fake.intercept, fake.submissions = intercept(), nil
					wantDelay, wantFailures := flowRetryMin, 0
					if lengthens {
						wantDelay, wantFailures = flowRetryMin<<i, i+1
					}
					Expect(run().RequeueAfter).To(Equal(wantDelay))
					Expect(fake.submittedSteps()).To(HaveExactElements(wantSubmitted))
					attempt := get().Status.FlowAttempt
					Expect(attempt.Failures).To(BeEquivalentTo(wantFailures))
					Expect(attempt.OutcomeUnknown).To(BeFalse())
					Expect(ready().Reason).To(Equal(reasonConfigFlowFailed))
					Expect(ready().Message).To(ContainSubstring(wantMessage))
					fake.comeBack()
					expireBackoff()
				}
				fake.intercept = nil
				run()
				Expect(get().Status.EntryID).To(Equal("entry-1"))
				Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
			},
			Entry("lengthens it when the start is refused", func() requestHook {
				return on(http.MethodPost, startPath, answerStatus(http.StatusInternalServerError))
			}, true, "Failed to start config flow: HTTP: start config flow failed: HTTP 500"),
			Entry("lengthens it when the start is not answered in time", func() requestHook {
				return on(http.MethodPost, startPath, hang)
			}, true, "Failed to start config flow"),
			Entry("does not lengthen it when the start cannot be sent", func() requestHook {
				return on(http.MethodGet, entriesPath, func(http.ResponseWriter, *http.Request) bool {
					fake.goAway()
					return false
				})
			}, false, "Failed to start config flow"),
			// Unlike a lost answer, this cannot have created an entry, so the flow is repeated.
			Entry("does not lengthen it when a later step cannot be sent", func() requestHook {
				return on(http.MethodPost, submitPath, func(http.ResponseWriter, *http.Request) bool {
					fake.goAway()
					return false
				})
			}, false, `Failed to submit config flow step "setup_tcp"`, "user"),
		)

		It("is not lengthened by Home Assistant being down", func() {
			create(twoForms("192.0.2.10")...)
			working := fake
			fake = newFakeFlowHA()
			fake.Close()
			for range 3 {
				Expect(run().RequeueAfter).To(Equal(30 * time.Second))
			}
			Expect(ready().Reason).To(Equal(reasonIntegrationHANotReady))
			fake = working
			Expect(run().RequeueAfter).To(Equal(flowRetryMin))
			Expect(get().Status.FlowAttempt.Failures).To(Equal(int32(1)))
		})
	})

	Context("reporting errors", func() {
		DescribeTable("withholds free text and values that Home Assistant puts in form errors",
			func(withSteps bool) {
				fake.onSubmit = func(_ http.ResponseWriter, _ string, body map[string]interface{}) flowReply {
					return rejectedForm("user", map[string]interface{}{
						"base": "login failed for " + body["password"].(string), "host": "invalid_host",
					})
				}
				configuration := map[string]hav1.IntegrationValue{"password": secretValue(), "host": value("Submitted-Host")}
				integration := newIntegration(name, form("user", configuration))
				if !withSteps {
					integration.Spec.Steps, integration.Spec.Configuration = nil, configuration
				}
				Expect(k8sClient.Create(ctx, integration)).To(Succeed())
				run()
				Expect(ready().Message).To(ContainSubstring("base=(text withheld), host=invalid_host"))
				Expect(published()).NotTo(Or(ContainSubstring("Hunter-2!"), ContainSubstring("login failed"), ContainSubstring("Submitted-Host")))
			},
			Entry("with steps", true),
			Entry("without steps", false),
		)

		It("names the step whose Secret is missing and leaves Home Assistant alone", func() {
			create(twoForms("192.0.2.10")...)
			run()
			missing := secretValue()
			missing.SecretKeyRef.Name = "steps-missing"
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Steps[1].Configuration = map[string]hav1.IntegrationValue{"password": missing}
			})
			Expect(run().RequeueAfter).To(Equal(30 * time.Second))
			Expect(ready().Reason).To(Equal(reasonSecretResolutionFailed))
			Expect(ready().Message).To(And(ContainSubstring(`step "setup_tcp"`), ContainSubstring("steps-missing")))
			Expect(fake.removed).To(BeEmpty())
			Expect(fake.starts).To(Equal(1), "only the first flow, before the change")
			Expect(get().Status.EntryID).To(Equal("entry-1"))
		})

		DescribeTable("shows only the status and the field names of an HTTP error",
			func(withSteps bool) {
				fake.onSubmit = func(w http.ResponseWriter, _ string, body map[string]interface{}) flowReply {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"errors": map[string]interface{}{"password": "expected int, got " + body["password"].(string)},
					})
					return nil
				}
				configuration := map[string]hav1.IntegrationValue{"password": secretValue()}
				integration := newIntegration(name, form("user", configuration))
				if !withSteps {
					integration.Spec.Steps, integration.Spec.Configuration = nil, configuration
				}
				Expect(k8sClient.Create(ctx, integration)).To(Succeed())
				run()
				Expect(ready().Message).To(ContainSubstring("HTTP 400, rejected fields: password"))
				Expect(published()).NotTo(Or(ContainSubstring("Hunter-2!"), ContainSubstring("expected int")))
			},
			Entry("with steps", true),
			Entry("without steps", false),
		)

		DescribeTable("withholds an abort reason that is free text",
			func(withSteps bool) {
				fake.first = flowReply{"type": "abort", "reason": "Exception: Hunter-2!"}
				integration := newIntegration(name, twoForms("192.0.2.10")...)
				if !withSteps {
					integration.Spec.Steps = nil
				}
				Expect(k8sClient.Create(ctx, integration)).To(Succeed())
				run()
				Expect(ready().Message).To(ContainSubstring("Config flow aborted: (text withheld)"))
				Expect(published()).NotTo(ContainSubstring("Hunter-2!"))
			},
			Entry("with steps", true),
			Entry("without steps", false),
		)
	})

	Context("changing the configuration", func() {
		It("replaces an entry the operator created when a Secret is rotated", func() {
			create(twoForms("192.0.2.10")[0], form("setup_tcp", map[string]hav1.IntegrationValue{"password": secretValue()}))
			run()
			Expect(get().Status.EntryID).To(Equal("entry-1"))

			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: secretName, Namespace: namespace}, secret)).To(Succeed())
			secret.Data["password"] = []byte("Rotated-3!")
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			r := &HomeAssistantIntegrationReconciler{Client: k8sClient}
			Expect(r.findIntegrationsForSecret(ctx, secret)).To(ConsistOf(reconcile.Request{NamespacedName: key}))

			run()
			Expect(fake.removed).To(Equal([]string{"entry-1"}))
			Expect(fake.submissions[3].body).To(Equal(map[string]interface{}{"password": "Rotated-3!"}))
			status := get().Status
			Expect(status.EntryID).To(Equal("entry-2"))
			Expect(status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("reports the removed entry when a later step fails, and recovers", func() {
			create(twoForms("192.0.2.10")...)
			run()
			succeed := fake.onSubmit
			fake.onSubmit = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
				if step == "user" {
					return formStep("setup_tcp")
				}
				return rejectedForm("setup_tcp", map[string]interface{}{"base": "cannot_connect"})
			}
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.99") })
			for _, want := range []time.Duration{30 * time.Second, time.Minute} {
				Expect(run().RequeueAfter).To(Equal(want))
				Expect(fake.removed).To(Equal([]string{"entry-1"}))
				Expect(get().Status.EntryID).To(BeEmpty())
				Expect(ready().Message).To(And(
					ContainSubstring("cannot_connect"), ContainSubstring("previous config entry has already been removed")))
				expireBackoff()
			}
			fake.onSubmit = succeed
			run()
			Expect(get().Status.EntryID).To(Equal("entry-2"))
			Expect(get().Status.FlowAttempt).To(BeNil())
		})

		It("keeps the old entry and tries again when Home Assistant refuses to delete it", func() {
			create(twoForms("192.0.2.10")...)
			run()
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.11") })
			refusals := 0
			fake.intercept = on(http.MethodDelete, entriesPath+"/entry-1", func(w http.ResponseWriter, r *http.Request) bool {
				refusals++
				return answerStatus(http.StatusInternalServerError)(w, r)
			})
			for i := range 2 {
				Expect(run().RequeueAfter).To(Equal(flowRetryMin))
				Expect(refusals).To(Equal(i + 1))
				Expect(fake.starts).To(Equal(1), "no new flow while the old entry exists")
				Expect(get().Status.EntryID).To(Equal("entry-1"))
				Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
				Expect(ready().Status).To(Equal(metav1.ConditionFalse))
				Expect(ready().Message).To(ContainSubstring("Failed to remove old config entry"))
			}
			fake.intercept = nil
			run()
			Expect(fake.removed).To(Equal([]string{"entry-1"}))
			Expect(get().Status.EntryID).To(Equal("entry-2"))
		})

		It("starts no flow when the removal cannot be recorded because the spec changed again, and reports it later", func() {
			create(twoForms("192.0.2.10")...)
			run()
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.11") })
			fake.intercept = on(http.MethodDelete, entriesPath+"/entry-1", func(http.ResponseWriter, *http.Request) bool {
				updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.12") })
				return false
			})
			Expect(run().RequeueAfter).To(Equal(staleStatusRetry))
			Expect(fake.starts).To(Equal(1))
			Expect(get().Status.EntryID).To(Equal("entry-1"), "the removal is not recorded")

			working := fake.first
			fake.first = flowReply{"type": "abort", "reason": "cannot_connect"}
			run()
			Expect(fake.starts).To(Equal(2))
			Expect(get().Status.EntryID).To(BeEmpty())
			Expect(ready().Message).To(And(
				ContainSubstring("cannot_connect"), ContainSubstring("previous config entry has already been removed")))

			fake.first = working
			expireBackoff()
			run()
			Expect(fake.submissions[3].body).To(HaveKeyWithValue("host", "192.0.2.12"))
			Expect(get().Status.EntryID).To(Equal("entry-2"))
			Expect(get().Status.FlowAttempt).To(BeNil())
		})

		It("reports an entry that the user removed until there is a new one", func() {
			create(twoForms("192.0.2.10")...)
			run()
			fake.drop("entry-1")
			working := fake.first
			fake.first = flowReply{"type": "abort", "reason": "cannot_connect"}
			run()
			Expect(fake.removed).To(BeEmpty())
			Expect(get().Status.EntryID).To(BeEmpty())
			Expect(ready().Message).To(And(
				ContainSubstring("cannot_connect"), ContainSubstring("previous config entry has already been removed")))

			fake.first = working
			expireBackoff()
			run()
			Expect(get().Status.EntryID).To(Equal("entry-2"))
			Expect(get().Status.FlowAttempt).To(BeNil())
			Expect(ready().Message).NotTo(ContainSubstring("removed"))
		})

		DescribeTable("keeps an entry it did not create and continues when the user removes it",
			func(origin hav1.IntegrationEntryOrigin) {
				fake.entries = []haclient.ConfigEntry{{EntryID: "by-hand", Domain: domain, Source: "user"}}
				create(twoForms("192.0.2.10")...)
				run()
				Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryAdopted))
				updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) { status.EntryOrigin = origin })
				updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.11") })

				Expect(run().RequeueAfter).To(Equal(entryRecheckInterval))
				Expect(fake.removed).To(BeEmpty())
				Expect(fake.starts).To(BeZero())
				Expect(get().Status.EntryID).To(Equal("by-hand"))
				Expect(ready().Status).To(Equal(metav1.ConditionFalse))
				Expect(ready().Reason).To(Equal(reasonAdoptedEntryKept))
				Expect(ready().Message).To(ContainSubstring("Delete it in Home Assistant"))

				fake.drop("by-hand")
				run()
				Expect(get().Status.EntryID).To(Equal("entry-1"))
				Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
				Expect(ready().Status).To(Equal(metav1.ConditionTrue))
			},
			Entry("adopted", hav1.IntegrationEntryAdopted),
			Entry("unknown origin", hav1.IntegrationEntryOrigin("")),
		)

		It("tells a string from a number", func() {
			fake.entries = []haclient.ConfigEntry{{EntryID: "by-hand", Domain: domain}}
			create(form("user", map[string]hav1.IntegrationValue{"port": value("443")}))
			run()
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Steps = []hav1.IntegrationFlowStep{form("user", map[string]hav1.IntegrationValue{"port": jsonValue("443")})}
			})
			run()
			Expect(ready().Reason).To(Equal(reasonAdoptedEntryKept))
		})

		It("keeps track of an entry that was created while the spec changed", func() {
			succeed := fake.onSubmit
			fake.onSubmit = func(w http.ResponseWriter, step string, body map[string]interface{}) flowReply {
				if step == "setup_tcp" && len(fake.entries) == 0 && len(fake.removed) == 0 {
					updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.11") })
				}
				return succeed(w, step, body)
			}
			create(twoForms("192.0.2.10")...)
			run()
			Expect(get().Status.EntryID).To(Equal("entry-1"))
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
			run()
			Expect(fake.removed).To(Equal([]string{"entry-1"}))
			Expect(get().Status.EntryID).To(Equal("entry-2"))
		})
	})

	It("keeps track of an entry that a flow without steps created while the spec changed", func() {
		fake.first = createdEntry("entry-1")
		fake.onStart = func() {
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.11") })
		}
		create(twoForms("192.0.2.10")...)
		run()
		Expect(fake.submissions).To(BeEmpty())
		Expect(get().Status.EntryID).To(Equal("entry-1"))
		Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
	})

	Context("deleting the resource", func() {
		DescribeTable("removes only an entry the operator created",
			func(origin hav1.IntegrationEntryOrigin, wantRemoved bool) {
				create(twoForms("192.0.2.10")...)
				run()
				updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) { status.EntryOrigin = origin })
				drainEvents()
				Expect(k8sClient.Delete(ctx, get())).To(Succeed())
				run()
				Expect(client.IgnoreNotFound(k8sClient.Get(ctx, key, &hav1.HomeAssistantIntegration{}))).To(Succeed())
				Expect(k8sClient.Get(ctx, key, &hav1.HomeAssistantIntegration{})).NotTo(Succeed())
				if wantRemoved {
					Expect(fake.removed).To(Equal([]string{"entry-1"}))
					Expect(drainEvents()).To(ContainSubstring(eventIntegrationRemoved))
					return
				}
				Expect(fake.removed).To(BeEmpty())
				Expect(drainEvents()).To(ContainSubstring(eventIntegrationKept))
			},
			Entry("created", hav1.IntegrationEntryCreated, true),
			Entry("adopted", hav1.IntegrationEntryAdopted, false),
			Entry("unknown origin", hav1.IntegrationEntryOrigin(""), false),
		)
	})

	Context("adopting", func() {
		claim := func(resourceName, haRef, entryID string) {
			GinkgoHelper()
			other := newIntegration(resourceName)
			other.Spec.HomeAssistantRef.Name = haRef
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			other.Status.EntryID = entryID
			Expect(k8sClient.Status().Update(ctx, other)).To(Succeed())
		}

		It("adopts the only entry of the domain", func() {
			fake.entries = []haclient.ConfigEntry{
				{EntryID: "other-domain", Domain: "mqtt"}, {EntryID: "only", Domain: domain},
			}
			create(twoForms("192.0.2.10")...)
			run()
			Expect(fake.starts).To(BeZero())
			Expect(get().Status.EntryID).To(Equal("only"))
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryAdopted))
			Expect(ready().Reason).To(Equal(reasonAlreadyConfigured))
		})

		It("refuses to choose between several entries", func() {
			fake.entries = []haclient.ConfigEntry{{EntryID: "a", Domain: domain}, {EntryID: "b", Domain: domain}}
			create(twoForms("192.0.2.10")...)
			Expect(run().RequeueAfter).To(Equal(entryRecheckInterval))
			Expect(fake.starts).To(BeZero())
			Expect(get().Status.EntryID).To(BeEmpty())
			Expect(ready().Reason).To(Equal(reasonAdoptionAmbiguous))
			Expect(ready().Message).To(ContainSubstring("2 omnik_inverter config entries"))
		})

		It("skips an entry that another resource holds", func() {
			fake.entries = []haclient.ConfigEntry{{EntryID: "a", Domain: domain}, {EntryID: "b", Domain: domain}}
			claim("int-other", haName, "a")
			claim("int-other-ha", "another-ha", "b")
			create(twoForms("192.0.2.10")...)
			run()
			Expect(get().Status.EntryID).To(Equal("b"))
		})

		It("does not adopt an entry whose holder the cache does not show yet", func() {
			fake.entries = []haclient.ConfigEntry{{EntryID: "a", Domain: domain}}
			claim("int-other", haName, "a")
			create(twoForms("192.0.2.10")...)
			_, err := reconcileWith(ctx, staleLister{k8sClient})
			Expect(err).NotTo(HaveOccurred())
			Expect(get().Status.EntryID).To(Equal("entry-1"))
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
		})

		It("creates its own entry when the others are held or ignored", func() {
			fake.entries = []haclient.ConfigEntry{
				{EntryID: "a", Domain: domain}, {EntryID: "ignored", Domain: domain, Source: "ignore"},
			}
			claim("int-other", haName, "a")
			create(twoForms("192.0.2.10")...)
			run()
			Expect(get().Status.EntryID).To(Equal("entry-1"))
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
		})

		DescribeTable("after an already_configured abort",
			func(appearing []string, wantReason, wantEntry string) {
				fake.onSubmit = func(_ http.ResponseWriter, _ string, _ map[string]interface{}) flowReply {
					for _, id := range appearing {
						fake.entries = append(fake.entries, haclient.ConfigEntry{EntryID: id, Domain: domain})
					}
					return flowReply{"type": "abort", "reason": "already_configured"}
				}
				create(twoForms("192.0.2.10")...)
				run()
				Expect(ready().Reason).To(Equal(wantReason))
				Expect(get().Status.EntryID).To(Equal(wantEntry))
				if wantEntry != "" {
					Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryAdopted))
				}
			},
			Entry("none", nil, reasonConfigFlowFailed, ""),
			Entry("one", []string{"a"}, reasonAlreadyConfigured, "a"),
			Entry("several", []string{"a", "b"}, reasonAdoptionAmbiguous, ""),
		)

		DescribeTable("adopts nothing after an already_configured abort until it can check the entries",
			func(breakLookup func(), wantMessage string) {
				fake.onSubmit = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
					fake.entries = []haclient.ConfigEntry{{EntryID: "a", Domain: domain}}
					return flowReply{"type": "abort", "reason": "already_configured"}
				}
				breakLookup()
				create(twoForms("192.0.2.10")...)
				Expect(run().RequeueAfter).To(Equal(flowRetryMin))
				Expect(fake.starts).To(Equal(1))
				Expect(get().Status.EntryID).To(BeEmpty())
				Expect(get().Status.EntryOrigin).To(BeEmpty())
				Expect(ready().Reason).To(Equal(reasonConfigFlowFailed))
				Expect(ready().Message).To(ContainSubstring("already_configured; " + wantMessage))

				fake.intercept, apiReader = nil, k8sClient
				expireBackoff()
				run()
				Expect(get().Status.EntryID).To(Equal("a"))
			},
			Entry("listing the entries fails", func() {
				fake.intercept = on(http.MethodGet, entriesPath, func(w http.ResponseWriter, r *http.Request) bool {
					return len(fake.submissions) > 0 && answerStatus(http.StatusInternalServerError)(w, r)
				})
			}, "failed to list config entries"),
			Entry("looking up the other resources fails", func() {
				apiReader = &failingLister{Client: k8sClient, successes: 1}
			}, "failed to look up the entries of other resources"),
		)

		It("neither adopts nor starts a flow when it cannot look up the other resources", func() {
			fake.entries = []haclient.ConfigEntry{{EntryID: "a", Domain: domain}}
			create(twoForms("192.0.2.10")...)
			apiReader = &failingLister{Client: k8sClient}
			_, err := reconcileWith(ctx, k8sClient)
			Expect(err).To(MatchError(ContainSubstring("API server unavailable")))
			Expect(get().Status.EntryID).To(BeEmpty())
			Expect(fake.starts).To(BeZero())
		})
	})

	Context("when the outcome of a flow is unknown", func() {
		// The entry exists in Home Assistant, but the operator is not told.
		createSilently := func(answer func(w http.ResponseWriter) flowReply) {
			fake.onSubmit = func(w http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
				if step == "user" {
					return formStep("setup_tcp")
				}
				fake.entries = append(fake.entries, haclient.ConfigEntry{EntryID: "silent", Domain: domain})
				return answer(w)
			}
		}
		expectStopped := func() {
			GinkgoHelper()
			for range 2 {
				Expect(run().RequeueAfter).To(BeZero())
				Expect(fake.starts).To(Equal(1))
				Expect(get().Status.EntryID).To(BeEmpty())
				Expect(get().Status.FlowAttempt.OutcomeUnknown).To(BeTrue())
				Expect(ready().Status).To(Equal(metav1.ConditionFalse))
				Expect(ready().Reason).To(Equal(reasonConfigFlowOutcomeUnknown))
			}
		}

		DescribeTable("neither retries nor adopts until the spec changes",
			func(answer func(w http.ResponseWriter) flowReply) {
				createSilently(answer)
				create(twoForms("192.0.2.10")...)
				run()
				expectStopped()

				updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.11") })
				run()
				Expect(get().Status.EntryID).To(Equal("silent"))
				Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryAdopted))
			},
			Entry("lost connection", dropConnection),
			Entry("server error", func(w http.ResponseWriter) flowReply {
				w.WriteHeader(http.StatusBadGateway)
				return nil
			}),
			Entry("unreadable answer", func(w http.ResponseWriter) flowReply {
				_, _ = w.Write([]byte(`{"type": "create_en`))
				return nil
			}),
			Entry("create_entry without an entry ID", func(http.ResponseWriter) flowReply {
				return flowReply{"type": "create_entry", "result": nil}
			}),
		)

		It("also reports that the previous entry is gone, until a flow succeeds", func() {
			create(twoForms("192.0.2.10")...)
			run()
			succeed := fake.onSubmit
			fake.onSubmit = func(w http.ResponseWriter, _ string, _ map[string]interface{}) flowReply { return dropConnection(w) }
			for i, host := range []string{"192.0.2.11", "192.0.2.12"} {
				updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms(host) })
				Expect(run().RequeueAfter).To(BeZero())
				Expect(fake.starts).To(Equal(i + 2))
				Expect(fake.removed).To(Equal([]string{"entry-1"}))
				Expect(ready().Reason).To(Equal(reasonConfigFlowOutcomeUnknown))
				Expect(ready().Message).To(ContainSubstring("previous config entry has already been removed"))
			}
			fake.onSubmit = succeed
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = twoForms("192.0.2.13") })
			run()
			Expect(get().Status.EntryID).To(Equal("entry-2"))
			Expect(ready().Message).NotTo(ContainSubstring("removed"))
		})

		It("stops after a timeout", func() {
			release := make(chan struct{})
			slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/flow/flow-1") {
					<-release
					return
				}
				fake.serve(w, r)
			}))
			defer slow.Close()
			defer close(release)
			create(twoForms("192.0.2.10")...)
			r := &HomeAssistantIntegrationReconciler{
				Client: k8sClient, Scheme: k8sClient.Scheme(), Recorder: recorder,
				NewHAClient:       func(string) *haclient.Client { return haclient.NewClient(slow.URL) },
				FlowSubmitTimeout: 500 * time.Millisecond,
			}
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			expectStopped()
		})

		It("waits longer for a submitted step than for other requests", func() {
			const usual = 500 * time.Millisecond
			submit := fake.onSubmit
			fake.onSubmit = func(w http.ResponseWriter, step string, body map[string]interface{}) flowReply {
				if step == "setup_tcp" {
					time.Sleep(2 * usual)
				}
				return submit(w, step, body)
			}
			create(twoForms("192.0.2.10")...)
			r := &HomeAssistantIntegrationReconciler{
				Client: k8sClient, Scheme: k8sClient.Scheme(), Recorder: recorder,
				NewHAClient: func(string) *haclient.Client { return haclient.NewClient(fake.URL).WithTimeout(usual) },
			}
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			Expect(get().Status.EntryID).To(Equal("entry-1"))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("remembers a flow that was running when the operator stopped", func() {
			stopping, stop := context.WithCancel(ctx)
			defer stop()
			createSilently(func(w http.ResponseWriter) flowReply {
				stop()
				return dropConnection(w)
			})
			create(twoForms("192.0.2.10")...)
			_, err := reconcileWith(stopping, k8sClient)
			Expect(err).To(HaveOccurred(), "the result cannot be stored any more")
			expectStopped()
		})

		It("treats a clear rejection as an ordinary failure", func() {
			fake.onSubmit = func(w http.ResponseWriter, _ string, _ map[string]interface{}) flowReply {
				w.WriteHeader(http.StatusNotFound)
				return nil
			}
			create(twoForms("192.0.2.10")...)
			Expect(run().RequeueAfter).To(Equal(flowRetryMin))
			Expect(ready().Reason).To(Equal(reasonConfigFlowFailed))
			Expect(get().Status.FlowAttempt.OutcomeUnknown).To(BeFalse())
		})

		It("does not act on an outdated status", func() {
			create(twoForms("192.0.2.10")...)
			stale := get()
			run()
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))

			_, err := reconcileWith(ctx, staleReader{k8sClient, stale})
			Expect(err).NotTo(HaveOccurred())
			fake.entries = nil // as if Home Assistant had not listed the new entry yet
			_, err = reconcileWith(ctx, staleReader{k8sClient, stale})
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.submissions).To(HaveLen(2), "only the first flow may submit steps")
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
		})
	})

	Context("resources without steps", func() {
		createLegacy := func() {
			GinkgoHelper()
			integration := newIntegration(name)
			integration.Spec.Configuration = map[string]hav1.IntegrationValue{"type": value("TCP"), "port": jsonValue("1883")}
			Expect(k8sClient.Create(ctx, integration)).To(Succeed())
		}

		It("keep the config hash of earlier releases", func() {
			// sha256 of "domain=omnik_inverter|plain:port=1883|plain:type=TCP"
			const hash = "72dc1cd2691a5f41165c61e5a30b5add4c8b19ed7cb2d59bab6c82769d9a4781"
			fake.entries = []haclient.ConfigEntry{{EntryID: "existing", Domain: domain}}
			createLegacy()
			updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) {
				status.EntryID, status.ConfigHash = "existing", hash
			})
			run()
			Expect(fake.removed).To(BeEmpty(), "an upgrade must not reconfigure")
			Expect(get().Status.ConfigHash).To(Equal(hash))
			Expect(get().Status.EntryOrigin).To(BeEmpty(), "the origin of an older entry is not known")
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("still adopt the first entry, replace it on a change and delete it", func() {
			fake.entries = []haclient.ConfigEntry{{EntryID: "a", Domain: domain}, {EntryID: "b", Domain: domain}}
			createLegacy()
			run()
			Expect(get().Status.EntryID).To(Equal("a"))
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryAdopted))
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Configuration["type"] = value("HTML") })
			run()
			Expect(fake.removed).To(Equal([]string{"a"}))
			Expect(get().Status.EntryID).To(Equal("b"))
			Expect(k8sClient.Delete(ctx, get())).To(Succeed())
			run()
			Expect(fake.removed).To(Equal([]string{"a", "b"}))
		})

		It("still retry every 30 seconds and leave the unfinished flow alone", func() {
			createLegacy()
			for i := range 3 {
				Expect(run().RequeueAfter).To(Equal(30 * time.Second))
				Expect(fake.starts).To(Equal(i + 1))
			}
			Expect(fake.aborts).To(BeZero())
			Expect(ready().Message).To(Equal(`Config flow did not complete: type=form, step "setup_tcp"`))
			Expect(get().Status.FlowAttempt).To(BeNil())
		})

		It("still report Ready when the entry ID cannot be read", func() {
			fake.first = flowReply{"type": "create_entry", "result": nil}
			createLegacy()
			run()
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})
	})

	Context("admission", func() {
		DescribeTable("rejects conflicting definitions",
			func(change func(*hav1.HomeAssistantIntegrationSpec), want string) {
				integration := newIntegration(name, twoForms("192.0.2.10")...)
				change(&integration.Spec)
				Expect(k8sClient.Create(ctx, integration)).To(MatchError(ContainSubstring(want)))
			},
			Entry("configuration and a step called user", func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Configuration = map[string]hav1.IntegrationValue{"type": value("TCP")}
			}, "both answer the first Config Flow step"),
			Entry("menuOption and configuration in one step", func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Steps[0].MenuOption = ptr.To("full")
			}, "menuOption and configuration are mutually exclusive"),
			Entry("the same step twice", func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Steps = append(spec.Steps, spec.Steps[0])
			}, "Duplicate value"),
		)

		It("accepts an empty configuration next to a step called user, and a form without fields", func() {
			integration := newIntegration(name, hav1.IntegrationFlowStep{StepID: "user"})
			integration.Spec.Configuration = map[string]hav1.IntegrationValue{}
			Expect(k8sClient.Create(ctx, integration)).To(Succeed())
		})
	})
})
