package migration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type backupReader struct {
	scanReader
	config          *haclient.BackupConfig
	agents          []haclient.BackupAgent
	err             error
	noAgentDefaults bool
}

type backupChangingReader struct {
	*backupReader
	changed string
}

func (r *backupChangingReader) ListBackupAgents(ctx context.Context, token string) ([]haclient.BackupAgent, error) {
	agents, err := r.backupReader.ListBackupAgents(ctx, token)
	r.config.CreateBackup.Password = &r.changed
	return agents, err
}

func TestVerifyBackupScopeAndKeyRejectsKeyChangedDuringAgentRead(t *testing.T) {
	include := true
	password := "original-key"
	reader := &backupReader{config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{
		IncludeDatabase: &include, AgentIDs: []string{"backup.local"}, Password: &password,
	}}, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
	digest, err := BackupScopeDigest(observeBackupPreflight(context.Background(), reader, "token"))
	if err != nil {
		t.Fatal(err)
	}
	changing := &backupChangingReader{backupReader: reader, changed: "replacement-key"}
	if err := VerifyBackupScopeAndKey(context.Background(), changing, "token", digest, []byte(password)); err == nil {
		t.Fatal("accepted a key changed during agent discovery")
	}
}

func (r *backupReader) GetBackupConfig(context.Context, string) (*haclient.BackupConfig, error) {
	if r.config != nil {
		if !r.noAgentDefaults && r.config.Agents == nil {
			r.config.Agents = make(map[string]haclient.BackupAgentConfig)
			for _, id := range r.config.CreateBackup.AgentIDs {
				value := true
				r.config.Agents[id] = haclient.BackupAgentConfig{Protected: &value}
			}
		}
		if r.config.CreateBackup.IncludeAllAddons == nil {
			value := false
			r.config.CreateBackup.IncludeAllAddons = &value
		}
		if r.config.CreateBackup.IncludeAddons == nil {
			r.config.CreateBackup.IncludeAddons = json.RawMessage(`null`)
		}
		if r.config.CreateBackup.IncludeFolders == nil {
			r.config.CreateBackup.IncludeFolders = json.RawMessage(`null`)
		}
	}
	return r.config, r.err
}
func (r *backupReader) ListBackupAgents(context.Context, string) ([]haclient.BackupAgent, error) {
	return r.agents, r.err
}

func TestScanBackupPreflightIsRedactedAndScopeBound(t *testing.T) {
	include := true
	password := "recovery-key-must-not-escape"
	reader := &backupReader{config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{IncludeDatabase: &include, AgentIDs: []string{"backup.local"}, Password: &password}}, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
	request := ScanRequest{SourceID: "source", Token: "token-must-not-escape", Target: Target{Namespace: "home", Name: "target", UID: "uid"}}
	report, err := Scan(context.Background(), reader, request)
	if err != nil || report.Backup == nil || report.Backup.Status != "Ready" || !report.Backup.Protected {
		t.Fatalf("backup preflight failed: %v", err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), password) || strings.Contains(string(encoded), request.Token) {
		t.Fatal("report contains credentials")
	}
	include = false
	if report.Backup.IncludeDatabase == nil || !*report.Backup.IncludeDatabase {
		t.Fatal("report retained a mutable source pointer")
	}
	changed, err := Scan(context.Background(), reader, request)
	if err != nil || changed.ID == report.ID {
		t.Fatalf("backup scope change did not change report ID: %v", err)
	}
}

func TestBackupPreflightFailsClosedWithoutSensitiveErrors(t *testing.T) {
	include := true
	password := "private-password"
	for _, reader := range []*backupReader{
		{err: errors.New("private-password")},
		{config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{IncludeDatabase: &include, AgentIDs: []string{"backup.local"}}}},
		{config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{IncludeDatabase: &include, AgentIDs: []string{"backup.local"}, Password: &password}}},
	} {
		result := observeBackupPreflight(context.Background(), reader, "token")
		encoded, err := json.Marshal(result)
		if err != nil || result.Status != "Blocked" || strings.Contains(string(encoded), password) {
			t.Fatalf("unsafe preflight: %s %v", encoded, err)
		}
	}
}

