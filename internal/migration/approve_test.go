package migration

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func TestApprovalPreviewRejectsStaleAndIsIdempotent(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: types.UID("operation")},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:            hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			BackupScopeDigest: "sha256:backup",
			SourceWorkload:    &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	preview, err := CreateApprovalPreview(context.Background(), kube, "home", "migration", "backup")
	if err != nil {
		t.Fatal(err)
	}
	tampered := preview
	tampered.TargetUID = "other-target"
	if err := ApplyApprovalPreview(context.Background(), kube, "home", "migration", tampered); err != nil {
		t.Fatal(err)
	}
	if err := ApplyApprovalPreview(context.Background(), kube, "home", "migration", preview); err != nil {
		t.Fatalf("idempotent apply: %v", err)
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Spec.Approvals) != 1 || stored.Spec.Approvals[0].TargetUID != preview.TargetUID {
		t.Fatalf("approvals = %#v", stored.Spec.Approvals)
	}
	stalePreview, err := CreateApprovalPreview(context.Background(), kube, "home", "migration", "source-stop")
	if err != nil {
		t.Fatal(err)
	}
	stored.Annotations = map[string]string{"changed": "true"}
	if err := kube.Update(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	if err := ApplyApprovalPreview(context.Background(), kube, "home", "migration", stalePreview); err == nil {
		t.Fatal("stale preview accepted")
	}
}

func TestApproveStageBindsCurrentOperationAndPreservesOtherFields(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: types.UID("operation")},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:            hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			SourceID:          "source-id",
			ReportID:          "sha256:report",
			BackupScopeDigest: "sha256:backup",
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	preview, err := ApproveStage(context.Background(), kube, "home", "migration", "backup")
	if err != nil {
		t.Fatal(err)
	}
	if preview.ApprovalID != "backup" || preview.OperationUID != "operation" {
		t.Fatalf("unexpected approval binding: %#v", preview)
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
	if stored.Spec.SourceID != "source-id" || len(stored.Spec.Approvals) != 1 {
		t.Fatalf("approval overwrote unrelated fields: %#v", stored.Spec)
	}
	if stored.Spec.Approvals[0].Digest != op.Spec.ReportID {
		t.Fatalf("backup approval must bind report: %#v", stored.Spec.Approvals[0])
	}
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup"); err != nil {
		t.Fatalf("direct approval should be idempotent: %v", err)
	}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Spec.Approvals) != 1 {
		t.Fatalf("duplicate approval: %#v", stored.Spec.Approvals)
	}
}

func TestApproveStageRejectsInvalidOrChangedBindings(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: types.UID("operation")},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup"); err == nil {
		t.Fatal("backup approval accepted without its required scope binding")
	}
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "approve-all"); err == nil {
		t.Fatal("unsupported approval stage accepted")
	}
}

func TestApproveStageBindsResumeToActualResultDigest(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: types.UID("operation")},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:  hav1alpha1.MigrationTarget{UID: "target"},
			Archive: &hav1alpha1.MigrationArchive{Digest: "sha256:archive"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			Verification: &hav1alpha1.MigrationVerificationStatus{ResultDigest: "sha256:result"},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	preview, err := ApproveStage(context.Background(), kube, "home", "migration", "resume")
	if err != nil {
		t.Fatal(err)
	}
	if preview.ResultDigest != "sha256:result" {
		t.Fatalf("resume digest = %q", preview.ResultDigest)
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
	if stored.Spec.Approvals[0].Digest != preview.ResultDigest {
		t.Fatalf("resume approval must bind result: %#v", stored.Spec.Approvals[0])
	}
}

func TestSourceStopApprovalDigestBindsReport(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{ReportID: "sha256:report"}}
	preview := migrationprotocol.ApprovalPreview{ApprovalID: "source-stop", ReviewID: "sha256:review"}
	if got := approvalDigest(op, preview); got != op.Spec.ReportID {
		t.Fatalf("source-stop digest = %q, want report ID", got)
	}
}
