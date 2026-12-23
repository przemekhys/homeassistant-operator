package migration

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func retryDecisionFixture(t *testing.T, funcs interceptor.Funcs) (client.Client, *ha.HomeAssistantMigration, *ha.HomeAssistantMigration, *corev1.ConfigMap) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = ha.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	old := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(old)
	old.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	old.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	old.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), old.Spec.ExecutionAttempts...)
	next := testutil.ValidOperation()
	next.Name, next.UID = "separate", "next-uid"
	next.Spec.ArchiveStorage = &ha.MigrationArchiveStorage{PVCName: "new-archive", DescriptorName: "new-descriptor"}
	controller, immutable := true, true
	receipt := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: WorkerReceiptName(request.RequestID), Namespace: old.Namespace, UID: "receipt-uid",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: ha.GroupVersion.String(), Kind: "HomeAssistantMigration", Name: old.Name, UID: old.UID, Controller: &controller}}},
		Immutable: &immutable, Data: map[string]string{"receipt.json": `{"phase":"Dispatching"}`}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(old, next, receipt).WithInterceptorFuncs(funcs).Build()
	return kube, old, next, receipt
}

func TestRetryDecisionRequiresBothConfirmationsAndPreservesHistory(t *testing.T) {
	kube, old, next, receipt := retryDecisionFixture(t, interceptor.Funcs{})
	ctx := context.Background()
	for _, args := range [][2]bool{{false, false}, {true, false}, {false, true}} {
		if _, err := AcknowledgeBackupRetry(ctx, kube, old.Namespace, old.Name, next.Name, args[0], args[1]); err == nil {
			t.Fatal("retry accepted without both explicit decisions")
		}
	}
	result, err := AcknowledgeBackupRetry(ctx, kube, old.Namespace, old.Name, next.Name, true, true)
	if err != nil || result.State != "RiskAcknowledged" {
		t.Fatalf("bound decision failed: %#v %v", result, err)
	}
	stored := &ha.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(next), stored); err != nil {
		t.Fatal(err)
	}
	if stored.Spec.RetryOf == nil || stored.Spec.RetryOf.UID != string(old.UID) ||
		len(stored.Spec.ExecutionRequests) != 0 || len(stored.Spec.ExecutionAttempts) != 0 || len(stored.Spec.ExecutionDispatches) != 0 {
		t.Fatal("risk acknowledgement created an execution or lost origin")
	}
	r := testutil.AcceptedBackupRequest(stored)
	r.BackupCommandAcknowledged = true
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrationprotocol.ValidateNewRequest(stored, r); err == nil {
		t.Fatal("risk acknowledgement replaced separate backup approvals")
	}
	assertRetryImportPreservesHistory(t, kube, old, receipt)
}

func TestRetryDecisionConcurrentAndLostUpdateResponse(t *testing.T) {
	var lost atomic.Bool
	funcs := interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		if err := c.Update(ctx, obj, opts...); err != nil {
			return err
		}
		if _, ok := obj.(*ha.HomeAssistantMigration); ok && lost.CompareAndSwap(false, true) {
			return errors.New("private lost response")
		}
		return nil
	}}
	kube, old, next, receipt := retryDecisionFixture(t, funcs)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := AcknowledgeBackupRetry(context.Background(), kube, old.Namespace, old.Name, next.Name, true, true)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("lost response or concurrent acknowledgement was not recovered: %v", err)
		}
	}
	// A fresh client invocation after restart is also idempotent.
	if _, err := AcknowledgeBackupRetry(context.Background(), kube, old.Namespace, old.Name, next.Name, true, true); err != nil {
		t.Fatal(err)
	}
	stored := &ha.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(next), stored); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, approval := range stored.Spec.Approvals {
		if approval.ID == "retry-risk" {
			count++
		}
	}
	if count != 1 || !lost.Load() || stored.Spec.RetryOf == nil ||
		!reflect.DeepEqual(stored.Spec.ExecutionDispatches, next.Spec.ExecutionDispatches) {
		t.Fatal("concurrency or restart duplicated a decision or dispatch")
	}
	assertRetryImportPreservesHistory(t, kube, old, receipt)
}

func TestConcurrentSeparateRetryOperationsRequireIndependentConsent(t *testing.T) {
	kube, old, first, receipt := retryDecisionFixture(t, interceptor.Funcs{})
	second := first.DeepCopy()
	second.Name, second.UID, second.ResourceVersion = "another", "another-uid", ""
	second.Spec.ArchiveStorage = &ha.MigrationArchiveStorage{PVCName: "another-archive", DescriptorName: "another-descriptor"}
	if err := kube.Create(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, name := range []string{first.Name, second.Name} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			_, err := AcknowledgeBackupRetry(context.Background(), kube, old.Namespace, old.Name, name, true, true)
			errs <- err
		}(name)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, expected := range []*ha.HomeAssistantMigration{first, second} {
		current := &ha.HomeAssistantMigration{}
		if err := kube.Get(context.Background(), client.ObjectKeyFromObject(expected), current); err != nil {
			t.Fatal(err)
		}
		if len(current.Spec.Approvals) != 1 || current.Spec.Approvals[0].ID != "retry-risk" ||
			current.Spec.Approvals[0].OperationUID != string(current.UID) ||
			len(current.Spec.ExecutionAttempts) != 0 || len(current.Spec.ExecutionDispatches) != 0 {
			t.Fatal("concurrent risk acknowledgements were shared or dispatched")
		}
	}
	assertRetryImportPreservesHistory(t, kube, old, receipt)
}

