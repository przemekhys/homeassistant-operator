package controller

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	migrationpkg "github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

type productionVerificationSource struct{}

func (productionVerificationSource) ReadMigrationVerification(_ context.Context, _ string, _, _ string) ([]byte, error) {
	return []byte(`{"entityId":"todo","items":[{"uid":"a","summary":"A","status":"needs_action"}]}`), nil
}

func TestHomelabUploadVerifiedReceiptIsObserved(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	request := hav1alpha1.MigrationExecutionRequest{
		Stage: "upload", RequestID: "sha256:" + strings.Repeat("a", 64),
		OperationUID: "operation", SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
		ArchiveDigest: "sha256:" + strings.Repeat("b", 64), ScopeDigest: "sha256:" + strings.Repeat("c", 64),
	}
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"}}
	receipt := migrationpkg.OnboardingReceipt{Version: "v1", OperationUID: string(op.UID), RequestID: request.RequestID,
		Stage: request.Stage, ArchiveDigest: request.ArchiveDigest, ScopeDigest: request.ScopeDigest, Phase: "Verified"}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	owned := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: migrationpkg.OnboardingReceiptName(request.RequestID), Namespace: op.Namespace,
		OwnerReferences: []metav1.OwnerReference{{UID: op.UID, Controller: &owned}}}, Data: map[string]string{"receipt.json": string(raw)}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cm).Build()
	observation, err := (&homelabMigrationExecutor{reader: kube}).Observe(context.Background(), op, request)
	if err != nil || !observation.Verified || observation.Phase != "Verified" {
		t.Fatalf("verified upload receipt not observed: %#v, %v", observation, err)
	}
}

func TestHomelabRestoreAcceptedReceiptVerifiesThroughHTTP(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1alpha1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	item := hav1alpha1.MigrationVerificationItem{Kind: "TodoItems", ID: "todo"}
	projection := []byte(`{"entityId":"todo","items":[{"uid":"a","summary":"A","status":"needs_action"}]}`)
	expected, err := migrationprotocol.ProjectionDigest(item.Kind, item.ID, projection)
	if err != nil {
		t.Fatal(err)
	}
	item.ExpectedDigest = expected
	set, err := migrationprotocol.VerificationDigest([]hav1alpha1.MigrationVerificationItem{item})
	if err != nil {
		t.Fatal(err)
	}
	handler := migrationpkg.NewVerificationProxy(productionVerificationSource{}, "token", "operation", "target-uid",
		"sha256:"+strings.Repeat("c", 64), "sha256:"+strings.Repeat("b", 64), set)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	verifier, err := migrationpkg.NewVerificationClient(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}
	restore := hav1alpha1.MigrationExecutionRequest{
		Stage: "restore", RequestID: "sha256:" + strings.Repeat("b", 64), OperationUID: "operation", SourceID: "source",
		Target: target, UploadRequestID: "sha256:" + strings.Repeat("c", 64), ArchiveDigest: "sha256:" + strings.Repeat("d", 64),
		ScopeDigest: "sha256:" + strings.Repeat("e", 64), VerificationDigest: set,
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:                       target,
			ExecutionProtocol:            "v1",
			TargetVerificationCredential: &hav1alpha1.MigrationSecretIdentity{Name: "target-token", Key: "token", UID: "target-token-uid", ResourceVersion: "1"},
			Verification:                 []hav1alpha1.MigrationVerificationItem{item},
			ExecutionRequests:            []hav1alpha1.MigrationExecutionRequest{restore},
			ExecutionAttempts:            []hav1alpha1.MigrationExecutionAttempt{{Stage: "restore", RequestID: restore.RequestID}},
			ExecutionDispatches:          []hav1alpha1.MigrationExecutionAttempt{{Stage: "restore", RequestID: restore.RequestID}},
		},
	}
	receipt := migrationpkg.OnboardingReceipt{Version: "v1", OperationUID: "operation", RequestID: restore.RequestID,
		Stage: "restore", UploadRequestID: restore.UploadRequestID, ArchiveDigest: restore.ArchiveDigest, ScopeDigest: restore.ScopeDigest, Phase: "Accepted"}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	controller := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: migrationpkg.OnboardingReceiptName(restore.RequestID), Namespace: "home",
		OwnerReferences: []metav1.OwnerReference{{UID: op.UID, Controller: &controller}}}, Data: map[string]string{"receipt.json": string(raw)}}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "target-token", Namespace: "home", UID: "target-token-uid", ResourceVersion: "1"}, Data: map[string][]byte{"token": []byte("target-token")}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cm, token).Build()
	observer := &homelabMigrationExecutor{reader: kube, verify: verifier}
	got, err := observer.Observe(context.Background(), op, restore)
	if err != nil || !got.AccessVerified || got.ResultDigest == "" {
		t.Fatalf("accepted receipt was not verified: %#v, %v", got, err)
	}
	changed := op.DeepCopy()
	changed.Spec.TargetVerificationCredential.UID = "replacement"
	got, err = observer.Observe(context.Background(), changed, restore)
	if err != nil || got.AccessVerified || got.Phase != "Blocked" || got.BlockedReason != "TargetVerificationCredentialUnavailable" {
		t.Fatalf("replaced target credential authorized verification: %#v, %v", got, err)
	}
}