func TestBackupScopeDigestBindsScopeAndRejectsIncompleteObservation(t *testing.T) {
	include := true
	scope := &BackupPreflight{Status: "Ready", Protected: true, IncludeDatabase: &include,
		AgentIDs: []string{"backup.remote", "backup.local"}, IncludeAllAddons: &include,
		IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`)}
	digest, err := BackupScopeDigest(scope)
	if err != nil || digest == "" {
		t.Fatalf("digest=%q err=%v", digest, err)
	}
	scope.AgentIDs[0], scope.AgentIDs[1] = scope.AgentIDs[1], scope.AgentIDs[0]
	reordered, err := BackupScopeDigest(scope)
	if err != nil || reordered != digest {
		t.Fatal("agent order changed scope identity")
	}
	include = false
	changed, err := BackupScopeDigest(scope)
	if err != nil || changed == digest {
		t.Fatal("database scope change was not detected")
	}
	scope.AgentIDs = []string{"backup.local", "backup.local"}
	if _, err := BackupScopeDigest(scope); err == nil {
		t.Fatal("duplicate agent accepted")
	}
	scope.AgentIDs = []string{"backup.local"}
	scope.Protected = false
	if _, err := BackupScopeDigest(scope); err == nil {
		t.Fatal("unprotected scope accepted")
	}
}

func TestBackupScopeDigestBindsContentSelections(t *testing.T) {
	include, all := true, false
	scope := &BackupPreflight{Status: "Ready", Protected: true, IncludeDatabase: &include,
		AgentIDs: []string{"backup.local"}, IncludeAllAddons: &all,
		IncludeAddons: json.RawMessage(`["app-b","app-a"]`), IncludeFolders: json.RawMessage(`["ssl","media"]`)}
	original, err := BackupScopeDigest(scope)
	if err != nil {
		t.Fatal(err)
	}
	scope.IncludeAddons = json.RawMessage(`["app-a","app-b"]`)
	scope.IncludeFolders = json.RawMessage(`["media","ssl"]`)
	reordered, err := BackupScopeDigest(scope)
	if err != nil || reordered != original {
		t.Fatalf("selection order changed digest: %v", err)
	}
	scope.IncludeFolders = json.RawMessage(`["ssl"]`)
	changed, err := BackupScopeDigest(scope)
	if err != nil || changed == original {
		t.Fatal("folder change was not bound")
	}
	scope.IncludeFolders = json.RawMessage(`null`)
	nullDigest, err := BackupScopeDigest(scope)
	if err != nil {
		t.Fatal(err)
	}
	scope.IncludeFolders = json.RawMessage(`[]`)
	emptyDigest, err := BackupScopeDigest(scope)
	if err != nil || emptyDigest == nullDigest {
		t.Fatal("null and empty selections were not distinguished")
	}
	scope.IncludeFolders = nil
	if _, err := BackupScopeDigest(scope); err == nil {
		t.Fatal("missing folder selection was accepted")
	}
	scope.IncludeFolders = json.RawMessage(`["ssl","ssl"]`)
	if _, err := BackupScopeDigest(scope); err == nil {
		t.Fatal("duplicate folders were accepted")
	}
}

func TestBackupPreflightReadsHomeAssistantContentSelection(t *testing.T) {
	var config haclient.BackupConfig
	if err := json.Unmarshal([]byte(`{"create_backup":{"include_database":true,"agent_ids":["backup.local"],"password":"key","include_addons":null,"include_all_addons":false,"include_folders":["media"]}}`), &config); err != nil {
		t.Fatal(err)
	}
	reader := &backupReader{config: &config, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
	observed := observeBackupPreflight(context.Background(), reader, "token")
	if observed.Status != "Ready" || string(observed.IncludeAddons) != "null" || string(observed.IncludeFolders) != `["media"]` || observed.IncludeAllAddons == nil || *observed.IncludeAllAddons {
		t.Fatalf("unexpected backup scope: %#v", observed)
	}
}

func TestBackupPreflightRequiresEveryAgentProtected(t *testing.T) {
	include, all, protected, unprotected := true, false, true, false
	password := "private-key"
	reader := &backupReader{noAgentDefaults: true, config: &haclient.BackupConfig{
		CreateBackup: haclient.BackupCreateConfig{IncludeDatabase: &include, AgentIDs: []string{"backup.local", "backup.remote"}, Password: &password,
			IncludeAddons: json.RawMessage(`null`), IncludeAllAddons: &all, IncludeFolders: json.RawMessage(`null`)},
		Agents: map[string]haclient.BackupAgentConfig{"backup.local": {Protected: &protected}, "backup.remote": {Protected: &protected}},
	}, agents: []haclient.BackupAgent{{ID: "backup.local"}, {ID: "backup.remote"}}}
	if got := observeBackupPreflight(context.Background(), reader, "token"); got.Status != "Ready" {
		t.Fatalf("protected agents rejected: %s", got.Reason)
	}
	for _, agent := range []haclient.BackupAgentConfig{{Protected: &unprotected}, {Protected: nil}} {
		reader.config.Agents["backup.remote"] = agent
		if got := observeBackupPreflight(context.Background(), reader, "token"); got.Status != "Blocked" {
			t.Fatal("unprotected or unknown agent accepted")
		}
	}
	delete(reader.config.Agents, "backup.remote")
	if got := observeBackupPreflight(context.Background(), reader, "token"); got.Status != "Blocked" {
		t.Fatal("missing agent protection accepted")
	}
}

func TestBackupPreflightReadsAgentProtectionFromHAConfig(t *testing.T) {
	var config haclient.BackupConfig
	if err := json.Unmarshal([]byte(`{"agents":{"backup.local":{"protected":false}},"create_backup":{"include_database":true,"agent_ids":["backup.local"],"password":"key","include_addons":null,"include_all_addons":false,"include_folders":null}}`), &config); err != nil {
		t.Fatal(err)
	}
	reader := &backupReader{noAgentDefaults: true, config: &config, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
	if got := observeBackupPreflight(context.Background(), reader, "token"); got.Status != "Blocked" || got.Protected {
		t.Fatal("HA's explicit unprotected setting was accepted")
	}
}

// strictBackupReader returns the observed values without filling omitted fields.
type strictBackupReader struct {
	config *haclient.BackupConfig
	agents []haclient.BackupAgent
	err    error
}

type sourcePreflightTestReader struct {
	strictBackupReader
	version string
	err     error
}

func (r sourcePreflightTestReader) GetConfig(context.Context, string) (*haclient.ConfigResponse, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &haclient.ConfigResponse{Version: r.version}, nil
}

func TestObserveSourceBackupRequiresFreshProtectedScope(t *testing.T) {
	include, all, protected := true, false, true
	password := "source-secret"
	config := haclient.BackupConfig{
		CreateBackup: haclient.BackupCreateConfig{
			IncludeDatabase: &include, IncludeAllAddons: &all,
			IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`),
			Password: &password, AgentIDs: []string{"backup.local"},
		},
		Agents: map[string]haclient.BackupAgentConfig{"backup.local": {Protected: &protected}},
	}
	reader := sourcePreflightTestReader{
		strictBackupReader: strictBackupReader{config: &config, agents: []haclient.BackupAgent{{ID: "backup.local"}}},
		version:            "2027.1.0",
	}
	digest, err := BackupScopeDigest(observeBackupPreflight(context.Background(), reader, "source-token"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, digest, version, result string
		err                           error
	}{
		{"unlisted stable", digest, "2027.1.0", "Pass", nil},
		{"unsupported version shape", digest, "2027.1.0-rc.1", "Unknown", nil},
		{"source timeout", digest, "2027.1.0", "Unknown", context.DeadlineExceeded},
		{"changed scope", "sha256:" + strings.Repeat("b", 64), "2027.1.0", "Fail", nil},
		{"missing scope", "", "2027.1.0", "Unknown", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := reader
			current.version, current.err = tc.version, tc.err
			check := observeSourceBackup(context.Background(), current, "source-token", tc.digest)
			if check.Result != tc.result || check.ID != "source-backup" || check.Stage != "backup" ||
				check.Reason == "" || check.Result != "Pass" && check.Remediation == "" {
				t.Fatalf("unexpected source observation: %#v", check)
			}
			encoded, err := json.Marshal(check)
			if err != nil || strings.Contains(string(encoded), password) || strings.Contains(string(encoded), "source-token") {
				t.Fatal("source check leaked credentials")
			}
		})
	}
}

