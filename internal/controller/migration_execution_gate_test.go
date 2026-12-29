package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	migrationpkg "github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRestoreTargetRequiresBoundArchiveEvidence(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Namespace: "home"},
		Spec:       ha.HomeAssistantMigrationSpec{Target: ha.MigrationTarget{Name: "target", UID: "target-uid"}},
	}
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: types.UID("target-uid")},
		Spec:       hav1.HomeAssistantSpec{Version: "2026.11.0"},
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target).Build()
	for _, stage := range []string{"upload", "restore"} {
		if err := checkRestoreTargetCompatibility(context.Background(), reader, op, ha.MigrationExecutionRequest{Stage: stage}); err == nil {
			t.Fatalf("%s without a bound archive was accepted", stage)
		}
	}
}

func TestArchiveVersionDirectionRequiresBoundEvidence(t *testing.T) {
	source := &migrationpkg.BackupSourceEvidence{HomeAssistantVersion: "2026.11.0"}
	digest, err := migrationprotocol.Digest(*source)
	if err != nil {
		t.Fatal(err)
	}
	descriptor := &migrationpkg.ArchiveDescriptor{
		Digest: "archive-digest", PVCUID: "pvc-uid",
		Validation: &migrationpkg.ArchiveValidation{SourceEvidenceDigest: digest},
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "descriptor", UID: "descriptor-uid"}}
	for _, stage := range []string{"upload", "restore"} {
		for _, tc := range []struct {
			name, source, target string
			wantErr              bool
		}{
			{"equal", "2026.11.0", "2026.11.0", false},
			{"upgrade", "2026.11.0", "2026.12.2", false},
			{"downgrade", "2026.12.2", "2026.11.0", true},
			{"uncomparable target", "2026.11.0", "latest", true},
			{"uncomparable source", "latest", "2026.12.2", true},
		} {
			t.Run(stage+"/"+tc.name, func(t *testing.T) {
				evidence := *source
				evidence.HomeAssistantVersion = tc.source
				bound := *descriptor
				validation := *descriptor.Validation
				validation.SourceEvidenceDigest, err = migrationprotocol.Digest(evidence)
				if err != nil {
					t.Fatal(err)
				}
				bound.Validation = &validation
				request := ha.MigrationExecutionRequest{Stage: stage, ArchiveRef: &ha.MigrationObjectReference{Name: cm.Name, UID: string(cm.UID)}, ArchiveDigest: bound.Digest, ArchivePVCUID: bound.PVCUID}
				if err := checkArchiveVersionDirection(request, &bound, cm, &evidence, tc.target); (err != nil) != tc.wantErr {
					t.Fatalf("version check = %v, want error %t", err, tc.wantErr)
				}
				request.ArchiveRef.UID = "foreign"
				if err := checkArchiveVersionDirection(request, &bound, cm, &evidence, tc.target); err == nil {
					t.Fatal("foreign descriptor accepted")
				}
				request.ArchiveRef.UID = string(cm.UID)
				request.ArchiveDigest = "foreign"
				if err := checkArchiveVersionDirection(request, &bound, cm, &evidence, tc.target); err == nil {
					t.Fatal("foreign archive digest accepted")
				}
				request.ArchiveDigest = bound.Digest
				request.ArchivePVCUID = "foreign"
				if err := checkArchiveVersionDirection(request, &bound, cm, &evidence, tc.target); err == nil {
					t.Fatal("foreign archive PVC accepted")
				}
				request.ArchivePVCUID = bound.PVCUID
				validation.SourceEvidenceDigest = "sha256:" + strings.Repeat("a", 64)
				if err := checkArchiveVersionDirection(request, &bound, cm, &evidence, tc.target); err == nil {
					t.Fatal("changed source evidence accepted")
				}
			})
		}
	}
}

func TestDeclaredRestoreVersionDirectionFailsClosed(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Namespace: "home"}, Spec: ha.HomeAssistantMigrationSpec{
		Target: ha.MigrationTarget{Name: "target", UID: "target-uid"},
	}}
	for _, tt := range []struct {
		name, source, target, uid string
		wantErr                   bool
	}{
		{"equal", "2026.11.0", "2026.11.0", "target-uid", false},
		{"newer", "2026.11.0", "2027.1.0", "target-uid", false},
		{"downgrade", "2026.12.2", "2026.11.0", "target-uid", true},
		{"prerelease", "2026.11.0", "2027.1.0-rc.1", "target-uid", true},
		{"missing source", "", "2026.11.0", "target-uid", true},
		{"foreign target", "2026.11.0", "2026.11.0", "foreign", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: types.UID(tt.uid)}, Spec: hav1.HomeAssistantSpec{Version: tt.target}}
			reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target).Build()
			err := checkDeclaredRestoreDirection(context.Background(), reader, op, tt.source)
			if (err != nil) != tt.wantErr {
				t.Fatalf("direction error=%v wantErr=%t", err, tt.wantErr)
			}
		})
	}
}

