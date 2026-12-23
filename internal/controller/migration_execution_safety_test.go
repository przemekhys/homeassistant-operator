package controller

import (
	"context"
	"strings"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestMigrationExecutionSafetyFailsClosedForEveryMissingProof(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("operation")},
	}
	ready := MigrationIsolationReadiness{
		Profile: migrationIsolationProfile, ProbeBoundUID: "operation",
		AdmissionReady: true, NetworkEnforced: true, WorkerRBACReady: true,
	}
	cases := []struct {
		name      string
		readiness MigrationIsolationReadiness
		want      string
	}{
		{"missing admission", func() MigrationIsolationReadiness { r := ready; r.AdmissionReady = false; return r }(), "IsolationAdmissionUnavailable"},
		{"excessive worker rbac", func() MigrationIsolationReadiness { r := ready; r.WorkerRBACReady = false; return r }(), "MigrationWorkerRBACUnavailable"},
		{"additional allowing policy", func() MigrationIsolationReadiness { r := ready; r.NetworkEnforced = false; return r }(), "NetworkPolicyEnforcementUnavailable"},
		{"stale probe", func() MigrationIsolationReadiness { r := ready; r.ProbeBoundUID = "old-operation"; return r }(), "IsolationProbeUnavailable"},
		{"unsupported profile", func() MigrationIsolationReadiness { r := ready; r.Profile = "label-only"; return r }(), "IsolationProfileUnsupported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check, err := evaluateMigrationIsolation(op, tc.readiness)
			if err != nil {
				t.Fatal(err)
			}
			if check.Reason != tc.want || check.Result == "Pass" {
				t.Fatalf("unsafe safety decision: %#v, want %s", check, tc.want)
			}
		})
	}
}

func TestWorkerInputIdentityIsRecheckedForBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	for _, stage := range []string{"backup", "restore"} {
		t.Run(stage, func(t *testing.T) {
			kube, op := requestTestObjects(t)
			obs := migrationRequestObservation{}
			if stage == "restore" {
				obs = migrationRequestObservation{ArchiveRef: &hav1alpha1.MigrationObjectReference{Name: "descriptor", UID: "descriptor-uid"}, ArchiveDigest: "sha256:" + strings.Repeat("c", 64), ArchivePVCUID: "pvc-uid"}
				op.Spec.Archive = &hav1alpha1.MigrationArchive{BackupID: "backup", AgentID: "backup.local", Digest: obs.ArchiveDigest}
				op.Spec.RestoreScopeDigest = "sha256:" + strings.Repeat("d", 64)
				vd, err := migrationprotocol.VerificationDigest(op.Spec.Verification)
				if err != nil {
					t.Fatal(err)
				}
				op.Spec.Approvals = append(op.Spec.Approvals,
					hav1alpha1.MigrationApproval{ID: "restore", Approved: true, SourceUID: op.Spec.SourceWorkload.UID, Digest: op.Spec.ReportID, TargetUID: op.Spec.Target.UID, ScopeDigest: op.Spec.RestoreScopeDigest, ArchiveDigest: obs.ArchiveDigest, VerificationDigest: vd},
					hav1alpha1.MigrationApproval{ID: "source-stop", Approved: true, Digest: op.Spec.ReportID, TargetUID: op.Spec.Target.UID, SourceUID: op.Spec.SourceWorkload.UID})
				if err := kube.Update(ctx, op); err != nil {
					t.Fatal(err)
				}
				if _, err := acceptMigrationRequest(ctx, kube, kube, op, "upload", obs); err != nil {
					t.Fatal(err)
				}
				if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
					t.Fatal(err)
				}
			}
			request, err := acceptMigrationRequest(ctx, kube, kube, op, stage, obs)
			if err != nil {
				t.Fatal(err)
			}
			if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
				t.Fatal(err)
			}
			if stage == "restore" {
				changed := op.DeepCopy()
				for i := range changed.Spec.Approvals {
					if changed.Spec.Approvals[i].ID == "restore" {
						changed.Spec.Approvals[i].SourceUID = "replacement"
					}
				}
				if err := migrationprotocol.ValidateNewRequest(changed, *request); err == nil {
					t.Fatal("restore accepted an approval for another source")
				}
			}
			check := func(candidate *hav1alpha1.HomeAssistantMigration) error {
				return validateMigrationWorkerInputs(kube.Scheme(), candidate, *request, "image", "worker", "archive")
			}
			if err := check(op); err != nil {
				t.Fatalf("valid request rejected without a CLI invocation: %v", err)
			}
			for name, mutate := range map[string]func(*hav1alpha1.HomeAssistantMigration){
				"source":    func(o *hav1alpha1.HomeAssistantMigration) { o.Spec.SourceID = "https://replacement.example" },
				"target":    func(o *hav1alpha1.HomeAssistantMigration) { o.Spec.Target.UID = "replacement" },
				"operation": func(o *hav1alpha1.HomeAssistantMigration) { o.UID = "replacement" },
			} {
				t.Run(name, func(t *testing.T) {
					changed := op.DeepCopy()
					mutate(changed)
					if err := check(changed); err == nil {
						t.Fatal("changed identity accepted")
					}
				})
			}
		})
	}
}
