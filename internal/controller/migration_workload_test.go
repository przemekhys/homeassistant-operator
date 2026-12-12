package controller

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestMigrationRestoreWorkloadRequiresMatchingSourceStopAndRestoreApprovals(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{
			Alpha: &hav1.AlphaSpec{
				MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
			},
		},
	}
	migration := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "default"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			Archive: &hav1alpha1.MigrationArchive{
				BackupID: "backup",
				AgentID:  "backup.local",
				Digest:   "archive",
			},
			RestoreScopeDigest: "scope",
			Approvals: []hav1alpha1.MigrationApproval{
				{
					ID:            "restore",
					Digest:        "decision",
					Approved:      true,
					TargetUID:     "target-uid",
					ArchiveDigest: "archive",
					ScopeDigest:   "scope",
				},
			},
		},
	}
	reconciler := &HomeAssistantReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(migration).Build(),
	}
	allowed, err := reconciler.migrationRestoreStartAllowed(context.Background(), ha)
	if err != nil || allowed {
		t.Fatalf("start before source-stop = %t, %v", allowed, err)
	}
	migration.Spec.Approvals = append(
		migration.Spec.Approvals,
		hav1alpha1.MigrationApproval{ID: "source-stop", Digest: "confirmed", Approved: true},
	)
	if err := reconciler.Update(context.Background(), migration); err != nil {
		t.Fatal(err)
	}
	allowed, err = reconciler.migrationRestoreStartAllowed(context.Background(), ha)
	if err != nil || allowed {
		t.Fatalf("unprotected onboarding started after approvals = %t, %v", allowed, err)
	}
	migration.Spec.Archive.Digest = "changed-archive"
	if err := reconciler.Update(context.Background(), migration); err != nil {
		t.Fatal(err)
	}
	allowed, err = reconciler.migrationRestoreStartAllowed(context.Background(), ha)
	if err != nil || allowed {
		t.Fatalf("start after archive changed = %t, %v", allowed, err)
	}
}

func TestMigrationRestorePreparationBlocksBootstrapBeforeAnyHARequest(t *testing.T) {
	ha := &hav1.HomeAssistant{Spec: hav1.HomeAssistantSpec{
		Alpha: &hav1.AlphaSpec{
			MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
		},
		Bootstrap: &hav1.BootstrapSpec{Enabled: true},
	}}
	reconciler := &HomeAssistantReconciler{}
	result, err := reconciler.reconcileBootstrap(context.Background(), ha)
	if err != nil || result.RequeueAfter != 0 || ha.Status.Bootstrap != nil {
		t.Fatalf("bootstrap during restore preparation = %#v, %v", result, err)
	}
	initContainers, err := reconciler.buildInitContainers(context.Background(), ha)
	if err != nil || len(initContainers) != 0 {
		t.Fatalf("init containers during restore preparation = %#v, %v", initContainers, err)
	}
}

func TestHomeAssistantReconcilerMapsMigrationToItsTarget(t *testing.T) {
	// The target controller must be woken when a migration's status changes,
	// because bootstrap and projections stay gated until verification plus resume
	// consent. The mapping must follow spec.target.name and stay in the same
	// namespace; a migration without a target name must not enqueue anything.
	reconciler := &HomeAssistantReconciler{}
	requests := reconciler.findHomeAssistantForMigration(context.Background(), &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "default"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
		},
	})
	if len(requests) != 1 || requests[0].Namespace != "default" || requests[0].Name != "target" {
		t.Fatalf("unexpected requests: %#v", requests)
	}
	if requests := reconciler.findHomeAssistantForMigration(context.Background(), &hav1alpha1.HomeAssistantMigration{}); len(requests) != 0 {
		t.Fatalf("empty target produced requests: %#v", requests)
	}
}

