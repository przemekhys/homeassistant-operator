package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/client/config"
)

// recoveryMockHA speaks the HA HTTP and websocket protocols, and deliberately
// loses the first generate response after accepting the command.
type recoveryMockHA struct {
	calls atomic.Int32
}

func (s *recoveryMockHA) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/config" {
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "2026.11.0"})
		return
	}
	if r.URL.Path != "/api/websocket" {
		http.NotFound(w, r)
		return
	}
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.WriteJSON(map[string]any{"type": "auth_required"})
	var auth map[string]any
	if conn.ReadJSON(&auth) != nil || auth["access_token"] != "synthetic-token" {
		return
	}
	_ = conn.WriteJSON(map[string]any{"type": "auth_ok"})
	var cmd map[string]any
	if conn.ReadJSON(&cmd) != nil {
		return
	}
	var result any
	switch cmd["type"] {
	case "backup/config/info":
		result = map[string]any{"schedule": map[string]any{"recurrence": "daily"}, "agents": map[string]any{"backup.local": map[string]any{"protected": true}}, "create_backup": map[string]any{"include_database": true, "agent_ids": []string{"backup.local"}, "password": "synthetic-recovery-key", "include_addons": nil, "include_all_addons": false, "include_folders": nil}}
	case "backup/agents/info":
		result = map[string]any{"agents": []any{map[string]any{"agent_id": "backup.local"}}}
	case "config/entity_registry/get":
		result = map[string]any{"entity_id": "todo.example", "unique_id": "todo", "platform": "local_todo"}
	case "get_states":
		result = []any{map[string]any{"entity_id": "todo.example", "state": "0"}}
	case "todo/item/list":
		result = map[string]any{"items": []any{}}
	case "backup/generate_with_automatic_settings":
		if s.calls.Add(1) == 1 {
			return // The command reached HA, but its response was lost.
		}
		result = map[string]any{"backup_job_id": "second-job"}
	default:
		return
	}
	_ = conn.WriteJSON(map[string]any{"id": cmd["id"], "type": "result", "success": true, "result": result})
}

