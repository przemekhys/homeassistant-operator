package v1alpha1

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestRetryRiskAdmission(t *testing.T) {
	old := testutil.ValidOperation()
	current := old.DeepCopy()
	current.Spec.RetryOf = &hav1alpha1.MigrationRetryOrigin{Name: "previous", UID: "previous-uid", RequestID: testutil.Digest}
	vd, err := migrationprotocol.VerificationDigest(old.Spec.Verification)
	if err != nil {
		t.Fatal(err)
	}
	current.Spec.Approvals = append(current.Spec.Approvals, hav1alpha1.MigrationApproval{
		ID: "retry-risk", Approved: true, OperationUID: string(old.UID), Digest: testutil.Digest,
		SourceUID: old.Spec.SourceWorkload.UID, TargetUID: old.Spec.Target.UID,
		ScopeDigest: old.Spec.BackupScopeDigest, VerificationDigest: vd,
	})
	if !cliMayAcknowledgeRetry(old, current) {
		t.Fatal("bound atomic retry decision rejected")
	}
	for name, mutate := range map[string]func(*hav1alpha1.HomeAssistantMigration){
		"origin only":      func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.Approvals = nil },
		"wrong digest":     func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.Approvals[0].Digest = "other" },
		"unrelated change": func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.SourceEndpoint = "https://other" },
		"dispatch": func(m *hav1alpha1.HomeAssistantMigration) {
			m.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: testutil.Digest}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := current.DeepCopy()
			mutate(changed)
			if cliMayAcknowledgeRetry(old, changed) {
				t.Fatal("unsafe retry transition accepted")
			}
		})
	}
	originOnly := old.DeepCopy()
	originOnly.Spec.RetryOf = current.Spec.RetryOf.DeepCopy()
	if !executionHistoryChanged(old, originOnly) || workerMayAppendOnlyDispatch(old, originOnly) {
		t.Fatal("retry origin must be protected as execution history")
	}
}

func TestBackupObservationAdmissionRequiresBoundDispatch(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	old := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(old)
	old.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{request}
	marker := hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: request.RequestID}
	old.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{marker}
	old.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{marker}
	current := old.DeepCopy()
	current.Spec.Resolutions = []hav1alpha1.MigrationResolution{{
		Version: "v1", Stage: "backup", RequestID: request.RequestID, Decision: "ObserveExternalResult",
		EvidenceRef: &hav1alpha1.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap",
			Name: "migration-resolution-" + strings.TrimPrefix(request.RequestID, "sha256:")[:40], UID: "hint-uid", Key: "result.json"},
	}}
	handler := &MigrationExecutionAdmission{
		OperatorUsername: "operator", CLIUsernames: map[string]struct{}{"alice": {}},
		decoder: admission.NewDecoder(scheme),
	}
	admit := func(user string, before, after *hav1alpha1.HomeAssistantMigration) bool {
		return handler.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			Kind:      metav1.GroupVersionKind{Group: "ha.homeassistant.io", Kind: "HomeAssistantMigration"},
			Operation: admissionv1.Update, UserInfo: authenticationv1.UserInfo{Username: user},
			OldObject: runtimeRawObject(t, before), Object: runtimeRawObject(t, after),
		}}).Allowed
	}
	if !admit("alice", old, current) {
		t.Fatal("configured CLI could not request observation")
	}
	if _, err := (&HomeAssistantMigrationCustomValidator{}).ValidateUpdate(context.Background(), old, current); err != nil {
		t.Fatalf("general admission rejected observation: %v", err)
	}
	if admit("bob", old, current) {
		t.Fatal("unconfigured identity requested observation")
	}
	for name, mutate := range map[string]func(*hav1alpha1.HomeAssistantMigration){
		"wrong hint": func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.Resolutions[0].EvidenceRef.Name = "other" },
		"wrong key":  func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.Resolutions[0].EvidenceRef.Key = "other" },
		"abort":      func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.Resolutions[0].Decision = "Abort" },
		"other spec": func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.SourceEndpoint = "https://other.example" },
		"dispatch":   func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.ExecutionDispatches = nil },
		"duplicate": func(m *hav1alpha1.HomeAssistantMigration) {
			m.Spec.Resolutions = append(m.Spec.Resolutions, m.Spec.Resolutions[0])
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := current.DeepCopy()
			mutate(changed)
			if admit("alice", old, changed) {
				t.Fatal("unsafe observation transition accepted")
			}
		})
	}
	undispatched := old.DeepCopy()
	undispatched.Spec.ExecutionDispatches = nil
	if admit("alice", undispatched, current) {
		t.Fatal("observation without a prior dispatch accepted")
	}
}