func TestMigrationRestoreStartAllowedWithVerificationGates(t *testing.T) {
	t.Setenv("MIGRATION_EXECUTION_ENABLED", "false")
	t.Setenv("MIGRATION_ISOLATION_ADMISSION_ENABLED", "false")
	// The restore window may start only when the target's exact UID is bound to a
	// durable operation with a valid proxy credential binding, a bound restore
	// approval, and verified source stop. A 2xx receipt or a ready Pod is not
	// enough; those are handled by the state machine, not this gate.
	ctx := context.Background()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme, corev1.AddToScheme, appsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{
			Alpha: &hav1.AlphaSpec{MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true}},
		},
	}
	yes := true
	bundle := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "bundle", Namespace: "default", UID: "bundle-uid"},
		Immutable:  &yes,
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, bundle, stoppedSourceFixture("default")).Build()
	if err := kube.Get(ctx, client.ObjectKeyFromObject(bundle), bundle); err != nil {
		t.Fatal(err)
	}
	archiveDigest := "sha256:" + strings.Repeat("c", 64)
	scopeDigest := "sha256:" + strings.Repeat("d", 64)
	migration := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "default", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceWorkload:     &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			Target:             hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			Archive:            &hav1alpha1.MigrationArchive{BackupID: "backup", AgentID: "backup.local", Digest: archiveDigest},
			RestoreScopeDigest: scopeDigest,
			Approvals: []hav1alpha1.MigrationApproval{
				{ID: "restore", Approved: true, Digest: "sha256:" + strings.Repeat("e", 64), TargetUID: "target-uid", ArchiveDigest: archiveDigest, ScopeDigest: scopeDigest},
			},
		},
	}
	if err := kube.Create(ctx, migration); err != nil {
		t.Fatal(err)
	}
	reconciler := &HomeAssistantReconciler{Client: kube}
	allowed, err := reconciler.migrationRestoreStartAllowed(ctx, ha)
	if err != nil || allowed {
		t.Fatalf("start without source stop = %t, %v", allowed, err)
	}
	migration.Spec.Approvals = append(migration.Spec.Approvals, hav1alpha1.MigrationApproval{ID: "source-stop", Approved: true, Digest: "sha256:" + strings.Repeat("f", 64), TargetUID: "target-uid", SourceUID: "source-uid"})
	if err := kube.Update(ctx, migration); err != nil {
		t.Fatal(err)
	}
	allowed, err = reconciler.migrationRestoreStartAllowed(ctx, ha)
	if err != nil || allowed {
		t.Fatalf("disabled execution must keep target stopped: %t, %v", allowed, err)
	}
	t.Setenv("MIGRATION_EXECUTION_ENABLED", "true")
	allowed, err = reconciler.migrationRestoreStartAllowed(ctx, ha)
	if err != nil || !allowed {
		t.Fatalf("start with restore approval and source stop = %t, %v", allowed, err)
	}
}

func TestMigrationVerificationAndResumeGateReleasesOnlyAfterVerifiedResume(t *testing.T) {
	// Ordinary bootstrap/projections/API writes stay blocked until the state
	// machine reaches AwaitingManualCutover or Completed with a resume consent
	// bound to the same target UID, archive digest, and verification digest.
	ctx := context.Background()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{
			Alpha: &hav1.AlphaSpec{MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true}},
		},
	}
	archiveDigest := "sha256:" + strings.Repeat("c", 64)
	verificationDigest := "sha256:" + strings.Repeat("d", 64)
	resultDigest := "sha256:" + strings.Repeat("e", 64)
	migration := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "default", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			ExecutionRequests: []hav1alpha1.MigrationExecutionRequest{
				{Stage: "restore", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}, ArchiveDigest: archiveDigest, VerificationDigest: verificationDigest},
			},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Phase: "AwaitingResumeApproval"},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha, migration).Build()
	passed, err := migrationVerificationAndResumePassed(ctx, kube, ha)
	if err != nil || passed {
		t.Fatalf("released before verified resume = %t, %v", passed, err)
	}
	// A resume consent with a matching digest cannot release while the phase is
	// still AwaitingResumeApproval: the digest must be verified first.
	migration.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "resume", Approved: true, Digest: resultDigest, TargetUID: "target-uid", ArchiveDigest: archiveDigest, VerificationDigest: verificationDigest},
	}
	if err := kube.Update(ctx, migration); err != nil {
		t.Fatal(err)
	}
	passed, err = migrationVerificationAndResumePassed(ctx, kube, ha)
	if err != nil || passed {
		t.Fatalf("released from unverified phase = %t, %v", passed, err)
	}
	migration.Status.Phase = "AwaitingManualCutover"
	if err := kube.Update(ctx, migration); err != nil {
		t.Fatal(err)
	}
	passed, err = migrationVerificationAndResumePassed(ctx, kube, ha)
	if err != nil || !passed {
		t.Fatalf("verified resume did not release = %t, %v", passed, err)
	}
	// A consent bound to a different target UID must not release.
	migration.Spec.Approvals[0].TargetUID = "other-uid"
	if err := kube.Update(ctx, migration); err != nil {
		t.Fatal(err)
	}
	passed, err = migrationVerificationAndResumePassed(ctx, kube, ha)
	if err != nil || passed {
		t.Fatalf("released with mismatched target UID = %t, %v", passed, err)
	}
}

