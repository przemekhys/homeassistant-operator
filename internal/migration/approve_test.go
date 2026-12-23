package migration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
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
	if err := ApplyApprovalPreview(context.Background(), kube, "home", "migration", tampered, true); err == nil {
		t.Fatal("tampered preview was accepted")
	}
	tampered = preview
	tampered.BackupCommandNotice = ""
	if err := ApplyApprovalPreview(context.Background(), kube, "home", "migration", tampered, true); err == nil {
		t.Fatal("backup preview without its command availability notice was accepted")
	}
	if err := ApplyApprovalPreview(context.Background(), kube, "home", "migration", preview, true); err != nil {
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
			SourceWorkload:    &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			ReportID:          "sha256:report",
			BackupScopeDigest: "sha256:backup",
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup"); err == nil {
		t.Fatal("backup approval was accepted without explicit acknowledgement")
	}
	preview, err := ApproveStage(context.Background(), kube, "home", "migration", "backup", true)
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
	if stored.Spec.Approvals[0].Digest != op.Spec.ReportID || stored.Spec.Approvals[0].SourceUID != "source-uid" || !stored.Spec.Approvals[0].BackupCommandAcknowledged {
		t.Fatalf("backup approval must bind report: %#v", stored.Spec.Approvals[0])
	}
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup", true); err != nil {
		t.Fatalf("direct approval should be idempotent: %v", err)
	}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Spec.Approvals) != 1 {
		t.Fatalf("duplicate approval: %#v", stored.Spec.Approvals)
	}
}

func TestLegacyBackupApprovalRequiresExplicitRenewalForOperationUID(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{ExecutionProtocol: "v1", ReportID: "report",
			Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}, BackupScopeDigest: "sha256:" + strings.Repeat("a", 64),
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			Verification:   []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:" + strings.Repeat("a", 64)}}}}
	vd, err := migrationprotocol.VerificationDigest(op.Spec.Verification)
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup", Approved: true, Digest: op.Spec.ReportID, SourceUID: "source-uid", TargetUID: "target-uid", ScopeDigest: op.Spec.BackupScopeDigest, VerificationDigest: vd},
		{ID: "backup-settings-stable", Approved: true, Digest: op.Spec.ReportID, SourceUID: "source-uid", TargetUID: "target-uid", ScopeDigest: op.Spec.BackupScopeDigest, VerificationDigest: vd},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup"); err == nil {
		t.Fatal("legacy approval renewed without explicit acknowledgement")
	}
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup-settings-stable"); err != nil {
		t.Fatalf("explicit settings approval could not be renewed: %v", err)
	}
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup", true); err != nil {
		t.Fatalf("explicit backup approval could not be renewed: %v", err)
	}
	current := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), current); err != nil {
		t.Fatal(err)
	}
	for _, approval := range current.Spec.Approvals {
		if approval.OperationUID != string(op.UID) {
			t.Fatal("renewed approval is not bound to operation")
		}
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
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup", true); err == nil {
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

// conflictClient injects a bounded number of optimistic-concurrency conflicts
// and can change the authoritative object between attempts.
type conflictClient struct {
	client.Client
	remaining  int
	onConflict func()
}

func (c *conflictClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	if c.remaining > 0 {
		c.remaining--
		if c.onConflict != nil {
			c.onConflict()
		}
		return apierrors.NewConflict(schema.GroupResource{Group: "ha.homeassistant.io", Resource: "homeassistantmigrations"}, obj.GetName(), errors.New("object has been modified"))
	}
	return c.Client.Update(ctx, obj, opts...)
}

func approvalFixture(t *testing.T) (*hav1alpha1.HomeAssistantMigration, *fake.ClientBuilder) {
	t.Helper()
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: types.UID("operation")},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			Target:            hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			ReportID:          "sha256:report",
			BackupScopeDigest: "sha256:backup",
			SourceWorkload:    &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}},
		},
	}
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return op, fake.NewClientBuilder().WithScheme(scheme).WithObjects(op)
}

func TestApproveStageRetriesTransientConflictAndStaysIdempotent(t *testing.T) {
	op, builder := approvalFixture(t)
	base := builder.Build()
	kube := &conflictClient{Client: base, remaining: 1}
	preview, err := ApproveStage(context.Background(), kube, "home", "migration", "backup", true)
	if err != nil {
		t.Fatalf("transient conflict was not retried: %v", err)
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := base.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Spec.Approvals) != 1 || stored.Spec.Approvals[0].Digest != op.Spec.ReportID {
		t.Fatalf("approvals = %#v", stored.Spec.Approvals)
	}
	if _, err := ApproveStage(context.Background(), base, "home", "migration", "backup", true); err != nil {
		t.Fatalf("repeated approval must be idempotent: %v", err)
	}
	if preview.ApprovalID != "backup" {
		t.Fatalf("preview = %#v", preview)
	}
}

