package migration

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func retryImportBoundaryFixture(t *testing.T, loseResponse bool) (client.Client, *ha.HomeAssistantMigration, *corev1.ConfigMap, ImportRequest) {
	t.Helper()
	scheme := importTestScheme(t)
	old := testutil.ValidOperation()
	oldRequest := testutil.AcceptedBackupRequest(old)
	old.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{oldRequest}
	old.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: oldRequest.RequestID}}
	old.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), old.Spec.ExecutionAttempts...)
	controller, immutable := true, true
	receipt := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: WorkerReceiptName(oldRequest.RequestID), Namespace: old.Namespace, UID: "receipt-uid",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: ha.GroupVersion.String(), Kind: "HomeAssistantMigration", Name: old.Name, UID: old.UID, Controller: &controller}}},
		Immutable: &immutable, Data: map[string]string{"receipt.json": `{"phase":"Dispatching"}`}}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: old.Spec.Target.Name, Namespace: old.Namespace, UID: types.UID(old.Spec.Target.UID)}}
	var responseLost atomic.Bool
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(old, receipt, target).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if operation, ok := obj.(*ha.HomeAssistantMigration); ok {
				operation.UID = types.UID("new-uid-" + operation.Name)
			}
			err := c.Create(ctx, obj, opts...)
			if err == nil && loseResponse && responseLost.CompareAndSwap(false, true) {
				return errors.New("simulated lost create response")
			}
			return err
		},
	}).Build()
	include, all := true, false
	report := &Report{SourceID: old.Spec.SourceID, Target: Target{Namespace: old.Namespace, Name: old.Spec.Target.Name, UID: old.Spec.Target.UID},
		Backup: &BackupPreflight{Status: "Ready", Protected: true, IncludeDatabase: &include, IncludeAllAddons: &all,
			IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`), AgentIDs: []string{"backup.local"}}}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	request := ImportRequest{Report: report, ReportID: report.ID, Namespace: old.Namespace, Name: "separate-operation",
		SourceTokenSecretRef: old.Spec.SourceTokenSecretRef.DeepCopy(), RecoveryKeySecretRef: old.Spec.RecoveryKeySecretRef.DeepCopy(),
		Scheme: scheme, ExecutionInput: &ResolvedExecutionInput{SourceWorkload: old.Spec.SourceWorkload.DeepCopy(),
			ArchiveStorage: &ha.MigrationArchiveStorage{PVCName: "new-archive", DescriptorName: "new-descriptor"}, Verification: old.Spec.Verification}}
	return kube, old, receipt, request
}

func assertRetryImportPreservesHistory(t *testing.T, kube client.Client, old *ha.HomeAssistantMigration, receipt *corev1.ConfigMap) {
	t.Helper()
	current := &ha.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(old), current); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(current.Spec.ExecutionRequests, old.Spec.ExecutionRequests) ||
		!reflect.DeepEqual(current.Spec.ExecutionAttempts, old.Spec.ExecutionAttempts) ||
		!reflect.DeepEqual(current.Spec.ExecutionDispatches, old.Spec.ExecutionDispatches) {
		t.Fatal("separate operation changed the old one-shot history")
	}
	currentReceipt := &corev1.ConfigMap{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(receipt), currentReceipt); err != nil ||
		currentReceipt.UID != receipt.UID || !reflect.DeepEqual(currentReceipt.Data, receipt.Data) ||
		!reflect.DeepEqual(currentReceipt.OwnerReferences, receipt.OwnerReferences) {
		t.Fatal("separate operation changed or deleted the old receipt")
	}
}

func TestSeparateImportRequiresConfirmationAndFreshBackupApproval(t *testing.T) {
	kube, old, receipt, request := retryImportBoundaryFixture(t, false)
	ctx := context.Background()
	if _, err := Import(ctx, kube, request); err == nil {
		t.Fatal("unconfirmed separate operation was created")
	}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: request.Namespace, Name: request.Name}, &ha.HomeAssistantMigration{}); !apierrors.IsNotFound(err) {
		t.Fatal("refusal created a new operation")
	}
	request.Confirmed = true
	result, err := Import(ctx, kube, request)
	if err != nil {
		t.Fatal(err)
	}
	next := result.Migration
	if next.UID == "" || next.UID == old.UID || len(next.Spec.ExecutionRequests) != 0 ||
		len(next.Spec.ExecutionAttempts) != 0 || len(next.Spec.ExecutionDispatches) != 0 {
		t.Fatalf("new operation reused old execution history: %#v", next.Spec)
	}
	newBackup := testutil.AcceptedBackupRequest(next)
	newBackup.BackupCommandAcknowledged = true
	newBackup.RequestID, err = migrationprotocol.RequestID(newBackup)
	if err != nil {
		t.Fatal(err)
	}
	if newBackup.RequestID == old.Spec.ExecutionRequests[0].RequestID || migrationprotocol.ValidateNewRequest(next, newBackup) == nil {
		t.Fatal("new backup reused the old identity or bypassed new approvals")
	}
	if _, err := ApproveStage(ctx, kube, next.Namespace, next.Name, "backup-settings-stable"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveStage(ctx, kube, next.Namespace, next.Name, "backup"); err == nil {
		t.Fatal("new backup approval did not require explicit acknowledgement")
	}
	if _, err := ApproveStage(ctx, kube, next.Namespace, next.Name, "backup", true); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(next), next); err != nil {
		t.Fatal(err)
	}
	if err := migrationprotocol.ValidateNewRequest(next, newBackup); err != nil {
		t.Fatalf("newly approved independent request rejected: %v", err)
	}
	assertRetryImportPreservesHistory(t, kube, old, receipt)
}

func TestSeparateImportConcurrentRequestsDoNotCreateExtraOperation(t *testing.T) {
	kube, old, receipt, request := retryImportBoundaryFixture(t, false)
	request.Confirmed = true
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := Import(context.Background(), kube, request)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	operations := &ha.HomeAssistantMigrationList{}
	if err := kube.List(context.Background(), operations, client.InNamespace(old.Namespace)); err != nil || len(operations.Items) != 2 {
		t.Fatalf("concurrent confirmations created unexpected operations: %d %v", len(operations.Items), err)
	}
	assertRetryImportPreservesHistory(t, kube, old, receipt)
}

func TestSeparateImportRecoversLostCreateResponseWithoutNewAttempt(t *testing.T) {
	kube, old, receipt, request := retryImportBoundaryFixture(t, true)
	request.Confirmed = true
	if _, err := Import(context.Background(), kube, request); err == nil || !strings.Contains(err.Error(), "lost create response") {
		t.Fatalf("lost response was not reported: %v", err)
	}
	result, err := Import(context.Background(), kube, request)
	if err != nil || !result.Reused || result.UID == "" || result.UID == string(old.UID) ||
		len(result.Migration.Spec.ExecutionAttempts) != 0 || len(result.Migration.Spec.ExecutionDispatches) != 0 {
		t.Fatalf("restart did not recover the separate operation: %#v %v", result, err)
	}
	assertRetryImportPreservesHistory(t, kube, old, receipt)
}
