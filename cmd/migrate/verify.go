package main

import (
	"encoding/json"
	"fmt"
	"regexp"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/spf13/cobra"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var verificationDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type verificationView struct {
	SchemaVersion string `json:"schemaVersion"`
	ResultDigest  string `json:"resultDigest,omitempty"`
	Verified      bool   `json:"verified"`
}

func newVerifyCommand() *cobra.Command {
	var namespace, name, output string
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Read the controller-published migration verification result",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output != "json" {
				return fmt.Errorf("verify output must be json")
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
				return fmt.Errorf("read migration verification: %w", err)
			}
			view := verificationView{SchemaVersion: "migration-verification/v1"}
			if op.Status.Execution != nil && op.Status.Execution.Verification != nil {
				digest := op.Status.Execution.Verification.ResultDigest
				if verificationDigestPattern.MatchString(digest) {
					view.ResultDigest = digest
					view.Verified = true
				}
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