func TestFinalBackupEvidenceAcceptsBoundUnlistedStableVersion(t *testing.T) {
	include, all, protected := true, false, true
	password := "private-key"
	reader := sourcePreflightTestReader{strictBackupReader: strictBackupReader{config: &haclient.BackupConfig{
		CreateBackup: haclient.BackupCreateConfig{IncludeDatabase: &include, IncludeAllAddons: &all,
			IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`), Password: &password, AgentIDs: []string{"backup.local"}},
		Agents: map[string]haclient.BackupAgentConfig{"backup.local": {Protected: &protected}},
	}, agents: []haclient.BackupAgent{{ID: "backup.local"}}}, version: "2027.1.0"}
	preflight := observeBackupPreflight(context.Background(), reader, "private-token")
	scope, err := BackupScopeDigest(preflight)
	if err != nil {
		t.Fatal(err)
	}
	op := testutil.ValidOperation()
	request := testutil.AcceptedBackupRequest(op)
	request.ScopeDigest = scope
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{UID: "pvc"}}
	receipt := &BackupDispatchReceipt{JobID: "job-id", SourceVersion: "2027.1.0"}
	details := &haclient.BackupDetails{AgentErrors: map[string]any{}, Backup: haclient.BackupArchive{
		ID: "job-id", Date: "2027-01-01T00:00:00Z", HomeAssistantVersion: "2027.1.0", Automatic: true,
		DatabaseIncluded: &include, HomeAssistantIncluded: &include, Folders: []string{}, Addons: []json.RawMessage{},
		FailedFolders: []string{}, FailedAddons: []json.RawMessage{}, FailedAgentIDs: []string{},
		Agents: map[string]haclient.BackupAgentCopy{"backup.local": {Protected: true, Size: 128}},
	}}
	if _, err := finalBackupEvidence(details, preflight, op, request, pvc, receipt); err != nil {
		t.Fatalf("bound stable source evidence rejected: %v", err)
	}
	receipt.SourceVersion = "2026.12.2"
	if _, err := finalBackupEvidence(details, preflight, op, request, pvc, receipt); err == nil {
		t.Fatal("mismatched independently observed version accepted")
	}
}

func TestSourcePreflightBindsWorkloadAndEndpointBeforeReadingHA(t *testing.T) {
	ctx := context.Background()
	include, all, protected := true, false, true
	password := "source-secret"
	reader := sourcePreflightTestReader{strictBackupReader: strictBackupReader{
		config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{
			IncludeDatabase: &include, IncludeAllAddons: &all, IncludeAddons: json.RawMessage(`null`),
			IncludeFolders: json.RawMessage(`null`), Password: &password, AgentIDs: []string{"backup.local"},
		}, Agents: map[string]haclient.BackupAgentConfig{"backup.local": {Protected: &protected}}},
		agents: []haclient.BackupAgent{{ID: "backup.local"}},
	}, version: "2027.1.0"}
	scope, err := BackupScopeDigest(observeBackupPreflight(ctx, reader, "private-token"))
	if err != nil {
		t.Fatal(err)
	}
	op := testutil.ValidOperation()
	op.Spec.BackupScopeDigest = scope
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{ha.AddToScheme, appsv1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: op.Spec.SourceTokenSecretRef.Name, Namespace: op.Namespace, UID: "token-uid"},
		Data: map[string][]byte{op.Spec.SourceTokenSecretRef.Key: []byte("private-token")}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testutil.SourceDeployment(), secret).Build()
	calls := 0
	factory := func(endpoint string) sourcePreflightReader {
		calls++
		if endpoint != op.Spec.SourceID {
			t.Fatal("foreign source endpoint reached")
		}
		return reader
	}
	check := observeSourceBackupResources(ctx, kube, op, factory)
	if check.Result != "Pass" || check.SubjectUID != testutil.SourceUID || calls != 1 {
		t.Fatalf("source observation = %#v calls=%d", check, calls)
	}
	for _, mutate := range []func(*ha.HomeAssistantMigration){
		func(o *ha.HomeAssistantMigration) { o.Spec.SourceEndpoint = "https://foreign.example" },
		func(o *ha.HomeAssistantMigration) {
			o.Spec.SourceID, o.Spec.SourceEndpoint = "http://source.example", "http://source.example"
		},
		func(o *ha.HomeAssistantMigration) { o.Spec.SourceWorkload.UID = "replacement" },
		func(o *ha.HomeAssistantMigration) { o.Spec.SourceTokenSecretRef.Name = "missing" },
	} {
		changed := op.DeepCopy()
		mutate(changed)
		check = observeSourceBackupResources(ctx, kube, changed, factory)
		if check.Result == "Pass" || calls != 1 {
			t.Fatalf("unbound source contacted: %#v calls=%d", check, calls)
		}
	}
}

func TestSourcePreflightObservesRealReadOnlyClient(t *testing.T) {
	var mutations atomic.Int32
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/config" {
			_, _ = w.Write([]byte(`{"version":"2027.1.0"}`))
			return
		}
		if r.URL.Path != "/api/websocket" {
			t.Errorf("unexpected request %s", r.URL.Path)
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
			result = map[string]any{"schedule": map[string]any{"recurrence": "daily"},
				"agents": map[string]any{"backup.local": map[string]any{"protected": true}},
				"create_backup": map[string]any{"include_database": true, "agent_ids": []string{"backup.local"},
					"password": "private-key", "include_addons": nil, "include_all_addons": false, "include_folders": nil}}
		case "backup/agents/info":
			result = map[string]any{"agents": []any{map[string]any{"agent_id": "backup.local"}}}
		default:
			mutations.Add(1)
			t.Errorf("unexpected source operation %v", command["type"])
			return
		}
		_ = conn.WriteJSON(map[string]any{"id": command["id"], "type": "result", "success": true, "result": result})
	}))
	defer server.Close()
	source := haclient.NewClient(server.URL)
	scope, err := BackupScopeDigest(observeBackupPreflight(context.Background(), source, "private-token"))
	if err != nil {
		t.Fatal(err)
	}
	op := testutil.ValidOperation()
	op.Spec.SourceID, op.Spec.SourceEndpoint, op.Spec.BackupScopeDigest = "https://source.example", "https://source.example", scope
	scheme := runtime.NewScheme()
	_ = appsv1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: op.Spec.SourceTokenSecretRef.Name, Namespace: op.Namespace, UID: "token-uid"},
		Data: map[string][]byte{op.Spec.SourceTokenSecretRef.Key: []byte("private-token")}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testutil.SourceDeployment(), secret).Build()
	check := observeSourceBackupResources(context.Background(), kube, op, func(endpoint string) sourcePreflightReader {
		return source
	})
	if check.Result != "Pass" || check.SubjectUID != testutil.SourceUID || mutations.Load() != 0 {
		t.Fatalf("read-only source check=%#v mutations=%d", check, mutations.Load())
	}
	body, _ := json.Marshal(check)
	if strings.Contains(string(body), "private-token") || strings.Contains(string(body), "private-key") {
		t.Fatal("source check leaked credentials")
	}
}

func (r strictBackupReader) GetBackupConfig(context.Context, string) (*haclient.BackupConfig, error) {
	return r.config, r.err
}

func (r strictBackupReader) ListBackupAgents(context.Context, string) ([]haclient.BackupAgent, error) {
	return r.agents, r.err
}

func TestBackupPreflightRejectsIncompleteOrAmbiguousObservations(t *testing.T) {
	include, all, protected := true, false, true
	password := "private-recovery-value"
	token := "private-source-token"
	config := haclient.BackupConfig{
		CreateBackup: haclient.BackupCreateConfig{
			IncludeDatabase: &include, IncludeAllAddons: &all,
			IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`),
			Password: &password, AgentIDs: []string{"backup.local"},
		},
		Agents: map[string]haclient.BackupAgentConfig{"backup.local": {Protected: &protected}},
	}
	for _, tc := range []struct {
		name   string
		reader strictBackupReader
		want   string
	}{
		{"complete", strictBackupReader{config: &config, agents: []haclient.BackupAgent{{ID: "backup.local"}}}, "Ready"},
		{"missing config", strictBackupReader{}, "Blocked"},
		{"remote error", strictBackupReader{err: errors.New(password + token)}, "Blocked"},
		{"missing destination", strictBackupReader{config: &config}, "Blocked"},
		{"duplicate destination", strictBackupReader{config: &config, agents: []haclient.BackupAgent{{ID: "backup.local"}, {ID: "backup.local"}}}, "Blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := observeBackupPreflight(context.Background(), tc.reader, token)
			encoded, err := json.Marshal(got)
			if err != nil || got.Status != tc.want {
				t.Fatalf("status %q, want %q; marshal error %v", got.Status, tc.want, err)
			}
			if strings.Contains(string(encoded), password) || strings.Contains(string(encoded), token) {
				t.Fatal("backup observation disclosed credentials")
			}
		})
	}
}

