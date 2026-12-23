package migration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func backupOutcomeFixture(t *testing.T, funcs interceptor.Funcs) (client.Client, *ha.HomeAssistantMigration) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = ha.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	op.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	op.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), op.Spec.ExecutionAttempts...)
	op.Spec.Approvals = []ha.MigrationApproval{{ID: "backup", SourceUID: testutil.SourceUID}, {ID: "backup-settings-stable", SourceUID: testutil.SourceUID}}
	receipt := BackupDispatchReceipt{RequestID: request.RequestID, OperationUID: string(op.UID), TargetUID: request.Target.UID,
		ReportID: request.ReportID, ScopeDigest: request.ScopeDigest, SourceVersion: "2026.11.0", Phase: "Accepted", JobID: "original-job"}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	controller := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: WorkerReceiptName(request.RequestID), Namespace: op.Namespace, UID: "receipt-uid",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: ha.GroupVersion.String(), Kind: "HomeAssistantMigration", Name: op.Name, UID: op.UID, Controller: &controller}}},
		Data: map[string]string{backupDispatchReceiptKey: string(raw)}}
	if funcs.Create == nil {
		funcs.Create = func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			obj.SetUID("hint-uid")
			return c.Create(ctx, obj, opts...)
		}
	}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: request.SourceToken.Name, Namespace: op.Namespace, UID: "source-token-uid", ResourceVersion: "1"}, Data: map[string][]byte{request.SourceToken.Key: []byte("private-token")}}
	key := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: request.RecoveryKey.Name, Namespace: op.Namespace, UID: "recovery-key-uid", ResourceVersion: "1"}, Data: map[string][]byte{request.RecoveryKey.Key: []byte("private-key")}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, cm, token, key).WithInterceptorFuncs(funcs).Build()
	return kube, op
}

func TestBackupOutcomeRejectsChangedBindingsWithoutWriting(t *testing.T) {
	for _, scenario := range []string{"wrong candidate", "changed source", "replaced workload", "changed scope", "changed token reference", "changed key reference", "rotated key", "missing receipt", "unaccepted receipt"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			kube, initial := backupOutcomeFixture(t, interceptor.Funcs{})
			op := &ha.HomeAssistantMigration{}
			if err := kube.Get(ctx, client.ObjectKeyFromObject(initial), op); err != nil {
				t.Fatal(err)
			}
			candidate := "original-job"
			switch scenario {
			case "wrong candidate":
				candidate = "similar-job"
			case "changed source":
				op.Spec.SourceID, op.Spec.SourceEndpoint = "https://other.example", "https://other.example"
			case "replaced workload":
				op.Spec.SourceWorkload.UID = "replacement"
			case "changed scope":
				op.Spec.BackupScopeDigest = "sha256:" + strings.Repeat("b", 64)
			case "changed token reference":
				op.Spec.SourceTokenSecretRef.Name = "other-token"
			case "changed key reference":
				op.Spec.RecoveryKeySecretRef.Name = "other-key"
			case "rotated key":
				key := &corev1.Secret{}
				if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: "recovery-key"}, key); err != nil {
					t.Fatal(err)
				}
				key.Data["key"] = []byte("rotated")
				if err := kube.Update(ctx, key); err != nil {
					t.Fatal(err)
				}
			case "missing receipt":
				cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: WorkerReceiptName(op.Spec.ExecutionRequests[0].RequestID), Namespace: op.Namespace}}
				if err := kube.Delete(ctx, cm); err != nil {
					t.Fatal(err)
				}
			case "unaccepted receipt":
				cm := &corev1.ConfigMap{}
				if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: WorkerReceiptName(op.Spec.ExecutionRequests[0].RequestID)}, cm); err != nil {
					t.Fatal(err)
				}
				var receipt BackupDispatchReceipt
				_ = json.Unmarshal([]byte(cm.Data[backupDispatchReceiptKey]), &receipt)
				receipt.Phase = "Dispatching"
				body, _ := json.Marshal(receipt)
				cm.Data[backupDispatchReceiptKey] = string(body)
				if err := kube.Update(ctx, cm); err != nil {
					t.Fatal(err)
				}
			}
			if err := kube.Update(ctx, op); err != nil {
				t.Fatal(err)
			}
			result, err := RequestBackupOutcomeObservation(ctx, kube, op.Namespace, op.Name, candidate, true)
			if err != nil || result.State != "Unknown" {
				t.Fatalf("unsafe binding accepted: %#v %v", result, err)
			}
			if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil || len(op.Spec.Resolutions) != 0 || len(op.Spec.ExecutionDispatches) != 1 {
				t.Fatal("unproven candidate changed execution history")
			}
		})
	}
}

func TestBackupOutcomeConcurrentObservationIsIdempotent(t *testing.T) {
	kube, op := backupOutcomeFixture(t, interceptor.Funcs{})
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, err := RequestBackupOutcomeObservation(context.Background(), kube, op.Namespace, op.Name, "original-job", true)
			if err != nil {
				errs <- err
			} else if view.State != "ObservationRequested" {
				errs <- errors.New("observation not requested")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	stored := &ha.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), stored); err != nil || len(stored.Spec.Resolutions) != 1 || len(stored.Spec.ExecutionDispatches) != 1 {
		t.Fatalf("concurrent observation changed history: %#v %v", stored.Spec, err)
	}
}

func TestBackupOutcomeLostUpdateResponseDoesNotDuplicateResolution(t *testing.T) {
	lost := false
	funcs := interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		if err := c.Update(ctx, obj, opts...); err != nil {
			return err
		}
		if _, ok := obj.(*ha.HomeAssistantMigration); ok && !lost {
			lost = true
			return errors.New("private upstream error")
		}
		return nil
	}}
	kube, op := backupOutcomeFixture(t, funcs)
	_, err := RequestBackupOutcomeObservation(context.Background(), kube, op.Namespace, op.Name, "original-job", true)
	if err == nil || strings.Contains(err.Error(), "private upstream") {
		t.Fatalf("lost response was not safely reported: %v", err)
	}
	result, err := RequestBackupOutcomeObservation(context.Background(), kube, op.Namespace, op.Name, "original-job", true)
	if err != nil || result.State != "ObservationRequested" {
		t.Fatalf("restart failed to recover exact resolution: %#v %v", result, err)
	}
	stored := &ha.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), stored); err != nil || len(stored.Spec.Resolutions) != 1 {
		t.Fatalf("resolution was duplicated: %#v %v", stored.Spec.Resolutions, err)
	}
}
