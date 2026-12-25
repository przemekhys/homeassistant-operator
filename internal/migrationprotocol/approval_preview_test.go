package migrationprotocol

import (
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestBackupApprovalPreviewDisclosesUnconfirmedCommand(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("operation"), ResourceVersion: "1"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target: hav1alpha1.MigrationTarget{UID: "target"}, BackupScopeDigest: "sha256:backup",
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{UID: "source"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	preview, err := NewApprovalPreview(op, "backup")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(string(raw)), "unconfirmed") {
		t.Fatalf("backup approval preview does not disclose unconfirmed command availability: %s", raw)
	}
}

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
		{"backup", func(op *hav1alpha1.HomeAssistantMigration) { op.Spec.SourceWorkload = nil }},
		{"backup-settings-stable", func(op *hav1alpha1.HomeAssistantMigration) { op.Spec.SourceWorkload = nil }},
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

func TestBackupApprovalPreviewBindsExternalSource(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("operation"), ResourceVersion: "1"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceID: "https://source.example", SourceEndpoint: "https://source.example",
			Target: hav1alpha1.MigrationTarget{UID: "target"}, BackupScopeDigest: "sha256:backup",
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	for _, stage := range []string{"backup", "backup-settings-stable"} {
		t.Run(stage, func(t *testing.T) {
			preview, err := NewApprovalPreview(op, stage)
			if err != nil || preview.SourceUID != "" || preview.SourceID != op.Spec.SourceID {
				t.Fatalf("external preview = %#v, %v", preview, err)
			}
			changed := op.DeepCopy()
			changed.Spec.SourceID = "https://other.example"
			changed.Spec.SourceEndpoint = changed.Spec.SourceID
			other, err := NewApprovalPreview(changed, stage)
			if err != nil || other.ReviewID == preview.ReviewID {
				t.Fatalf("source change did not change review: %#v, %v", other, err)
			}
			for _, invalid := range []string{"", "https://other.example", "https://user:password@source.example", "https://source.example?token=secret"} {
				changed = op.DeepCopy()
				changed.Spec.SourceEndpoint = invalid
				if _, err := NewApprovalPreview(changed, stage); err == nil {
					t.Fatalf("invalid or mismatched endpoint accepted: %q", invalid)
				}
			}
			for _, invalid := range []string{"https://user:password@source.example", "https://source.example?token=secret"} {
				changed = op.DeepCopy()
				changed.Spec.SourceID, changed.Spec.SourceEndpoint = invalid, invalid
				if _, err := NewApprovalPreview(changed, stage); err == nil {
					t.Fatal("sensitive source identity accepted")
				}
			}
		})
	}
	if _, err := NewApprovalPreview(op, "source-stop"); err == nil {
		t.Fatal("external source without workload accepted for source-stop")
	}
}
