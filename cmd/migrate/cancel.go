package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

func newCancelCommand() *cobra.Command {
	var namespace, name string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "cancel",
		Short: "Request cancellation without deleting migration artifacts",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !confirm {
				return fmt.Errorf("cancel requires --confirm")
			}
			kubeconfig, contextName, err := kubeOptions(cmd)
			if err != nil {
				return err
			}
			kube, _, err := migrationKubeClientWithOptions(kubeconfig, contextName)
			if err != nil {
				return err
			}
			return migration.Cancel(cmd.Context(), kube, namespace, name)
		},
	}
	cmd.Flags().StringVar(&namespace, "namespace", "", "Migration namespace")
	cmd.Flags().StringVar(&name, "name", "", "HomeAssistantMigration name")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "Acknowledge cancellation request")
	addKubeFlags(cmd)
	_ = cmd.MarkFlagRequired("namespace")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}
