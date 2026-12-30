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
	"io"
	"net/http"
	"strings"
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

// formField is a field of a reconfigure form as Home Assistant serializes it.
type formField map[string]interface{}

func required(name string) formField { return formField{"name": name, "required": true} }
func optional(name string) formField { return formField{"name": name, "optional": true} }

// with returns the field with one more property.
func (f formField) with(property string, value interface{}) formField {
	field := formField{property: value}
	for key, old := range f {
		field[key] = old
	}
	return field
}

func (f formField) suggests(value interface{}) formField {
	return f.with("description", map[string]interface{}{"suggested_value": value})
}

func formWith(stepID string, fields ...formField) flowReply {
	return flowReply{"type": "form", "step_id": stepID, "data_schema": fields}
}

func aborted(reason string) flowReply { return flowReply{"type": "abort", "reason": reason} }

type values = map[string]hav1.IntegrationValue

var _ = Describe("HomeAssistantIntegration changed in place", func() {
	const (
		haName      = "test-ha-reconfigure"
		namespace   = "default"
		name        = "int-reconfigure"
		domain      = "omnik_inverter"
		secretName  = "reconfigure-credentials"
		entriesPath = "/api/config/config_entries/entry"
		startPath   = "/api/config/config_entries/flow"
		uploadPath  = "/api/file_upload"
	)

	var (
		fake     *fakeFlowHA
		recorder *events.FakeRecorder
		token    string
		// mayLeaveFlowOpen is set by tests in which nobody can know or cancel the flow.
		mayLeaveFlowOpen bool
	)

	key := types.NamespacedName{Name: name, Namespace: namespace}
	value := func(v string) hav1.IntegrationValue { return hav1.IntegrationValue{Value: ptr.To(v)} }
	jsonValue := func(v string) hav1.IntegrationValue { return hav1.IntegrationValue{JSONValue: ptr.To(v)} }
	secretKey := func(key string) hav1.IntegrationValue {
		return hav1.IntegrationValue{SecretKeyRef: &hav1.IntegrationSecretKeyRef{Name: secretName, Key: key}}
	}
	file := func() hav1.IntegrationValue {
		return hav1.IntegrationValue{FileSecretKeyRef: &hav1.IntegrationFileSecretKeyRef{Name: secretName, Key: "password"}}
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
	// fieldsOf returns the configuration that holds the settings: that of the last step, or
	// spec.configuration without steps.
	fieldsOf := func(spec *hav1.HomeAssistantIntegrationSpec) values {
		if len(spec.Steps) > 0 {
			return spec.Steps[len(spec.Steps)-1].Configuration
		}
		return spec.Configuration
	}
	set := func(field string, v hav1.IntegrationValue) {
		GinkgoHelper()
		updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { fieldsOf(spec)[field] = v })
	}
	changeSecret := func(change func(*corev1.Secret)) {
		GinkgoHelper()
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: secretName, Namespace: namespace}, secret)).To(Succeed())
		change(secret)
		Expect(k8sClient.Update(ctx, secret)).To(Succeed())
	}
	touchSecret := func() {
		GinkgoHelper()
		changeSecret(func(secret *corev1.Secret) {
			secret.Labels = map[string]string{"touched": time.Now().Format("150405.000000")}
		})
	}
	reconcileWith := func(reconcileCtx context.Context) (reconcile.Result, error) {
		r := &HomeAssistantIntegrationReconciler{
			Client: k8sClient, APIReader: k8sClient, Scheme: k8sClient.Scheme(), Recorder: recorder,
			NewHAClient:       func(string) *haclient.Client { return haclient.NewClient(fake.URL) },
			FlowSubmitTimeout: time.Second,
		}
		return r.Reconcile(reconcileCtx, reconcile.Request{NamespacedName: key})
	}
	run := func() reconcile.Result {
		GinkgoHelper()
		result, err := reconcileWith(ctx)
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

	// configure creates the resource, with spec.steps or without, and lets it create its entry.
	configure := func(withSteps bool, fields values) {
		GinkgoHelper()
		integration := &hav1.HomeAssistantIntegration{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Finalizers: []string{integrationFinalizerName}},
			Spec: hav1.HomeAssistantIntegrationSpec{
				HomeAssistantRef: hav1.HomeAssistantReference{Name: haName}, Domain: domain, Configuration: fields,
			},
		}
		if withSteps {
			integration.Spec.Configuration = nil
			integration.Spec.Steps = []hav1.IntegrationFlowStep{
				{StepID: "user", Configuration: values{"type": value("TCP")}}, {StepID: "setup", Configuration: fields},
			}
		}
		Expect(k8sClient.Create(ctx, integration)).To(Succeed())
		run()
		Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		fake.submissions, fake.starts = nil, 0
	}
	// adopt is configure with an entry that already exists.
	adopt := func(withSteps bool, fields values) {
		GinkgoHelper()
		fake.entries = []haclient.ConfigEntry{{EntryID: "entry-1", Domain: domain, Source: "user", SupportsReconfigure: true}}
		configure(withSteps, fields)
		Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryAdopted))
	}
	defaults := func() values { return values{"host": value("192.0.2.10"), "password": secretKey("password")} }

	expectChangedInPlace := func(want map[string]interface{}) {
		GinkgoHelper()
		Expect(fake.submissions).To(HaveLen(1))
		Expect(fake.submissions[0].body).To(Equal(want))
		Expect(fake.reconfigured).To(Equal([]string{"entry-1"}))
		Expect(fake.starts).To(BeZero())
		Expect(fake.removed).To(BeEmpty())
		status := get().Status
		Expect(status.EntryID).To(Equal("entry-1"))
		Expect(status.FlowAttempt).To(BeNil())
		Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		Expect(ready().ObservedGeneration).To(Equal(get().Generation))
	}
	expectReplaced := func() {
		GinkgoHelper()
		Expect(fake.removed).To(Equal([]string{"entry-1"}))
		Expect(get().Status.EntryID).To(Equal("entry-2"))
		Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
		Expect(ready().Status).To(Equal(metav1.ConditionTrue))
	}
	expectKept := func(reason, message string) {
		GinkgoHelper()
		Expect(fake.removed).To(BeEmpty())
		Expect(fake.starts).To(BeZero())
		Expect(get().Status.EntryID).To(Equal("entry-1"))
		Expect(ready().Status).To(Equal(metav1.ConditionFalse))
		Expect(ready().Reason).To(Equal(reason))
		Expect(ready().Message).To(ContainSubstring(message))
	}
	// expectAtRest checks that nothing happens, not even a status write, without a change.
	expectAtRest := func() {
		GinkgoHelper()
		run() // replaces the message about the last change
		before, flows := get().ResourceVersion, len(fake.reconfigured)
		run()
		Expect(get().ResourceVersion).To(Equal(before))
		Expect(fake.reconfigured).To(HaveLen(flows))
	}

	BeforeEach(func() {
		fake = newFakeFlowHA()
		recorder = events.NewFakeRecorder(200)
		token, mayLeaveFlowOpen = "test-token", false
		fake.first = formStep("user")
		entryIDs := []string{"entry-1", "entry-2", "entry-3"}
		fake.onSubmit = func(_ http.ResponseWriter, step string, body map[string]interface{}) flowReply {
			if _, hasType := body["type"]; step == "user" && hasType {
				return formStep("setup")
			}
			id := entryIDs[0]
			entryIDs = entryIDs[1:]
			if len(fake.entries) > 0 {
				id = "duplicate"
			}
			return createdEntry(id)
		}
		// The step ID differs from every spec.steps entry, as it does in Home Assistant.
		fake.reconfigure = formWith("reconfigure", required("host").suggests("192.0.2.10"), required("password"))
		fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
			return aborted("reconfigure_successful")
		}

		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: haName + "-api-token", Namespace: namespace},
			Data:       map[string][]byte{"token": []byte(token)},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: namespace},
			Data:       map[string][]byte{"password": []byte("Hunter-2!"), "same": []byte("Hunter-2!")},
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
		if !mayLeaveFlowOpen {
			// An open reconfigure flow stops Home Assistant from asking for a new login.
			Expect(fake.flowOpen).To(BeFalse(), "a flow was left open in Home Assistant")
		}
	})

	Context("detecting what changed", func() {
		DescribeTable("submits a changed field and keeps the entry",
			func(withSteps bool) {
				configure(withSteps, defaults())
				expectAtRest()
				set("host", value("192.0.2.11"))
				run()
				expectChangedInPlace(map[string]interface{}{"host": "192.0.2.11", "password": "Hunter-2!"})
				Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
				Expect(drainEvents()).To(ContainSubstring("Config entry entry-1 changed in place"))
				expectAtRest()
			},
			Entry("with steps", true),
			Entry("without steps", false),
		)

		It("submits several changed fields together, and spec values that did not change", func() {
			fake.reconfigure = formWith("user", required("host"), required("port"), required("name").suggests("edited by hand"))
			configure(false, values{"host": value("a"), "port": jsonValue("1"), "name": value("n")})
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Configuration["host"], spec.Configuration["port"] = value("b"), jsonValue("2")
			})
			run()
			expectChangedInPlace(map[string]interface{}{"host": "b", "port": float64(2), "name": "n"})
		})

		It("submits a field that was added to the spec", func() {
			fake.reconfigure = formWith("user", required("host"), optional("port"))
			configure(true, values{"host": value("a")})
			set("port", jsonValue("1"))
			run()
			expectChangedInPlace(map[string]interface{}{"host": "a", "port": float64(1)})
		})

		DescribeTable("replaces the entry when the change does not fit",
			func(withSteps bool, change func(*hav1.HomeAssistantIntegrationSpec), wantFlows int, wantObstacle string) {
				fields := defaults()
				fields["name"] = value("Roof")
				configure(withSteps, fields)
				updateSpec(change)
				run()
				Expect(fake.reconfigured).To(HaveLen(wantFlows))
				expectReplaced()
				Expect(drainEvents()).To(ContainSubstring("cannot be applied in place (" + wantObstacle))
			},
			Entry("only some changed fields are in the form", true, func(spec *hav1.HomeAssistantIntegrationSpec) {
				fields := spec.Steps[1].Configuration
				fields["host"], fields["name"] = value("192.0.2.11"), value("Shed")
			}, 1, "not in the reconfigure form: name"),
			Entry("the same without steps", false, func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Configuration["host"], spec.Configuration["name"] = value("192.0.2.11"), value("Shed")
			}, 1, "not in the reconfigure form: name"),
			Entry("a field was removed", true, func(spec *hav1.HomeAssistantIntegrationSpec) {
				delete(spec.Steps[1].Configuration, "name")
			}, 0, "removed from the spec: name"),
			Entry("a menu option was added", true, func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Steps = append(spec.Steps, hav1.IntegrationFlowStep{StepID: "menu", MenuOption: ptr.To("full")})
			}, 1, "not in the reconfigure form: next_step_id"),
		)

		It("does not submit a changed menu option", func() {
			configure(true, defaults())
			menu := hav1.IntegrationFlowStep{StepID: "menu", MenuOption: ptr.To("full")}
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps = append(spec.Steps, menu) })
			run()
			expectReplaced()
			fake.submissions = nil
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps[2].MenuOption = ptr.To("api_key") })
			run()
			Expect(fake.removed).To(Equal([]string{"entry-1", "entry-2"}))
		})

		DescribeTable("does not contact Home Assistant when no value changed",
			func(change func(*hav1.HomeAssistantIntegrationSpec), wantNewHash bool) {
				configure(true, defaults())
				hash := get().Status.ConfigHash
				updateSpec(change)
				run()
				Expect(fake.reconfigured).To(BeEmpty())
				Expect(fake.removed).To(BeEmpty())
				Expect(ready().Status).To(Equal(metav1.ConditionTrue))
				status := get().Status
				if wantNewHash {
					Expect(status.ConfigHash).NotTo(Equal(hash))
				} else {
					Expect(status.ConfigHash).To(Equal(hash))
				}
				Expect(status.AppliedConfiguration.ConfigHash).To(Equal(status.ConfigHash))
				expectAtRest()
			},
			Entry("steps in another order", func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Steps[0], spec.Steps[1] = spec.Steps[1], spec.Steps[0]
			}, false),
			Entry("the first step moved to configuration", func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Configuration, spec.Steps = spec.Steps[0].Configuration, spec.Steps[1:]
			}, true),
			Entry("everything moved to configuration", func(spec *hav1.HomeAssistantIntegrationSpec) {
				spec.Configuration = values{"type": value("TCP"), "host": value("192.0.2.10"), "password": secretKey("password")}
				spec.Steps = nil
			}, true),
		)

		It("treats a string that became a number as a change with steps, but not without", func() {
			fake.reconfigure = formWith("user", required("port"))
			configure(true, values{"port": value("1")})
			set("port", jsonValue("1"))
			run()
			expectChangedInPlace(map[string]interface{}{"port": float64(1)})

			Expect(k8sClient.Delete(ctx, get())).To(Succeed())
			run()
			fake.reconfigured = nil
			configure(false, values{"port": value("1")})
			set("port", jsonValue("1"))
			run()
			Expect(fake.reconfigured).To(BeEmpty())
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		DescribeTable("never opens the old entry with another integration",
			func(withSteps bool) {
				configure(withSteps, defaults())
				updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Domain = "other" })
				run()
				Expect(fake.reconfigured).To(BeEmpty())
				expectReplaced()
			},
			Entry("with steps", true),
			Entry("without steps", false),
		)

		It("has nothing to do when a change is reverted before it was seen", func() {
			configure(true, defaults())
			set("host", value("192.0.2.11"))
			set("host", value("192.0.2.10"))
			run()
			Expect(fake.reconfigured).To(BeEmpty())
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("replaces an entry without any fields", func() {
			fake.onSubmit = nil
			fake.first = createdEntry("entry-1")
			configure(false, nil)
			updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) {
				status.ConfigHash, status.AppliedConfiguration = "of an older spec", nil
			})
			fake.first = createdEntry("entry-2")
			run()
			Expect(fake.reconfigured).To(BeEmpty())
			expectReplaced()
		})
	})

	Context("Secrets", func() {
		DescribeTable("submits a referenced Secret that changed",
			func(change func()) {
				configure(true, defaults())
				change()
				run()
				Expect(fake.submissions).To(HaveLen(1))
				Expect(fake.removed).To(BeEmpty())
				Expect(ready().Status).To(Equal(metav1.ConditionTrue))
				Expect(published()).NotTo(Or(ContainSubstring("Hunter-2!"), ContainSubstring("Rotated-3!")))
				expectAtRest()
			},
			Entry("rotated", func() {
				changeSecret(func(secret *corev1.Secret) { secret.Data["password"] = []byte("Rotated-3!") })
			}),
			Entry("only its metadata", func() { touchSecret() }),
			Entry("another key with the same value", func() { set("password", secretKey("same")) }),
		)

		It("replaces a created entry when the form lacks the field of a Secret that was saved again", func() {
			fake.reconfigure = formWith("user", required("host"))
			configure(true, defaults())
			touchSecret()
			run()
			expectReplaced()
		})

		It("leaves Home Assistant alone while a Secret is missing", func() {
			configure(true, defaults())
			missing := secretKey("password")
			missing.SecretKeyRef.Name = "reconfigure-missing"
			set("password", missing)
			run()
			Expect(fake.reconfigured).To(BeEmpty())
			expectKept(reasonSecretResolutionFailed, "reconfigure-missing")
		})

		DescribeTable("an already_configured abort after a Secret was saved again",
			func(otherEntry bool, change func(), wantReady bool) {
				configure(true, defaults())
				if otherEntry {
					fake.entries = append(fake.entries, haclient.ConfigEntry{EntryID: "other", Domain: domain})
				}
				fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
					return aborted("already_configured")
				}
				change()
				run()
				if wantReady {
					Expect(ready().Status).To(Equal(metav1.ConditionTrue))
					Expect(ready().Message).To(ContainSubstring("already has this configuration"))
					expectAtRest()
					return
				}
				expectKept(reasonReconfigureRejected, "already_configured")
			},
			Entry("means the entry itself", false, touchSecret, true),
			Entry("can mean another entry", true, touchSecret, false),
			Entry("is a refusal when a value changed", false, func() { set("host", value("192.0.2.11")) }, false),
		)

		It("records the version that was submitted when the Secret is rotated meanwhile", func() {
			configure(true, defaults())
			touchSecret()
			fake.onReconfigure = func(_ http.ResponseWriter, _ string, body map[string]interface{}) flowReply {
				if body["password"] == "Hunter-2!" {
					changeSecret(func(secret *corev1.Secret) { secret.Data["password"] = []byte("Rotated-3!") })
				}
				return aborted("reconfigure_successful")
			}
			run()
			run()
			Expect(fake.submissions).To(HaveLen(2))
			Expect(fake.submissions[1].body).To(HaveKeyWithValue("password", "Rotated-3!"))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})
	})

	Context("Secret files", func() {
		fileField := func(field formField) formField {
			return field.with("selector", map[string]interface{}{"file": map[string]interface{}{"accept": ".pem"}})
		}

		DescribeTable("uploads the file when the form has its field",
			func(field formField, change func()) {
				fake.first = formWith("user", fileField(optional("ca")), required("host"))
				fake.reconfigure = formWith("user", fileField(field), required("host"))
				configure(false, values{"ca": file(), "host": value("a")})
				fake.uploads = 0
				change()
				run()
				Expect(fake.uploads).To(Equal(1))
				Expect(fake.submissions[0].body).To(HaveKeyWithValue("ca", "file-1"))
				Expect(fake.removed).To(BeEmpty())
				Expect(fake.deletedFiles).To(BeEmpty())
			},
			Entry("file changed", required("ca"), touchSecret),
			Entry("another field changed", required("ca"), func() { set("host", value("b")) }),
			Entry("another field changed and the file is optional", optional("ca"), func() { set("host", value("b")) }),
		)

		It("removes the upload when Home Assistant refuses the change", func() {
			fake.first = formWith("user", fileField(required("ca")))
			fake.reconfigure = formWith("user", fileField(required("ca")))
			fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
				return rejectedForm("user", map[string]interface{}{"ca": "invalid_certificate"})
			}
			configure(false, values{"ca": file()})
			touchSecret()
			run()
			expectKept(reasonReconfigureRejected, `rejected reconfigure step "user": ca=invalid_certificate`)
			Expect(fake.deletedFiles).To(Equal([]string{"file-2"}))
		})

		It("keeps the entry when the upload fails", func() {
			fake.first = formWith("user", fileField(required("ca")))
			fake.reconfigure = formWith("user", fileField(required("ca")))
			configure(false, values{"ca": file()})
			fake.intercept = on(http.MethodPost, uploadPath, answerStatus(http.StatusRequestEntityTooLarge))
			touchSecret()
			run()
			expectKept(reasonFileUploadFailed, "HTTP 413")
			Expect(fake.submissions).To(BeEmpty())
		})

		It("does not upload to a field that takes no file", func() {
			fake.first = formWith("user", fileField(required("ca")))
			fake.reconfigure = formWith("user", required("ca"))
			configure(false, values{"ca": file()})
			fake.uploads = 0
			touchSecret()
			run()
			expectReplaced()
			Expect(fake.uploads).To(Equal(1), "only for the new entry")
		})
	})

	Context("upgrading the operator", func() {
		forgetRecord := func(hash string) {
			GinkgoHelper()
			updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) {
				status.AppliedConfiguration = nil
				if hash != "same" {
					status.ConfigHash = hash
				}
			})
		}

		DescribeTable("adds the record without contacting the flow API when nothing changed",
			func(withSteps bool) {
				configure(withSteps, defaults())
				record := get().Status.AppliedConfiguration
				forgetRecord("same")
				run()
				Expect(get().Status.AppliedConfiguration).To(Equal(record))
				Expect(fake.reconfigured).To(BeEmpty())
				Expect(fake.starts).To(BeZero())
				Expect(fake.removed).To(BeEmpty())
			},
			Entry("with steps", true),
			Entry("without steps", false),
		)

		DescribeTable("without a record every field counts as changed",
			func(hash string, fits bool) {
				if fits {
					fake.reconfigure = formWith("user", required("host"), required("password"), required("type"))
				}
				configure(true, defaults())
				forgetRecord(hash)
				run()
				if !fits {
					expectReplaced()
					return
				}
				expectChangedInPlace(map[string]interface{}{"host": "192.0.2.10", "password": "Hunter-2!", "type": "TCP"})
				Expect(get().Status.AppliedConfiguration.Fields).To(HaveLen(3))
			},
			Entry("changed during the upgrade, form has all fields", "older", true),
			Entry("changed during the upgrade, form lacks one", "older", false),
			Entry("no hash, form has all fields", "", true),
		)

		It("ignores a record that an older operator left behind", func() {
			configure(true, defaults())
			updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) { status.ConfigHash = "written by an older operator" })
			set("host", value("192.0.2.11"))
			run()
			// Only host changed since the record, but type may have changed as well.
			expectReplaced()
		})

		It("renews the record after the API token changed, without touching the entry", func() {
			configure(true, defaults())
			before := get().Status
			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: haName + "-api-token", Namespace: namespace}, secret)).To(Succeed())
			secret.Data["token"] = []byte("another-token")
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			run()
			Expect(get().Status.ConfigHash).To(Equal(before.ConfigHash))
			Expect(get().Status.AppliedConfiguration).NotTo(Equal(before.AppliedConfiguration))
			Expect(fake.reconfigured).To(BeEmpty())
			set("host", value("192.0.2.11"))
			run()
			expectChangedInPlace(map[string]interface{}{"host": "192.0.2.11", "password": "Hunter-2!"})
		})

		It("records neither values nor hashes that can be checked without the token", func() {
			configure(true, values{"host": value("Plain-Pa55"), "password": secretKey("password")})
			fields := get().Status.AppliedConfiguration.Fields
			Expect(fields).To(HaveLen(3))
			Expect(fields[0]).To(And(HaveField("StepID", "setup"), HaveField("Name", "host"),
				HaveField("Fingerprint", MatchRegexp(`^hmac-sha256:[0-9a-f]{64}$`))))
			Expect(fields[1].Fingerprint).To(MatchRegexp(`^secret:` + secretName + `/password/\d+$`))
			host := fields[0].Fingerprint
			Expect(published()).NotTo(Or(ContainSubstring("Plain-Pa55"), ContainSubstring("Hunter-2!"), ContainSubstring(token)))

			// The same value gives another fingerprint in another resource or with another token.
			s := &stepsReconcile{integration: get(), token: token, answers: flowAnswers{first: flowAnswer{
				values: map[string]any{"host": "Plain-Pa55"}, fingerprint: configFingerprint{plainValues: map[string]string{"host": ""}},
			}}}
			Expect(s.wantedConfiguration().Fields[0].Fingerprint).To(Equal(host))
			s.integration.Name = "other"
			Expect(s.wantedConfiguration().Fields[0].Fingerprint).NotTo(Equal(host))
			s.integration.Name, s.token = name, "other"
			Expect(s.wantedConfiguration().Fields[0].Fingerprint).NotTo(Equal(host))
		})
	})

	Context("adopted entries", func() {
		DescribeTable("are changed in place",
			func(withSteps bool, origin hav1.IntegrationEntryOrigin) {
				adopt(withSteps, defaults())
				Expect(fake.reconfigured).To(BeEmpty(), "adopting submits nothing")
				updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) { status.EntryOrigin = origin })
				set("host", value("192.0.2.11"))
				run()
				expectChangedInPlace(map[string]interface{}{"host": "192.0.2.11", "password": "Hunter-2!"})
				Expect(get().Status.EntryOrigin).To(Equal(origin))

				Expect(k8sClient.Delete(ctx, get())).To(Succeed())
				run()
				if withSteps {
					Expect(fake.removed).To(BeEmpty(), "the entry stays")
				} else {
					Expect(fake.removed).To(Equal([]string{"entry-1"}))
				}
			},
			Entry("with steps", true, hav1.IntegrationEntryAdopted),
			Entry("without steps", false, hav1.IntegrationEntryAdopted),
			Entry("unknown origin with steps", true, hav1.IntegrationEntryOrigin("")),
			Entry("unknown origin without steps", false, hav1.IntegrationEntryOrigin("")),
		)

		It("are kept with steps when the change does not fit, without opening the form at every check", func() {
			adopt(true, defaults())
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) { spec.Steps[0].Configuration["type"] = value("JSON") })
			for range 3 {
				Expect(run().RequeueAfter).To(BeNumerically("~", entryRecheckInterval, time.Second))
				Expect(fake.reconfigured).To(HaveLen(1))
				expectKept(reasonAdoptedEntryKept, "not in the reconfigure form: type")
			}
			fake.drop("entry-1")
			run()
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
		})

		It("are replaced without steps when the change does not fit, as before", func() {
			adopt(false, defaults())
			fake.reconfigure = formWith("user", required("password"))
			set("host", value("192.0.2.11"))
			run()
			Expect(fake.removed).To(Equal([]string{"entry-1"}))
			Expect(get().Status.EntryOrigin).To(Equal(hav1.IntegrationEntryCreated))
		})

		It("are not opened when they are ignored discoveries", func() {
			adopt(false, defaults())
			fake.entries[0].Source = "ignore"
			set("host", value("192.0.2.11"))
			run()
			Expect(fake.reconfigured).To(BeEmpty())
			Expect(fake.removed).To(Equal([]string{"entry-1"}))
		})

		It("do not go back and forth when two resources without steps share one", func() {
			adopt(false, defaults())
			other := &hav1.HomeAssistantIntegration{
				ObjectMeta: metav1.ObjectMeta{Name: name + "-2", Namespace: namespace, Finalizers: []string{integrationFinalizerName}},
				Spec:       *get().Spec.DeepCopy(),
			}
			other.Spec.Configuration["host"] = value("192.0.2.99")
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			set("host", value("192.0.2.11"))
			mine := key
			defer func() { key = mine }()
			for range 3 {
				key = mine
				run()
				key = client.ObjectKeyFromObject(other)
				run()
			}
			Expect(fake.submissions).To(HaveLen(1))
		})
	})

	Context("opening the flow", func() {
		DescribeTable("without reconfigure support, replaces the entry only if Home Assistant loaded the integration",
			func(state, reason string, wantReplaced bool) {
				configure(true, defaults())
				fake.entries[0].SupportsReconfigure = false
				fake.entries[0].State, fake.entries[0].Reason = state, reason
				set("host", value("192.0.2.11"))
				result := run()
				Expect(fake.reconfigured).To(BeEmpty())
				if wantReplaced {
					expectReplaced()
					return
				}
				Expect(result.RequeueAfter).To(Equal(flowRetryMin))
				expectKept(reasonConfigFlowFailed, "cannot tell whether it can be changed in place")
				Expect(published()).NotTo(ContainSubstring("free text"))

				fake.entries[0].State, fake.entries[0].Reason = "loaded", ""
				expireBackoff()
				run()
				expectReplaced()
			},
			Entry("loaded", "loaded", "", true),
			Entry("device offline", "setup_retry", "free text", true),
			Entry("device offline without a reason", "setup_retry", "", true),
			Entry("login refused", "setup_error", "free text", true),
			Entry("code cannot be imported", "setup_error", "Import error", false),
			Entry("failed without a reason", "setup_error", "", false),
			Entry("disabled", "not_loaded", "", false),
			Entry("starting", "setup_in_progress", "", false),
			Entry("stopping", "unload_in_progress", "", false),
			Entry("migration failed", "migration_error", "free text", false),
			Entry("unload failed", "failed_unload", "free text", false),
			Entry("a state this operator does not know", "Free text", "", false),
		)

		It("keeps the entry when Home Assistant does not report its state", func() {
			configure(true, defaults())
			fake.intercept = on(http.MethodGet, entriesPath, func(w http.ResponseWriter, _ *http.Request) bool {
				_, _ = io.WriteString(w, `[{"entry_id":"entry-1","domain":"omnik_inverter","source":"user","reason":null}]`)
				return true
			})
			set("host", value("192.0.2.11"))
			run()
			expectKept(reasonConfigFlowFailed, "cannot tell")
		})

		DescribeTable("keeps the entry and tries again when the flow does not open",
			func(withSteps bool, state string, first flowReply, intercept requestHook, wantMessage string) {
				mayLeaveFlowOpen = first == nil
				configure(withSteps, defaults())
				form := fake.reconfigure
				if first != nil {
					fake.reconfigure = first
				}
				fake.intercept = intercept
				fake.entries[0].State = state
				set("host", value("192.0.2.11"))
				for _, wantDelay := range []time.Duration{30 * time.Second, time.Minute} {
					Expect(run().RequeueAfter).To(Equal(wantDelay))
					expectKept(reasonConfigFlowFailed, wantMessage)
					Expect(fake.submissions).To(BeEmpty())
					expireBackoff()
				}
				fake.reconfigure, fake.intercept, fake.reconfigured = form, nil, nil
				run()
				expectChangedInPlace(map[string]interface{}{"host": "192.0.2.11", "password": "Hunter-2!"})
			},
			Entry("abort: the entry has no reconfigure", true, "", aborted("reconfigure_not_supported"), nil, "reconfigure_not_supported"),
			Entry("abort: device offline", true, "setup_retry", aborted("cannot_connect"), nil, "cannot_connect"),
			Entry("abort: without steps", false, "", aborted("cannot_connect"), nil, "cannot_connect"),
			Entry("abort: entry not loaded", true, "not_loaded", aborted("entry_not_loaded"), nil, "entry_not_loaded"),
			Entry("success before any value was submitted", true, "", aborted("reconfigure_successful"), nil, "before it asked for values"),
			Entry("abort with free text", true, "", aborted("Oops: Hunter-2!"), nil, "(text withheld)"),
			Entry("answer without a type", true, "", flowReply{}, nil, "unexpected answer"),
			Entry("answer of an unknown type", true, "", flowReply{"type": "new_type", "step_id": "x"}, nil, "unexpected answer of type new_type"),
			Entry("HTTP 400", true, "", nil, on(http.MethodPost, startPath, answerStatus(http.StatusBadRequest)), "HTTP 400"),
			Entry("HTTP 401", true, "", nil, on(http.MethodPost, startPath, answerStatus(http.StatusUnauthorized)), "HTTP 401"),
			Entry("HTTP 500", false, "setup_retry", nil, on(http.MethodPost, startPath, answerStatus(http.StatusInternalServerError)), "HTTP 500"),
			Entry("HTTP 503", true, "", nil, on(http.MethodPost, startPath, answerStatus(http.StatusServiceUnavailable)), "HTTP 503"),
			Entry("no answer in time", true, "", nil, on(http.MethodPost, startPath, hang), "Failed to start reconfigure flow"),
		)

		It("does not count Home Assistant being down as a failure", func() {
			configure(true, defaults())
			set("host", value("192.0.2.11"))
			fake.intercept = on(http.MethodGet, entriesPath, func(http.ResponseWriter, *http.Request) bool {
				fake.goAway()
				return false
			})
			Expect(run().RequeueAfter).To(Equal(flowRetryMin))
			expectKept(reasonConfigFlowFailed, "Failed to start reconfigure flow")
			Expect(get().Status.FlowAttempt.Failures).To(BeZero())
			run() // the entries cannot be listed either
			expectKept(reasonIntegrationHANotReady, "Failed to list config entries")
			fake.comeBack()
		})

		DescribeTable("creates a new entry when the old one is gone",
			func(withSteps bool, disappear func()) {
				configure(withSteps, defaults())
				set("host", value("192.0.2.11"))
				disappear()
				if len(fake.entries) > 0 {
					run()
					expectKept(reasonConfigFlowFailed, "HTTP 500")
					fake.intercept = nil
				}
				run()
				Expect(fake.reconfigured).To(BeEmpty())
				Expect(fake.removed).To(BeEmpty())
				Expect(fake.starts).To(Equal(1))
				Expect(get().Status.EntryID).To(Equal("entry-2"))
				Expect(get().Status.FlowAttempt).To(BeNil())
			},
			Entry("before the reconcile, with steps", true, func() { fake.drop("entry-1") }),
			Entry("before the reconcile, without steps", false, func() { fake.drop("entry-1") }),
			Entry("just before the start", true, func() {
				fake.intercept = on(http.MethodPost, startPath, func(w http.ResponseWriter, r *http.Request) bool {
					fake.drop("entry-1")
					return answerStatus(http.StatusInternalServerError)(w, r)
				})
			}),
		)
	})

	Context("matching the form", func() {
		DescribeTable("fills in the form",
			func(fields []formField, want map[string]interface{}) {
				fake.reconfigure = formWith("broker", append(fields, required("host"))...)
				configure(true, values{"host": value("a"), "name": value("Roof")})
				set("host", value("b"))
				run()
				want["host"] = "b"
				expectChangedInPlace(want)
				Expect(published()).NotTo(ContainSubstring("Stored-4!"))
			},
			Entry("without spec fields that it lacks", nil, map[string]interface{}{}),
			Entry("with the suggested value", []formField{required("mode").suggests("tcp").with("default", "udp")},
				map[string]interface{}{"mode": "tcp"}),
			Entry("with the default", []formField{optional("mode").with("default", "udp")}, map[string]interface{}{"mode": "udp"}),
			Entry("with an optional value", []formField{optional("mode").suggests("tcp")}, map[string]interface{}{"mode": "tcp"}),
			Entry("with false, zero and empty values", []formField{
				required("tls").suggests(false), required("id").suggests(0), required("path").suggests(""),
			}, map[string]interface{}{"tls": false, "id": float64(0), "path": ""}),
			Entry("without an optional password that is not filled in", []formField{optional("password")}, map[string]interface{}{}),
			Entry("without null", []formField{optional("mode").suggests(nil)}, map[string]interface{}{}),
			Entry("with the default instead of null", []formField{required("mode").suggests(nil).with("default", "udp")},
				map[string]interface{}{"mode": "udp"}),
			Entry("with a password placeholder", []formField{required("password").suggests("__**password_not_changed**__")},
				map[string]interface{}{"password": "__**password_not_changed**__"}),
			Entry("with a stored password", []formField{required("password").with("default", "Stored-4!")},
				map[string]interface{}{"password": "Stored-4!"}),
			Entry("with a spec value over the filled-in one", []formField{required("name").suggests("Shed")},
				map[string]interface{}{"name": "Roof"}),
			Entry("with an unchanged field that may be hidden", []formField{required("name").with("visible", map[string]string{"field": "tls"})},
				map[string]interface{}{"name": "Roof"}),
		)

		DescribeTable("replaces the entry when the form does not fit",
			func(first flowReply, wantObstacle string) {
				fake.reconfigure = first
				configure(true, values{"host": value("a"), "name": value("Roof")})
				set("host", value("b"))
				run()
				expectReplaced()
				Expect(fake.aborts).To(Equal(1), "the reconfigure flow is cancelled")
				Expect(drainEvents()).To(ContainSubstring(wantObstacle))
			},
			Entry("menu", flowReply{"type": "menu", "step_id": "reconfigure", "menu_options": []string{"full"}}, "type menu"),
			Entry("external step", flowReply{"type": "external", "step_id": "auth"}, "type external"),
			Entry("progress step", flowReply{"type": "progress", "step_id": "wait"}, "type progress"),
			Entry("no fields", formWith("confirm"), "not in the reconfigure form: host"),
			Entry("only a later form can have the field", formWith("reconfigure", required("mode").suggests("tcp")), "not in the reconfigure form: host"),
			Entry("required value missing", formWith("reconfigure", required("host"), required("password")), `requires "password"`),
			Entry("required value is null", formWith("reconfigure", required("host"), required("mode").suggests(nil)), `requires "mode"`),
			Entry("changed field may be hidden", formWith("reconfigure", required("host").with("visible", false)), `may ignore a new value for "host"`),
			Entry("changed field is read-only", formWith("reconfigure",
				required("host").with("selector", map[string]interface{}{"text": map[string]interface{}{"read_only": true}})),
				`may ignore a new value for "host"`),
			Entry("section that is not in the spec", formWith("reconfigure", required("host"),
				required("advanced").with("type", "expandable").with("schema", []formField{optional("ssl")})), `has a section "advanced"`),
		)

		DescribeTable("submits a section only if the spec sets all of it",
			func(section string, wantInPlace bool) {
				fake.reconfigure = formWith("user", required("advanced").with("type", "expandable").
					with("schema", []formField{optional("ssl"), optional("port")}))
				configure(true, values{"advanced": jsonValue(`{}`)})
				set("advanced", jsonValue(section))
				run()
				if wantInPlace {
					expectChangedInPlace(map[string]interface{}{"advanced": map[string]interface{}{"ssl": true, "port": float64(1)}})
					return
				}
				expectReplaced()
			},
			Entry("all", `{"ssl": true, "port": 1}`, true),
			Entry("a part", `{"ssl": true}`, false),
			Entry("no section", `true`, false),
		)

		DescribeTable("a field that is in two steps",
			func(other string, wantInPlace bool) {
				fake.reconfigure = formWith("user", required("host"), required("port"))
				configure(true, values{"host": value("a"), "port": value("1")})
				updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) {
					spec.Steps[0].Configuration["host"] = value(other)
					spec.Steps[1].Configuration["port"] = value("2")
				})
				run()
				if wantInPlace {
					expectChangedInPlace(map[string]interface{}{"host": "a", "port": "2"})
					return
				}
				expectReplaced()
				Expect(drainEvents()).To(ContainSubstring(`different values for "host"`))
			},
			Entry("with the same value", "a", true),
			Entry("with different values", "b", false),
		)

		It("replaces the entry even if the flow cannot be cancelled", func() {
			mayLeaveFlowOpen = true
			fake.reconfigure = formWith("user", required("name"))
			configure(true, defaults())
			fake.intercept = on(http.MethodDelete, startPath+"/flow-1", answerStatus(http.StatusInternalServerError))
			set("host", value("192.0.2.11"))
			run()
			expectReplaced()
		})
	})

	Context("after a submit", func() {
		badRequest := func(w http.ResponseWriter, body map[string]interface{}) flowReply {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"errors": map[string]interface{}{"password": "not valid: " + body["password"].(string)},
			})
			return nil
		}
		answerWith := func(reply flowReply) func(http.ResponseWriter, map[string]interface{}) flowReply {
			return func(http.ResponseWriter, map[string]interface{}) flowReply { return reply }
		}

		DescribeTable("never replaces an entry whose new values were refused",
			func(withSteps bool, answer func(http.ResponseWriter, map[string]interface{}) flowReply, wantMessage string) {
				configure(withSteps, defaults())
				applied := get().Status.AppliedConfiguration
				refuse := func(w http.ResponseWriter, _ string, body map[string]interface{}) flowReply { return answer(w, body) }
				succeed := fake.onReconfigure
				fake.onReconfigure = refuse
				set("host", value("Submitted-Host"))
				for i, wantDelay := range []time.Duration{30 * time.Second, time.Minute} {
					Expect(run().RequeueAfter).To(Equal(wantDelay))
					Expect(fake.submissions).To(HaveLen(i + 1))
					expectKept(reasonReconfigureRejected, wantMessage)
					Expect(fake.flowOpen).To(BeFalse(), "the refused flow is cancelled")
					Expect(get().Status.AppliedConfiguration).To(Equal(applied), "nothing was applied")
					Expect(run().RequeueAfter).To(BeNumerically("<=", wantDelay))
					Expect(fake.submissions).To(HaveLen(i+1), "another event does not shorten the delay")
					expireBackoff()
				}
				Expect(published()).NotTo(Or(ContainSubstring("Hunter-2!"), ContainSubstring("Submitted-Host")))

				By("not replacing it when it later turns out that the change does not fit")
				form := fake.reconfigure
				fake.reconfigure = formWith("user", required("password"))
				run()
				expectKept(reasonReconfigureRejected, "not in the reconfigure form: host")
				fake.entries[0].SupportsReconfigure = false
				expireBackoff()
				run()
				expectKept(reasonReconfigureRejected, "no reconfigure flow")
				fake.entries[0].SupportsReconfigure = true

				By("being ready at once when the change is reverted")
				flows := len(fake.reconfigured)
				set("host", value("192.0.2.10"))
				Expect(run().RequeueAfter).To(BeZero())
				Expect(ready().Status).To(Equal(metav1.ConditionTrue))
				Expect(get().Status.FlowAttempt).To(BeNil())
				Expect(fake.reconfigured).To(HaveLen(flows))

				By("trying another change at once")
				fake.reconfigure, fake.onReconfigure = form, succeed
				fake.reconfigured, fake.submissions = nil, nil
				set("host", value("192.0.2.12"))
				run()
				expectChangedInPlace(map[string]interface{}{"host": "192.0.2.12", "password": "Hunter-2!"})
			},
			Entry("form errors", true, answerWith(rejectedForm("reconfigure", map[string]interface{}{"base": "invalid_auth"})), "base=invalid_auth"),
			Entry("form errors without steps", false, answerWith(rejectedForm("reconfigure", map[string]interface{}{"base": "invalid_auth"})), "base=invalid_auth"),
			Entry("form errors with free text", true, answerWith(rejectedForm("reconfigure", map[string]interface{}{"base": "Hunter-2! is wrong"})), "base=(text withheld)"),
			Entry("errors on another step", true, answerWith(rejectedForm("other", map[string]interface{}{"base": "invalid_auth"})), "base=invalid_auth"),
			Entry("the same form without errors", true, answerWith(formWith("reconfigure", required("host"))), "asked for again"),
			Entry("HTTP 400", true, badRequest, "HTTP 400, rejected fields: password"),
			Entry("HTTP 404", true, func(w http.ResponseWriter, _ map[string]interface{}) flowReply {
				w.WriteHeader(http.StatusNotFound)
				return nil
			}, "HTTP 404"),
			Entry("different device", true, answerWith(aborted("unique_id_mismatch")), "unique_id_mismatch"),
			Entry("different device without steps", false, answerWith(aborted("unique_id_mismatch")), "delete the entry in Home Assistant"),
			Entry("different device by another name", true, answerWith(aborted("wrong_nvr")), "wrong_nvr"),
			Entry("another flow is open", true, answerWith(aborted("already_in_progress")), "already_in_progress"),
			Entry("abort with free text", true, answerWith(aborted("Hunter-2! is wrong")), "(text withheld)"),
			Entry("menu", true, answerWith(flowReply{"type": "menu", "step_id": "next", "menu_options": []string{"a"}}), "type menu"),
			Entry("external step", true, answerWith(flowReply{"type": "external", "step_id": "auth"}), "type external"),
			Entry("a form that needs an unknown value", true, answerWith(formWith("mfa", required("code"))), `requires "code"`),
		)

		It("answers a later form by the same rules", func() {
			configure(true, values{"host": value("a"), "serial": jsonValue("1234")})
			fake.reconfigure = formWith("reconfigure", required("host"))
			fake.onReconfigure = func(_ http.ResponseWriter, step string, _ map[string]interface{}) flowReply {
				if step == "reconfigure" {
					return formWith("ups", required("serial"), optional("alias").suggests("x"))
				}
				return aborted("reconfigure_successful")
			}
			set("host", value("b"))
			run()
			Expect(fake.submissions).To(Equal([]flowSubmission{
				{"reconfigure", map[string]interface{}{"host": "b"}},
				{"ups", map[string]interface{}{"serial": float64(1234), "alias": "x"}},
			}))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("does not adopt another entry that already has the values", func() {
			configure(true, defaults())
			fake.entries = append(fake.entries, haclient.ConfigEntry{EntryID: "other", Domain: domain})
			fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
				return aborted("already_configured")
			}
			set("host", value("192.0.2.11"))
			run()
			expectKept(reasonReconfigureRejected, "already_configured")
		})

		It("notices during the wait that the entry was deleted", func() {
			configure(true, defaults())
			fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply { return aborted("wrong_device") }
			set("host", value("192.0.2.11"))
			for range 5 {
				run()
				expireBackoff()
			}
			run()
			Expect(run().RequeueAfter).To(Equal(entryRecheckInterval))
			fake.drop("entry-1")
			run()
			Expect(get().Status.EntryID).To(Equal("entry-2"))
			Expect(ready().Status).To(Equal(metav1.ConditionTrue))
		})

		It("reports the change as stored, not as working", func() {
			configure(true, defaults())
			fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
				fake.entries[0].State = "failed_unload"
				return aborted("reconfigure_successful")
			}
			set("host", value("192.0.2.11"))
			run()
			expectChangedInPlace(map[string]interface{}{"host": "192.0.2.11", "password": "Hunter-2!"})
			expectAtRest()
		})

		DescribeTable("records what was submitted when the spec changes meanwhile",
			func(withSteps bool, next string) {
				configure(withSteps, defaults())
				fake.onReconfigure = func(_ http.ResponseWriter, _ string, body map[string]interface{}) flowReply {
					if body["host"] == "192.0.2.11" {
						set("host", value(next))
					}
					return aborted("reconfigure_successful")
				}
				set("host", value("192.0.2.11"))
				run()
				run()
				Expect(fake.submissions).To(HaveLen(2))
				Expect(fake.submissions[1].body).To(HaveKeyWithValue("host", next))
				Expect(ready().Status).To(Equal(metav1.ConditionTrue))
				Expect(fake.removed).To(BeEmpty())
			},
			Entry("to something else, with steps", true, "192.0.2.12"),
			Entry("to something else, without steps", false, "192.0.2.12"),
			Entry("back to the old value, with steps", true, "192.0.2.10"),
			Entry("back to the old value, without steps", false, "192.0.2.10"),
		)

		It("submits nothing when the spec changed after the flow was started", func() {
			configure(false, defaults())
			fake.intercept = on(http.MethodPost, startPath, func(http.ResponseWriter, *http.Request) bool {
				if len(fake.reconfigured) == 0 {
					set("host", value("192.0.2.12"))
				}
				return false
			})
			set("host", value("192.0.2.11"))
			Expect(run().RequeueAfter).To(Equal(staleStatusRetry))
			Expect(fake.submissions).To(BeEmpty())
			Expect(fake.aborts).To(Equal(1))
			run()
			Expect(fake.submissions[0].body).To(HaveKeyWithValue("host", "192.0.2.12"))
			Expect(fake.removed).To(BeEmpty())
		})
	})

	Context("when the outcome is unknown", func() {
		// The answer is lost; Home Assistant may or may not have applied the values.
		lose := func(answer func(http.ResponseWriter) flowReply) {
			fake.onReconfigure = func(w http.ResponseWriter, _ string, _ map[string]interface{}) flowReply { return answer(w) }
		}
		expectStopped := func() {
			GinkgoHelper()
			for range 2 {
				Expect(run().RequeueAfter).To(Equal(entryRecheckInterval))
				expectKept(reasonConfigFlowOutcomeUnknown, "Check whether config entry entry-1 has the new configuration")
				Expect(fake.submissions).To(HaveLen(1))
				Expect(fake.aborts).To(BeZero(), "Home Assistant may still be working on the flow")
			}
		}
		succeed := func() {
			fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply {
				return aborted("reconfigure_successful")
			}
			fake.reconfigured, fake.submissions = nil, nil
		}

		DescribeTable("stops, and submits the old values again when the change is reverted",
			func(withSteps bool, answer func(http.ResponseWriter) flowReply) {
				mayLeaveFlowOpen = true
				configure(withSteps, defaults())
				lose(answer)
				set("host", value("192.0.2.11"))
				run()
				expectStopped()

				succeed()
				set("host", value("192.0.2.10"))
				run()
				expectChangedInPlace(map[string]interface{}{"host": "192.0.2.10", "password": "Hunter-2!"})
				expectAtRest()
			},
			Entry("lost connection", true, dropConnection),
			Entry("lost connection without steps", false, dropConnection),
			Entry("HTTP 502", true, func(w http.ResponseWriter) flowReply {
				w.WriteHeader(http.StatusBadGateway)
				return nil
			}),
			Entry("unreadable answer", true, func(w http.ResponseWriter) flowReply {
				_, _ = io.WriteString(w, `{"type": "ab`)
				return nil
			}),
			Entry("a new entry", true, func(http.ResponseWriter) flowReply {
				return flowReply{"type": "create_entry", "result": nil}
			}),
		)

		It("stops after a timeout", func() {
			mayLeaveFlowOpen = true
			configure(true, defaults())
			fake.intercept = on(http.MethodPost, startPath+"/flow-1", func(w http.ResponseWriter, r *http.Request) bool {
				fake.submissions = append(fake.submissions, flowSubmission{})
				return hang(w, r)
			})
			set("host", value("192.0.2.11"))
			run()
			expectStopped()
		})

		It("counts the fields of the lost submit as changed in the next change", func() {
			mayLeaveFlowOpen = true
			fake.reconfigure = formWith("user", required("host"), required("password"), optional("name"))
			configure(true, defaults())
			lose(dropConnection)
			set("host", value("192.0.2.11"))
			run()
			expectStopped()

			succeed()
			fake.reconfigure = formWith("user", required("password"), optional("name"))
			updateSpec(func(spec *hav1.HomeAssistantIntegrationSpec) {
				fieldsOf(spec)["host"], fieldsOf(spec)["name"] = value("192.0.2.10"), value("Roof")
			})
			run()
			Expect(fake.submissions[0].step).To(Equal("user"), "of the new entry")
			expectReplaced()
		})

		It("still does not trust the entry after the next change is refused", func() {
			mayLeaveFlowOpen = true
			configure(true, defaults())
			lose(dropConnection)
			set("host", value("192.0.2.11"))
			run()
			fake.onReconfigure = func(http.ResponseWriter, string, map[string]interface{}) flowReply { return aborted("wrong_device") }
			set("host", value("192.0.2.12"))
			run()
			expectKept(reasonReconfigureRejected, "wrong_device")
			succeed()
			set("host", value("192.0.2.10"))
			run()
			expectChangedInPlace(map[string]interface{}{"host": "192.0.2.10", "password": "Hunter-2!"})
		})

		It("knows after a lost submit without a record that the entry is uncertain", func() {
			mayLeaveFlowOpen = true
			fake.reconfigure = formWith("user", required("host"), required("password"))
			configure(false, defaults())
			updateStatus(func(status *hav1.HomeAssistantIntegrationStatus) { status.AppliedConfiguration = nil })
			lose(dropConnection)
			set("host", value("192.0.2.11"))
			run()
			succeed()
			set("host", value("192.0.2.10"))
			run()
			expectChangedInPlace(map[string]interface{}{"host": "192.0.2.10", "password": "Hunter-2!"})
		})

		It("does not count a submit that was never sent", func() {
			configure(true, defaults())
			applied := get().Status.AppliedConfiguration
			fake.intercept = on(http.MethodPost, startPath, func(http.ResponseWriter, *http.Request) bool {
				fake.goAway()
				return false
			})
			set("host", value("192.0.2.11"))
			mayLeaveFlowOpen = true // Home Assistant is gone before the flow can be cancelled
			Expect(run().RequeueAfter).To(Equal(flowRetryMin))
			expectKept(reasonConfigFlowFailed, `Failed to submit reconfigure step "reconfigure"`)
			attempt := get().Status.FlowAttempt
			Expect(attempt.OutcomeUnknown).To(BeFalse())
			Expect(attempt.Refused).To(BeFalse())
			Expect(attempt.Failures).To(BeZero())
			Expect(get().Status.AppliedConfiguration).To(Equal(applied))
			fake.comeBack()
		})

		DescribeTable("remembers a submit during which the operator stopped",
			func(withSteps bool) {
				mayLeaveFlowOpen = true
				stopping, stop := context.WithCancel(ctx)
				defer stop()
				configure(withSteps, defaults())
				lose(func(w http.ResponseWriter) flowReply {
					stop()
					return dropConnection(w)
				})
				set("host", value("192.0.2.11"))
				_, err := reconcileWith(stopping)
				Expect(err).To(HaveOccurred(), "the result cannot be stored any more")
				expectStopped()
				succeed()
				set("host", value("192.0.2.10"))
				run()
				expectChangedInPlace(map[string]interface{}{"host": "192.0.2.10", "password": "Hunter-2!"})
			},
			Entry("with steps", true),
			Entry("without steps", false),
		)

		It("starts again when the operator stopped before the submit", func() {
			mayLeaveFlowOpen = true
			stopping, stop := context.WithCancel(ctx)
			defer stop()
			configure(true, defaults())
			fake.intercept = on(http.MethodPost, startPath, func(http.ResponseWriter, *http.Request) bool {
				stop()
				return false
			})
			set("host", value("192.0.2.11"))
			_, err := reconcileWith(stopping)
			Expect(err).To(HaveOccurred())
			Expect(fake.submissions).To(BeEmpty())
			fake.intercept, fake.reconfigured = nil, nil
			run()
			expectChangedInPlace(map[string]interface{}{"host": "192.0.2.11", "password": "Hunter-2!"})
		})

		It("leaves the entry claimed for other resources", func() {
			mayLeaveFlowOpen = true
			configure(true, defaults())
			lose(dropConnection)
			set("host", value("192.0.2.11"))
			run()
			other := &hav1.HomeAssistantIntegration{
				ObjectMeta: metav1.ObjectMeta{Name: name + "-2", Namespace: namespace, Finalizers: []string{integrationFinalizerName}},
				Spec:       *get().Spec.DeepCopy(),
			}
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			mine := key
			defer func() { key = mine }()
			key = client.ObjectKeyFromObject(other)
			run()
			Expect(get().Status.EntryID).To(Equal("duplicate"), "it creates its own entry")
		})
	})
})
