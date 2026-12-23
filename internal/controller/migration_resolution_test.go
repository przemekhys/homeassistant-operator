package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

type testResolutionObserver struct {
	calls   int
	result  migrationStageObservation
	failure bool
}

func TestHomelabExecutionExposesReadOnlyResolutionObserver(t *testing.T) {
	var observer migrationStageObserver = &homelabMigrationExecutor{}
	if _, ok := observer.(migrationResolutionObserver); !ok {
		t.Fatal("production execution does not handle confirmed backup observations")
	}
}

func TestHomelabResolutionRejectsReplacedSourceBeforeHARead(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if err := appsv1.AddToScheme(kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	addAcceptedResolutionReceipt(t, kube, op, *r)
	if err := kube.Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	replacement := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: op.Namespace, UID: "replacement"}}
	if err := kube.Create(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	executor := &homelabMigrationExecutor{reader: kube, writer: kube, scheme: kube.Scheme(), options: HomelabExecutionOptions{Enabled: true}}
	e := migrationprotocol.Evidence{Version: "v1", Stage: "backup", OperationUID: string(op.UID), RequestID: r.RequestID,
		SourceID: r.SourceID, TargetUID: r.Target.UID, BackupID: "job-id"}
	if err := migration.ValidateBackupOutcomeBinding(ctx, kube, op, "job-id"); err != nil {
		t.Fatalf("fixture receipt or credentials are not bound: %v", err)
	}
	if _, err := executor.ObserveExternalResult(ctx, op, *r, e); err == nil {
		t.Fatal("replacement source accepted for HA observation")
	}
}

func addAcceptedResolutionReceipt(t *testing.T, kube client.Client, op *ha.HomeAssistantMigration, r ha.MigrationExecutionRequest) {
	t.Helper()
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	op.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), op.Spec.ExecutionAttempts...)
	body, err := json.Marshal(migration.BackupDispatchReceipt{RequestID: r.RequestID, OperationUID: string(op.UID), TargetUID: r.Target.UID,
		ReportID: r.ReportID, ScopeDigest: r.ScopeDigest, SourceVersion: "2026.11.0", Phase: "Accepted", JobID: "job-id"})
	if err != nil {
		t.Fatal(err)
	}
	controller := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: migration.WorkerReceiptName(r.RequestID), Namespace: op.Namespace,
		OwnerReferences: []metav1.OwnerReference{{APIVersion: ha.GroupVersion.String(), Kind: "HomeAssistantMigration", Name: op.Name, UID: op.UID, Controller: &controller}}},
		Data: map[string]string{"receipt.json": string(body)}}
	if err := kube.Create(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
}

func TestBackupResolutionObservationDoesNotGrantMutation(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if err := batchv1.AddToScheme(kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	op.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), op.Spec.ExecutionAttempts...)
	if err := kube.Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	job, err := buildMigrationWorkerJob(kube.Scheme(), op, *r, "operator:test", "worker", "archive")
	if err != nil {
		t.Fatal(err)
	}
	job.CreationTimestamp = metav1.NewTime(time.Now().Add(-2 * time.Minute))
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	if err := kube.Create(ctx, job); err != nil {
		t.Fatal(err)
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "archive", Namespace: op.Namespace, UID: "pvc-uid"}}
	if err := controllerutil.SetControllerReference(op, pvc, kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	if err := kube.Create(ctx, pvc); err != nil {
		t.Fatal(err)
	}
	e := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: "backup", SourceID: r.SourceID, TargetUID: r.Target.UID, JobID: "actual-job"}
	calls := 0
	o := &migrationBackupQualification{migrationWorkerObserver: migrationWorkerObserver{reader: kube}, kube: kube, scheme: kube.Scheme(), options: BackupQualificationOptions{Image: "operator:test", ServiceAccount: "worker", VerifyIsolation: func(context.Context, *ha.HomeAssistantMigration) error { return nil }}, readResolution: func(_ context.Context, _ string, _ []byte, _ ha.MigrationExecutionRequest, _ migrationprotocol.Evidence) (migration.BackupResolutionObservation, error) {
		calls++
		return migration.BackupResolutionObservation{BackupID: "actual-job", AgentID: "backup.local", Size: 100}, nil
	}}
	if _, err := o.ObserveExternalResult(ctx, op, *r, e); err == nil {
		t.Fatal("indicated ID without accepted receipt started resolution")
	}
	jobs := &batchv1.JobList{}
	if err := kube.List(ctx, jobs, client.InNamespace(op.Namespace)); err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 1 {
		t.Fatal("unbound ID created an observation job")
	}
	for _, j := range jobs.Items {
		if j.Name == job.Name {
			continue
		}
		if !strings.Contains(strings.Join(j.Spec.Template.Spec.Containers[0].Args, " "), "--mode observe-backup") {
			t.Fatal("resolution created mutating worker")
		}
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	if len(op.Spec.ExecutionAttempts) != 1 || len(op.Spec.ExecutionDispatches) != 1 {
		t.Fatal("resolution changed execution history")
	}
	op.Spec.ExecutionDispatches = nil
	if _, err := o.ObserveExternalResult(ctx, op, *r, e); err == nil || calls != 0 {
		t.Fatal("foreign dispatch accepted")
	}
}

