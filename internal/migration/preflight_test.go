package migration

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestObserveTargetReadinessRejectsChangedIdentityAndForeignPVC(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, hav1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec:       hav1alpha1.HomeAssistantMigrationSpec{Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}},
	}
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Version: "2026.11.0", Alpha: &hav1.AlphaSpec{
			MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target).Build()
	if got := observeTargetReadiness(context.Background(), kube, op); got.Result != "Pass" {
		t.Fatalf("new target: %#v", got)
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "target-data", Namespace: "home"}}
	if err := kube.Create(context.Background(), pvc); err != nil {
		t.Fatal(err)
	}
	if got := observeTargetReadiness(context.Background(), kube, op); got.Result != "Fail" || got.Reason != "TargetPVCCollision" {
		t.Fatalf("foreign PVC accepted: %#v", got)
	}
	op.Spec.Target.UID = "different"
	if got := observeTargetReadiness(context.Background(), kube, op); got.Result != "Fail" || got.Reason != "TargetIdentityMismatch" {
		t.Fatalf("changed target identity accepted: %#v", got)
	}
}

func TestObserveArchiveSeparationUsesBoundCSIVolumeIdentity(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, appsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Namespace: "home"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive"},
		},
	}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: "source-uid"},
		Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "source"}}, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Volumes: []corev1.Volume{{
			Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "source-data"}},
		}}}}},
	}
	sourceClaim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "source-data", Namespace: "home", UID: "source-pvc"},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "source-pv"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	sourcePV := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "source-pv", UID: "source-pv-uid"},
		Spec: corev1.PersistentVolumeSpec{
			ClaimRef:               &corev1.ObjectReference{Name: "source-data", Namespace: "home", UID: "source-pvc"},
			PersistentVolumeSource: corev1.PersistentVolumeSource{CSI: &corev1.CSIPersistentVolumeSource{Driver: "csi.example", VolumeHandle: "source-volume"}},
		},
	}
	archive := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "archive-pv", UID: "archive-pv-uid"},
		Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
			CSI: &corev1.CSIPersistentVolumeSource{Driver: "csi.example", VolumeHandle: "archive-volume"},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(deployment, sourceClaim, sourcePV).Build()
	result, reason := observeArchiveSeparation(context.Background(), kube, op, archive)
	if result != "Pass" {
		t.Fatalf("distinct CSI volumes: %s %s", result, reason)
	}
	oldPod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "source-old", Namespace: "home", Labels: map[string]string{"app": "source"}}, Spec: corev1.PodSpec{Volumes: []corev1.Volume{{
		Name: "old-data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "archive"}},
	}}}}
	if err := kube.Create(context.Background(), oldPod); err != nil {
		t.Fatal(err)
	}
	result, reason = observeArchiveSeparation(context.Background(), kube, op, archive)
	if result != "Fail" || reason != "ArchiveSharesSourcePVC" {
		t.Fatalf("old source Pod's archive claim not detected: %s %s", result, reason)
	}
	if err := kube.Delete(context.Background(), oldPod); err != nil {
		t.Fatal(err)
	}
	archive.Spec.CSI.VolumeHandle = "source-volume"
	result, reason = observeArchiveSeparation(context.Background(), kube, op, archive)
	if result != "Fail" || reason != "ArchiveSharesSourceVolume" {
		t.Fatalf("same underlying volume: %s %s", result, reason)
	}
	archive.Spec.CSI.Driver = "other-driver"
	result, _ = observeArchiveSeparation(context.Background(), kube, op, archive)
	if result != "Unknown" {
		t.Fatalf("cross-driver volume identities must remain unknown: %s", result)
	}
}

