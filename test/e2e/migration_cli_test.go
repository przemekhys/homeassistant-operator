package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

// TestMigrationCLIOnCluster is the packaged-CLI acceptance gate for T074.
// It deliberately requires a disposable cluster provisioned by
// hack/migration-cli-e2e.sh. The test invokes only the packaged binary and
// does not construct a reconciler, inject a client, port-forward HA, or write
// execution records/approvals itself.
//
// The runner owns source and target fixtures. It exports:
//
//	HA_MIGRATION_CLI_E2E=true
//	HA_MIGRATION_CLI_BINARY=/absolute/path/to/ha-operator-migrate
//	HA_MIGRATION_CLI_NAMESPACE=<fixture namespace>
//	HA_MIGRATION_CLI_NAME=<migration name>
func TestMigrationCLIOnCluster(t *testing.T) {
	if os.Getenv("HA_MIGRATION_CLI_E2E") != "true" {
		t.Skip("set HA_MIGRATION_CLI_E2E=true only from hack/migration-cli-e2e.sh")
	}
	binary := os.Getenv("HA_MIGRATION_CLI_BINARY")
	namespace := os.Getenv("HA_MIGRATION_CLI_NAMESPACE")
	name := os.Getenv("HA_MIGRATION_CLI_NAME")
	sourceURL := os.Getenv("HA_MIGRATION_CLI_SOURCE_URL")
	executionConfig := os.Getenv("HA_MIGRATION_CLI_EXECUTION_CONFIG")
	reportPath := os.Getenv("HA_MIGRATION_CLI_REPORT")
	if binary == "" || namespace == "" || name == "" || sourceURL == "" || executionConfig == "" || reportPath == "" {
		t.Fatal("CLI binary, namespace, name, source URL, execution config, and report path are required")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("HA_MIGRATION_CLI_BINARY must be an absolute packaged-binary path")
	}
	if info, err := os.Stat(binary); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("invalid packaged CLI %q: %v", binary, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	adminConfig := os.Getenv("HA_MIGRATION_CLI_ADMIN_KUBECONFIG")
	if adminConfig == "" {
		t.Fatal("disposable fixture administrator kubeconfig is required")
	}
	secretCanaries := make([][]byte, 0, 3)
	for _, ref := range []struct{ name, key string }{
		{"ha-source-token", "token"}, {"ha-recovery-key", "key"}, {"ha-target-verification-token", "token"},
	} {
		cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", adminConfig, "-n", namespace,
			"get", "secret/"+ref.name, "-o", "jsonpath={.data."+ref.key+"}")
		encoded, err := cmd.Output()
		if err != nil {
			t.Fatalf("read fixture credential %s: %v", ref.name, err)
		}
		value, err := base64.StdEncoding.DecodeString(string(encoded))
		if err != nil || len(value) == 0 {
			t.Fatalf("invalid fixture credential %s", ref.name)
		}
		secretCanaries = append(secretCanaries, value)
	}
	assertRedacted := func(data []byte) {
		t.Helper()
		for _, secret := range secretCanaries {
			if bytes.Contains(data, secret) {
				t.Fatal("CLI output or report contained fixture secret")
			}
		}
	}
	run := func(args ...string) map[string]any {
		t.Helper()
		var out []byte
		var err error
		for attempt := 0; attempt < 5; attempt++ {
			cmd := exec.CommandContext(ctx, binary, args...)
			out, err = cmd.CombinedOutput()
			assertRedacted(out)
			if err == nil || len(args) == 0 || args[0] != "approve" || !strings.Contains(string(out), "the object has been modified") {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("%s failed: %v\n%s", binary, err, out)
		}
		var view map[string]any
		if err := json.Unmarshal(out, &view); err != nil {
			t.Fatalf("%s output is not JSON: %v\n%s", args, err, out)
		}
		return view
	}

	scan := exec.CommandContext(ctx, binary, "scan", "--source-url", sourceURL,
		"--source-token-secret", "ha-source-token", "--namespace", namespace, "--target", "migration-target")
	report, err := scan.Output()
	assertRedacted(report)
	if err != nil {
		t.Fatalf("scan failed: %v", err)
	}
	if err := os.WriteFile(reportPath, report, 0o600); err != nil {
		t.Fatal(err)
	}
	var reportView map[string]any
	if err := json.Unmarshal(report, &reportView); err != nil {
		t.Fatalf("scan output is not JSON: %v", err)
	}
	backup, _ := reportView["backup"].(map[string]any)
	if backup["status"] != "Ready" {
		t.Fatalf("scan backup preflight is not ready: %#v", backup)
	}
	reportID, _ := reportView["id"].(string)
	if reportID == "" {
		t.Fatalf("scan report lacks id: %#v", reportView)
	}
	run("import", "--report", reportPath, "--report-id", reportID, "--namespace", namespace,
		"--target", "migration-target", "--name", name, "--source-token-secret", "ha-source-token",
		"--recovery-key-secret", "ha-recovery-key", "--execution-config", executionConfig, "--confirm")

	statusArgs := []string{"status", "--namespace", namespace, "--name", name, "--output", "json"}
	status := run(statusArgs...)
	if status["schemaVersion"] == nil {
		t.Fatalf("status lacks schemaVersion: %#v", status)
	}
	verification := run("verify", "--namespace", namespace, "--name", name, "--output", "json")
	if verification["schemaVersion"] != "migration-verification/v1" {
		t.Fatalf("unexpected verification response: %#v", verification)
	}

	// A real manager/worker lifecycle must first establish the backup binding;
	// this loop uses only the public CLI to approve the currently valid stage.
	reviewPath := filepath.Join(t.TempDir(), "backup-review.json")
	reviewCmd := exec.CommandContext(ctx, binary, "approve", "--namespace", namespace, "--name", name,
		"--stage", "backup-settings-stable", "--out", reviewPath)
	reviewOutput, err := reviewCmd.CombinedOutput()
	assertRedacted(reviewOutput)
	if err != nil {
		t.Fatalf("create approval review: %v", err)
	}
	reviewBytes, err := os.ReadFile(reviewPath)
	if err != nil {
		t.Fatal(err)
	}
	assertRedacted(reviewBytes)
	for _, stage := range []string{"backup-settings-stable", "backup"} {
		result := run("approve", "--namespace", namespace, "--name", name, "--stage", stage, "--confirm")
		if result["schemaVersion"] != "migration-approval-result/v1" {
			t.Fatalf("%s approval response: %#v", stage, result)
		}
	}
	waitPhase := func(expected string) {
		t.Helper()
		deadline := time.NewTimer(5 * time.Minute)
		defer deadline.Stop()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		var last map[string]any
		for {
			last = run(statusArgs...)
			if last["phase"] == expected {
				t.Logf("migration reached %s: %#v", expected, last)
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v; last status: %#v", expected, ctx.Err(), last)
			case <-deadline.C:
				t.Fatalf("timed out waiting for %s; last status: %#v", expected, last)
			case <-ticker.C:
			}
		}
	}
	waitPhase("BackupReady")
	for _, stage := range []string{"source-stop", "restore"} {
		result := run("approve", "--namespace", namespace, "--name", name, "--stage", stage, "--confirm")
		if result["schemaVersion"] != "migration-approval-result/v1" {
			t.Fatalf("%s approval response: %#v", stage, result)
		}
	}
	ownerConfig := os.Getenv("HA_MIGRATION_CLI_SOURCE_OWNER_KUBECONFIG")
	if ownerConfig == "" {
		t.Fatal("source owner kubeconfig is required")
	}
	stop := exec.CommandContext(ctx, "kubectl", "--kubeconfig", ownerConfig, "-n", namespace,
		"scale", "deployment/migration-source", "--replicas=0")
	if out, err := stop.CombinedOutput(); err != nil {
		t.Fatalf("source owner could not stop workload: %v\n%s", err, out)
	}
	waitPhase("AwaitingResumeApproval")
	run("approve", "--namespace", namespace, "--name", name, "--stage", "resume", "--confirm")
	waitPhase("AwaitingManualCutover")
	// The disposable fixture has no external route to switch; acknowledging
	// manual cutover is the explicit operator action for this isolated setup.
	run("approve", "--namespace", namespace, "--name", name, "--stage", "manual-cutover", "--confirm")
	waitPhase("Completed")

	sourceState := exec.CommandContext(ctx, "kubectl", "--kubeconfig", ownerConfig, "-n", namespace,
		"get", "deployment/migration-source", "-o", "json")
	sourceJSON, err := sourceState.Output()
	if err != nil {
		t.Fatalf("read source deployment: %v", err)
	}
	var source struct {
		Spec struct {
			Replicas *int32 `json:"replicas"`
		} `json:"spec"`
		Status struct {
			Replicas int32 `json:"replicas"`
		} `json:"status"`
	}
	if err := json.Unmarshal(sourceJSON, &source); err != nil || source.Spec.Replicas == nil || *source.Spec.Replicas != 0 || source.Status.Replicas != 0 {
		t.Fatalf("source deployment is not stopped: %v", err)
	}
	var target struct {
		Metadata struct {
			Generation int64 `json:"generation"`
		} `json:"metadata"`
		Spec struct {
			Replicas *int32 `json:"replicas"`
		} `json:"spec"`
		Status struct {
			ReadyReplicas      int32 `json:"readyReplicas"`
			UpdatedReplicas    int32 `json:"updatedReplicas"`
			ObservedGeneration int64 `json:"observedGeneration"`
		} `json:"status"`
	}
	targetDeadline := time.NewTimer(5 * time.Minute)
	defer targetDeadline.Stop()
	for {
		targetState := exec.CommandContext(ctx, "kubectl", "-n", namespace, "get", "statefulset/migration-target", "-o", "json")
		targetJSON, err := targetState.Output()
		if err != nil {
			t.Fatalf("read target statefulset: %v", err)
		}
		if err := json.Unmarshal(targetJSON, &target); err != nil {
			t.Fatalf("decode target statefulset: %v", err)
		}
		if target.Spec.Replicas != nil && *target.Spec.Replicas == 1 && target.Status.ReadyReplicas == 1 &&
			target.Status.UpdatedReplicas == 1 && target.Status.ObservedGeneration >= target.Metadata.Generation {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for target readiness: %v", ctx.Err())
		case <-targetDeadline.C:
			t.Fatalf("target statefulset did not become ready: %#v", target.Status)
		case <-time.After(5 * time.Second):
		}
	}
	verification = run("verify", "--namespace", namespace, "--name", name, "--output", "json")
	finalDigest, ok := verification["resultDigest"].(string)
	if verification["schemaVersion"] != "migration-verification/v1" || verification["verified"] != true || !ok || !strings.HasPrefix(finalDigest, "sha256:") {
		t.Fatalf("unexpected final verification response: %#v", verification)
	}
	token := secretCanaries[2]
	// Execute locally inside the actual HA container; no token is put in argv
	// or output. Check recovered configuration bytes and the real To-do item.
	checkTarget := func() string {
		t.Helper()
		const script = `import hashlib,json,sys,urllib.request
token=sys.stdin.read()
req=urllib.request.Request("http://127.0.0.1:8123/api/services/todo/get_items?return_response",data=json.dumps({"entity_id":"todo.fixture_todo"}).encode(),headers={"Authorization":"Bearer "+token,"Content-Type":"application/json"})
data=json.load(urllib.request.urlopen(req,timeout=30))
assert any(x.get("summary")=="migration fixture item" for x in data["service_response"]["todo.fixture_todo"]["items"])
print(hashlib.sha256(open("/config/configuration.yaml","rb").read()).hexdigest())`
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		for {
			cmd := exec.CommandContext(checkCtx, "kubectl", "--kubeconfig", adminConfig, "-n", namespace,
				"exec", "migration-target-0", "-c", "home-assistant", "-i", "--", "python", "-c", script)
			cmd.Stdin = bytes.NewReader(token)
			out, err := cmd.Output()
			if err == nil {
				return strings.TrimSpace(string(out))
			}
			select {
			case <-checkCtx.Done():
				t.Fatalf("check restored target data: %v (last attempt: %v)", checkCtx.Err(), err)
			case <-time.After(5 * time.Second):
			}
		}
	}
	beforeRestart := checkTarget()
	restart := exec.CommandContext(ctx, "kubectl", "--kubeconfig", adminConfig, "-n", namespace,
		"rollout", "restart", "statefulset/migration-target")
	if out, err := restart.CombinedOutput(); err != nil {
		t.Fatalf("restart target: %v: %s", err, out)
	}
	rollout := exec.CommandContext(ctx, "kubectl", "--kubeconfig", adminConfig, "-n", namespace,
		"rollout", "status", "statefulset/migration-target", "--timeout=5m")
	if out, err := rollout.CombinedOutput(); err != nil {
		t.Fatalf("wait for target restart: %v: %s", err, out)
	}
	if afterRestart := checkTarget(); beforeRestart != afterRestart {
		t.Fatal("restored configuration changed after target restart")
	}
	// Inspect the stopped source's independent PVC without starting a second HA.
	haVersion := os.Getenv("HA_MIGRATION_CLI_HA_VERSION")
	if haVersion == "" {
		t.Fatal("fixture HA version is required")
	}
	inspectManifest := fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: migration-source-data-check
spec:
  restartPolicy: Never
  containers:
  - name: check
    image: ghcr.io/home-assistant/home-assistant:%s
    imagePullPolicy: Never
    command: ["python", "-c"]
    args:
    - 'import glob; assert any(b"migration fixture item" in open(p,"rb").read() for p in glob.glob("/source/.storage/local_todo.*"))'
    volumeMounts:
    - name: source
      mountPath: /source
      readOnly: true
  volumes:
  - name: source
    persistentVolumeClaim:
      claimName: migration-source-data
      readOnly: true
`, haVersion)
	createCheck := exec.CommandContext(ctx, "kubectl", "--kubeconfig", adminConfig, "-n", namespace, "create", "-f", "-")
	createCheck.Stdin = strings.NewReader(inspectManifest)
	if out, err := createCheck.CombinedOutput(); err != nil {
		t.Fatalf("create source data check: %v: %s", err, out)
	}
	waitCheck := exec.CommandContext(ctx, "kubectl", "--kubeconfig", adminConfig, "-n", namespace,
		"wait", "pod/migration-source-data-check", "--for=jsonpath={.status.phase}=Succeeded", "--timeout=3m")
	if out, err := waitCheck.CombinedOutput(); err != nil {
		t.Fatalf("source data is unavailable on its retained PVC: %v: %s", err, out)
	}

	diagnosticsPath := filepath.Join(t.TempDir(), "diagnostics.json")
	diag := exec.CommandContext(ctx, binary, "diagnostics", "--namespace", namespace, "--name", name, "--out", diagnosticsPath)
	out, err := diag.CombinedOutput()
	assertRedacted(out)
	if err != nil {
		t.Fatalf("diagnostics failed: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(diagnosticsPath)
	if err != nil {
		t.Fatal(err)
	}
	assertRedacted(raw)
	if err := migration.ValidateDiagnosticsJSON(raw); err != nil {
		t.Fatalf("diagnostics output is not allowlisted: %v\n%s", err, raw)
	}
	fmt.Fprintln(os.Stderr, "migration CLI E2E completed using packaged CLI")
}
