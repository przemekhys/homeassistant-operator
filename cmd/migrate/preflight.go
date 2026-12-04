package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

func newPreflightCommand() *cobra.Command {
	var namespace, name, output string
	cmd := &cobra.Command{
		Use:   "preflight",
		Short: "Read migration preflight evidence without writing resources",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output != "json" {
				return fmt.Errorf("preflight output must be json")
			}
			kubeconfig, contextName, err := kubeOptions(cmd)
			if err != nil {
				return err
			}
			kube, _, err := migrationKubeClientWithOptions(kubeconfig, contextName)
			if err != nil {
				return err
			}
			result, err := migration.ReadPreflight(cmd.Context(), kube, namespace, name)
			if err != nil {
				return fmt.Errorf("read migration preflight: %w", err)
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}
	cmd.Flags().StringVar(&namespace, "namespace", "", "Migration namespace")
	cmd.Flags().StringVar(&name, "name", "", "HomeAssistantMigration name")
	cmd.Flags().StringVar(&output, "output", "json", "Output format (json)")
	addKubeFlags(cmd)
	_ = cmd.MarkFlagRequired("namespace")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}
