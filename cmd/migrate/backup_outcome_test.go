package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestBackupOutcomeCommandIsRegistered(t *testing.T) {
	command, _, err := newRootCommand().Find([]string{"backup-outcome", "observe"})
	if err != nil || command == nil || command.Name() != "observe" || command.Flags().Lookup("backup-id") == nil || command.Flags().Lookup("confirm") == nil {
		t.Fatalf("backup outcome command unavailable: %v", err)
	}
}

func TestBackupOutcomeCommandKeepsUnprovenCandidateUnknown(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = ha.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	op.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	op.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), op.Spec.ExecutionAttempts...)
	op.Spec.Approvals = []ha.MigrationApproval{{ID: "backup", SourceUID: testutil.SourceUID}, {ID: "backup-settings-stable", SourceUID: testutil.SourceUID}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	output := &bytes.Buffer{}
	cmd := newBackupOutcomeCommandForClient(kube)
	cmd.SetOut(output)
	cmd.SetErr(output)
	cmd.SetArgs([]string{"observe", "--namespace", op.Namespace, "--name", op.Name, "--backup-id", "candidate-private", "--confirm"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"state":"Unknown"`) || strings.Contains(output.String(), "candidate-private") {
		t.Fatalf("unproven candidate was promoted or exposed: %s", output)
	}
	for _, warning := range []string{"two backups", "concurrent", "storage", "retention", "new operation", "new approval"} {
		if !strings.Contains(strings.ToLower(output.String()), warning) {
			t.Fatalf("missing retry-risk warning %q: %s", warning, output)
		}
	}
	stored := &ha.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Spec.Resolutions) != 0 || len(stored.Spec.ExecutionDispatches) != 1 {
		t.Fatal("unproven candidate changed durable execution history")
	}
}

func TestBackupOutcomeCommandRequiresExplicitConfirmationAndRetainsReceipt(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = ha.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	op.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	op.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), op.Spec.ExecutionAttempts...)
	op.Spec.Approvals = []ha.MigrationApproval{{ID: "backup", SourceUID: testutil.SourceUID}, {ID: "backup-settings-stable", SourceUID: testutil.SourceUID}}
	receipt := migration.BackupDispatchReceipt{RequestID: request.RequestID, OperationUID: string(op.UID), TargetUID: request.Target.UID,
		ReportID: request.ReportID, ScopeDigest: request.ScopeDigest, SourceVersion: "2026.11.0", Phase: "Accepted", JobID: "bound-job"}
	body, _ := json.Marshal(receipt)
	controller := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: migration.WorkerReceiptName(request.RequestID), Namespace: op.Namespace, UID: "receipt-uid",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: ha.GroupVersion.String(), Kind: "HomeAssistantMigration", Name: op.Name, UID: op.UID, Controller: &controller}}},
		Data: map[string]string{"receipt.json": string(body)}}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: request.SourceToken.Name, Namespace: op.Namespace, UID: "source-token-uid", ResourceVersion: "1"}, Data: map[string][]byte{request.SourceToken.Key: []byte("private-token")}}
	key := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: request.RecoveryKey.Name, Namespace: op.Namespace, UID: "recovery-key-uid", ResourceVersion: "1"}, Data: map[string][]byte{request.RecoveryKey.Key: []byte("private-key")}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, cm, token, key).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			obj.SetUID("hint-uid")
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	run := func(confirm bool) string {
		t.Helper()
		out := &bytes.Buffer{}
		cmd := newBackupOutcomeCommandForClient(kube)
		cmd.SetOut(out)
		args := []string{"observe", "--namespace", op.Namespace, "--name", op.Name, "--backup-id", "bound-job"}
		if confirm {
			args = append(args, "--confirm")
		}
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if out := run(false); !strings.Contains(out, `"state":"ConfirmationRequired"`) {
		t.Fatalf("missing confirmation was not reported: %s", out)
	}
	stored := &ha.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), stored); err != nil || len(stored.Spec.Resolutions) != 0 {
		t.Fatalf("preview changed operation: %v", err)
	}
	if out := run(true); !strings.Contains(out, `"state":"ObservationRequested"`) || strings.Contains(out, `"state":"Verified"`) ||
		strings.Contains(out, "private-token") || strings.Contains(out, "private-key") || strings.Contains(out, op.Spec.SourceEndpoint) {
		t.Fatalf("observation was misstated or exposed sensitive data: %s", out)
	}
	if out := run(true); !strings.Contains(out, `"state":"ObservationRequested"`) {
		t.Fatalf("restart repeated or lost observation: %s", out)
	}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), stored); err != nil || len(stored.Spec.Resolutions) != 1 || len(stored.Spec.ExecutionDispatches) != 1 {
		t.Fatalf("unexpected durable history: %#v %v", stored.Spec, err)
	}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(cm), &corev1.ConfigMap{}); err != nil {
		t.Fatal("original receipt was removed")
	}
}
