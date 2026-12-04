package v1alpha1

import (
	"context"
	"encoding/json"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestMigrationExecutionAdmissionRestrictsHistoryWriters(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	h := &MigrationExecutionAdmission{
		OperatorUsername: "system:serviceaccount:operator:manager",
		CLIUsernames:     map[string]struct{}{"system:serviceaccount:home:migration-cli": {}},
		WorkerUsernames:  map[string]struct{}{"system:serviceaccount:home:migration-worker-backup": {}},
		StageWorkers:     map[string]string{"backup": "system:serviceaccount:home:migration-worker-backup"},
		decoder:          admission.NewDecoder(scheme),
	}
	attempt := hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: "sha256:attempt"}
	old := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		ExecutionAttempts: []hav1alpha1.MigrationExecutionAttempt{attempt},
	}}
	dispatch := old.DeepCopy()
	dispatch.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{attempt}
	request := func(user string, current *hav1alpha1.HomeAssistantMigration) admission.Request {
		return admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			UID: types.UID("test"), Operation: admissionv1.Update,
			Kind:     metav1.GroupVersionKind{Group: "ha.homeassistant.io", Version: "v1alpha1", Kind: "HomeAssistantMigration"},
			UserInfo: authenticationv1.UserInfo{Username: user}, OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, current),
		}}
	}
	if response := h.Handle(context.Background(), request("alice", dispatch)); response.Allowed {
		t.Fatalf("untrusted dispatch allowed: %s", response.Result.Message)
	}
	if response := h.Handle(context.Background(), request("system:serviceaccount:home:migration-worker-backup", dispatch)); !response.Allowed {
		t.Fatalf("worker dispatch rejected: %s", response.Result.Message)
	}
	if response := h.Handle(context.Background(), request("system:serviceaccount:home:migration-worker-upload", dispatch)); response.Allowed {
		t.Fatal("wrong-stage worker dispatch allowed")
	}
	changedAttempt := old.DeepCopy()
	changedAttempt.Spec.ExecutionAttempts = append(changedAttempt.Spec.ExecutionAttempts, hav1alpha1.MigrationExecutionAttempt{Stage: "restore", RequestID: "sha256:other"})
	if response := h.Handle(context.Background(), request("system:serviceaccount:home:migration-worker", changedAttempt)); response.Allowed {
		t.Fatalf("worker attempt mutation allowed: %s", response.Result.Message)
	}
	if response := h.Handle(context.Background(), request("system:serviceaccount:operator:manager", changedAttempt)); !response.Allowed {
		t.Fatalf("operator attempt mutation rejected: %s", response.Result.Message)
	}
}

func TestMigrationExecutionAdmissionRejectsCLIExecutionHistoryMutation(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	h := &MigrationExecutionAdmission{
		OperatorUsername: "system:serviceaccount:operator:manager",
		CLIUsernames:     map[string]struct{}{"system:serviceaccount:home:migration-cli": {}},
		WorkerUsernames:  map[string]struct{}{},
		decoder:          admission.NewDecoder(scheme),
	}
	old := &hav1alpha1.HomeAssistantMigration{}
	current := old.DeepCopy()
	current.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: "sha256:attempt"}}
	response := h.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		UID: types.UID("test"), Operation: admissionv1.Update,
		Kind:      metav1.GroupVersionKind{Group: "ha.homeassistant.io", Version: "v1alpha1", Kind: "HomeAssistantMigration"},
		UserInfo:  authenticationv1.UserInfo{Username: "system:serviceaccount:home:migration-cli"},
		OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, current),
	}})
	if response.Allowed {
		t.Fatal("CLI execution history mutation allowed")
	}
}

func TestMigrationExecutionAdmissionAllowsCLIAppendOnlyApproval(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli := "system:serviceaccount:home:migration-cli"
	h := &MigrationExecutionAdmission{
		OperatorUsername: "system:serviceaccount:operator:manager",
		CLIUsernames:     map[string]struct{}{cli: {}},
		decoder:          admission.NewDecoder(scheme),
	}
	old := &hav1alpha1.HomeAssistantMigration{}
	current := old.DeepCopy()
	current.Spec.Approvals = []hav1alpha1.MigrationApproval{{ID: "backup", Digest: "report", Approved: true}}
	response := h.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		UID: types.UID("test"), Operation: admissionv1.Update,
		Kind:      metav1.GroupVersionKind{Group: "ha.homeassistant.io", Version: "v1alpha1", Kind: "HomeAssistantMigration"},
		UserInfo:  authenticationv1.UserInfo{Username: cli},
		OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, current),
	}})
	if !response.Allowed {
		t.Fatalf("CLI approval rejected: %s", response.Result.Message)
	}
}