func TestBoundBackupResolutionSchedulesOnlyReadObservation(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	if err := batchv1.AddToScheme(kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	addAcceptedResolutionReceipt(t, kube, op, *r)
	if err := kube.Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	job, err := buildMigrationWorkerJob(kube.Scheme(), op, *r, "operator:test", "worker", "archive")
	if err != nil {
		t.Fatal(err)
	}
	job.CreationTimestamp = metav1.NewTime(time.Now().Add(-2 * time.Minute))
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	if err := kube.Create(ctx, job); err != nil {
		t.Fatal(err)
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "archive", Namespace: op.Namespace, UID: "pvc-uid"}}
	if err := controllerutil.SetControllerReference(op, pvc, kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	if err := kube.Create(ctx, pvc); err != nil {
		t.Fatal(err)
	}
	e := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: r.RequestID,
		Stage: "backup", SourceID: r.SourceID, TargetUID: r.Target.UID, BackupID: "job-id"}
	reads := 0
	observer := &migrationBackupQualification{migrationWorkerObserver: migrationWorkerObserver{reader: kube}, kube: kube, scheme: kube.Scheme(),
		options: BackupQualificationOptions{Image: "operator:test", ServiceAccount: "worker", VerifyIsolation: func(context.Context, *ha.HomeAssistantMigration) error { return nil }},
		readResolution: func(_ context.Context, _ string, _ []byte, _ ha.MigrationExecutionRequest, candidate migrationprotocol.Evidence) (migration.BackupResolutionObservation, error) {
			reads++
			if candidate.BackupID != "job-id" {
				t.Fatal("wrong candidate was read")
			}
			return migration.BackupResolutionObservation{BackupID: "job-id", AgentID: "backup.local", Size: 100}, nil
		}}
	result, err := observer.ObserveExternalResult(ctx, op, *r, e)
	if err != nil || reads != 1 || result.Verified || result.Phase != "Dispatching" {
		t.Fatalf("read-only observation was misstated: %#v reads=%d err=%v", result, reads, err)
	}
	jobs := &batchv1.JobList{}
	if err := kube.List(ctx, jobs, client.InNamespace(op.Namespace)); err != nil || len(jobs.Items) != 2 {
		t.Fatalf("expected one read-only continuation: jobs=%d err=%v", len(jobs.Items), err)
	}
	for _, current := range jobs.Items {
		if current.Name != job.Name && !strings.Contains(strings.Join(current.Spec.Template.Spec.Containers[0].Args, " "), "--mode observe-backup") {
			t.Fatal("resolution created a mutating worker")
		}
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil || len(op.Spec.ExecutionDispatches) != 1 {
		t.Fatal("resolution changed one-shot dispatch")
	}
}

func TestHomelabResolutionObservesBoundBackupWithoutDispatch(t *testing.T) {
	upgrader := websocket.Upgrader{}
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		reads.Add(1)
		var result any
		switch command["type"] {
		case "backup/config/info":
			result = map[string]any{"schedule": map[string]any{"recurrence": "daily"}, "agents": map[string]any{"backup.local": map[string]any{"protected": true}}, "create_backup": map[string]any{"include_database": true, "agent_ids": []string{"backup.local"}, "password": "sensitive-key", "include_addons": nil, "include_all_addons": false, "include_folders": nil}}
		case "backup/agents/info":
			result = map[string]any{"agents": []any{map[string]any{"agent_id": "backup.local"}}}
		case "backup/details":
			result = map[string]any{"agent_errors": map[string]any{}, "backup": map[string]any{"backup_id": "job-id", "date": "2026-11-16T12:00:00Z", "homeassistant_version": "2026.11.0", "with_automatic_settings": true, "database_included": true, "homeassistant_included": true, "folders": []any{}, "addons": []any{}, "failed_folders": []any{}, "failed_addons": []any{}, "failed_agent_ids": []any{}, "agents": map[string]any{"backup.local": map[string]any{"protected": true, "size": 123}}}}
		default:
			t.Errorf("unexpected mutating source operation %v", command["type"])
			return
		}
		_ = conn.WriteJSON(map[string]any{"id": command["id"], "type": "result", "success": true, "result": result})
	}))
	defer server.Close()
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	_ = appsv1.AddToScheme(kube.Scheme())
	_ = batchv1.AddToScheme(kube.Scheme())
	include, all := true, false
	scope, err := migration.BackupScopeDigest(&migration.BackupPreflight{Status: "Ready", Protected: true, IncludeDatabase: &include,
		IncludeAllAddons: &all, IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`), AgentIDs: []string{"backup.local"}})
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.SourceID, op.Spec.SourceEndpoint, op.Spec.BackupScopeDigest = server.URL, server.URL, scope
	for i := range op.Spec.Approvals {
		op.Spec.Approvals[i].ScopeDigest = scope
	}
	if err := kube.Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	addAcceptedResolutionReceipt(t, kube, op, *r)
	if err := kube.Update(ctx, op); err != nil {
		t.Fatal(err)
	}
	source := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: op.Namespace, UID: "source-uid"}}
	if err := kube.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	job, err := buildMigrationWorkerJob(kube.Scheme(), op, *r, "operator:test", "worker", "archive")
	if err != nil {
		t.Fatal(err)
	}
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	if err := kube.Create(ctx, job); err != nil {
		t.Fatal(err)
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "archive", Namespace: op.Namespace, UID: "pvc-uid"}}
	if err := controllerutil.SetControllerReference(op, pvc, kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	if err := kube.Create(ctx, pvc); err != nil {
		t.Fatal(err)
	}
	e := migrationprotocol.Evidence{Version: "v1", Stage: "backup", OperationUID: string(op.UID), RequestID: r.RequestID,
		SourceID: r.SourceID, TargetUID: r.Target.UID, BackupID: "job-id"}
	executor := &homelabMigrationExecutor{reader: kube, writer: kube, scheme: kube.Scheme(),
		options: HomelabExecutionOptions{Enabled: true, Image: "operator:test", ServiceAccount: "worker"}}
	observed, err := executor.ObserveExternalResult(ctx, op, *r, e)
	if err != nil || reads.Load() == 0 || observed.Verified || observed.Phase != "Dispatching" {
		t.Fatalf("production observation failed or claimed success: %#v reads=%d err=%v", observed, reads.Load(), err)
	}
	jobs := &batchv1.JobList{}
	if err := kube.List(ctx, jobs, client.InNamespace(op.Namespace)); err != nil || len(jobs.Items) != 2 {
		t.Fatalf("expected a single read-only continuation: %d %v", len(jobs.Items), err)
	}
	for _, current := range jobs.Items {
		if current.Name != job.Name && !strings.Contains(strings.Join(current.Spec.Template.Spec.Containers[0].Args, " "), "--mode observe-backup") {
			t.Fatal("resolution started a mutating worker")
		}
	}
}

func (o *testResolutionObserver) Observe(context.Context, *ha.HomeAssistantMigration, ha.MigrationExecutionRequest) (migrationStageObservation, error) {
	return migrationStageObservation{}, errors.New("lost response")
}
func (o *testResolutionObserver) ObserveExternalResult(_ context.Context, _ *ha.HomeAssistantMigration, _ ha.MigrationExecutionRequest, _ migrationprotocol.Evidence) (migrationStageObservation, error) {
	o.calls++
	if o.failure {
		return migrationStageObservation{}, errors.New("private error")
	}
	return o.result, nil
}

func TestResolutionEvidenceBindsImmutableConfigMap(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	addAcceptedResolutionReceipt(t, kube, op, *r)
	e := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: "backup", SourceID: r.SourceID, TargetUID: r.Target.UID, BackupID: "job-id"}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "external-evidence", Namespace: op.Namespace, UID: "evidence-uid"}, Immutable: &yes, Data: map[string]string{"result.json": string(b)}}
	if err := kube.Create(ctx, cm); err != nil {
		t.Fatal(err)
	}
	resolution := ha.MigrationResolution{Version: "v1", Stage: "backup", RequestID: r.RequestID, Decision: "ObserveExternalResult", EvidenceRef: &ha.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: cm.Name, UID: string(cm.UID), Key: "result.json"}}
	if _, err := readMigrationResolutionEvidence(ctx, kube, op, *r, resolution); err != nil {
		t.Fatal(err)
	}
	observer := &testResolutionObserver{result: migrationStageObservation{Phase: "Accepted", JobID: "job-id", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: r.Stage, SourceID: r.SourceID, TargetUID: r.Target.UID}}
	op.Spec.Resolutions = []ha.MigrationResolution{resolution}
	wrapped := resolutionAwareObserver{reader: kube, delegate: observer}
	result, err := wrapped.Observe(ctx, op, *r)
	if err != nil || observer.calls != 1 || result.JobID != "job-id" {
		t.Fatal("read-only observation did not resume", err)
	}
	observer.result.JobID = "foreign-job"
	if _, err := wrapped.Observe(ctx, op, *r); err == nil {
		t.Fatal("foreign observed job accepted")
	}
	observer.result.JobID = "job-id"
	observer.failure = true
	if _, err := wrapped.Observe(ctx, op, *r); err == nil || strings.Contains(err.Error(), "private error") {
		t.Fatal("unavailable result accepted or leaked")
	}
	foreign := resolution
	ref := *resolution.EvidenceRef
	ref.UID = "foreign"
	foreign.EvidenceRef = &ref
	if _, err := readMigrationResolutionEvidence(ctx, kube, op, *r, foreign); err == nil {
		t.Fatal("foreign UID accepted")
	}
	e.TargetUID = "foreign"
	b, _ = json.Marshal(e)
	cm.Data["result.json"] = string(b)
	if err := kube.Update(ctx, cm); err != nil {
		t.Fatal(err)
	}
	if _, err := readMigrationResolutionEvidence(ctx, kube, op, *r, resolution); err == nil {
		t.Fatal("foreign target accepted")
	}
	before := observer.calls
	if _, err := wrapped.Observe(ctx, op, *r); err == nil || observer.calls != before {
		t.Fatal("foreign evidence reached observer")
	}
	op.Spec.Resolutions = append(op.Spec.Resolutions, resolution)
	if _, err := wrapped.Observe(ctx, op, *r); err == nil {
		t.Fatal("ambiguous set of observations accepted")
	}
}

func TestResolutionCannotPromoteHintWithoutDispatchReceiptAfterRestart(t *testing.T) {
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
	op.Spec.ExecutionDispatches = append([]ha.MigrationExecutionAttempt(nil), op.Spec.ExecutionAttempts...)
	evidence := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: request.RequestID,
		Stage: "backup", SourceID: request.SourceID, TargetUID: request.Target.UID, BackupID: "similar-scheduled-backup"}
	body, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	immutable := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "candidate", Namespace: op.Namespace, UID: "candidate-uid"},
		Immutable: &immutable, Data: map[string]string{"result.json": string(body)}}
	if err := kube.Create(ctx, cm); err != nil {
		t.Fatal(err)
	}
	op.Spec.Resolutions = []ha.MigrationResolution{{Version: "v1", Stage: "backup", RequestID: request.RequestID,
		Decision: "ObserveExternalResult", EvidenceRef: &ha.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: cm.Name, UID: string(cm.UID), Key: "result.json"}}}
	// A collaborator claiming success cannot turn an operator-supplied ID into
	// evidence that the ID came from the original dispatch.
	result := migrationStageObservation{Phase: "Verified", Verified: true, JobID: evidence.BackupID,
		OperationUID: string(op.UID), RequestID: request.RequestID, Stage: "backup", SourceID: request.SourceID,
		TargetUID: request.Target.UID, ScopeDigest: request.ScopeDigest, VerificationDigest: request.VerificationDigest,
		ArchiveDigest: "sha256:" + strings.Repeat("d", 64), ArchiveRef: &ha.MigrationObjectReference{Name: "archive", UID: "archive-uid"}, ArchivePVCUID: "pvc-uid"}
	for restart := 0; restart < 2; restart++ {
		op.Status = ha.HomeAssistantMigrationStatus{}
		observer := &testResolutionObserver{result: result}
		phase, _, _ := migrationModelPhase(ctx, op, resolutionAwareObserver{reader: kube, delegate: observer})
		if phase != "Unknown" || observer.calls != 0 {
			t.Fatalf("unbound ID promoted after restart %d: phase=%s calls=%d", restart, phase, observer.calls)
		}
		if len(op.Spec.ExecutionDispatches) != 1 || len(op.Spec.ExecutionRequests) != 1 {
			t.Fatal("resolution changed one-shot history")
		}
	}
}

func TestResolutionRequiresCompleteMatchingAcceptedReceipt(t *testing.T) {
	for _, scenario := range []string{"dispatching", "other backup", "missing source version", "foreign owner", "wrong owner kind"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			kube, op := requestTestObjects(t)
			r, err := acceptBackupRequest(ctx, kube, kube, op)
			if err != nil {
				t.Fatal(err)
			}
			if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
				t.Fatal(err)
			}
			addAcceptedResolutionReceipt(t, kube, op, *r)
			cm := &corev1.ConfigMap{}
			if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: migration.WorkerReceiptName(r.RequestID)}, cm); err != nil {
				t.Fatal(err)
			}
			var receipt migration.BackupDispatchReceipt
			if err := json.Unmarshal([]byte(cm.Data["receipt.json"]), &receipt); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "dispatching":
				receipt.Phase = "Dispatching"
			case "other backup":
				receipt.JobID = "similar-job"
			case "missing source version":
				receipt.SourceVersion = ""
			case "foreign owner":
				cm.OwnerReferences[0].UID = "other"
			case "wrong owner kind":
				cm.OwnerReferences[0].Kind = "Other"
			}
			body, _ := json.Marshal(receipt)
			cm.Data["receipt.json"] = string(body)
			if err := kube.Update(ctx, cm); err != nil {
				t.Fatal(err)
			}
			e := migrationprotocol.Evidence{Version: "v1", Stage: "backup", OperationUID: string(op.UID),
				RequestID: r.RequestID, SourceID: r.SourceID, TargetUID: r.Target.UID, BackupID: "job-id"}
			if boundResolutionBackupReceipt(ctx, kube, op, *r, e) {
				t.Fatal("incomplete or foreign receipt established provenance")
			}
		})
	}
}

func TestResolutionAbortBlocksAllStagesWithoutSuccess(t *testing.T) {
	op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{UID: "operation"}, Spec: ha.HomeAssistantMigrationSpec{ExecutionProtocol: "v1", SourceID: "source", Target: ha.MigrationTarget{UID: "target"}}}
	r := ha.MigrationExecutionRequest{Stage: "backup", RequestID: "request", OperationUID: "operation", SourceID: "source", Target: op.Spec.Target}
	op.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{r}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	op.Spec.Resolutions = []ha.MigrationResolution{{Version: "v1", Stage: "backup", RequestID: r.RequestID, Decision: "Abort"}}
	phase, reason, err := migrationModelPhase(context.Background(), op, &modelTestExecutor{})
	if err != nil || phase != "Blocked" || reason != "AbortRequested" {
		t.Fatalf("phase=%s reason=%s err=%v", phase, reason, err)
	}
}

func TestResolutionAbortPreservesAcceptedHistoryAfterStatusLoss(t *testing.T) {
	op := &ha.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{UID: "operation"},
		Spec: ha.HomeAssistantMigrationSpec{
			ExecutionProtocol: "v1", SourceID: "source", Target: ha.MigrationTarget{UID: "target"},
			ExecutionRequests: []ha.MigrationExecutionRequest{{
				Stage: "upload", RequestID: "request", OperationUID: "operation", SourceID: "source", Target: ha.MigrationTarget{UID: "target"},
			}},
			ExecutionAttempts:   []ha.MigrationExecutionAttempt{{Stage: "upload", RequestID: "request"}},
			ExecutionDispatches: []ha.MigrationExecutionAttempt{{Stage: "upload", RequestID: "request"}},
			Resolutions:         []ha.MigrationResolution{{Version: "v1", Stage: "upload", RequestID: "request", Decision: "Abort"}},
		},
	}
	phase, reason, err := migrationModelPhase(context.Background(), op, &modelTestExecutor{})
	if err != nil || phase != "Blocked" || reason != "AbortRequested" {
		t.Fatalf("phase=%s reason=%s err=%v", phase, reason, err)
	}
	if len(op.Spec.ExecutionRequests) != 1 || len(op.Spec.ExecutionAttempts) != 1 || len(op.Spec.ExecutionDispatches) != 1 {
		t.Fatalf("abort erased accepted history: %#v", op.Spec)
	}
}

func TestResolutionReconstructsVerifiedStageAfterStatusLoss(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	addAcceptedResolutionReceipt(t, kube, op, *r)
	archive := "sha256:" + strings.Repeat("d", 64)
	ref := &ha.MigrationObjectReference{Name: "descriptor", UID: "descriptor-uid"}
	e := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: r.Stage, SourceID: r.SourceID, TargetUID: r.Target.UID, JobID: "job-id", ArchiveDescriptorRef: ref, ArchiveDigest: archive}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "evidence", Namespace: op.Namespace, UID: "evidence-uid"}, Immutable: &yes, Data: map[string]string{"evidence.json": string(b)}}
	if err := kube.Create(ctx, cm); err != nil {
		t.Fatal(err)
	}
	op.Spec.Resolutions = []ha.MigrationResolution{{Version: "v1", Stage: r.Stage, RequestID: r.RequestID, Decision: "ObserveExternalResult", EvidenceRef: &ha.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: cm.Name, UID: string(cm.UID), Key: "evidence.json"}}}
	verified := migrationStageObservation{Phase: "Verified", Verified: true, JobID: "job-id", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: r.Stage, SourceID: r.SourceID, TargetUID: r.Target.UID, ArchiveDigest: archive, ArchiveRef: ref, ArchivePVCUID: "pvc-uid", ScopeDigest: r.ScopeDigest, VerificationDigest: r.VerificationDigest}
	for i := 0; i < 2; i++ {
		op.Status = ha.HomeAssistantMigrationStatus{}
		observer := &testResolutionObserver{result: verified}
		phase, reason, err := migrationModelPhase(ctx, op, resolutionAwareObserver{reader: kube, delegate: observer})
		if err != nil || phase != "BackupReady" || reason != "UploadRequestMissing" || observer.calls != 1 {
			t.Fatalf("restart %d phase=%s reason=%s err=%v", i, phase, reason, err)
		}
	}
	verified.ArchiveDigest = "sha256:" + strings.Repeat("e", 64)
	phase, _, err := migrationModelPhase(ctx, op, resolutionAwareObserver{reader: kube, delegate: &testResolutionObserver{result: verified}})
	if err == nil || phase != "Unknown" {
		t.Fatal("foreign archive qualified")
	}
}
