package migration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRecordUnsupportedBackupObservation(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := ha.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "operation", Namespace: "home", UID: "operation-uid"}}
	receipt := BackupDispatchReceipt{RequestID: "sha256:" + strings.Repeat("a", 64), OperationUID: string(op.UID), Phase: "Accepted"}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	controller := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: WorkerReceiptName(receipt.RequestID), Namespace: op.Namespace,
		OwnerReferences: []metav1.OwnerReference{{UID: op.UID, Controller: &controller}},
	}, Data: map[string]string{backupDispatchReceiptKey: string(data)}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, cm).Build()

	cause := UnsupportedVersionError("2020.1.0")
	if !errors.Is(cause, errUnsupportedArchiveProfile) || !strings.Contains(cause.Error(), UnsupportedVersionRemediation("2020.1.0")) {
		t.Fatalf("unsupported error lost reason or remediation: %v", cause)
	}
	recordBackupObservationError(ctx, kube, op.Namespace, op.Name, receipt.RequestID, cause)
	if err := kube.Get(ctx, client.ObjectKeyFromObject(cm), cm); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(cm.Data[backupDispatchReceiptKey]), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.BlockedReason != "UnsupportedArchiveProfile" {
		t.Fatalf("blocked reason = %q", receipt.BlockedReason)
	}
}