func TestMigrationExecutionAdmissionRejectsWorkerApprovalVerificationAndStatusWrites(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	worker := "system:serviceaccount:home:migration-worker"
	h := &MigrationExecutionAdmission{
		OperatorUsername: "system:serviceaccount:operator:manager",
		WorkerUsernames:  map[string]struct{}{worker: {}},
		decoder:          admission.NewDecoder(scheme),
	}
	old := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		Approvals:    []hav1alpha1.MigrationApproval{{ID: "backup", Approved: true}},
		Verification: []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
	}}
	request := func(current *hav1alpha1.HomeAssistantMigration, subresource string) admission.Request {
		return admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			UID: types.UID("test"), Operation: admissionv1.Update,
			Kind:        metav1.GroupVersionKind{Group: "ha.homeassistant.io", Version: "v1alpha1", Kind: "HomeAssistantMigration"},
			SubResource: subresource, UserInfo: authenticationv1.UserInfo{Username: worker},
			OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, current),
		}}
	}
	mutatedApproval := old.DeepCopy()
	mutatedApproval.Spec.Approvals[0].Approved = false
	if response := h.Handle(context.Background(), request(mutatedApproval, "")); response.Allowed {
		t.Fatal("worker approval mutation allowed")
	}
	mutatedVerification := old.DeepCopy()
	mutatedVerification.Spec.Verification[0].ID = "other"
	if response := h.Handle(context.Background(), request(mutatedVerification, "")); response.Allowed {
		t.Fatal("worker verification mutation allowed")
	}
	status := old.DeepCopy()
	status.Status.Phase = "Completed"
	if response := h.Handle(context.Background(), request(status, "status")); response.Allowed {
		t.Fatal("worker status mutation allowed")
	}
}

func TestMigrationExecutionAdmissionRejectsWorkerEvidenceConfigMapAndCreate(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	worker := "system:serviceaccount:home:migration-worker"
	h := &MigrationExecutionAdmission{
		OperatorUsername: "system:serviceaccount:operator:manager",
		WorkerUsernames:  map[string]struct{}{worker: {}},
		decoder:          admission.NewDecoder(scheme),
	}
	configMap := []byte(`{"metadata":{"name":"evidence","labels":{"ha.homeassistant.io/migration-uid":"uid"}}}`)
	// Kubernetes admission represents PATCH as Operation=UPDATE; validate both
	// operation classes handled by the webhook.
	for _, operation := range []admissionv1.Operation{admissionv1.Create, admissionv1.Update} {
		response := h.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			UID: types.UID("test"), Operation: operation,
			Kind:     metav1.GroupVersionKind{Version: "v1", Kind: "ConfigMap"},
			UserInfo: authenticationv1.UserInfo{Username: worker},
			Object:   runtime.RawExtension{Raw: configMap},
		}})
		if response.Allowed {
			t.Fatalf("worker ConfigMap %s allowed", operation)
		}
	}
	operation := &hav1alpha1.HomeAssistantMigration{}
	response := h.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		UID: types.UID("test"), Operation: admissionv1.Create,
		Kind:     metav1.GroupVersionKind{Group: "ha.homeassistant.io", Version: "v1alpha1", Kind: "HomeAssistantMigration"},
		UserInfo: authenticationv1.UserInfo{Username: worker}, Object: runtimeRawObject(t, operation),
	}})
	if !response.Allowed {
		t.Fatalf("creation without execution history should remain available to normal API validation: %s", response.Result.Message)
	}
}

func runtimeRawObject(t *testing.T, object runtime.Object) runtime.RawExtension {
	t.Helper()
	raw, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return runtime.RawExtension{Raw: raw}
}
