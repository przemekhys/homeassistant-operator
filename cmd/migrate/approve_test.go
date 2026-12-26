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

func TestBackupApprovalExplainsUnconfirmedCommandAvailability(t *testing.T) {
	cmd := newApproveCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(out.String())
	if !strings.Contains(text, "backup") || !strings.Contains(text, "unconfirmed") {
		t.Fatalf("approval help does not disclose unconfirmed backup command availability: %s", out.String())
	}
}

func TestBackupApprovalRequiresExplicitAcknowledgement(t *testing.T) {
	useOfflineKubeconfig(t)
	previous := approveStage
	t.Cleanup(func() { approveStage = previous })
	called := false
	approveStage = func(_ context.Context, _ client.Client, _, _, _ string, _ ...bool) (migrationprotocol.ApprovalPreview, error) {
		called = true
		return migrationprotocol.ApprovalPreview{ReviewID: "sha256:test"}, nil
	}
	cmd := newApproveCommand()
	cmd.SetArgs([]string{"--namespace", "home", "--name", "migration", "--stage", "backup", "--confirm"})
	if err := cmd.Execute(); err == nil || called {
		t.Fatal("backup approval was recorded without explicit acknowledgement of the unconfirmed command")
	}
}

func TestApproveCommandAcceptsDirectConfirmedStage(t *testing.T) {
	useOfflineKubeconfig(t)
	previous := approveStage
	t.Cleanup(func() { approveStage = previous })
	approveStage = func(_ context.Context, _ client.Client, _, _, stage string, ack ...bool) (migrationprotocol.ApprovalPreview, error) {
		if stage != "backup" {
			t.Fatalf("stage = %q", stage)
		}
		if len(ack) != 1 || !ack[0] {
			t.Fatal("explicit acknowledgement was not passed to the approval writer")
		}
		return migrationprotocol.ApprovalPreview{ReviewID: "sha256:test"}, nil
	}
	cmd := newApproveCommand()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"--namespace", "home", "--name", "migration", "--stage", "backup", "--confirm", "--acknowledge-unconfirmed-backup-command"})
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