func TestRetryDecisionRejectsChangedOrReplacedOrigin(t *testing.T) {
	kube, old, next, _ := retryDecisionFixture(t, interceptor.Funcs{})
	old.UID = types.UID("other-uid")
	if err := kube.Update(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	if _, err := AcknowledgeBackupRetry(context.Background(), kube, old.Namespace, old.Name, next.Name, true, true); err == nil {
		t.Fatal("replacement origin accepted despite its historical request binding")
	}
}

func TestRetryOriginIsRereadBeforeExecution(t *testing.T) {
	kube, old, next, _ := retryDecisionFixture(t, interceptor.Funcs{})
	ctx := context.Background()
	if _, err := AcknowledgeBackupRetry(ctx, kube, old.Namespace, old.Name, next.Name, true, true); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(next), next); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackupRetryOrigin(ctx, kube, next); err != nil {
		t.Fatalf("bound original rejected: %v", err)
	}
	for _, change := range []func(*ha.HomeAssistantMigration){
		func(o *ha.HomeAssistantMigration) { o.UID = "replacement" },
		func(o *ha.HomeAssistantMigration) { o.Spec.ExecutionDispatches = nil },
		func(o *ha.HomeAssistantMigration) { o.Spec.SourceWorkload.UID = "replacement" },
	} {
		stored := &ha.HomeAssistantMigration{}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(old), stored); err != nil {
			t.Fatal(err)
		}
		original := stored.DeepCopy()
		change(stored)
		if err := kube.Update(ctx, stored); err != nil {
			t.Fatal(err)
		}
		if err := VerifyBackupRetryOrigin(ctx, kube, next); err == nil {
			t.Fatal("changed original accepted")
		}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(old), stored); err != nil {
			t.Fatal(err)
		}
		original.ResourceVersion = stored.ResourceVersion
		if err := kube.Update(ctx, original); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAcknowledgedRetryRequiresFreshApprovalsAndDispatchesOnce(t *testing.T) {
	kube, old, next, receipt := retryDecisionFixture(t, interceptor.Funcs{})
	ctx := context.Background()
	include := true
	password := "private-key"
	projection := []byte(`{"entityId":"todo.example","items":[]}`)
	source := &verifyingDispatchSource{dispatchSource: &dispatchSource{backupReader: backupReader{
		config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{IncludeDatabase: &include, AgentIDs: []string{"backup.local"}, Password: &password}},
		agents: []haclient.BackupAgent{{ID: "backup.local"}},
	}, id: "new-job"}, projections: map[string][]byte{"TodoItems/todo.example": projection}}
	scope, err := BackupScopeDigest(observeBackupPreflight(ctx, source, "private-token"))
	if err != nil {
		t.Fatal(err)
	}
	digest, err := migrationprotocol.ProjectionDigest("TodoItems", "todo.example", projection)
	if err != nil {
		t.Fatal(err)
	}
	next.Spec.BackupScopeDigest = scope
	next.Spec.Verification[0].ExpectedDigest = digest
	if err := kube.Update(ctx, next); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []*corev1.Secret{
		{ObjectMeta: metav1.ObjectMeta{Name: "source-token", Namespace: next.Namespace, UID: "source-token-uid"}, Data: map[string][]byte{"token": []byte("private-token")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "recovery-key", Namespace: next.Namespace, UID: "recovery-key-uid"}, Data: map[string][]byte{"key": []byte(password)}},
	} {
		if err := kube.Create(ctx, secret); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := AcknowledgeBackupRetry(ctx, kube, old.Namespace, old.Name, next.Name, true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveStage(ctx, kube, next.Namespace, next.Name, "backup-settings-stable"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveStage(ctx, kube, next.Namespace, next.Name, "backup", true); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(next), next); err != nil {
		t.Fatal(err)
	}
	request := testutil.AcceptedBackupRequest(next)
	request.BackupCommandAcknowledged = true
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	if request.RequestID == old.Spec.ExecutionRequests[0].RequestID {
		t.Fatal("new attempt reused original request identity")
	}
	if err := migrationprotocol.ValidateNewRequest(next, request); err != nil {
		t.Fatalf("new approvals not bound: %v", err)
	}
	next.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	next.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	if err := kube.Update(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err := RunBackupWorker(ctx, kube, kube.Scheme(), next.Namespace, next.Name, request.RequestID, source); err != nil || source.calls != 1 {
		t.Fatalf("newly approved backup was not dispatched once: calls=%d err=%v", source.calls, err)
	}
	if err := RunBackupWorker(ctx, kube, kube.Scheme(), next.Namespace, next.Name, request.RequestID, source); err == nil || source.calls != 1 {
		t.Fatalf("restart dispatched backup again: calls=%d err=%v", source.calls, err)
	}
	assertRetryImportPreservesHistory(t, kube, old, receipt)
}
