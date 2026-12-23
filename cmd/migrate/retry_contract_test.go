package main

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// These contracts exercise explicit consent without implying that the complete
// retry flow has passed its separate integration and end-to-end qualification.
func TestRetryCommandRequiresSeparateRiskAcknowledgement(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = ha.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	old := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(old)
	old.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	old.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	old.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), old.Spec.ExecutionAttempts...)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(old).Build()
	root := newBackupOutcomeCommandForClient(kube)
	retry, _, err := root.Find([]string{"retry"})
	if err != nil || retry == nil || retry.Name() != "retry" {
		t.Fatal("explicit new-attempt command is unavailable")
	}
	for _, name := range []string{"namespace", "name", "new-name", "confirm", "acknowledge-duplicate-risk"} {
		if retry.Flags().Lookup(name) == nil {
			t.Fatalf("new-attempt command lacks %s", name)
		}
	}
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	root.SetArgs([]string{"retry", "--namespace", old.Namespace, "--name", old.Name, "--new-name", "separate", "--confirm"})
	if err := root.Execute(); err == nil {
		t.Fatal("new attempt accepted without separate duplicate-risk acknowledgement")
	}
	ops := &ha.HomeAssistantMigrationList{}
	if err := kube.List(context.Background(), ops, client.InNamespace(old.Namespace)); err != nil || len(ops.Items) != 1 {
		t.Fatalf("unacknowledged retry created an operation: %d %v", len(ops.Items), err)
	}
	for _, term := range []string{"two backups", "concurrent", "storage", "retention"} {
		if !strings.Contains(strings.ToLower(retry.Long), term) {
			t.Fatalf("new-attempt explanation lacks risk %q", term)
		}
	}
}

func TestRetryWarningIsShownBeforeConfirmation(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = ha.AddToScheme(scheme)
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	cmd := newBackupOutcomeCommandForClient(kube)
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetErr(&output)
	cmd.SetArgs([]string{"retry", "--namespace", "default", "--name", "old", "--new-name", "new"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("retry without confirmation unexpectedly succeeded")
	}
	warning := strings.ToLower(output.String() + " " + err.Error())
	for _, term := range []string{"two backups", "concurrent", "storage", "retention"} {
		if !strings.Contains(warning, term) {
			t.Errorf("warning shown before confirmation lacks %q", term)
		}
	}
}

func TestRetryConfirmedDecisionIsBoundAndIdempotentAcrossRestart(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = ha.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	old := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(old)
	old.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{request}
	old.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	old.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), old.Spec.ExecutionAttempts...)
	next := testutil.ValidOperation()
	next.Name, next.UID = "separate", "new-operation-uid"
	next.Spec.ArchiveStorage = &ha.MigrationArchiveStorage{PVCName: "separate-archive", DescriptorName: "separate-descriptor"}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(old, next).Build()
	before := old.DeepCopy()
	run := func() error {
		cmd := newBackupOutcomeCommandForClient(kube)
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"retry", "--namespace", old.Namespace, "--name", old.Name, "--new-name", next.Name, "--confirm", "--acknowledge-duplicate-risk"})
		return cmd.Execute()
	}
	if err := run(); err != nil {
		t.Fatalf("explicit new-attempt decision rejected: %v", err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- run()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent or restarted confirmation failed: %v", err)
		}
	}
	storedOld := &ha.HomeAssistantMigration{}
	storedNext := &ha.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(old), storedOld); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(next), storedNext); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(storedOld.Spec, before.Spec) {
		t.Fatal("new-attempt decision changed old history")
	}
	if storedNext.UID == storedOld.UID || len(storedNext.Spec.ExecutionRequests) != 0 ||
		len(storedNext.Spec.ExecutionAttempts) != 0 || len(storedNext.Spec.ExecutionDispatches) != 0 {
		t.Fatal("risk acknowledgement itself dispatched or reused the old attempt")
	}
	if storedNext.Spec.RetryOf == nil || storedNext.Spec.RetryOf.UID != string(old.UID) ||
		storedNext.Spec.RetryOf.Name != old.Name || storedNext.Spec.RetryOf.RequestID != request.RequestID {
		t.Fatal("risk acknowledgement is not bound to the original dispatch")
	}
	riskCount := 0
	for _, approval := range storedNext.Spec.Approvals {
		if approval.ID == "backup" && approval.Approved {
			t.Fatal("risk acknowledgement bypassed a separate backup approval")
		}
		if approval.ID == "retry-risk" && approval.Approved && approval.OperationUID == string(next.UID) && approval.Digest == request.RequestID {
			riskCount++
		}
	}
	if riskCount != 1 {
		t.Fatal("risk acknowledgement was not durably bound exactly once")
	}
}
