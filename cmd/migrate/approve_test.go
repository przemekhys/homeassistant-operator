package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func TestApproveCommandContractRequiresStageOrReview(t *testing.T) {
	cmd := newApproveCommand()
	if cmd.Flags().Lookup("stage") == nil || cmd.Flags().Lookup("review") == nil ||
		cmd.Flags().Lookup("confirm") == nil {
		t.Fatal("approve command lacks stage/review/confirm flags")
	}
}

func TestApproveCommandAcceptsDirectConfirmedStage(t *testing.T) {
	useOfflineKubeconfig(t)
	previous := approveStage
	t.Cleanup(func() { approveStage = previous })
	approveStage = func(_ context.Context, _ client.Client, _, _, stage string) (migrationprotocol.ApprovalPreview, error) {
		if stage != "backup" {
			t.Fatalf("stage = %q", stage)
		}
		return migrationprotocol.ApprovalPreview{ReviewID: "sha256:test"}, nil
	}
	cmd := newApproveCommand()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"--namespace", "home", "--name", "migration", "--stage", "backup", "--confirm"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "migration-approval-result/v1") {
		t.Fatalf("unexpected output: %s", output.String())
	}
}

func TestApproveCommandRejectsUnsupportedStageWithoutWriting(t *testing.T) {
	cmd := newApproveCommand()
	cmd.SetArgs([]string{"--namespace", "home", "--name", "migration", "--stage", "approve-all", "--confirm"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "unsupported approval stage") {
		t.Fatalf("error = %v", err)
	}
}