func TestMigrationRestoreStatefulSetOmitsConfigurationProjections(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{
			Alpha: &hav1.AlphaSpec{
				MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
			},
			AdditionalVolumes: &hav1.AdditionalVolumesSpec{
				Volumes: []corev1.Volume{{Name: "unsafe-config"}},
				VolumeMounts: []corev1.VolumeMount{
					{Name: "unsafe-config", MountPath: "/config/unsafe"},
				},
			},
		},
	}
	reconciler := &HomeAssistantReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).Build(),
	}
	sts, err := reconciler.buildStatefulSet(context.Background(), ha)
	if err != nil {
		t.Fatal(err)
	}
	if *sts.Spec.Replicas != 0 || len(sts.Spec.Template.Spec.InitContainers) != 0 {
		t.Fatalf("restore StatefulSet started or ran init: %#v", sts.Spec)
	}
	selector := sts.Spec.Template.Labels[migrationTargetLabel]
	if selector == "" || selector != migrationTargetSelector(string(ha.UID)) || selector == migrationTargetSelector("different-uid") {
		t.Fatal("restore target selector is not bound to target UID")
	}
	if _, immutableSelector := sts.Spec.Selector.MatchLabels[migrationTargetLabel]; immutableSelector {
		t.Fatal("migration label must not change the StatefulSet selector")
	}
	for _, volume := range sts.Spec.Template.Spec.Volumes {
		if volume.Name != "config" && volume.Name != "device-0" {
			t.Fatalf("restore StatefulSet projected volume %q", volume.Name)
		}
	}
	archive := "sha256:" + strings.Repeat("a", 64)
	set := "sha256:" + strings.Repeat("b", 64)
	result := "sha256:" + strings.Repeat("c", 64)
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: ha.Namespace, UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:            hav1alpha1.MigrationTarget{Name: ha.Name, UID: string(ha.UID)},
			ExecutionRequests: []hav1alpha1.MigrationExecutionRequest{{Stage: "restore", Target: hav1alpha1.MigrationTarget{Name: ha.Name, UID: string(ha.UID)}, ArchiveDigest: archive, VerificationDigest: set}},
			Approvals:         []hav1alpha1.MigrationApproval{{ID: "resume", Approved: true, Digest: result, TargetUID: string(ha.UID), ArchiveDigest: archive, VerificationDigest: set}},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Phase: "Completed"},
	}
	if err := reconciler.Create(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	sts, err = reconciler.buildStatefulSet(context.Background(), ha)
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range sts.Spec.Template.Spec.Containers[0].VolumeMounts {
		if mount.MountPath == "/config/configuration.yaml" || mount.MountPath == "/config/unsafe" || mount.MountPath == "/config/secrets.yaml" {
			t.Fatalf("completed migration overlays recovered configuration at %s", mount.MountPath)
		}
	}
}