func TestObserveArchiveSeparationStatefulSetClaimTemplate(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, appsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	one := int32(1)
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Namespace: "home"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "StatefulSet", Name: "source", UID: "source-uid"},
			ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive"},
		},
	}
	source := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: "source-uid"},
		Spec: appsv1.StatefulSetSpec{Replicas: &one, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "source"}}, VolumeClaimTemplates: []corev1.PersistentVolumeClaim{{
			ObjectMeta: metav1.ObjectMeta{Name: "data"},
		}}},
	}
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data-source-0", Namespace: "home", UID: "claim-uid"},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "source-pv"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	pv := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "source-pv", UID: "source-pv-uid"},
		Spec: corev1.PersistentVolumeSpec{
			ClaimRef:               &corev1.ObjectReference{Name: claim.Name, Namespace: claim.Namespace, UID: claim.UID},
			PersistentVolumeSource: corev1.PersistentVolumeSource{CSI: &corev1.CSIPersistentVolumeSource{Driver: "csi.example", VolumeHandle: "source"}},
		},
	}
	archive := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "archive-pv", UID: "archive-pv-uid"},
		Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
			CSI: &corev1.CSIPersistentVolumeSource{Driver: "csi.example", VolumeHandle: "archive"},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(source, claim, pv).Build()
	got, reason := observeArchiveSeparation(context.Background(), kube, op, archive)
	if got != "Pass" {
		t.Fatalf("distinct StatefulSet storage: %s %s", got, reason)
	}
	oldPod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "source-1", Namespace: "home", Labels: map[string]string{"app": "source"}}, Spec: corev1.PodSpec{Volumes: []corev1.Volume{{
		Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "archive"}},
	}}}}
	if err := kube.Create(context.Background(), oldPod); err != nil {
		t.Fatal(err)
	}
	got, reason = observeArchiveSeparation(context.Background(), kube, op, archive)
	if got != "Fail" || reason != "ArchiveSharesSourcePVC" {
		t.Fatalf("removed StatefulSet ordinal's claim not detected: %s %s", got, reason)
	}
	if err := kube.Delete(context.Background(), oldPod); err != nil {
		t.Fatal(err)
	}
	archive.Spec.CSI.VolumeHandle = "source"
	got, reason = observeArchiveSeparation(context.Background(), kube, op, archive)
	if got != "Fail" || reason != "ArchiveSharesSourceVolume" {
		t.Fatalf("shared StatefulSet storage: %s %s", got, reason)
	}
	two := int32(2)
	source.Spec.Replicas = &two
	if err := kube.Update(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	got, _ = observeArchiveSeparation(context.Background(), kube, op, archive)
	if got != "Unknown" {
		t.Fatalf("multi-replica source accepted: %s", got)
	}
}

type accessReviewClient struct {
	client.Client
	allowed bool
	err     error
	calls   int
}

func (c *accessReviewClient) Create(_ context.Context, object client.Object, _ ...client.CreateOption) error {
	c.calls++
	review, ok := object.(*authorizationv1.SelfSubjectAccessReview)
	if !ok {
		return errors.New("unexpected write")
	}
	review.Status.Allowed = c.allowed
	return c.err
}

func TestObserveCLIPermissionsUsesAuthorizationReviewAndFailsClosed(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceWorkload:       &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source"},
			SourceTokenSecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "token"}},
			RecoveryKeySecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "recovery"}},
		},
	}
	kube := &accessReviewClient{allowed: true}
	if got := ObserveCLIPermissions(context.Background(), kube, op); got.Result != "Pass" || kube.calls != 8 {
		t.Fatalf("allowed observations = %#v, calls=%d", got, kube.calls)
	}
	kube.allowed = false
	if got := ObserveCLIPermissions(context.Background(), kube, op); got.Result != "Fail" {
		t.Fatalf("denied observation = %#v", got)
	}
	kube.err = errors.New("unavailable")
	if got := ObserveCLIPermissions(context.Background(), kube, op); got.Result != "Unknown" {
		t.Fatalf("unavailable observation = %#v", got)
	}
}

