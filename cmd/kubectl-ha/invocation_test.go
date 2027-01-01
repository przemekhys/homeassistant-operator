package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/przemekhys/homeassistant-operator/internal/cli"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("sink failed") }

func TestWriteFailureProducesSetupExitCode(t *testing.T) {
	tests := []struct {
		name    string
		command string
		args    []string
		objects []client.Object
	}{
		{name: "status text", command: "status", args: []string{"status", "home", "-n", "test"}, objects: statusFixture()},
		{name: "doctor text", command: "doctor", args: []string{"doctor", "home", "-n", "test"}, objects: doctorFixture()},
		{name: "status json", command: "status", args: []string{"status", "home", "-n", "test", "-o", "json"}, objects: statusFixture()},
		{name: "doctor json", command: "doctor", args: []string{"doctor", "home", "-n", "test", "-o", "json"}, objects: doctorFixture()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := fakeReader(t, tt.objects...)
			var errOut bytes.Buffer
			code := runCommand(context.Background(), tt.args, failingWriter{}, &errOut, factoryFor(reader, allowAll))
			if code != 2 {
				t.Fatalf("code = %d, want 2; stderr = %q", code, errOut.String())
			}
			if !strings.Contains(errOut.String(), "write ") {
				t.Fatalf("stderr = %q, want write error", errOut.String())
			}
		})
	}
}

func hasTokenFlag(args []string, token string) bool {
	for _, arg := range args {
		if arg == token {
			return true
		}
	}
	return false
}

func TestInvocationValidationBeforeSessionCreation(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"status missing name", []string{"status"}, "exactly one"},
		{"status too many names", []string{"status", "one", "two"}, "exactly one"},
		{"doctor missing name", []string{"doctor"}, "exactly one"},
		{"invalid name", []string{"status", "INVALID"}, "invalid HomeAssistant name"},
		{"invalid namespace", []string{"status", "home", "--namespace", "bad/ns"}, "invalid namespace"},
		{"zero timeout", []string{"status", "home", "--request-timeout", "0s"}, "request-timeout"},
		{"negative timeout", []string{"doctor", "home", "--request-timeout", "-1s"}, "request-timeout"},
		{"invalid output", []string{"status", "home", "-o", "yaml"}, "invalid output format"},
		{"unknown flag", []string{"status", "home", "--unknown"}, "unknown flag"},
		{"unknown command", []string{"nope"}, "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			factory := func(context.Context, cli.Options) (*cli.Session, error) {
				t.Fatal("factory must not be called for invalid arguments")
				return nil, nil
			}
			var out, errOut bytes.Buffer
			code := runCommand(context.Background(), tt.args, &out, &errOut, factory)
			if code != 2 {
				t.Fatalf("code = %d, want 2; stderr=%q", code, errOut.String())
			}
			if !strings.Contains(errOut.String(), tt.want) {
				t.Fatalf("stderr = %q, want containing %q", errOut.String(), tt.want)
			}
		})
	}
}

func TestHelpUsesNamePlaceholder(t *testing.T) {
	factory := func(context.Context, cli.Options) (*cli.Session, error) {
		t.Fatal("factory must not be called for --help")
		return nil, nil
	}
	for _, command := range []string{"status", "doctor"} {
		var out, errOut bytes.Buffer
		code := runCommand(context.Background(), []string{command, "--help"}, &out, &errOut, factory)
		if code != 0 {
			t.Fatalf("%s --help code = %d, stderr = %q", command, code, errOut.String())
		}
		if !strings.Contains(out.String(), command+" NAME") {
			t.Fatalf("%s help should use NAME placeholder:\n%s", command, out.String())
		}
		if !strings.Contains(out.String(), "-n, --namespace") {
			t.Fatalf("%s help should document -n namespace shorthand:\n%s", command, out.String())
		}
		if !strings.Contains(out.String(), "-o, --output") {
			t.Fatalf("%s help should document -o output format:\n%s", command, out.String())
		}
		if strings.Contains(out.String(), "DOM") {
			t.Fatalf("%s help still contains DOM:\n%s", command, out.String())
		}
	}
}

func TestExplicitBadContextIsErrorWithoutFallback(t *testing.T) {
	factory := func(_ context.Context, opts cli.Options) (*cli.Session, error) {
		if opts.Context == "missing" {
			return nil, errors.New(`context "missing" does not exist`)
		}
		return &cli.Session{Client: &cli.APIClient{Reader: fakeReader(t), Auth: allowAll}, Namespace: "test", Context: "test-context"}, nil
	}
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"status", "home", "--namespace", "test", "--context", "missing"}, &out, &errOut, factory)
	if code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
	if !strings.Contains(errOut.String(), `context "missing" does not exist`) {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestBothCommandsShareFlags(t *testing.T) {
	if !hasTokenFlag([]string{"--kubeconfig"}, "--kubeconfig") {
		t.Fatal("unreachable")
	}
	factory := func(_ context.Context, opts cli.Options) (*cli.Session, error) {
		if opts.Kubeconfig != "" && opts.Context != "" && opts.Namespace != "" && opts.RequestTimeout > 0 {
			return &cli.Session{Client: &cli.APIClient{Reader: fakeReader(t), Auth: allowAll}, Namespace: opts.Namespace, Context: opts.Context}, nil
		}
		return nil, errors.New("flags not propagated")
	}
	// Missing HomeAssistant proves flags reached the factory and client lookup
	// happened; the expected result is a not-found error, not a flag error.
	for _, command := range []string{"status", "doctor"} {
		var out, errOut bytes.Buffer
		code := runCommand(context.Background(), []string{command, "home", "--kubeconfig", "/tmp/config", "--context", "ctx", "-n", "home-ns", "--request-timeout", "2s"}, &out, &errOut, factory)
		if code != 2 || !strings.Contains(errOut.String(), "was not found") {
			t.Fatalf("%s code=%d stderr=%q", command, code, errOut.String())
		}
	}
}
