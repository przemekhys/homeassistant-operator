package cli

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestCheckVersions(t *testing.T) {
	home := testHome()
	if result := checkVersions(home); result.State != CheckOK {
		t.Fatalf("matching version = %+v", result)
	}
	mismatch := testHome()
	mismatch.Status.Version = "2026.11.1"
	result := checkVersions(mismatch)
	if result.State != CheckProblem {
		t.Fatalf("mismatch = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
	empty := testHome()
	empty.Status.Version = ""
	if result := checkVersions(empty); result.State != CheckUnknown {
		t.Fatalf("empty version = %+v", result)
	}
	stale := testHome()
	stale.Status.ObservedGeneration = 1
	if result := checkVersions(stale); result.State != CheckUnknown {
		t.Fatalf("stale version = %+v", result)
	}
}

func TestCheckMounts(t *testing.T) {
	home := testHome()
	if result := checkMounts(home); result.State != CheckOK {
		t.Fatalf("no additional mounts = %+v", result)
	}
	valid := testHome()
	valid.Spec.AdditionalVolumes = &hav1.AdditionalVolumesSpec{
		Volumes:      []corev1.Volume{{Name: "extra", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
		VolumeMounts: []corev1.VolumeMount{{Name: "extra", MountPath: "/extra"}},
	}
	if result := checkMounts(valid); result.State != CheckOK {
		t.Fatalf("valid mount = %+v", result)
	}
	conflicting := testHome()
	conflicting.Spec.AdditionalVolumes = &hav1.AdditionalVolumesSpec{
		Volumes: []corev1.Volume{
			{Name: "extra", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
			{Name: "extra", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "extra", MountPath: "/extra"},
			{Name: "extra", MountPath: "/extra"},
			{Name: "extra", MountPath: "/config"},
			{Name: "missing", MountPath: "/other"},
		},
	}
	result := checkMounts(conflicting)
	if result.State != CheckProblem {
		t.Fatalf("conflicting mounts = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
	if len(result.Checks) < 4 {
		t.Fatalf("expected multiple conflict checks, got %d", len(result.Checks))
	}
}

func migrationFor(home *hav1.HomeAssistant, name, targetUID string) *hav1alpha1.HomeAssistantMigration {
	return &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: home.Namespace, Generation: 1},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target: hav1alpha1.MigrationTarget{Name: home.Name, UID: targetUID},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{
			Phase: "WaitingForApproval",
			Conditions: []metav1.Condition{{
				Type: "Ready", Status: metav1.ConditionTrue, Reason: "Approved", ObservedGeneration: 1,
			}},
		},
	}
}

func testRestoreHome() *hav1.HomeAssistant {
	home := testHome()
	home.UID = types.UID("home-uid")
	return home
}

func TestCheckRestore(t *testing.T) {
	ctx := context.Background()
	home := testRestoreHome()
	apiEmpty := &APIClient{Reader: newTestReader(t), Auth: allowAllAuth}
	result := checkRestore(ctx, apiEmpty, "test", home)
	if result.State != CheckOK {
		t.Fatalf("no migration = %+v", result)
	}

	enabledHome := testRestoreHome()
	enabledHome.Spec.Alpha = &hav1.AlphaSpec{MigrationRestore: &hav1.MigrationRestoreAlphaSpec{Enabled: true}}
	result = checkRestore(ctx, apiEmpty, "test", enabledHome)
	if result.State != CheckProblem {
		t.Fatalf("restore enabled without migration = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	other := migrationFor(home, "other-uid", "different-uid")
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, other), Auth: allowAllAuth}, "test", home)
	if result.State != CheckOK {
		t.Fatalf("migration for another UID should be ignored = %+v", result)
	}

	ambiguous := migrationFor(home, "ambiguous", "")
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, ambiguous), Auth: allowAllAuth}, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("ambiguous migration = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	passing := migrationFor(home, "migration", string(home.UID))
	passing.Status.Execution = &hav1alpha1.MigrationExecutionStatus{
		ObservedGeneration: 1,
		Preflight: &hav1alpha1.MigrationPreflightStatus{
			Ready: true,
			Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "credentials", Stage: "restore", Result: "Pass"},
				{ID: "archive-profile", Stage: "restore", Result: "Pass"},
			},
		},
	}
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, passing), Auth: allowAllAuth}, "test", home)
	if result.State != CheckOK {
		t.Fatalf("passing migration = %+v", result)
	}

	failing := migrationFor(home, "failing", string(home.UID))
	failing.Status.Execution = &hav1alpha1.MigrationExecutionStatus{
		ObservedGeneration: 1,
		Preflight: &hav1alpha1.MigrationPreflightStatus{
			Ready: false,
			Checks: []hav1alpha1.MigrationPreflightCheck{{
				ID: "credentials", Stage: "restore", Result: "Fail", Reason: "CredentialsUnavailable", Remediation: "Restore the referenced credential Secret",
			}},
		},
	}
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, failing), Auth: allowAllAuth}, "test", home)
	if result.State != CheckProblem {
		t.Fatalf("failing preflight = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
	foundRemediation := false
	for _, check := range result.Checks {
		if strings.Contains(check.NextStep, "credential Secret") {
			foundRemediation = true
		}
	}
	if !foundRemediation {
		t.Fatalf("preflight remediation not propagated: %+v", result.Checks)
	}

	unknownCheck := migrationFor(home, "unknown-check", string(home.UID))
	unknownCheck.Status.Execution = &hav1alpha1.MigrationExecutionStatus{
		ObservedGeneration: 1,
		Preflight: &hav1alpha1.MigrationPreflightStatus{
			Ready: false,
			Checks: []hav1alpha1.MigrationPreflightCheck{{
				ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending",
			}},
		},
	}
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, unknownCheck), Auth: allowAllAuth}, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("unknown preflight = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	stale := migrationFor(home, "stale", string(home.UID))
	stale.Generation = 2
	stale.Status.Conditions[0].ObservedGeneration = 2
	stale.Status.Execution = &hav1alpha1.MigrationExecutionStatus{
		ObservedGeneration: 1,
		Preflight: &hav1alpha1.MigrationPreflightStatus{
			Ready:  true,
			Checks: []hav1alpha1.MigrationPreflightCheck{{ID: "credentials", Result: "Pass"}},
		},
	}
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, stale), Auth: allowAllAuth}, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("stale preflight = %+v", result)
	}

	missingPreflight := migrationFor(home, "no-preflight", string(home.UID))
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, missingPreflight), Auth: allowAllAuth}, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("missing preflight = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	blocked := migrationFor(home, "blocked", string(home.UID))
	blocked.Status.Conditions[0].Status = metav1.ConditionFalse
	blocked.Status.Conditions[0].Reason = "RestoreBlocked"
	result = checkRestore(ctx, &APIClient{Reader: newTestReader(t, blocked), Auth: allowAllAuth}, "test", home)
	if result.State != CheckProblem {
		t.Fatalf("blocked migration = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
}