func TestLegacyApprovalRenewalThroughAdmission(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	old := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(old)
	request.BackupCommandAcknowledged = true
	var err error
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	verification, err := migrationprotocol.VerificationDigest(old.Spec.Verification)
	if err != nil {
		t.Fatal(err)
	}
	old.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup", Approved: true, Digest: old.Spec.ReportID, ScopeDigest: old.Spec.BackupScopeDigest,
			TargetUID: old.Spec.Target.UID, SourceUID: old.Spec.SourceWorkload.UID, VerificationDigest: verification},
	}
	old.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{request}
	current := old.DeepCopy()
	current.Spec.Approvals[0].OperationUID = string(old.UID)
	current.Spec.Approvals[0].BackupCommandAcknowledged = true
	handler := &MigrationExecutionAdmission{
		OperatorUsername: "operator", CLIUsernames: map[string]struct{}{"alice": {}},
		decoder: admission.NewDecoder(scheme),
	}
	admit := func(user string, before, after *hav1alpha1.HomeAssistantMigration) bool {
		return handler.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			Kind:      metav1.GroupVersionKind{Group: "ha.homeassistant.io", Kind: "HomeAssistantMigration"},
			Operation: admissionv1.Update, UserInfo: authenticationv1.UserInfo{Username: user},
			OldObject: runtimeRawObject(t, before), Object: runtimeRawObject(t, after),
		}}).Allowed
	}
	if !admit("alice", old, current) {
		t.Fatal("configured CLI could not renew legacy approval")
	}
	if _, err := (&HomeAssistantMigrationCustomValidator{}).ValidateUpdate(context.Background(), old, current); err != nil {
		t.Fatalf("general admission rejected legacy renewal: %v", err)
	}
	if admit("bob", old, current) {
		t.Fatal("unconfigured identity renewed an approval")
	}
	for name, mutate := range map[string]func(*hav1alpha1.HomeAssistantMigration){
		"unrelated spec": func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.SourceEndpoint = "https://other.example" },
		"changed scope":  func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.Approvals[0].ScopeDigest = "other" },
		"changed history": func(m *hav1alpha1.HomeAssistantMigration) {
			m.Spec.ExecutionAttempts = append(m.Spec.ExecutionAttempts, hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: request.RequestID})
		},
		"missing acknowledgement": func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.Approvals[0].BackupCommandAcknowledged = false },
	} {
		t.Run(name, func(t *testing.T) {
			changed := current.DeepCopy()
			mutate(changed)
			if admit("alice", old, changed) {
				t.Fatal("unsafe approval renewal accepted")
			}
			if _, err := (&HomeAssistantMigrationCustomValidator{}).ValidateUpdate(context.Background(), old, changed); err == nil {
				t.Fatal("general admission accepted unsafe approval renewal")
			}
		})
	}
	dispatched := old.DeepCopy()
	marker := hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: request.RequestID}
	dispatched.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{marker}
	dispatched.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{marker}
	dispatchedRenewal := dispatched.DeepCopy()
	dispatchedRenewal.Spec.Approvals[0] = current.Spec.Approvals[0]
	if admit("alice", dispatched, dispatchedRenewal) {
		t.Fatal("approval renewal accepted after dispatch")
	}
}

func TestMigrationEvidenceLabelRemovalRequiresOperator(t *testing.T) {
	h := &MigrationExecutionAdmission{OperatorUsername: "operator"}
	old := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"ha.homeassistant.io/migration-uid": "operation"}}}
	current := &corev1.ConfigMap{}
	req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Kind: metav1.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, Operation: admissionv1.Update,
		UserInfo: authenticationv1.UserInfo{Username: "other"}, OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, current),
	}}
	if h.Handle(context.Background(), req).Allowed {
		t.Fatal("removal of an evidence label was allowed")
	}
	req.UserInfo.Username = "operator"
	if !h.Handle(context.Background(), req).Allowed {
		t.Fatal("operator could not update evidence")
	}
}

func TestStageWorkerIdentityMappingAndNamespace(t *testing.T) {
	stages, err := stageWorkerMap([]string{
		"system:serviceaccount:*:custom-backup",
		"system:serviceaccount:*:custom-upload",
		"system:serviceaccount:*:custom-restore",
	}, "custom-backup")
	if err != nil {
		t.Fatal(err)
	}
	if !matchesServiceAccount(stages["upload"], "system:serviceaccount:home:custom-upload", "home") ||
		matchesServiceAccount(stages["upload"], "system:serviceaccount:other:custom-upload", "home") {
		t.Fatal("worker identity did not respect request namespace")
	}
	if !matchesServiceAccount("system:serviceaccount:operators:worker", "system:serviceaccount:operators:worker", "home") ||
		matchesServiceAccount("system:serviceaccount:operators:worker", "system:serviceaccount:home:worker", "home") {
		t.Fatal("explicitly qualified identity did not retain its namespace")
	}
	if _, err := stageWorkerMap([]string{"system:serviceaccount:one:custom-backup", "system:serviceaccount:two:custom-backup"}, "custom-backup"); err == nil {
		t.Fatal("ambiguous stage identity accepted")
	}
	if _, err := stageWorkerMap([]string{"system:serviceaccount:*:single"}, "single"); err != nil {
		t.Fatalf("single-account profile rejected: %v", err)
	}
}