func TestApproveExternalSourceBackupStages(t *testing.T) {
	for _, stage := range []string{"backup", "backup-settings-stable"} {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/saved-%t", stage, saved), func(t *testing.T) {
				op, _ := approvalFixture(t)
				op.Spec.SourceWorkload = nil
				op.Spec.SourceID = "https://source.example"
				op.Spec.SourceEndpoint = op.Spec.SourceID
				scheme := runtime.NewScheme()
				if err := hav1alpha1.AddToScheme(scheme); err != nil {
					t.Fatal(err)
				}
				base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
				preview, err := CreateApprovalPreview(context.Background(), base, "home", "migration", stage)
				if err != nil || preview.SourceID != op.Spec.SourceID {
					t.Fatalf("external preview = %#v, %v", preview, err)
				}
				if saved {
					err = ApplyApprovalPreview(context.Background(), base, "home", "migration", preview, true)
				} else {
					_, err = ApproveStage(context.Background(), base, "home", "migration", stage, true)
				}
				if err != nil {
					t.Fatalf("external source approval failed: %v", err)
				}
			})
		}
	}
}

func TestApproveStageRejectsChangedEvidenceDuringConflictRetry(t *testing.T) {
	_, builder := approvalFixture(t)
	base := builder.Build()
	kube := &conflictClient{Client: base, remaining: 1, onConflict: func() {
		current := &hav1alpha1.HomeAssistantMigration{}
		if err := base.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, current); err != nil {
			t.Fatal(err)
		}
		current.Spec.ReportID = "sha256:changed"
		if err := base.Update(context.Background(), current); err != nil {
			t.Fatal(err)
		}
	}}
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup", true); err == nil ||
		!strings.Contains(err.Error(), "evidence changed") {
		t.Fatalf("changed evidence was silently approved: %v", err)
	}
}

func TestApprovalRejectsChangedArchiveStorageDuringConflictRetry(t *testing.T) {
	for _, savedPreview := range []bool{false, true} {
		t.Run(fmt.Sprintf("saved-preview-%t", savedPreview), func(t *testing.T) {
			_, builder := approvalFixture(t)
			base := builder.Build()
			preview, err := CreateApprovalPreview(context.Background(), base, "home", "migration", "backup")
			if err != nil {
				t.Fatal(err)
			}
			kube := &conflictClient{Client: base, remaining: 1, onConflict: func() {
				current := &hav1alpha1.HomeAssistantMigration{}
				if err := base.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, current); err != nil {
					t.Fatal(err)
				}
				class := "longhorn"
				current.Spec.ArchiveStorage = &hav1alpha1.MigrationArchiveStorage{PVCName: "archive", StorageClassName: &class}
				if err := base.Update(context.Background(), current); err != nil {
					t.Fatal(err)
				}
			}}
			if savedPreview {
				err = ApplyApprovalPreview(context.Background(), kube, "home", "migration", preview, true)
			} else {
				_, err = ApproveStage(context.Background(), kube, "home", "migration", "backup", true)
			}
			if err == nil || !strings.Contains(err.Error(), "evidence changed") {
				t.Fatalf("changed archive storage was accepted: %v", err)
			}
		})
	}
}

func TestApproveStageBoundsPersistentConflicts(t *testing.T) {
	_, builder := approvalFixture(t)
	kube := &conflictClient{Client: builder.Build(), remaining: approvalRetryAttempts + 1}
	if _, err := ApproveStage(context.Background(), kube, "home", "migration", "backup", true); err == nil ||
		!strings.Contains(err.Error(), "did not settle") {
		t.Fatalf("unbounded conflict handling: %v", err)
	}
}

func TestApplyApprovalPreviewRetriesStatusConflictButRejectsChangedIdentity(t *testing.T) {
	_, builder := approvalFixture(t)
	base := builder.Build()
	preview, err := CreateApprovalPreview(context.Background(), base, "home", "migration", "backup")
	if err != nil {
		t.Fatal(err)
	}
	conflict := &conflictClient{Client: base, remaining: 1}
	if err := ApplyApprovalPreview(context.Background(), conflict, "home", "migration", preview, true); err != nil {
		t.Fatalf("status-only conflict was not retried: %v", err)
	}

	secondPreview, err := CreateApprovalPreview(context.Background(), base, "home", "migration", "source-stop")
	if err != nil {
		t.Fatal(err)
	}
	changed := &conflictClient{Client: base, remaining: 1, onConflict: func() {
		current := &hav1alpha1.HomeAssistantMigration{}
		if err := base.Get(context.Background(), types.NamespacedName{Namespace: "home", Name: "migration"}, current); err != nil {
			t.Fatal(err)
		}
		current.Spec.SourceWorkload.UID = "other-source"
		if err := base.Update(context.Background(), current); err != nil {
			t.Fatal(err)
		}
	}}
	if err := ApplyApprovalPreview(context.Background(), changed, "home", "migration", secondPreview, true); err == nil ||
		!strings.Contains(err.Error(), "evidence changed") {
		t.Fatalf("changed review identity was accepted: %v", err)
	}
}
