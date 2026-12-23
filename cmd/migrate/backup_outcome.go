package main

import (
	"encoding/json"
	"fmt"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/spf13/cobra"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func newBackupOutcomeCommandForClient(kube client.Client) *cobra.Command {
	return newBackupOutcomeCommand(func(*cobra.Command) (client.Client, error) { return kube, nil })
}

func newBackupOutcomeCommand(factory func(*cobra.Command) (client.Client, error)) *cobra.Command {
	root := &cobra.Command{Use: "backup-outcome", Short: "Inspect an ambiguous backup without retrying it"}
	var namespace, name, backupID string
	var confirm bool
	observe := &cobra.Command{
		Use:   "observe",
		Short: "Request read-only observation of a backup with a bound dispatch receipt",
		RunE: func(cmd *cobra.Command, _ []string) error {
			kube, err := factory(cmd)
			if err != nil {
				return fmt.Errorf("kubernetes access unavailable")
			}
			result, err := migration.RequestBackupOutcomeObservation(cmd.Context(), kube, namespace, name, backupID, confirm)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}
	observe.Flags().StringVar(&namespace, "namespace", "", "Migration namespace")
	observe.Flags().StringVar(&name, "name", "", "Migration operation name")
	observe.Flags().StringVar(&backupID, "backup-id", "", "Specific candidate backup ID")
	observe.Flags().BoolVar(&confirm, "confirm", false, "Request a read-only observation; never sends another backup")
	addKubeFlags(observe)
	_ = observe.MarkFlagRequired("namespace")
	_ = observe.MarkFlagRequired("name")
	_ = observe.MarkFlagRequired("backup-id")
	root.AddCommand(observe)
	root.AddCommand(newBackupRetryCommand(factory))
	return root
}

func newBackupRetryCommand(factory func(*cobra.Command) (client.Client, error)) *cobra.Command {
	var namespace, oldName, newName string
	var confirm, acknowledge bool
	const warning = "A new attempt may create two backups, concurrent work, additional storage use, and retention effects."
	cmd := &cobra.Command{
		Use:   "retry",
		Short: "Acknowledge risks for a separately created migration",
		Long: warning + " " +
			"Create a separate migration first; this command records consent only and does not start a backup.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !confirm || !acknowledge {
				return fmt.Errorf("%s New attempt requires --confirm and --acknowledge-duplicate-risk", warning)
			}
			kube, err := factory(cmd)
			if err != nil {
				return fmt.Errorf("kubernetes access unavailable")
			}
			result, err := migration.AcknowledgeBackupRetry(cmd.Context(), kube, namespace, oldName, newName, confirm, acknowledge)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}
	cmd.Flags().StringVar(&namespace, "namespace", "", "Migration namespace")
	cmd.Flags().StringVar(&oldName, "name", "", "Original migration name")
	cmd.Flags().StringVar(&newName, "new-name", "", "Already-created separate migration name")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "Confirm the separate retry decision")
	cmd.Flags().BoolVar(&acknowledge, "acknowledge-duplicate-risk", false, "Acknowledge duplicate backup and resource risks")
	addKubeFlags(cmd)
	_ = cmd.MarkFlagRequired("namespace")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("new-name")
	return cmd
}

func newBackupOutcomeProductionCommand() *cobra.Command {
	return newBackupOutcomeCommand(func(cmd *cobra.Command) (client.Client, error) {
		kubeconfig, contextName, err := kubeOptions(cmd)
		if err != nil {
			return nil, err
		}
		kube, _, err := migrationKubeClientWithOptions(kubeconfig, contextName)
		return kube, err
	})
}
