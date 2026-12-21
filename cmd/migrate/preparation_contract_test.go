package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestVersionContractIsJSONAndSecretFree(t *testing.T) {
	cmd := newVersionCommand()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stdout)
	cmd.SetArgs([]string{"--output=json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["schemaVersion"] != "migration-cli-version/v1" || got["protocol"] != "v1" {
		t.Fatalf("unexpected version contract: %#v", got)
	}
	if got["archiveFormat"] != "metadata-v2/securetar-v3/gzip-tar" {
		t.Fatalf("missing supported archive format: %#v", got)
	}
	if strings.Contains(strings.ToLower(stdout.String()), "token") {
		t.Fatalf("version output leaked secret-like field: %s", stdout.String())
	}
}

func TestVersionCommandMatchesGoldenContract(t *testing.T) {
	cmd := newVersionCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--output=json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "version.json"))
	if err != nil {
		t.Fatal(err)
	}
	var gotProjection, wantProjection map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &gotProjection); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &wantProjection); err != nil {
		t.Fatal(err)
	}
	wantProjection["goos"] = goruntime.GOOS
	wantProjection["goarch"] = goruntime.GOARCH
	if !mapsEqual(gotProjection, wantProjection) {
		t.Fatalf("version output:\n got %#v\nwant %#v", gotProjection, wantProjection)
	}
	if stderr.Len() != 0 {
		t.Fatalf("version wrote stderr: %s", stderr.String())
	}
}