func TestNewHomelabExecutionReconcilerIsDefaultOffAndStartsOnlyBackup(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	options := HomelabExecutionOptions{Image: "worker:test", ServiceAccount: "worker", ArchiveSize: resource.MustParse("1Gi")}
	if _, err := NewHomelabExecutionReconciler(kube, kube, scheme, options); err == nil {
		t.Fatal("disabled execution constructor accepted")
	}
	options.Enabled = true
	reconciler, err := NewHomelabExecutionReconciler(kube, kube, scheme, options)
	if err != nil {
		t.Fatal(err)
	}
	executor, ok := reconciler.stageObserver.(*homelabMigrationExecutor)
	if !ok {
		t.Fatalf("unexpected production observer: %T", reconciler.stageObserver)
	}
	if err := executor.Start(context.Background(), &hav1alpha1.HomeAssistantMigration{}, hav1alpha1.MigrationExecutionRequest{Stage: "upload"}); err == nil ||
		!strings.Contains(err.Error(), "authoritative migration operation") {
		t.Fatalf("upload accepted without authoritative operation: %v", err)
	}
}

func TestHomelabExecutorUploadRequiresFinalSourceStop(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1alpha1.AddToScheme, corev1.AddToScheme, appsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			ExecutionProtocol: "v1", SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive"},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{Preflight: &hav1alpha1.MigrationPreflightStatus{
			Ready: true, Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "execution-readiness", Result: "Pass"},
				{ID: "isolation", Result: "Pass"},
				{ID: "execution-safety", Result: "Pass"},
				{ID: "isolation-probe", Result: "Pass"},
			},
		}}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	o := &homelabMigrationExecutor{writer: kube, reader: kube, scheme: scheme,
		options: HomelabExecutionOptions{Enabled: true, Image: "worker:test", ServiceAccount: "worker", ArchiveSize: resource.MustParse("1Gi")}}
	err := o.Start(context.Background(), op, hav1alpha1.MigrationExecutionRequest{Stage: "upload"})
	if err == nil || !strings.Contains(err.Error(), "source stop") {
		t.Fatalf("upload accepted without source-stop: %v", err)
	}
}

func TestHomelabExecutorPrepareRequiresAuthoritativeVerifiedBackupAndStop(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1alpha1.AddToScheme, corev1.AddToScheme, appsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	o := &homelabMigrationExecutor{reader: kube}
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"}}
	if _, stopped, err := o.Prepare(context.Background(), op, "upload"); err == nil || stopped {
		t.Fatalf("prepare accepted unverifiable operation: stopped=%t err=%v", stopped, err)
	}
}

func TestProductionExecutionGateRequiresFreshPreflightAndSourceStop(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			ExecutionProtocol: "v1",
			SourceWorkload:    &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
		},
	}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("production permit accepted without preflight")
	}
	op.Status.Execution = &hav1alpha1.MigrationExecutionStatus{Preflight: &hav1alpha1.MigrationPreflightStatus{
		Ready: true, Checks: []hav1alpha1.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "isolation", Result: "Pass"},
			{ID: "execution-safety", Result: "Pass"},
			{ID: "isolation-probe", Result: "Pass"},
		},
	}}
	if err := MigrationExecutionGate(op); err != nil {
		t.Fatalf("preflight was unexpectedly rejected: %v", err)
	}
}

func TestHomelabExecutionConstructorRequiresConcreteDependencies(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	options := HomelabExecutionOptions{Enabled: true, Image: "worker:test", ServiceAccount: "worker", ArchiveSize: resource.MustParse("1Gi")}
	if _, err := NewHomelabExecutionReconciler(kube, nil, scheme, options); err == nil {
		t.Fatal("constructor accepted missing reader")
	}
	if _, err := NewHomelabExecutionReconciler(kube, kube, scheme, options); err != nil {
		t.Fatalf("constructor rejected concrete dependencies: %v", err)
	}
}

func TestProductionWorkerRechecksSourceStopBeforeStarting(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme, corev1.AddToScheme, appsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec:       hav1alpha1.HomeAssistantMigrationSpec{Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			Preflight: &hav1alpha1.MigrationPreflightStatus{Ready: true, Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "execution-readiness", Result: "Pass"},
			}},
		}},
	}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Version: "2026.11.0"}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, target).Build()
	for _, stage := range []string{"upload", "restore"} {
		err := startProductionMigrationWorker(context.Background(), kube, kube, scheme, op,
			hav1alpha1.MigrationExecutionRequest{Stage: stage}, "image", "worker", "archive")
		if err == nil || !strings.Contains(err.Error(), "source stop") {
			t.Fatalf("%s: expected source-stop refusal, got %v", stage, err)
		}
	}
}

