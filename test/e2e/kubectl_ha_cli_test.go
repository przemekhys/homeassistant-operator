package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func normalizeCollectedLine(data []byte) []byte {
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "Collected: ") {
			lines[i] = "Collected: <timestamp>"
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// TestKubectlHAPluginInvocation is an opt-in integration check that compares
// the packaged binary invoked directly with `kubectl ha` against the same
// configured cluster. It does not create or mutate any resources.
//
// Required environment:
//
//	HA_KUBECTL_HA_E2E=true
//	HA_KUBECTL_HA_BINARY=/absolute/path/to/kubectl-ha
//	HA_KUBECTL_HA_KUBECONFIG=/path/to/kubeconfig
//	HA_KUBECTL_HA_NAMESPACE=<namespace>
//	HA_KUBECTL_HA_NAME=<homeassistant name>
func TestKubectlHAPluginInvocation(t *testing.T) {
	if os.Getenv("HA_KUBECTL_HA_E2E") != "true" {
		t.Skip("set HA_KUBECTL_HA_E2E=true only with a disposable test cluster")
	}
	binary := os.Getenv("HA_KUBECTL_HA_BINARY")
	kubeconfig := os.Getenv("HA_KUBECTL_HA_KUBECONFIG")
	namespace := os.Getenv("HA_KUBECTL_HA_NAMESPACE")
	name := os.Getenv("HA_KUBECTL_HA_NAME")
	if binary == "" || kubeconfig == "" || namespace == "" || name == "" {
		t.Fatal("HA_KUBECTL_HA_BINARY, HA_KUBECTL_HA_KUBECONFIG, HA_KUBECTL_HA_NAMESPACE and HA_KUBECTL_HA_NAME are required")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("HA_KUBECTL_HA_BINARY must be an absolute path")
	}
	info, err := os.Stat(binary)
	if err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("invalid kubectl-ha binary %q: %v", binary, err)
	}
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Fatalf("kubectl is required for plugin discovery: %v", err)
	}
	pluginDir := t.TempDir()
	pluginPath := filepath.Join(pluginDir, "kubectl-ha")
	if err := os.Symlink(binary, pluginPath); err != nil {
		t.Fatal(err)
	}
	env := append([]string{}, os.Environ()...)
	env = append(env, "PATH="+pluginDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	type result struct {
		stdout []byte
		stderr []byte
		code   int
	}
	run := func(command string, args ...string) result {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, command, args...)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		code := 0
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				t.Fatalf("%s failed to start: %v", command, err)
			}
		}
		return result{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code}
	}

	for _, subcommand := range []string{"status", "doctor"} {
		t.Run(subcommand, func(t *testing.T) {
			args := []string{subcommand, name, "--kubeconfig", kubeconfig, "--namespace", namespace}
			direct := run(binary, args...)
			plugin := run("kubectl", append([]string{"ha"}, args...)...)
			expectedHeader := fmt.Sprintf("HomeAssistant: %s/%s\n", namespace, name)
			for invocation, res := range map[string]result{"direct": direct, "plugin": plugin} {
				if res.code != 0 && res.code != 1 {
					t.Fatalf("%s invocation must exit 0 or 1, got %d\nstderr:\n%s", invocation, res.code, res.stderr)
				}
				if !strings.HasPrefix(string(res.stdout), expectedHeader) {
					t.Fatalf("%s invocation report must start with %q\nstdout:\n%s\nstderr:\n%s", invocation, expectedHeader, res.stdout, res.stderr)
				}
			}
			if direct.code != plugin.code {
				t.Fatalf("exit codes differ: direct=%d plugin=%d\ndirect stderr=%s\nplugin stderr=%s",
					direct.code, plugin.code, direct.stderr, plugin.stderr)
			}
			normalizedDirect := normalizeCollectedLine(direct.stdout)
			normalizedPlugin := normalizeCollectedLine(plugin.stdout)
			if !bytes.Equal(normalizedDirect, normalizedPlugin) {
				t.Fatalf("reports differ between direct and kubectl ha invocation\ndirect:\n%s\nplugin:\n%s", direct.stdout, plugin.stdout)
			}
		})
	}
}