func TestObservePreparationResourcesDoesNotInferPermissionsOrLeakSecrets(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	yes := true
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Namespace: "home", Name: "migration", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:               hav1alpha1.MigrationTarget{Name: "target"},
			SourceTokenSecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "token"}, Key: "token"},
			RecoveryKeySecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "recovery"}, Key: "key"},
			ArchiveStorage:       &hav1alpha1.MigrationArchiveStorage{PVCName: "archive"},
		},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "token", Namespace: "home", UID: "token-uid"}, Data: map[string][]byte{"token": []byte("secret-canary")}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "recovery", Namespace: "home", UID: "recovery-uid"}, Data: map[string][]byte{"key": []byte("recovery-canary")}},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "archive", Namespace: "home", UID: "pvc-uid", OwnerReferences: []metav1.OwnerReference{{UID: op.UID, Controller: &yes}}},
			Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "archive-pv"},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.PersistentVolume{
			ObjectMeta: metav1.ObjectMeta{Name: "archive-pv", UID: "pv-uid"},
			Spec: corev1.PersistentVolumeSpec{
				ClaimRef: &corev1.ObjectReference{Name: "archive", Namespace: "home", UID: "pvc-uid"},
				Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
			},
		},
	).Build()
	checks := ObservePreparationResources(context.Background(), kube, op)
	if len(checks) != 3 || checks[0].Result != "Pass" || checks[1].Result != "Unknown" ||
		checks[1].Reason != "ArchiveSeparationUnproven" || checks[2].Result != "Pass" {
		t.Fatalf("unexpected observations: %#v", checks)
	}
	for _, check := range checks {
		if strings.Contains(check.Reason, "canary") {
			t.Fatal("secret value leaked into preflight")
		}
	}
	pv := &corev1.PersistentVolume{}
	if err := kube.Get(context.Background(), client.ObjectKey{Name: "archive-pv"}, pv); err != nil {
		t.Fatal(err)
	}
	pv.Spec.ClaimRef.UID = "different-pvc"
	if err := kube.Update(context.Background(), pv); err != nil {
		t.Fatal(err)
	}
	checks = ObservePreparationResources(context.Background(), kube, op)
	if checks[1].Result != "Fail" || checks[1].Reason != "ArchivePVBindingMismatch" {
		t.Fatalf("substituted PV binding accepted: %#v", checks[1])
	}
	op.Spec.RecoveryKeySecretRef.Name = "token"
	checks = ObservePreparationResources(context.Background(), kube, op)
	if checks[0].Result == "Pass" {
		t.Fatal("shared credential Secret accepted")
	}
}

func TestObserveArchiveProvisioningRequiresSingleDefaultProvisioner(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := storagev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"},
		Spec:       hav1alpha1.HomeAssistantMigrationSpec{ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive"}},
	}
	sc := &storagev1.StorageClass{
		ObjectMeta:  metav1.ObjectMeta{Name: "default", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}},
		Provisioner: "example.csi.test",
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sc).Build()
	checks := ObservePreparationResources(context.Background(), kube, op)
	if checks[1].Result != "Unknown" || checks[2].Result != "Pass" || checks[2].Reason != "DefaultProvisionerConfigured" {
		t.Fatalf("unexpected provisioning observation: %#v", checks)
	}
	another := sc.DeepCopy()
	another.Name = "another"
	another.ResourceVersion = ""
	if err := kube.Create(context.Background(), another); err != nil {
		t.Fatal(err)
	}
	checks = ObservePreparationResources(context.Background(), kube, op)
	if checks[2].Result != "Unknown" {
		t.Fatalf("ambiguous default classes accepted: %#v", checks)
	}
}

func TestPreflightFailsClosedForUnsupportedOrUnprovenInputs(t *testing.T) {
	ready := PreflightInput{
		HomeAssistantVersion: "2026.11.0",
		StorageProvisionable: true,
		SupportedLayout:      true,
		CredentialsReadable:  true,
		PermissionsReadable:  true,
		IsolationProbeFresh:  true,
		SourceStopped:        true,
	}
	if got := EvaluatePreflight(ready); !got.Ready {
		t.Fatalf("ready preflight blocked: %#v", got)
	}
	cases := []struct {
		name   string
		mutate func(*PreflightInput)
	}{
		{"wrong version", func(in *PreflightInput) { in.HomeAssistantVersion = "2026.10.0" }},
		{"storage unavailable", func(in *PreflightInput) { in.StorageProvisionable = false }},
		{"layout unsupported", func(in *PreflightInput) { in.SupportedLayout = false }},
		{"unknown stage", func(in *PreflightInput) { in.Stage = "unsupported" }},
		{"source active during upload", func(in *PreflightInput) { in.Stage = "upload"; in.SourceStopped = false }},
		{"source active during restore", func(in *PreflightInput) { in.Stage = "restore"; in.SourceStopped = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := ready
			tc.mutate(&input)
			if got := EvaluatePreflight(input); got.Ready {
				t.Fatalf("unsafe preflight pass: %#v", got)
			}
		})
	}
}