func TestHomelabOnboardingSidecarUsesImagePullSecrets(t *testing.T) {
	t.Setenv("MIGRATION_EXECUTION_ENABLED", "true")
	t.Setenv("MIGRATION_WORKER_IMAGE", "example.invalid/private/worker:v1")
	t.Setenv(migrationWorkerImagePullSecretsEnv, `[{"name":"registry"}]`)
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme, appsv1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec:       hav1.HomeAssistantSpec{Alpha: &hav1.AlphaSpec{MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true}}},
	}
	r := &HomeAssistantReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).Build()}
	sts, err := r.buildStatefulSet(context.Background(), ha)
	if err != nil {
		t.Fatal(err)
	}
	if len(sts.Spec.Template.Spec.ImagePullSecrets) != 1 || sts.Spec.Template.Spec.ImagePullSecrets[0].Name != "registry" {
		t.Fatalf("homelab sidecar lacks pull secret: %#v", sts.Spec.Template.Spec.ImagePullSecrets)
	}
}

func TestStatefulSetImagePullSecretsTriggerReconcile(t *testing.T) {
	current := &appsv1.StatefulSet{}
	current.Spec.Template.Spec.Containers = []corev1.Container{{Name: "home-assistant"}}
	desired := current.DeepCopy()
	desired.Spec.Template.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "registry"}}
	if !needsUpdate(current, desired) {
		t.Fatal("adding a pull secret did not trigger an update")
	}
	if !needsUpdate(desired, current) {
		t.Fatal("removing a pull secret did not trigger an update")
	}
	replacement := desired.DeepCopy()
	replacement.Spec.Template.Spec.ImagePullSecrets[0].Name = "other-registry"
	if !needsUpdate(desired, replacement) {
		t.Fatal("changing a pull secret did not trigger an update")
	}
	if needsUpdate(desired, desired.DeepCopy()) {
		t.Fatal("identical pull secrets triggered an update")
	}
	empty := current.DeepCopy()
	empty.Spec.Template.Spec.ImagePullSecrets = []corev1.LocalObjectReference{}
	if needsUpdate(current, empty) {
		t.Fatal("nil and empty pull secret lists triggered an update")
	}
}

func TestMigrationRestoreDoesNotWriteConfigurationOrRouteTraffic(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{
			Alpha: &hav1.AlphaSpec{
				MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
			},
		},
	}
	configuration := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "target-config", Namespace: "default"},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "target"},
			Configuration:    "homeassistant:\n  name: must-not-project\n",
		},
	}
	sourceService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "default"},
		Spec:       corev1.ServiceSpec{Selector: map[string]string{"instance": "source"}},
	}
	kube := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(ha, configuration, sourceService).
		Build()
	configReconciler := &HomeAssistantConfigurationReconciler{Client: kube, Scheme: scheme}
	if _, err := configReconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "default", Name: "target-config"}}); err != nil {
		t.Fatal(err)
	}
	configMap := &corev1.ConfigMap{}
	if err := kube.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: "target-configuration"}, configMap); err == nil {
		t.Fatal("restore preparation projected configuration ConfigMap")
	}
	workloadReconciler := &HomeAssistantReconciler{Client: kube, Scheme: scheme}
	if _, err := workloadReconciler.migrationRestoreStartAllowed(context.Background(), ha); err != nil {
		t.Fatal(err)
	}
	currentService := &corev1.Service{}
	if err := kube.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: "source"}, currentService); err != nil {
		t.Fatal(err)
	}
	if currentService.Spec.Selector["instance"] != "source" {
		t.Fatal("restore gate modified source routing")
	}
}

func TestMigrationRestoreDoesNotCreateConfigurationWhenNoneExists(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{hav1.AddToScheme, hav1alpha1.AddToScheme, appsv1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
		Spec: hav1.HomeAssistantSpec{Alpha: &hav1.AlphaSpec{
			MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ha).Build()
	reconciler := &HomeAssistantReconciler{Client: kube, Scheme: scheme}
	sts, err := reconciler.buildStatefulSet(context.Background(), ha)
	if err != nil {
		t.Fatal(err)
	}
	for _, volume := range sts.Spec.Template.Spec.Volumes {
		if volume.Name == "ha-configuration" {
			t.Fatal("restore StatefulSet injected replacement configuration")
		}
	}
}