func TestMigrationExecutionGateBackupCommandExceptionRequiresBoundAcknowledgement(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.SourceWorkload = &ha.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"}
	op.Status.Execution = &ha.MigrationExecutionStatus{ObservedGeneration: op.Generation,
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "source-backup", Stage: "backup", Result: "Pass", SubjectUID: "source-uid"},
			{ID: "backup-command", Stage: "backup", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed"},
			{ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending"},
		}}}
	if err := MigrationExecutionGateForStage(op, request.Stage); err != nil {
		t.Fatalf("bound single backup was rejected: %v", err)
	}
	if err := MigrationExecutionGateForStage(op, "restore"); err == nil {
		t.Fatal("backup exception or pending archive permitted restore")
	}
	op.Spec.Approvals[0].BackupCommandAcknowledged = false
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("revoked acknowledgement permitted backup")
	}
	op.Spec.Approvals[0].BackupCommandAcknowledged = true
	op.Status.Execution.Preflight.Checks[2].Result = "Fail"
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("known unavailable command permitted backup")
	}
	op.Status.Execution.Preflight.Checks[2].Result = "Unknown"
	op.Status.Execution.Preflight.Checks = append(op.Status.Execution.Preflight.Checks,
		ha.MigrationPreflightCheck{ID: "isolation", Stage: "restore", Result: "Unknown"})
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("unrelated unknown condition was ignored")
	}
}

func TestMigrationBackupGateRejectsMissingCommandOrArchiveCheck(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if _, err := acceptBackupRequest(ctx, kube, kube, op); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.SourceWorkload = &ha.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"}
	op.Status.Execution = &ha.MigrationExecutionStatus{ObservedGeneration: op.Generation,
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{{ID: "execution-readiness", Result: "Pass"}}}}
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("missing command and archive checks permitted backup")
	}
	op.Status.Execution.Preflight.Checks = append(op.Status.Execution.Preflight.Checks,
		ha.MigrationPreflightCheck{ID: "backup-command", Stage: "backup", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed"})
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("missing pending archive check permitted backup")
	}
	op.Status.Execution.Preflight.Checks = append(op.Status.Execution.Preflight.Checks,
		ha.MigrationPreflightCheck{ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending"})
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("missing source backup observation permitted backup")
	}
	op.Status.Execution.Preflight.Checks = append(op.Status.Execution.Preflight.Checks,
		ha.MigrationPreflightCheck{ID: "source-backup", Stage: "backup", Result: "Pass", Reason: "ProtectedBackupScopeObserved", SubjectUID: "source-uid"})
	if err := MigrationExecutionGateForStage(op, "backup"); err != nil {
		t.Fatalf("bound backup with both checks rejected: %v", err)
	}
}

func TestBackupGateRequiresSourceObservationBoundToWorkload(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if _, err := acceptBackupRequest(ctx, kube, kube, op); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.SourceWorkload = &ha.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"}
	op.Status.Execution = &ha.MigrationExecutionStatus{ObservedGeneration: op.Generation,
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "backup-command", Stage: "backup", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed"},
			{ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending"},
			{ID: "source-backup", Stage: "backup", Result: "Pass", Reason: "ProtectedBackupScopeObserved", SubjectUID: "source-uid"},
		}}}
	if err := MigrationExecutionGateForStage(op, "backup"); err != nil {
		t.Fatalf("bound source rejected: %v", err)
	}
	check := &op.Status.Execution.Preflight.Checks[3]
	for _, uid := range []string{"", "replacement"} {
		check.SubjectUID = uid
		if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
			t.Fatalf("source UID %q accepted", uid)
		}
	}
	check.SubjectUID, check.Stage = "source-uid", "restore"
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("source check for wrong stage accepted")
	}
	check.Stage = "backup"
	archive := &op.Status.Execution.Preflight.Checks[2]
	archive.Result, archive.Reason = "Pass", "ArchiveEvidenceVerified"
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("nonexistent archive accepted as verified")
	}
}