func TestBackupPreflightReportsCommandAvailabilityAsUnconfirmed(t *testing.T) {
	include, all, protected := true, false, true
	password := "test-key"
	config := haclient.BackupConfig{
		CreateBackup: haclient.BackupCreateConfig{
			IncludeDatabase: &include, IncludeAllAddons: &all,
			IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`),
			Password: &password, AgentIDs: []string{"backup.local"},
		},
		Agents: map[string]haclient.BackupAgentConfig{"backup.local": {Protected: &protected}},
	}
	reader := strictBackupReader{config: &config, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
	result := observeBackupPreflight(context.Background(), reader, "test-token")
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var projection struct {
		CommandAvailability string `json:"commandAvailability"`
	}
	if err := json.Unmarshal(raw, &projection); err != nil {
		t.Fatal(err)
	}
	if result.Status != "Ready" || projection.CommandAvailability != "Unknown" {
		t.Fatalf("read-only observations were mistaken for proof of backup command: %s", raw)
	}
}

func TestBackupPreflightRejectsMissingContentSelection(t *testing.T) {
	include, all, protected := true, false, true
	password := "test-key"
	for _, missing := range []string{"database", "all-addons", "addons", "folders"} {
		t.Run(missing, func(t *testing.T) {
			config := haclient.BackupConfig{
				CreateBackup: haclient.BackupCreateConfig{
					IncludeDatabase: &include, IncludeAllAddons: &all,
					IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`),
					Password: &password, AgentIDs: []string{"backup.local"},
				},
				Agents: map[string]haclient.BackupAgentConfig{"backup.local": {Protected: &protected}},
			}
			switch missing {
			case "database":
				config.CreateBackup.IncludeDatabase = nil
			case "all-addons":
				config.CreateBackup.IncludeAllAddons = nil
			case "addons":
				config.CreateBackup.IncludeAddons = nil
			case "folders":
				config.CreateBackup.IncludeFolders = nil
			}
			reader := strictBackupReader{config: &config, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
			if got := observeBackupPreflight(context.Background(), reader, "test-token"); got.Status != "Blocked" {
				t.Fatalf("missing %s accepted: %#v", missing, got)
			}
		})
	}
}

