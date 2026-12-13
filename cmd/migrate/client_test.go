package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const kubeconfigTemplate = `apiVersion: v1
kind: Config
clusters:
- name: %[1]s
  cluster:
    server: %[2]s
    insecure-skip-tls-verify: true
contexts:
- name: %[1]s
  context:
    cluster: %[1]s
    user: %[1]s
users:
- name: %[1]s
  user:
    token: %[1]s-token
current-context: %[1]s
`

func writeKubeconfig(t *testing.T, dir, name, server string) string {
	t.Helper()
	path := filepath.Join(dir, name+".kubeconfig")
	contents := strings.ReplaceAll(kubeconfigTemplate, "%[1]s", name)
	contents = strings.ReplaceAll(contents, "%[2]s", server)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMigrationRESTConfigUsesActiveContext(t *testing.T) {
	dir := t.TempDir()
	path := writeKubeconfig(t, dir, "active", "https://active.example:6443")
	t.Setenv("KUBECONFIG", path)
	cfg, err := migrationRESTConfig("", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "https://active.example:6443" {
		t.Fatalf("host = %q", cfg.Host)
	}
}

func TestMigrationRESTConfigHonoursExplicitPathAndContext(t *testing.T) {
	dir := t.TempDir()
	first := writeKubeconfig(t, dir, "first", "https://first.example:6443")
	second := writeKubeconfig(t, dir, "second", "https://second.example:6443")
	cfg, err := migrationRESTConfig(first, "first")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "https://first.example:6443" {
		t.Fatalf("host = %q", cfg.Host)
	}
	// An explicit context overrides the file's current-context but still uses
	// the standard loading rules.
	t.Setenv("KUBECONFIG", first+string(os.PathListSeparator)+second)
	cfg, err = migrationRESTConfig("", "second")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "https://second.example:6443" {
		t.Fatalf("merged KUBECONFIG host = %q", cfg.Host)
	}
}

func TestMigrationRESTConfigFailsClosedForExplicitMissingPath(t *testing.T) {
	t.Setenv("KUBECONFIG", writeKubeconfig(t, t.TempDir(), "fallback", "https://fallback.example:6443"))
	if _, err := migrationRESTConfig(filepath.Join(t.TempDir(), "absent.kubeconfig"), ""); err == nil {
		t.Fatal("explicitly missing kubeconfig silently fell back to another cluster")
	}
}

func TestMigrationRESTConfigRejectsUnknownContext(t *testing.T) {
	path := writeKubeconfig(t, t.TempDir(), "known", "https://known.example:6443")
	if _, err := migrationRESTConfig(path, "unknown"); err == nil {
		t.Fatal("unknown context was accepted")
	}
}