func TestProductionStartRechecksRevokedBackupApproval(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.Approvals[0].Approved = false
	op.Spec.SourceWorkload = &ha.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"}
	if err := kube.Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	op.Status.Execution = &ha.MigrationExecutionStatus{ObservedGeneration: op.Generation, Preflight: &ha.MigrationPreflightStatus{Ready: true,
		Checks: []ha.MigrationPreflightCheck{{ID: "execution-readiness", Result: "Pass"},
			{ID: "source-backup", Stage: "backup", Result: "Pass", SubjectUID: "source-uid"},
			{ID: "backup-command", Stage: "backup", Result: "Pass"},
			{ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending"}}}}
	if err := kube.Status().Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	executor := &homelabMigrationExecutor{reader: kube, writer: kube, scheme: kube.Scheme(), options: HomelabExecutionOptions{Image: "image", ServiceAccount: "worker"}}
	err = executor.Start(ctx, op, *request)
	if err == nil || !strings.Contains(err.Error(), "approval or bindings") {
		t.Fatalf("revoked approval did not block production start: %v", err)
	}
}

func TestProductionStartRejectsReplacedSourceWorkload(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if err := appsv1.AddToScheme(kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Status.Execution = &ha.MigrationExecutionStatus{ObservedGeneration: op.Generation, Preflight: &ha.MigrationPreflightStatus{Ready: true,
		Checks: []ha.MigrationPreflightCheck{{ID: "execution-readiness", Result: "Pass"},
			{ID: "source-backup", Stage: "backup", Result: "Pass", SubjectUID: "source-uid"},
			{ID: "backup-command", Stage: "backup", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed"},
			{ID: "archive-profile", Stage: "restore", Result: "Unknown", Reason: "ArchivePending"}}}}
	if err := kube.Status().Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	replacement := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: op.Namespace, UID: "replacement"}}
	if err := kube.Create(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	executor := &homelabMigrationExecutor{reader: kube, writer: kube, scheme: kube.Scheme(), options: HomelabExecutionOptions{Image: "image", ServiceAccount: "worker"}}
	err = executor.Start(ctx, op, *request)
	if err == nil || !strings.Contains(err.Error(), "source identity") {
		t.Fatalf("replaced source did not block production start: %v", err)
	}
}

func TestPublishedBackupPreflightRequiresObservedSource(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if _, err := acceptBackupRequest(ctx, kube, kube, op); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	(&HomeAssistantMigrationReconciler{}).publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	status := op.Status.Execution.Preflight
	if status.Ready {
		t.Fatal("unobserved source left backup preflight ready")
	}
	for _, check := range status.Checks {
		if check.ID == "source-backup" && check.Result == "Unknown" {
			return
		}
	}
	t.Fatalf("missing source observation: %#v", status)
}

func TestPublishedBackupPreflightRejectsPlaintextBoundSource(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/config" {
			_, _ = w.Write([]byte(`{"version":"2027.1.0"}`))
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]any{"type": "auth_required"})
		var auth map[string]any
		if conn.ReadJSON(&auth) != nil {
			return
		}
		_ = conn.WriteJSON(map[string]any{"type": "auth_ok"})
		var command map[string]any
		if conn.ReadJSON(&command) != nil {
			return
		}
		var result any
		switch command["type"] {
		case "backup/config/info":
			result = map[string]any{"schedule": map[string]any{"recurrence": "daily"}, "agents": map[string]any{"backup.local": map[string]any{"protected": true}}, "create_backup": map[string]any{"include_database": true, "agent_ids": []string{"backup.local"}, "password": "private-key", "include_addons": nil, "include_all_addons": false, "include_folders": nil}}
		case "backup/agents/info":
			result = map[string]any{"agents": []any{map[string]any{"agent_id": "backup.local"}}}
		default:
			t.Errorf("unexpected source operation %v", command["type"])
			return
		}
		_ = conn.WriteJSON(map[string]any{"id": command["id"], "type": "result", "success": true, "result": result})
	}))
	defer server.Close()
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if err := appsv1.AddToScheme(kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	include, all := true, false
	scope, err := migrationpkg.BackupScopeDigest(&migrationpkg.BackupPreflight{Status: "Ready", Protected: true,
		IncludeDatabase: &include, IncludeAllAddons: &all, IncludeAddons: json.RawMessage(`null`),
		IncludeFolders: json.RawMessage(`null`), AgentIDs: []string{"backup.local"}})
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.SourceID, op.Spec.SourceEndpoint, op.Spec.BackupScopeDigest = server.URL, server.URL, scope
	op.Spec.SourceWorkload = &ha.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"}
	for i := range op.Spec.Approvals {
		op.Spec.Approvals[i].ScopeDigest = scope
	}
	if err := kube.Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	source := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: op.Namespace, UID: "source-uid"}}
	if err := kube.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := acceptBackupRequest(ctx, kube, kube, op); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	(&HomeAssistantMigrationReconciler{Client: kube, APIReader: kube}).publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	if op.Status.Execution.Preflight.Ready {
		t.Fatalf("plaintext source accepted: %#v", op.Status.Execution.Preflight)
	}
	foundSource := false
	for _, check := range op.Status.Execution.Preflight.Checks {
		if check.ID == "" || check.Stage == "" || check.Reason == "" ||
			(check.Result != "Pass" && check.Result != "Fail" && check.Result != "Unknown") ||
			(check.Result != "Pass" && check.Remediation == "") {
			t.Fatalf("incomplete published check: %#v", check)
		}
		if check.ID == "source-backup" {
			foundSource = check.Reason == "SecureSourceTransportRequired" && check.Result == "Unknown"
		}
	}
	if !foundSource {
		t.Fatal("source check did not explain the transport requirement")
	}
	public, err := json.Marshal(op.Status.Execution.Preflight)
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{"sensitive-token", "private-key", server.URL} {
		if strings.Contains(string(public), sensitive) {
			t.Fatal("published preflight exposed source data or credentials")
		}
	}
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("plaintext source passed the backup gate")
	}
}