func TestProductionRestorePVCIsFreshAndMigrationOwned(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Alpha: &hav1.AlphaSpec{MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true}}}}
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target, op).Build()
	r := &HomeAssistantMigrationReconciler{Client: kube, Scheme: scheme}
	if err := r.ensureRestorePVC(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	pvc := &corev1.PersistentVolumeClaim{}
	if err := kube.Get(context.Background(), client.ObjectKey{Namespace: "home", Name: "target-data"}, pvc); err != nil {
		t.Fatal(err)
	}
	owner := metav1.GetControllerOf(pvc)
	if owner == nil || owner.UID != "operation" {
		t.Fatalf("PVC owner = %#v", owner)
	}
}

func TestProductionRestorePVCRejectsExistingForeignClaim(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Alpha: &hav1.AlphaSpec{MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true}}}}
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}}}
	foreign := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "target-data", Namespace: "home", UID: "foreign"}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target, op, foreign).Build()
	r := &HomeAssistantMigrationReconciler{Client: kube, Scheme: scheme}
	if err := r.ensureRestorePVC(context.Background(), op); err == nil {
		t.Fatal("foreign target PVC was adopted")
	}
}

func TestProductionRestorePVCRejectsChangedTargetIdentity(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "replacement-uid"},
		Spec: hav1.HomeAssistantSpec{Alpha: &hav1.AlphaSpec{MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true}}}}
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target, op).Build()
	r := &HomeAssistantMigrationReconciler{Client: kube, Scheme: scheme}
	if err := r.ensureRestorePVC(context.Background(), op); err == nil {
		t.Fatal("changed target identity was accepted")
	}
	pvc := &corev1.PersistentVolumeClaim{}
	if err := kube.Get(context.Background(), client.ObjectKey{Namespace: "home", Name: "target-data"}, pvc); err == nil {
		t.Fatal("PVC created for a changed target identity")
	}
}

func TestProductionSourceStopRejectsActiveAndTerminatingPods(t *testing.T) {
	replicas := int32(0)
	now := metav1.Now()
	base := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: "source-uid", Generation: 1},
		Spec:   appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "source"}}},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 1}}
	for _, pod := range []*corev1.Pod{
		{ObjectMeta: metav1.ObjectMeta{Name: "active", Namespace: "home", Labels: map[string]string{"app": "source"}}, Status: corev1.PodStatus{Phase: corev1.PodRunning}},
		{ObjectMeta: metav1.ObjectMeta{Name: "terminating", Namespace: "home", Labels: map[string]string{"app": "source"}, DeletionTimestamp: &now, Finalizers: []string{"test"}}, Status: corev1.PodStatus{Phase: corev1.PodRunning}},
	} {
		scheme := runtime.NewScheme()
		_ = appsv1.AddToScheme(scheme)
		_ = corev1.AddToScheme(scheme)
		_ = hav1alpha1.AddToScheme(scheme)
		kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(base.DeepCopy(), pod).Build()
		op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Namespace: "home"}, Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			Approvals:      []hav1alpha1.MigrationApproval{{ID: "source-stop", Approved: true, Digest: "approved", SourceUID: "source-uid"}},
		}}
		stopped, err := sourceStopVerified(context.Background(), kube, op)
		if err != nil || stopped {
			t.Fatalf("pod %s allowed stop: %t, %v", pod.Name, stopped, err)
		}
	}
}

func TestProductionSourceStopRequiresObservedGenerationAndMatchingApproval(t *testing.T) {
	replicas := int32(0)
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: "source-uid", Generation: 2},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "source"}}},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: 1},
	}
	scheme := runtime.NewScheme()
	_ = appsv1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	_ = hav1alpha1.AddToScheme(scheme)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(deployment).Build()
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Namespace: "home"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			Approvals:      []hav1alpha1.MigrationApproval{{ID: "source-stop", Approved: true, Digest: "approved", SourceUID: "source-uid"}},
		},
	}
	if stopped, err := sourceStopVerified(context.Background(), kube, op); err != nil || stopped {
		t.Fatalf("stale workload observation accepted: %t, %v", stopped, err)
	}
	deployment.Status.ObservedGeneration = 2
	if err := kube.Update(context.Background(), deployment); err != nil {
		t.Fatal(err)
	}
	op.Spec.Approvals[0].SourceUID = "replacement"
	if stopped, err := sourceStopVerified(context.Background(), kube, op); err != nil || stopped {
		t.Fatalf("mismatched source-stop approval accepted: %t, %v", stopped, err)
	}
}
