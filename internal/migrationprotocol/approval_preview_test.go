package migrationprotocol

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestApprovalPreviewContractRequiresSupportedStageAndBoundReview(t *testing.T) {
	for _, stage := range []string{"backup-settings-stable", "backup", "source-stop", "restore", "resume", "manual-cutover"} {
		if !SupportedApprovalID(stage) {
			t.Fatalf("supported stage rejected: %s", stage)
		}
	}
	for _, stage := range []string{"approve-all", "upload", "", "backup,restore"} {
		if SupportedApprovalID(stage) {
			t.Fatalf("unsupported stage accepted: %s", stage)
		}
	}
}

func TestApprovalPreviewBindsStageSpecificInputs(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("operation"), ResourceVersion: "1"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:             hav1alpha1.MigrationTarget{UID: "target"},
			BackupScopeDigest:  "sha256:backup",
			RestoreScopeDigest: "sha256:restore",
			SourceWorkload:     &hav1alpha1.MigrationSourceWorkload{UID: "source"},
			Archive:            &hav1alpha1.MigrationArchive{Digest: "sha256:archive"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			Verification: &hav1alpha1.MigrationVerificationStatus{ResultDigest: "sha256:result"},
		}},
	}
	for _, stage := range []string{"backup-settings-stable", "backup", "source-stop", "restore", "resume", "manual-cutover"} {
		preview, err := NewApprovalPreview(op, stage)
		if err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		if preview.ReviewID == "" {
			t.Fatalf("%s has no review ID", stage)
		}
	}
	op.Spec.Archive = nil
	if _, err := NewApprovalPreview(op, "restore"); err == nil {
		t.Fatal("restore without archive binding accepted")
	}
}

func TestApprovalPreviewChangesWhenBoundInputsChange(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("operation"), ResourceVersion: "1"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:            hav1alpha1.MigrationTarget{UID: "target"},
			BackupScopeDigest: "sha256:backup",
			SourceWorkload:    &hav1alpha1.MigrationSourceWorkload{UID: "source"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	original, err := NewApprovalPreview(op, "backup")
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.Target.UID = "replacement-target"
	changed, err := NewApprovalPreview(op, "backup")
	if err != nil {
		t.Fatal(err)
	}
	if original.ReviewID == changed.ReviewID {
		t.Fatal("target identity change did not invalidate approval review")
	}
}

func TestApprovalPreviewRequiresEveryStageSpecificBinding(t *testing.T) {
	base := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("operation"), ResourceVersion: "1"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:             hav1alpha1.MigrationTarget{UID: "target"},
			BackupScopeDigest:  "sha256:backup",
			RestoreScopeDigest: "sha256:restore",
			SourceWorkload:     &hav1alpha1.MigrationSourceWorkload{UID: "source"},
			Archive:            &hav1alpha1.MigrationArchive{Digest: "sha256:archive"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			Verification: &hav1alpha1.MigrationVerificationStatus{ResultDigest: "sha256:result"},
		}},
	}
	for _, tc := range []struct {
		stage  string
		mutate func(*hav1alpha1.HomeAssistantMigration)
	}{
		{"backup", func(op *hav1alpha1.HomeAssistantMigration) { op.Spec.BackupScopeDigest = "" }},
		{"source-stop", func(op *hav1alpha1.HomeAssistantMigration) { op.Spec.SourceWorkload = nil }},
		{"restore", func(op *hav1alpha1.HomeAssistantMigration) { op.Spec.RestoreScopeDigest = "" }},
		{"resume", func(op *hav1alpha1.HomeAssistantMigration) { op.Status.Execution.Verification.ResultDigest = "" }},
		{"manual-cutover", func(op *hav1alpha1.HomeAssistantMigration) { op.Spec.Archive = nil }},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			op := base.DeepCopy()
			tc.mutate(op)
			if _, err := NewApprovalPreview(op, tc.stage); err == nil {
				t.Fatalf("%s accepted missing binding", tc.stage)
			}
		})
	}
}