func TestPreflightAllowsRunningSourceForBackupWithoutIsolationProbe(t *testing.T) {
	input := PreflightInput{
		HomeAssistantVersion: "2026.11.0",
		Stage:                "backup",
		StorageProvisionable: true,
		SupportedLayout:      true,
		CredentialsReadable:  true,
		PermissionsReadable:  true,
	}
	if got := EvaluatePreflight(input); !got.Ready {
		t.Fatalf("backup preflight unexpectedly requires stop or isolation probe: %#v", got)
	}
}

func TestPreflightRequiresReadableCredentialsAndPermissions(t *testing.T) {
	ready := PreflightInput{
		HomeAssistantVersion: "2026.11.0",
		StorageProvisionable: true,
		SupportedLayout:      true,
		CredentialsReadable:  true,
		PermissionsReadable:  true,
	}
	for _, tc := range []struct {
		name   string
		mutate func(*PreflightInput)
	}{
		{"missing credentials", func(input *PreflightInput) { input.CredentialsReadable = false }},
		{"missing permissions", func(input *PreflightInput) { input.PermissionsReadable = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := ready
			tc.mutate(&input)
			result := EvaluatePreflight(input)
			if result.Ready || len(result.Reasons) != 1 {
				t.Fatalf("unsafe preflight result: %#v", result)
			}
		})
	}
}

func TestObservePreflightIsReadOnly(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, hav1.AddToScheme, hav1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{
				Kind: "Deployment", Name: "source", UID: "source-uid",
			},
			ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive"},
		},
	}
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Version: "2026.11.0", Alpha: &hav1.AlphaSpec{
			MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, target).Build()
	if checks := ObservePreflight(context.Background(), kube, op); len(checks) == 0 {
		t.Fatal("missing read-only observations")
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKey{Namespace: "home", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
	if stored.ResourceVersion != op.ResourceVersion || stored.Status.Execution != nil {
		t.Fatalf("preflight mutated operation: %#v", stored)
	}
}

func TestEvaluateObservedPreflightFailsClosedForMissingStorageAndCredentials(t *testing.T) {
	passing := []hav1alpha1.MigrationPreflightCheck{
		{ID: "credentials", Result: "Pass"},
		{ID: "archive-storage", Result: "Pass"},
		{ID: "archive-provisioning", Result: "Pass"},
		{ID: "target", Result: "Pass"},
	}
	if got := EvaluateObservedPreflight(passing); !got.Ready {
		t.Fatalf("fully observed preflight blocked: %#v", got)
	}
	for _, tc := range []struct {
		name   string
		checks []hav1alpha1.MigrationPreflightCheck
	}{
		{"no evidence", nil},
		{"storage unknown", []hav1alpha1.MigrationPreflightCheck{{ID: "archive-storage", Result: "Unknown", Reason: "ArchiveStorageUnavailable"}}},
		{"credentials denied", []hav1alpha1.MigrationPreflightCheck{{ID: "credentials", Result: "Fail", Reason: "CredentialsUnavailable"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := EvaluateObservedPreflight(tc.checks); got.Ready || len(got.Reasons) == 0 {
				t.Fatalf("unsafe observed preflight: %#v", got)
			}
		})
	}
}

func TestReadPreflightUsesOnlyOperationStatus(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			Preflight: &hav1alpha1.MigrationPreflightStatus{Ready: false, Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "probe", Result: "Unknown", Reason: "probe missing"},
			}},
		}},
	}).Build()
	result, err := ReadPreflight(context.Background(), kube, "home", "migration")
	if err != nil {
		t.Fatal(err)
	}
	if result.Ready || len(result.Reasons) == 0 || result.Reasons[0] != "probe missing" {
		t.Fatalf("unexpected result: %#v", result)
	}
	if result.SchemaVersion != "migration-preflight/v1" {
		t.Fatalf("schema version = %q", result.SchemaVersion)
	}
}