func TestOnboardingGateRequiresArchiveCheckForEachStage(t *testing.T) {
	for _, stage := range []string{"upload", "restore"} {
		t.Run(stage, func(t *testing.T) {
			op := &ha.HomeAssistantMigration{
				Spec: ha.HomeAssistantMigrationSpec{ExecutionRequests: []ha.MigrationExecutionRequest{{Stage: stage}}},
				Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{Preflight: &ha.MigrationPreflightStatus{
					Ready: true, Checks: []ha.MigrationPreflightCheck{{ID: "execution-readiness", Result: "Pass"}},
				}}},
			}
			if err := MigrationExecutionGateForStage(op, stage); err == nil {
				t.Fatal("missing archive check permitted onboarding")
			}
		})
	}
}

func TestPublishedBackupPreflightKeepsCommandUnknown(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if _, err := acceptBackupRequest(ctx, kube, kube, op); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	reconciler := &HomeAssistantMigrationReconciler{}
	reconciler.publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	status := op.Status.Execution.Preflight
	if status.Ready || !backupCommandAcknowledged(op) {
		t.Fatalf("unobserved source or acknowledgement was misstated: %#v", status)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "backup-command" {
			found = true
			if check.Result != "Unknown" || check.Stage != "backup" || check.Reason == "" || check.Remediation == "" {
				t.Fatalf("command availability was misstated: %#v", check)
			}
		}
	}
	if !found {
		t.Fatal("published preflight omitted the unconfirmed command")
	}
	op.Spec.Approvals[0].BackupCommandAcknowledged = false
	reconciler.publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	if op.Status.Execution.Preflight.Ready {
		t.Fatal("revoked acknowledgement left preflight ready")
	}
}

func TestPublishedLegacyBackupCannotSkipUnconfirmedCommand(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	// Historical requests remain readable but do not grant the new exception.
	op.Spec.ExecutionRequests[0].BackupCommandAcknowledged = false
	op.Spec.ExecutionRequests[0].RequestID, err = migrationprotocol.RequestID(op.Spec.ExecutionRequests[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := migrationprotocol.ValidateAccepted(op); err != nil {
		t.Fatalf("historical accepted request no longer readable: %v", err)
	}
	(&HomeAssistantMigrationReconciler{}).publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	status := op.Status.Execution.Preflight
	if status.Ready {
		t.Fatal("legacy backup bypassed explicit command acknowledgement")
	}
	foundCommand, foundPending := false, false
	for _, check := range status.Checks {
		if check.ID == "backup-command" && check.Result == "Unknown" && check.Reason == "CommandAvailabilityUnconfirmed" {
			foundCommand = true
		}
		if check.ID == "archive-profile" && check.Result == "Unknown" && check.Reason == "ArchivePending" {
			foundPending = true
		}
	}
	if !foundCommand || !foundPending {
		t.Fatalf("missing warning or pending archive: %#v (original %s)", status, request.RequestID)
	}
}

func TestPublishedRestorePreflightDoesNotAssumeArchiveVerification(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	request, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	op.Spec.ExecutionRequests = append(op.Spec.ExecutionRequests, ha.MigrationExecutionRequest{Stage: "upload"})
	reconciler := &HomeAssistantMigrationReconciler{}
	reconciler.publishCompleteExecutionPreflight(ctx, op, "Preparing", "ExecutionAttemptNotStarted")
	status := op.Status.Execution.Preflight
	if status.Ready {
		t.Fatal("unobserved archive validation was treated as ready")
	}
	for _, check := range status.Checks {
		if check.ID == "archive-profile" {
			if check.Result != "Unknown" || check.Stage != "restore" || check.Reason == "" || check.Remediation == "" {
				t.Fatalf("unsafe archive status: %#v", check)
			}
			return
		}
	}
	t.Fatal("preflight omitted unverified archive for upload")
}

func TestMigrationExecutionGateRejectsStaleGeneration(t *testing.T) {
	op := &ha.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Generation: 3},
		Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
			ObservedGeneration: 2,
			Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
				{ID: "execution-readiness", Result: "Pass"},
			}},
		}},
	}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("stale preflight allowed execution")
	}
	op.Status.Execution.ObservedGeneration = op.Generation
	if err := MigrationExecutionGate(op); err != nil {
		t.Fatalf("current preflight rejected: %v", err)
	}
}

