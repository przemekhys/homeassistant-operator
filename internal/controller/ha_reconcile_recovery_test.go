/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestHARecoveryDoesNotRepeatAmbiguousMigration(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		appsv1.AddToScheme, batchv1.AddToScheme, corev1.AddToScheme,
		hav1.AddToScheme, hav1alpha1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Alpha: &hav1.AlphaSpec{
			MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
		}},
	}
	migration := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "migration", Namespace: "default", UID: "operation", Generation: 1,
			Finalizers: []string{migrationOperationFinalizer},
			Annotations: map[string]string{
				migrationReceiptAnnotation: `{"generation":1,"sourceID":"source","targetUID":"target-uid","stage":"approved"}`,
			},
		},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			ExecutionProtocol: "v1", SourceID: "source",
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			Target:         hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			ReportID:       "report", BackupScopeDigest: "scope",
			Archive:            &hav1alpha1.MigrationArchive{BackupID: "backup", AgentID: "backup.local", Digest: "sha256:archive"},
			RestoreScopeDigest: "sha256:scope",
			Approvals: []hav1alpha1.MigrationApproval{
				{ID: "backup", Digest: "report", ScopeDigest: "scope", TargetUID: "target-uid", Approved: true},
				{ID: "restore", Digest: "decision", Approved: true, TargetUID: "target-uid", ArchiveDigest: "sha256:archive", ScopeDigest: "sha256:scope"},
				{ID: "source-stop", Digest: "confirmed", Approved: true, SourceUID: "source-uid"},
			},
		},
	}
	bindTestVerification(t, migration)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(migration).
		WithObjects(migration, target, stoppedSourceFixture("default")).Build()
	key := client.ObjectKeyFromObject(migration)

	for restart := 0; restart < 3; restart++ {
		reconciler := &HomeAssistantMigrationReconciler{Client: kube, Scheme: scheme}
		if _, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatalf("reconcile after restart %d: %v", restart, err)
		}
		stored := &hav1alpha1.HomeAssistantMigration{}
		if err := kube.Get(context.Background(), key, stored); err != nil {
			t.Fatal(err)
		}
		if stored.Status.Phase != "Unknown" || stored.Annotations[migrationReceiptAnnotation] != migration.Annotations[migrationReceiptAnnotation] {
			t.Fatalf("ambiguous receipt changed after restart %d: phase %q", restart, stored.Status.Phase)
		}
		jobs := &batchv1.JobList{}
		if err := kube.List(context.Background(), jobs, client.InNamespace("default")); err != nil {
			t.Fatal(err)
		}
		if len(jobs.Items) != 0 {
			t.Fatalf("restart %d created %d jobs for an ambiguous operation", restart, len(jobs.Items))
		}
	}
}
