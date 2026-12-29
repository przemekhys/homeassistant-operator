package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusCommandContract(t *testing.T) {
	cmd := newStatusCommand()
	for _, flag := range []string{"namespace", "name", "output", "kubeconfig", "context"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Fatalf("status lacks --%s", flag)
		}
	}
	if got := cmd.Flags().Lookup("output").DefValue; got != "json" {
		t.Fatalf("status output default = %q", got)
	}
}

func TestStatusCommandRejectsNonJSONOutput(t *testing.T) {
	cmd := newStatusCommand()
	cmd.SetArgs([]string{"--namespace", "home", "--name", "migration", "--output", "text"})
	err := cmd.Execute()
	if err == nil || err.Error() != "status output must be json" {
		t.Fatalf("error = %v", err)
	}
}

func TestCancelCommandRequiresConfirmation(t *testing.T) {
	cmd := newCancelCommand()
	cmd.SetArgs([]string{"--namespace", "home", "--name", "migration"})
	err := cmd.Execute()
	if err == nil || err.Error() != "cancel requires --confirm" {
		t.Fatalf("error = %v", err)
	}
}

func TestMigrationGuideDocumentsRecoveryAndCancellation(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "how-to", "migrate-existing-instance.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"ha-operator-migrate cancel", "--confirm", "Unknown", "do not rerun backup, upload, or restore", "automatic rollback", "abort"} {
		if !strings.Contains(string(guide), required) {
			t.Fatalf("guide lacks recovery instruction %q", required)
		}
	}
}

func TestMigrationDocumentationDescribesCurrentWorkflowAndScope(t *testing.T) {
	for path, required := range map[string][]string{
		filepath.Join("..", "..", "docs", "how-to", "migrate-existing-instance.md"): {
			"--stage backup --confirm", "--stage source-stop --confirm",
			"--stage restore --confirm", "ha-operator-migrate verify",
			"--stage resume --confirm", "--stage manual-cutover --confirm",
			"does not automate source stopping", "resolve-unknown-migration-outcome.md",
		},
		filepath.Join("..", "..", "docs", "how-to", "resolve-unknown-migration-outcome.md"): {
			"ha-operator-migrate backup-outcome observe",
			"ha-operator-migrate backup-outcome retry", "--acknowledge-duplicate-risk",
			"does not start a backup or replace fresh preflight", "Check the original backup attempt",
			"Acknowledge a separate backup attempt", "receipt.json", `select(.phase == "Accepted")`,
			"not proof of provenance",
		},
		filepath.Join("..", "..", "docs", "reference", "compatibility.md"): {
			"Trusted-homelab migration scope", "default-off",
			"signed checksums", "automatic traffic cutover",
		},
		filepath.Join("..", "..", "docs", "explanation", "resource-ownership.md"): {
			"Migration resources", "never adopts an existing target data PVC",
			"does not delete the archive or target PVC",
			"does not create or apply a synthetic configuration",
		},
	} {
		document, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range required {
			if !strings.Contains(string(document), text) {
				t.Fatalf("%s lacks %q", path, text)
			}
		}
	}
}

func TestProjectEntryPointsDescribeMigrationScope(t *testing.T) {
	for path, required := range map[string][]string{
		filepath.Join("..", "..", "README.md"): {
			"experimental, trusted-homelab workflow", "default-off",
			"does not stop the source", "independent user trial",
		},
		filepath.Join("..", "..", "docs", "index.md"): {
			"experimental, default-off trusted-homelab", "manual handover",
			"independent user trial",
		},
		filepath.Join("..", "..", "CHANGELOG.md"): {
			"Experimental trusted-homelab migration package", "default-off",
			"automatic rollback", "not a published release",
		},
	} {
		document, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range required {
			if !strings.Contains(string(document), text) {
				t.Fatalf("%s lacks %q", path, text)
			}
		}
	}
}