func TestStageGateRejectsStaleGenerationWithoutCLI(t *testing.T) {
	for _, stage := range []string{"backup", "restore"} {
		t.Run(stage, func(t *testing.T) {
			op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Generation: 3},
				Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
					ObservedGeneration: 2, Preflight: &ha.MigrationPreflightStatus{Ready: true,
						Checks: []ha.MigrationPreflightCheck{{ID: "execution-readiness", Result: "Pass"}}}}}}
			if err := MigrationExecutionGateForStage(op, stage); err == nil {
				t.Fatal("stale controller status permitted dispatch")
			}
			op.Status.Execution.ObservedGeneration = op.Generation
			if err := MigrationExecutionGateForStage(op, stage); err != nil {
				t.Fatalf("fresh controller evidence unexpectedly required CLI: %v", err)
			}
		})
	}
}

func TestMigrationExecutionGateRequiresSafetyAndProbe(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err != nil {
		t.Fatal(err)
	}
	op.Status.Execution.Preflight.Checks[0].Result = "Unknown"
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("unknown readiness allowed worker execution")
	}
}

func TestMigrationExecutionGateDoesNotTreatUnknownCommandAsApproval(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "backup-command", Result: "Unknown", Reason: "CommandAvailabilityUnconfirmed"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("unknown backup command enabled dispatch without a bound approval")
	}
}

func TestProductionWorkerRequiresExecutionGate(t *testing.T) {
	op := &ha.HomeAssistantMigration{}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("production execution accepted without preflight")
	}
}

func TestMigrationExecutionGateRejectsNonPassingPublishedChecks(t *testing.T) {
	for _, id := range []string{"isolation", "execution-safety"} {
		for _, result := range []string{"Fail", "Unknown"} {
			t.Run(id+"/"+result, func(t *testing.T) {
				op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
					Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
						{ID: "execution-readiness", Result: "Pass"},
						{ID: id, Result: result},
					}},
				}}}
				if err := MigrationExecutionGate(op); err == nil {
					t.Fatal("non-passing published check allowed execution")
				}
			})
		}
	}
}

func TestMigrationExecutionGateRejectsDuplicateChecks(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "isolation", Result: "Pass"},
			{ID: "isolation", Result: "Fail"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("duplicate check allowed execution")
	}
}

func TestMigrationExecutionGateRejectsMalformedStageEvenWhenPass(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
			{ID: "isolation", Stage: "restroe", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("invalid stage on a passing check allowed execution")
	}
}

func TestMigrationExecutionGateRejectsUnknownExecutionStage(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGateForStage(op, "restroe"); err == nil {
		t.Fatal("invalid execution stage allowed")
	}
}

func TestMigrationExecutionGateRejectsWhitespaceIdentity(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"}, {ID: " ", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGateForStage(op, "backup"); err == nil {
		t.Fatal("unnamed check allowed execution")
	}
}

func TestMigrationExecutionGateRejectsDisabledOrInvalidExecutionProfile(t *testing.T) {
	op := &ha.HomeAssistantMigration{Status: ha.HomeAssistantMigrationStatus{Execution: &ha.MigrationExecutionStatus{
		Preflight: &ha.MigrationPreflightStatus{Ready: true, Checks: []ha.MigrationPreflightCheck{
			{ID: "execution-readiness", Result: "Pass"},
		}},
	}}}
	if err := MigrationExecutionGate(op); err != nil {
		t.Fatal(err)
	}
	op.Status.Execution.Preflight.Ready = false
	if err := MigrationExecutionGate(op); err == nil {
		t.Fatal("non-ready execution profile allowed")
	}
}
