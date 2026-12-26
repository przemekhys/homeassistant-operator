package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
)

func TestSafeSourceIDRejectsCredentialsAndQuery(t *testing.T) {
	if got, err := safeSourceID("https://ha.example.test/base"); err != nil ||
		got != "https://ha.example.test/base" {
		t.Fatalf("safeSourceID() = %q, %v", got, err)
	}
	for _, unsafe := range []string{
		"https://token@ha.example.test", "https://ha.example.test/?token=secret", "not-a-url",
		"https://ha.example.test/#secret", "ftp://ha.example.test", "http://ha.example.test",
	} {
		if _, err := safeSourceID(unsafe); err == nil {
			t.Fatalf("unsafe source URL accepted: %s", unsafe)
		}
	}
}

func TestImportCommandAcceptsSourceTokenReference(t *testing.T) {
	cmd := newImportCommand()
	if cmd.Flags().Lookup("source-token-secret") == nil || cmd.Flags().Lookup("source-token-key") == nil {
		t.Fatal("source token Secret reference flags are missing")
	}
	if got := cmd.Flags().Lookup("source-token-key").DefValue; got != "token" {
		t.Fatalf("default token key = %q", got)
	}
}

func TestImportCommandAcceptsRecoveryKeyReference(t *testing.T) {
	cmd := newImportCommand()
	if cmd.Flags().Lookup("recovery-key-secret") == nil || cmd.Flags().Lookup("recovery-key-key") == nil {
		t.Fatal("recovery key Secret reference flags are missing")
	}
	if got := cmd.Flags().Lookup("recovery-key-key").DefValue; got != "key" {
		t.Fatalf("default recovery key = %q", got)
	}
}

func TestVersionCommandOutputsSupportedProfile(t *testing.T) {
	cmd := newVersionCommand()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"--output", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("version command: %v", err)
	}
	var got map[string]string
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("decode version output: %v", err)
	}
	if got["schemaVersion"] != "migration-cli-version/v1" ||
		got["protocol"] != "v1" || got["homeAssistant"] != "2026.11.0" {
		t.Fatalf("unexpected version output: %#v", got)
	}
}

func TestRootCommandReportsErrorsOnce(t *testing.T) {
	root := newRootCommand()
	root.SetArgs([]string{"scan"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.Execute(); err == nil {
		t.Fatal("expected scan validation error")
	}

	oldStderr := os.Stderr
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = write
	reportCommandError(errors.New("single error"))
	_ = write.Close()
	os.Stderr = oldStderr

	output, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(output); got != "single error\n" {
		t.Fatalf("error output = %q, want exactly one line", got)
	}
}
