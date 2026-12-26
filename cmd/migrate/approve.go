package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

var (
	createApprovalPreview = migration.CreateApprovalPreview
	applyApprovalPreview  = migration.ApplyApprovalPreview
	approveStage          = migration.ApproveStage
)

func newApproveCommand() *cobra.Command {
	var namespace, name, stage, review, out string
	var confirm bool
	var acknowledgeBackupCommand bool
	cmd := &cobra.Command{
		Use:   "approve",
		Short: "Create or apply a reviewed migration approval",
		Long:  "Create or apply a reviewed migration approval. Backup command availability is unconfirmed; explicitly acknowledge this limitation when approving backup.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if name == "" || namespace == "" {
				return fmt.Errorf("approve requires --namespace and --name")
			}
			if stage != "" {
				if review != "" {
					return fmt.Errorf("approve --stage cannot be combined with --review")
				}
				if !migrationprotocol.SupportedApprovalID(stage) {
					return fmt.Errorf("unsupported approval stage")
				}
				if stage == "backup" && confirm && !acknowledgeBackupCommand {
					return fmt.Errorf("backup approval requires --acknowledge-unconfirmed-backup-command")
				}
				kubeconfig, contextName, err := kubeOptions(cmd)
				if err != nil {
					return err
				}
				kube, _, err := migrationKubeClientWithOptions(kubeconfig, contextName)
				if err != nil {
					return err
				}
				if confirm {
					if out != "" {
						return fmt.Errorf("approve --stage --confirm cannot be combined with --out")
					}
					preview, err := approveStage(cmd.Context(), kube, namespace, name, stage, acknowledgeBackupCommand)
					if err != nil {
						return fmt.Errorf("approve migration stage: %w", err)
					}
					return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{
						"schemaVersion": "migration-approval-result/v1", "reviewID": preview.ReviewID,
					})
				}
				if out == "" {
					return fmt.Errorf("approve --stage requires --confirm or --out")
				}
				preview, err := createApprovalPreview(cmd.Context(), kube, namespace, name, stage)
				if err != nil {
					return fmt.Errorf("create approval preview: %w", err)
				}
				raw, err := json.MarshalIndent(preview, "", "  ")
				if err != nil {
					return err
				}
				return os.WriteFile(out, append(raw, '\n'), 0o600)
			}
			if review == "" || !confirm {
				return fmt.Errorf("approve requires --stage (--confirm or --out) or --review --confirm")
			}
			raw, err := os.ReadFile(review)
			if err != nil {
				return fmt.Errorf("read approval review: %w", err)
			}
			var preview migrationprotocol.ApprovalPreview
			if err := json.Unmarshal(raw, &preview); err != nil {
				return fmt.Errorf("parse approval review: %w", err)
			}
			if preview.ApprovalID == "backup" && !acknowledgeBackupCommand {
				return fmt.Errorf("backup approval requires --acknowledge-unconfirmed-backup-command")
			}
			kubeconfig, contextName, err := kubeOptions(cmd)
			if err != nil {
				return err
			}
			kube, _, err := migrationKubeClientWithOptions(kubeconfig, contextName)
			if err != nil {
				return err
			}
			if err := applyApprovalPreview(cmd.Context(), kube, namespace, name, preview, acknowledgeBackupCommand); err != nil {
				return fmt.Errorf("apply approval review: %w", err)
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{
				"schemaVersion": "migration-approval-result/v1", "reviewID": preview.ReviewID,
			})
		},
	}
	cmd.Flags().StringVar(&namespace, "namespace", "", "Migration namespace")
	cmd.Flags().StringVar(&name, "name", "", "HomeAssistantMigration name")
	cmd.Flags().StringVar(&stage, "stage", "", "Approval stage to preview")
	cmd.Flags().StringVar(&review, "review", "", "Path to a saved approval preview")
	cmd.Flags().StringVar(&out, "out", "", "Path for the approval preview")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "Confirm applying the reviewed approval")
	cmd.Flags().BoolVar(&acknowledgeBackupCommand, "acknowledge-unconfirmed-backup-command", false, "Acknowledge unconfirmed backup command availability")
	addKubeFlags(cmd)
	return cmd
}