// TestMigrationRecoveryRetryOnCluster exercises the packaged CLI and durable
// Kubernetes objects in a disposable cluster, with a networked HA mock and the
// worker executable. It does not qualify real HA, the manager, or worker Pods.
func TestMigrationRecoveryRetryOnCluster(t *testing.T) {
	if os.Getenv("HA_MIGRATION_RECOVERY_CLUSTER") != "true" {
		t.Skip("requires an explicitly isolated recovery test cluster")
	}
	binary := os.Getenv("HA_MIGRATION_RECOVERY_CLI")
	worker := os.Getenv("HA_MIGRATION_RECOVERY_WORKER")
	kubeconfig := os.Getenv("KUBECONFIG")
	expectedContext := os.Getenv("HA_MIGRATION_RECOVERY_K3D_CONTEXT")
	if binary == "" || worker == "" || kubeconfig == "" || !strings.HasPrefix(expectedContext, "k3d-") {
		t.Fatal("isolated KUBECONFIG, migration CLI and worker binaries, and k3d context are required")
	}
	config, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil || config.CurrentContext != expectedContext {
		t.Fatal("recovery test refuses a different or unavailable Kubernetes context")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	scheme := runtime.NewScheme()
	if err := ha.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cfg, err := ctrlconfig.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	kube, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "migration-recovery-e2e-"}}
	if err := kube.Create(ctx, ns); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { backupCleanupNamespace(t, kube, ns) })
	create := func(obj client.Object) {
		t.Helper()
		if err := kube.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "source-token", Namespace: ns.Name}, Data: map[string][]byte{"token": []byte("synthetic-token")}}
	key := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "recovery-key", Namespace: ns.Name}, Data: map[string][]byte{"key": []byte("synthetic-recovery-key")}}
	create(token)
	create(key)
	mock := &recoveryMockHA{}
	server := httptest.NewServer(mock)
	defer server.Close()
	yes, no := true, false
	scope, err := migration.BackupScopeDigest(&migration.BackupPreflight{Status: "Ready", Protected: true,
		IncludeDatabase: &yes, IncludeAllAddons: &no, AgentIDs: []string{"backup.local"},
		IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`)})
	if err != nil {
		t.Fatal(err)
	}
	projection, err := migrationprotocol.ProjectionDigest("TodoItems", "todo.example", []byte(`{"entityId":"todo.example","items":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	old := testutil.ValidOperation()
	old.Namespace, old.UID = ns.Name, ""
	old.Spec.SourceID, old.Spec.SourceEndpoint = server.URL, server.URL
	old.Spec.BackupScopeDigest = scope
	old.Spec.Verification[0].ExpectedDigest = projection
	create(old)
	approve := func(op *ha.HomeAssistantMigration) {
		t.Helper()
		if _, err := migration.ApproveStage(ctx, kube, ns.Name, op.Name, "backup-settings-stable"); err != nil {
			t.Fatal(err)
		}
		if _, err := migration.ApproveStage(ctx, kube, ns.Name, op.Name, "backup", true); err != nil {
			t.Fatal(err)
		}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
			t.Fatal(err)
		}
	}
	accept := func(op *ha.HomeAssistantMigration) ha.MigrationExecutionRequest {
		t.Helper()
		r := testutil.AcceptedBackupRequest(op)
		r.SourceToken.UID, r.SourceToken.ResourceVersion = string(token.UID), token.ResourceVersion
		r.RecoveryKey.UID, r.RecoveryKey.ResourceVersion = string(key.UID), key.ResourceVersion
		r.BackupCommandAcknowledged = true
		var err error
		r.RequestID, err = migrationprotocol.RequestID(r)
		if err != nil || migrationprotocol.ValidateNewRequest(op, r) != nil {
			t.Fatalf("invalid request: %v", err)
		}
		op.Spec.ExecutionRequests = append(op.Spec.ExecutionRequests, r)
		op.Spec.ExecutionAttempts = append(op.Spec.ExecutionAttempts, ha.MigrationExecutionAttempt{Stage: "backup", RequestID: r.RequestID})
		if err := kube.Update(ctx, op); err != nil {
			t.Fatal(err)
		}
		return r
	}
	approve(old)
	first := accept(old)
	runWorker := func(op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest) error {
		t.Helper()
		cmd := exec.CommandContext(ctx, worker, "--namespace", ns.Name, "--migration", op.Name, "--stage", "backup", "--request-id", request.RequestID)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("worker returned: %s", output)
		}
		return err
	}
	if err := runWorker(old, first); err == nil || mock.calls.Load() != 1 {
		t.Fatalf("lost response was not preserved: calls=%d err=%v", mock.calls.Load(), err)
	}
	if err := runWorker(old, first); err == nil || mock.calls.Load() != 1 {
		t.Fatal("worker restart repeated unknown backup")
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(old), old); err != nil {
		t.Fatal(err)
	}
	before := old.Spec.DeepCopy()
	receipt := &corev1.ConfigMap{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: migration.WorkerReceiptName(first.RequestID)}, receipt); err != nil {
		t.Fatal(err)
	}
	receiptData := receipt.Data["receipt.json"]
	observe := func(name, candidate string) migration.BackupOutcomeView {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, "backup-outcome", "observe", "--namespace", ns.Name, "--name", name, "--backup-id", candidate, "--confirm")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("observation CLI failed: %v: %s", err, output)
		}
		var view migration.BackupOutcomeView
		if err := json.Unmarshal(output, &view); err != nil {
			t.Fatalf("invalid observation response: %v", err)
		}
		return view
	}
	view := observe(old.Name, "unverified-id")
	if view.State != "Unknown" {
		t.Fatalf("unproven backup was accepted: %#v", view)
	}
	next := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "retry", Namespace: ns.Name}, Spec: *old.Spec.DeepCopy()}
	next.Spec.ExecutionRequests, next.Spec.ExecutionAttempts, next.Spec.ExecutionDispatches, next.Spec.Approvals = nil, nil, nil, nil
	next.Spec.ArchiveStorage = &ha.MigrationArchiveStorage{PVCName: "new-archive", DescriptorName: "new-descriptor"}
	create(next)
	cmd := exec.CommandContext(ctx, binary, "backup-outcome", "retry", "--namespace", ns.Name, "--name", old.Name, "--new-name", next.Name, "--confirm", "--acknowledge-duplicate-risk")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("retry CLI failed: %v: %s", err, output)
	}
	if mock.calls.Load() != 1 {
		t.Fatal("risk acknowledgement itself dispatched backup")
	}
	approve(next)
	second := accept(next)
	if second.RequestID == first.RequestID || second.OperationUID == first.OperationUID {
		t.Fatal("new attempt reused historical identity")
	}
	if err := runWorker(next, second); err != nil || mock.calls.Load() != 2 {
		t.Fatalf("separately approved backup failed: calls=%d err=%v", mock.calls.Load(), err)
	}
	if err := runWorker(next, second); err == nil || mock.calls.Load() != 2 {
		t.Fatal("new attempt dispatched more than once")
	}
	view = observe(next.Name, "second-job")
	if view.State != "ObservationRequested" || view.Reason != "ArchiveVerificationStillRequired" {
		t.Fatalf("bound read-only observation rejected: %#v", view)
	}
	current := &ha.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(old), current); err != nil || !reflect.DeepEqual(&current.Spec, before) {
		t.Fatal("original request or dispatch was modified")
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(receipt), receipt); err != nil || receipt.Data["receipt.json"] != receiptData ||
		!strings.Contains(receiptData, `"phase":"Dispatching"`) {
		t.Fatal("original ambiguous receipt was modified")
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(next), current); err != nil || len(current.Spec.ExecutionRequests) != 1 {
		t.Fatal("observation improperly initiated upload or restore")
	}
}