func TestReadPreflightRejectsStaleOrEmptyChecks(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                 string
		generation, observed int64
		checks               []hav1alpha1.MigrationPreflightCheck
		reason               string
	}{
		{name: "missing checks", generation: 1, observed: 1, reason: "preflight checks are missing"},
		{name: "stale generation", generation: 2, observed: 1, reason: "preflight evidence is stale", checks: []hav1alpha1.MigrationPreflightCheck{{ID: "test", Result: "Pass"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op := &hav1alpha1.HomeAssistantMigration{
				ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", Generation: tc.generation},
				Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
					ObservedGeneration: tc.observed,
					Preflight:          &hav1alpha1.MigrationPreflightStatus{Ready: true, Checks: tc.checks},
				}},
			}
			kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
			got, err := ReadPreflight(context.Background(), kube, "home", "migration")
			if err != nil || got.Ready || !slices.Contains(got.Reasons, tc.reason) {
				t.Fatalf("unsafe preflight = %#v, %v", got, err)
			}
			if len(got.ControllerChecks) != len(tc.checks) || len(got.FreshChecks) == 0 {
				t.Fatalf("controller and fresh checks were not distinguished: %#v", got)
			}
		})
	}
}

func TestObserveTargetReadinessAcceptsQualifiedVersionAndExplainsRejection(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, hav1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec:       hav1alpha1.HomeAssistantMigrationSpec{Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}},
	}
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Version: "2026.11.0", Alpha: &hav1.AlphaSpec{
			MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target).Build()
	if got := observeTargetReadiness(context.Background(), kube, op); got.Result != "Pass" {
		t.Fatalf("qualified target rejected: %#v", got)
	}
	target.Spec.Version = "2026.12.2"
	if err := kube.Update(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	got := observeTargetReadiness(context.Background(), kube, op)
	if got.Result != "Fail" || got.Reason != "UnsupportedTargetVersion" ||
		!strings.Contains(got.Remediation, "2026.12.2") || !strings.Contains(got.Remediation, "2026.11.0") {
		t.Fatalf("unsupported version lacks actionable remediation: %#v", got)
	}
}

func TestArchiveProvisioningRequiresExplicitClassWhenDefaultsAreAmbiguous(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := storagev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"},
		Spec:       hav1alpha1.HomeAssistantMigrationSpec{ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive"}},
	}
	first := &storagev1.StorageClass{
		ObjectMeta:  metav1.ObjectMeta{Name: "local-path", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}},
		Provisioner: "rancher.io/local-path",
	}
	second := &storagev1.StorageClass{
		ObjectMeta:  metav1.ObjectMeta{Name: "longhorn", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}},
		Provisioner: "driver.longhorn.io",
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(first, second).Build()
	checks := ObservePreparationResources(context.Background(), kube, op)
	if checks[2].Result == "Pass" || !strings.Contains(checks[2].Remediation, "multiple default StorageClasses") {
		t.Fatalf("ambiguous defaults were guessed: %#v", checks[2])
	}
	selected := "longhorn"
	op.Spec.ArchiveStorage.StorageClassName = &selected
	checks = ObservePreparationResources(context.Background(), kube, op)
	if checks[2].Result != "Pass" || checks[2].Reason != "ArchiveProvisionerSelected" {
		t.Fatalf("explicit class rejected: %#v", checks[2])
	}
	missing := "absent"
	op.Spec.ArchiveStorage.StorageClassName = &missing
	checks = ObservePreparationResources(context.Background(), kube, op)
	if checks[2].Result == "Pass" || !strings.Contains(checks[2].Remediation, "does not exist") {
		t.Fatalf("missing class accepted: %#v", checks[2])
	}
}

func TestBoundArchiveStorageChecksSelectedClass(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	selected, other := "longhorn", "local-path"
	controller := true
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:         hav1alpha1.MigrationTarget{Name: "target"},
			ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{},
		},
	}
	for _, tc := range []struct {
		name, want       string
		selected, actual *string
	}{
		{"mismatch", "ArchivePVCStorageClassMismatch", &selected, &other},
		{"missing class", "ArchivePVCStorageClassMismatch", &selected, nil},
		{"matching", "ArchivePVIdentityUnproven", &selected, &selected},
		{"no selection", "ArchivePVIdentityUnproven", nil, &other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op.Spec.ArchiveStorage.StorageClassName = tc.selected
			pvc := &corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{OwnerReferences: []metav1.OwnerReference{{UID: op.UID, Controller: &controller}}},
				Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: tc.actual},
			}
			archive, _ := observeBoundArchiveStorage(context.Background(), kube, op, "archive", pvc,
				hav1alpha1.MigrationPreflightCheck{}, hav1alpha1.MigrationPreflightCheck{})
			if archive.Reason != tc.want {
				t.Fatalf("archive reason = %q, want %q", archive.Reason, tc.want)
			}
		})
	}
}
