package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

func TestDiagnosticsCommandContract(t *testing.T) {
	cmd := newDiagnosticsCommand()
	for _, flag := range []string{"namespace", "name", "out", "output", "kubeconfig", "context"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Fatalf("diagnostics lacks --%s", flag)
		}
	}
	if got := cmd.Flags().Lookup("output").DefValue; got != "json" {
		t.Fatalf("diagnostics output default = %q", got)
	}
	if err := cmd.MarkFlagRequired("name"); err != nil {
		t.Fatal(err)
	}
}

func TestDiagnosticsCommandRejectsNonJSONOutput(t *testing.T) {
	cmd := newDiagnosticsCommand()
	cmd.SetArgs([]string{"--namespace", "home", "--name", "migration", "--output", "text"})
	err := cmd.Execute()
	if err == nil || err.Error() != "diagnostics output must be json" {
		t.Fatalf("error = %v", err)
	}
}

func TestDiagnosticsGoldenFixtureIsAllowlisted(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "diagnostics.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := migration.ValidateDiagnosticsJSON(raw); err != nil {
		t.Fatalf("golden diagnostics fixture is not allowlisted: %v", err)
	}
}
