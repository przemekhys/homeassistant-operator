package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOptionsValidate(t *testing.T) {
	tests := []struct {
		name    string
		opts    Options
		args    []string
		want    string
		wantErr string
	}{
		{name: "valid", opts: Options{RequestTimeout: 10 * time.Second, Namespace: "homes"}, args: []string{"home"}, want: "home"},
		{name: "valid json output", opts: Options{RequestTimeout: 10 * time.Second, Output: OutputJSON}, args: []string{"home"}, want: "home"},
		{name: "invalid output", opts: Options{RequestTimeout: 10 * time.Second, Output: "yaml"}, args: []string{"home"}, wantErr: "invalid output format"},
		{name: "missing", opts: Options{RequestTimeout: time.Second}, args: nil, wantErr: "exactly one"},
		{name: "too many", opts: Options{RequestTimeout: time.Second}, args: []string{"a", "b"}, wantErr: "exactly one"},
		{name: "invalid name", opts: Options{RequestTimeout: time.Second}, args: []string{"INVALID_NAME"}, wantErr: "invalid HomeAssistant name"},
		{name: "zero timeout", opts: Options{RequestTimeout: 0}, args: []string{"home"}, wantErr: "request-timeout"},
		{name: "negative timeout", opts: Options{RequestTimeout: -time.Second}, args: []string{"home"}, wantErr: "request-timeout"},
		{name: "invalid namespace", opts: Options{RequestTimeout: time.Second, Namespace: "bad/ns"}, args: []string{"home"}, wantErr: "invalid namespace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.opts.Validate(tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewOptionsDefaults(t *testing.T) {
	opts := NewOptions()
	if opts.RequestTimeout != 10*time.Second {
		t.Fatalf("default timeout = %s, want 10s", opts.RequestTimeout)
	}
	if opts.Output != OutputText {
		t.Fatalf("default output = %q, want %q", opts.Output, OutputText)
	}
}

func writeKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	content := `apiVersion: v1
kind: Config
clusters:
- name: cluster-a
  cluster:
    server: https://127.0.0.1:6443
contexts:
- name: context-a
  context:
    cluster: cluster-a
    user: user-a
    namespace: homes
users:
- name: user-a
  user: {}
current-context: context-a
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRESTConfigAndNamespaceResolution(t *testing.T) {
	path := writeKubeconfig(t)
	config, err := LoadRESTConfig(path, "context-a")
	if err != nil {
		t.Fatal(err)
	}
	if config.Host != "https://127.0.0.1:6443" {
		t.Fatalf("host = %q", config.Host)
	}
	if _, err := LoadRESTConfig(path, "missing-context"); err == nil {
		t.Fatal("explicit missing context must fail without fallback")
	}
	if _, err := LoadRESTConfig(filepath.Join(t.TempDir(), "missing"), "context-a"); err == nil {
		t.Fatal("explicit missing kubeconfig must fail without fallback")
	}
	ns, err := ResolveNamespace(path, "context-a", "")
	if err != nil || ns != "homes" {
		t.Fatalf("namespace = %q, error = %v", ns, err)
	}
	ns, err = ResolveNamespace(path, "context-a", "explicit")
	if err != nil || ns != "explicit" {
		t.Fatalf("explicit namespace = %q, error = %v", ns, err)
	}
	if got := ResolveContext(path, ""); got != "context-a" {
		t.Fatalf("context = %q", got)
	}
	if got := ResolveContext(path, "override"); got != "override" {
		t.Fatalf("context = %q", got)
	}
}