func TestNamespaceScopedWildcardAdmission(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	stages, err := stageWorkerMap([]string{"system:serviceaccount:*:custom-backup", "system:serviceaccount:*:custom-upload", "system:serviceaccount:*:custom-restore"}, "custom-backup")
	if err != nil {
		t.Fatal(err)
	}
	h := &MigrationExecutionAdmission{
		OperatorUsername: "operator",
		CLIUsernames:     map[string]struct{}{"system:serviceaccount:*:cli": {}},
		WorkerUsernames:  map[string]struct{}{"system:serviceaccount:*:custom-backup": {}, "system:serviceaccount:*:custom-upload": {}},
		StageWorkers:     stages, decoder: admission.NewDecoder(scheme),
	}
	attempt := hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: "request"}
	old := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{ExecutionAttempts: []hav1alpha1.MigrationExecutionAttempt{attempt}}}
	current := old.DeepCopy()
	current.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{attempt}
	req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Namespace: "home", Kind: metav1.GroupVersionKind{Group: "ha.homeassistant.io", Kind: "HomeAssistantMigration"}, Operation: admissionv1.Update,
		UserInfo:  authenticationv1.UserInfo{Username: "system:serviceaccount:home:custom-backup"},
		OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, current),
	}}
	if !h.Handle(context.Background(), req).Allowed {
		t.Fatal("matching worker was rejected")
	}
	for _, username := range []string{"system:serviceaccount:other:custom-backup", "system:serviceaccount:home:custom-upload"} {
		req.UserInfo.Username = username
		if h.Handle(context.Background(), req).Allowed {
			t.Fatalf("wrong namespace or stage allowed: %s", username)
		}
	}
	current = old.DeepCopy()
	current.Spec.Approvals = []hav1alpha1.MigrationApproval{{ID: "backup", Approved: true}}
	req.Object = runtimeRawObject(t, current)
	req.UserInfo.Username = "system:serviceaccount:home:cli"
	if !h.Handle(context.Background(), req).Allowed {
		t.Fatal("CLI identity in operation namespace rejected")
	}
}

func TestMigrationExecutionAdmissionRestrictsHistoryWriters(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	h := &MigrationExecutionAdmission{
		OperatorUsername: "system:serviceaccount:operator:manager",
		CLIUsernames:     map[string]struct{}{"system:serviceaccount:home:migration-cli": {}},
		CLIGroups:        map[string]struct{}{"migration-approvers": {}},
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
			UserInfo: authenticationv1.UserInfo{Username: user, Groups: []string{"migration-approvers"}}, OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, current),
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

func TestMigrationExecutionAdmissionAllowsConfiguredUserAndGroup(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	h := &MigrationExecutionAdmission{
		OperatorUsername: "system:serviceaccount:operator:manager",
		CLIUsernames:     map[string]struct{}{"alice": {}},
		CLIGroups:        map[string]struct{}{"migration-approvers": {}},
		decoder:          admission.NewDecoder(scheme),
	}
	old := &hav1alpha1.HomeAssistantMigration{}
	current := old.DeepCopy()
	current.Spec.Approvals = []hav1alpha1.MigrationApproval{{ID: "backup", Digest: "report", Approved: true}}
	request := func(username string, groups []string, object *hav1alpha1.HomeAssistantMigration) admission.Request {
		return admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			UID: types.UID("test"), Operation: admissionv1.Update,
			Kind:      metav1.GroupVersionKind{Group: "ha.homeassistant.io", Version: "v1alpha1", Kind: "HomeAssistantMigration"},
			UserInfo:  authenticationv1.UserInfo{Username: username, Groups: groups},
			OldObject: runtimeRawObject(t, old), Object: runtimeRawObject(t, object),
		}}
	}
	for _, tc := range []struct {
		name   string
		user   string
		groups []string
		allow  bool
	}{
		{name: "explicit user", user: "alice", allow: true},
		{name: "group member", user: "carol", groups: []string{"developers", "migration-approvers"}, allow: true},
		{name: "unknown user", user: "bob"},
		{name: "wrong group", user: "dave", groups: []string{"developers"}},
		{name: "empty groups", user: "alice-other"},
	} {
		if response := h.Handle(context.Background(), request(tc.user, tc.groups, current)); response.Allowed != tc.allow {
			t.Errorf("%s: allowed = %v, want %v (%s)", tc.name, response.Allowed, tc.allow, response.Result.Message)
		}
	}
	historyMutation := current.DeepCopy()
	historyMutation.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: "sha256:attempt"}}
	if response := h.Handle(context.Background(), request("alice", nil, historyMutation)); response.Allowed {
		t.Fatal("configured user mutated controller-owned execution history")
	}
}
