package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

func newStatusCommand() *cobra.Command {
	var namespace, name, output string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Read the non-secret migration operation status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output != "json" {
				return fmt.Errorf("status output must be json")
			}
			kubeconfig, contextName, err := kubeOptions(cmd)
			if err != nil {
				return err
			}
			kube, _, err := migrationKubeClientWithOptions(kubeconfig, contextName)
			if err != nil {
				return err
			}
			op := &hav1alpha1.HomeAssistantMigration{}
			if err := kube.Get(cmd.Context(), client.ObjectKey{Namespace: namespace, Name: name}, op); err != nil {
				return fmt.Errorf("read migration status: %w", err)
			}
			view, err := migration.StatusForMigration(op)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(view)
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