func mapsEqual(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func TestImportPartialResultWritesSafeJSON(t *testing.T) {
	useOfflineKubeconfig(t)
	reportPath, reportID := writeTestImportReport(t, "https://ha.example.test")
	original := importOperation
	t.Cleanup(func() { importOperation = original })
	importOperation = func(_ context.Context, _ client.Client, _ migration.ImportRequest) (*migration.ImportResult, error) {
		result := &migration.ImportResult{
			Migration: &hav1alpha1.HomeAssistantMigration{},
			Name:      "migration",
			UID:       "operation-uid",
			Partial:   true,
		}
		return result, &migration.PartialImportError{OperationName: "migration", OperationUID: "operation-uid", Cause: errors.New("redacted")}
	}

	cmd := newImportCommand()
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--report", reportPath, "--report-id", reportID, "--namespace", "default", "--target", "target", "--name", "migration", "--confirm"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "partial") {
		t.Fatalf("partial import should report failure: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["name"] != "migration" || got["uid"] != "operation-uid" || got["partial"] != true {
		t.Fatalf("unsafe or incomplete partial output: %#v", got)
	}
	if strings.Contains(stdout.String(), "redacted") || strings.Contains(stdout.String(), "migration\":{") {
		t.Fatalf("partial output leaked internals: %s", stdout.String())
	}
}

func TestCLICommandsExposeKubeContextFlags(t *testing.T) {
	for _, command := range []*cobra.Command{newScanCommand(), newImportCommand(), newPreflightCommand()} {
		if command.Flags().Lookup("kubeconfig") == nil || command.Flags().Lookup("context") == nil {
			t.Fatalf("%s lacks explicit kubeconfig/context flags", command.Name())
		}
	}
}

func TestRootCommandReportsOneSafeErrorToStderr(t *testing.T) {
	root := newRootCommand()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"import", "--report", "/missing", "--report-id", "report", "--namespace", "home", "--target", "target", "--name", "migration"})
	err := root.Execute()
	if err == nil {
		t.Fatal("import without confirmation unexpectedly succeeded")
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("cobra wrote output directly: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	var reported bytes.Buffer
	original := os.Stderr
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	os.Stderr = w
	reportCommandError(err)
	_ = w.Close()
	os.Stderr = original
	if _, readErr := reported.ReadFrom(r); readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Count(reported.String(), "\n") != 1 || strings.Contains(reported.String(), "usage:") {
		t.Fatalf("error not reported once and safely: %q", reported.String())
	}
}

func TestImportCommandExposesOptionalExecutionConfig(t *testing.T) {
	cmd := newImportCommand()
	flag := cmd.Flags().Lookup("execution-config")
	if flag == nil {
		t.Fatal("import lacks --execution-config")
	}
	if flag.DefValue != "" {
		t.Fatalf("execution config default = %q, want empty legacy mode", flag.DefValue)
	}
}

func TestImportExecutionConfigRequiresSourceCredentialReference(t *testing.T) {
	useOfflineKubeconfig(t)
	reportPath, reportID := writeTestImportReport(t, "https://ha.example.test")
	configPath := filepath.Join(t.TempDir(), "migration-input.yaml")
	if err := os.WriteFile(configPath, []byte(`
schemaVersion: migration-input/v1
sourceWorkload:
  kind: Deployment
  name: source
archiveStorage:
  pvcName: archive
  descriptorName: descriptor
verification:
  - kind: TodoItems
    id: todo
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newImportCommand()
	cmd.SetArgs([]string{
		"--report", reportPath, "--report-id", reportID, "--namespace", "default", "--target", "target",
		"--name", "migration", "--execution-config", configPath, "--confirm",
	})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "source token reference") {
		t.Fatalf("execution config without source credential: %v", err)
	}
}

func TestPreflightCommandContract(t *testing.T) {
	cmd := newPreflightCommand()
	if cmd.Flags().Lookup("kubeconfig") == nil || cmd.Flags().Lookup("context") == nil ||
		cmd.Flags().Lookup("namespace") == nil || cmd.Flags().Lookup("name") == nil {
		t.Fatal("preflight lacks explicit connection and operation flags")
	}
	if got := cmd.Flags().Lookup("output").DefValue; got != "json" {
		t.Fatalf("preflight output default = %q", got)
	}
}

func TestPreflightJSONSeparatesStaleControllerAndFreshChecks(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", Generation: 2},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			ObservedGeneration: 1,
			Preflight: &hav1alpha1.MigrationPreflightStatus{Ready: true, Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "controller-only", Result: "Pass"},
			}},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	result, err := migration.ReadPreflight(context.Background(), kube, "home", "migration")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var projection struct {
		SchemaVersion    string                               `json:"schemaVersion"`
		Ready            bool                                 `json:"ready"`
		Reasons          []string                             `json:"reasons"`
		ControllerChecks []hav1alpha1.MigrationPreflightCheck `json:"controllerChecks"`
		FreshChecks      []hav1alpha1.MigrationPreflightCheck `json:"freshChecks"`
	}
	if err := json.Unmarshal(raw, &projection); err != nil {
		t.Fatal(err)
	}
	if projection.SchemaVersion != "migration-preflight/v1" || projection.Ready ||
		len(projection.ControllerChecks) != 1 || projection.ControllerChecks[0].ID != "controller-only" ||
		len(projection.FreshChecks) == 0 || !strings.Contains(strings.Join(projection.Reasons, ","), "stale") {
		t.Fatalf("unexpected preflight projection: %s", raw)
	}
	for _, check := range projection.FreshChecks {
		if check.ID == "controller-only" {
			t.Fatal("controller status was presented as a fresh observation")
		}
	}
}

func TestPreflightNonPassingChecksIncludeNextStep(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", Generation: 1},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			ObservedGeneration: 1,
			Preflight: &hav1alpha1.MigrationPreflightStatus{Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "controller-check", Result: "Unknown", Reason: "EvidenceUnavailable"},
			}},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	result, err := migration.ReadPreflight(context.Background(), kube, "home", "migration")
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]hav1alpha1.MigrationPreflightCheck{result.Checks, result.ControllerChecks, result.FreshChecks} {
		for _, check := range list {
			if check.Result != "Pass" && (check.ID == "" || check.Reason == "" || check.Remediation == "") {
				t.Errorf("non-passing check lacks explanation or next step: %#v", check)
			}
		}
	}
}

func TestPreflightTargetCheckIdentifiesStageAndTarget(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "operation", Generation: 1},
		Spec:       hav1alpha1.HomeAssistantMigrationSpec{Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"}},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			ObservedGeneration: 1,
			Preflight: &hav1alpha1.MigrationPreflightStatus{Ready: false, Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "target", Result: "Unknown", Reason: "TargetUnavailable"},
			}},
		}},
	}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "target-uid"}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, target).Build()
	result, err := migration.ReadPreflight(context.Background(), kube, "home", "migration")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result.FreshChecks)
	if err != nil {
		t.Fatal(err)
	}
	var projection []map[string]any
	if err := json.Unmarshal(raw, &projection); err != nil {
		t.Fatal(err)
	}
	for _, check := range projection {
		if check["id"] == "target" {
			stage, ok := check["stage"].(string)
			if !ok || stage == "" || check["subjectUID"] != "target-uid" {
				t.Fatalf("target observation lacks stage or target identity: %s", raw)
			}
			return
		}
	}
	t.Fatalf("target observation missing: %s", raw)
}

func TestPreflightReportsPendingArchiveBeforeBackup(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", Generation: 1},
		Status: hav1alpha1.HomeAssistantMigrationStatus{Execution: &hav1alpha1.MigrationExecutionStatus{
			ObservedGeneration: 1,
			Preflight: &hav1alpha1.MigrationPreflightStatus{Ready: true, Checks: []hav1alpha1.MigrationPreflightCheck{
				{ID: "execution-readiness", Result: "Pass"},
			}},
		}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	result, err := migration.ReadPreflight(context.Background(), kube, "home", "migration")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var projection struct {
		FreshChecks []hav1alpha1.MigrationPreflightCheck `json:"freshChecks"`
	}
	if err := json.Unmarshal(raw, &projection); err != nil {
		t.Fatal(err)
	}
	for _, check := range projection.FreshChecks {
		if check.ID == "archive-profile" {
			if check.Result != "Unknown" || check.Reason != "ArchivePending" || check.Remediation == "" {
				t.Fatalf("archive reported incorrectly: %#v", check)
			}
			return
		}
	}
	t.Fatalf("pending archive omitted from preflight: %s", raw)
}

func TestImportRequiresConfirmationBeforeReadingReport(t *testing.T) {
	cmd := newImportCommand()
	cmd.SetArgs([]string{
		"--report", "/definitely/missing.json", "--report-id", "report",
		"--namespace", "home", "--target", "target", "--name", "migration",
	})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "requires --confirm") {
		t.Fatalf("error = %v, want confirmation refusal", err)
	}
}

func TestImportRejectsMissingReportWithoutSecretLeak(t *testing.T) {
	cmd := newImportCommand()
	cmd.SetArgs([]string{
		"--report", "/definitely/missing.json", "--report-id", "report",
		"--namespace", "home", "--target", "target", "--name", "migration",
		"--source-token-secret", "sensitive-token-name", "--confirm",
	})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "read report") {
		t.Fatalf("error = %v, want missing report", err)
	}
	if strings.Contains(err.Error(), "sensitive-token-name") {
		t.Fatalf("error leaked secret reference: %v", err)
	}
}

func TestImportRejectsMissingExecutionConfigWithoutSecretLeak(t *testing.T) {
	useOfflineKubeconfig(t)
	reportPath, reportID := writeTestImportReport(t, "https://ha.example.test")
	cmd := newImportCommand()
	cmd.SetArgs([]string{
		"--report", reportPath, "--report-id", reportID, "--namespace", "default", "--target", "target",
		"--name", "migration", "--source-token-secret", "secret-canary", "--execution-config", "/missing/config.yaml", "--confirm",
	})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "read execution config") {
		t.Fatalf("error = %v, want execution-config refusal", err)
	}
	if strings.Contains(err.Error(), "secret-canary") {
		t.Fatalf("error leaked secret reference: %v", err)
	}
}

func TestImportRejectsInvalidExecutionConfigWithoutSecretLeak(t *testing.T) {
	useOfflineKubeconfig(t)
	reportPath, reportID := writeTestImportReport(t, "https://ha.example.test")
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("schemaVersion: migration-input/v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newImportCommand()
	cmd.SetArgs([]string{
		"--report", reportPath, "--report-id", reportID, "--namespace", "default", "--target", "target",
		"--name", "migration", "--source-token-secret", "secret-canary", "--execution-config", configPath, "--confirm",
	})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "unsupported migration input schema version") {
		t.Fatalf("error = %v, want schema refusal", err)
	}
	if strings.Contains(err.Error(), "secret-canary") {
		t.Fatalf("error leaked secret reference: %v", err)
	}
}

func TestPreparationGoldenFixturesAreValidRedactedJSON(t *testing.T) {
	for _, name := range []string{
		"preflight-ready.json", "status-unknown.json", "approval-preview.json",
		"verification.json", "diagnostics.json", "import-partial-error.json",
	} {
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		var projection map[string]any
		if err := json.Unmarshal(raw, &projection); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, ok := projection["schemaVersion"]; !ok {
			t.Fatalf("%s lacks schemaVersion", name)
		}
		if strings.Contains(strings.ToLower(string(raw)), "real-secret") {
			t.Fatalf("%s contains unredacted secret", name)
		}
	}
}

func TestVerificationFixtureMatchesProjection(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "verification.json"))
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("0", 64)
	if !verificationDigestPattern.MatchString(digest) {
		t.Fatal("fixture digest does not satisfy verification contract")
	}
	want, err := json.Marshal(verificationView{
		SchemaVersion: "migration-verification/v1",
		ResultDigest:  digest,
		Verified:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotJSON, wantJSON map[string]any
	if err := json.Unmarshal(raw, &gotJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &wantJSON); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(gotJSON)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := json.Marshal(wantJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, expected) {
		t.Fatalf("fixture = %s, want projection %s", got, expected)
	}
}

func useOfflineKubeconfig(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	config := `apiVersion: v1
kind: Config
clusters:
- name: offline
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: offline
  context:
    cluster: offline
    user: offline
current-context: offline
users:
- name: offline
  user: {}
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
}

func writeTestImportReport(t *testing.T, source string) (string, string) {
	t.Helper()
	report := migration.Report{
		SourceID: source,
		Target:   migration.Target{Namespace: "default", Name: "target", UID: "target-uid"},
	}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, report.ID
}

func TestImportRejectsUnapprovedReportAndUnsafeSourceBeforeKubernetes(t *testing.T) {
	for _, tc := range []struct {
		name, source, reportID, want string
	}{
		{name: "unapproved", source: "https://ha.example.test", reportID: "wrong", want: "report ID"},
		{name: "unsafe source", source: "not-an-http-url", want: "source URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, id := writeTestImportReport(t, tc.source)
			if tc.reportID != "" {
				id = tc.reportID
			}
			cmd := newImportCommand()
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			cmd.SetArgs([]string{
				"--report", path, "--report-id", id, "--namespace", "default", "--target", "target",
				"--name", "migration", "--source-token-secret", "token", "--execution-config", "missing",
				"--kubeconfig", "/definitely/missing-kubeconfig", "--confirm",
			})
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q before Kubernetes access", err, tc.want)
			}
		})
	}
}

func TestMigrationGuideDocumentsExecutionInputAndSafePreflight(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "how-to", "migrate-existing-instance.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{
		"--execution-config migration-input.yaml",
		"--source-token-secret ha-source-token",
		"preflight",
		"read-only",
		"does not provide mutual TLS",
		"does not provide",
	} {
		if !strings.Contains(string(guide), required) {
			t.Fatalf("guide lacks required migration instruction %q", required)
		}
	}
}