func TestVerifyBackupScopeReobservesAndRejectsChangedOrUnavailableSource(t *testing.T) {
	include := true
	password := "sensitive-key"
	reader := &backupReader{config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{
		IncludeDatabase: &include, AgentIDs: []string{"backup.local"}, Password: &password,
	}}, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
	approved := observeBackupPreflight(context.Background(), reader, "token")
	digest, err := BackupScopeDigest(approved)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackupScope(context.Background(), reader, "token", digest); err != nil {
		t.Fatal(err)
	}
	include = false
	if err := VerifyBackupScope(context.Background(), reader, "token", digest); err == nil {
		t.Fatal("changed scope was accepted")
	}
	reader.err = errors.New(password)
	if err := VerifyBackupScope(context.Background(), reader, "token", digest); err == nil ||
		strings.Contains(err.Error(), password) {
		t.Fatalf("unavailable source or leaked key: %v", err)
	}
}

func TestVerifyBackupScopeAndKeyRequiresMatchingKey(t *testing.T) {
	include := true
	password := "private-recovery-key"
	reader := &backupReader{config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{
		IncludeDatabase: &include, AgentIDs: []string{"backup.local"}, Password: &password,
	}}, agents: []haclient.BackupAgent{{ID: "backup.local"}}}
	digest, err := BackupScopeDigest(observeBackupPreflight(context.Background(), reader, "token"))
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackupScopeAndKey(context.Background(), reader, "token", digest, []byte(password)); err != nil {
		t.Fatal(err)
	}
	for _, key := range [][]byte{nil, []byte("wrong-private-key")} {
		err := VerifyBackupScopeAndKey(context.Background(), reader, "token", digest, key)
		if err == nil || strings.Contains(err.Error(), password) || strings.Contains(err.Error(), string(key)) && len(key) > 0 {
			t.Fatalf("invalid key was accepted or leaked: %v", err)
		}
	}
}
