package main

import (
	"encoding/json"
	"fmt"
	"os"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/version"
	"github.com/spf13/cobra"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func newDiagnosticsCommand() *cobra.Command {
	var namespace, name, output, out string
	cmd := &cobra.Command{
		Use:   "diagnostics",
		Short: "Write an allowlisted, pseudonymized migration diagnostics report",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output != "json" {
				return fmt.Errorf("diagnostics output must be json")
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
				return fmt.Errorf("read migration diagnostics: %w", err)
			}
			view, err := migration.DiagnosticsForMigration(op)
			if err != nil {
				return err
			}
			view.CLIVersion = version.Version
			raw, err := json.Marshal(view)
			if err != nil {
				return fmt.Errorf("encode migration diagnostics: %w", err)
			}
			if err := migration.ValidateDiagnosticsJSON(raw); err != nil {
				return err
			}
			if out != "" {
				if err := os.WriteFile(out, append(raw, '\n'), 0o600); err != nil {
					return fmt.Errorf("write migration diagnostics: %w", err)
				}
				return nil
			}
			_, err = cmd.OutOrStdout().Write(append(raw, '\n'))
			return err
		},
	}
	cmd.Flags().StringVar(&namespace, "namespace", "", "Migration namespace")
	cmd.Flags().StringVar(&name, "name", "", "HomeAssistantMigration name")
	cmd.Flags().StringVar(&out, "out", "", "Write the diagnostics report to this file")
	cmd.Flags().StringVar(&output, "output", "json", "Output format (json)")
	addKubeFlags(cmd)
	_ = cmd.MarkFlagRequired("namespace")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}
