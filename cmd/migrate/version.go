package main

import (
	"encoding/json"
	"fmt"
	goruntime "runtime"

	"github.com/spf13/cobra"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/version"
)

func newVersionCommand() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print migration CLI version and supported MVP profile",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output != "json" {
				return fmt.Errorf("version output must be json")
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{
				"schemaVersion":         "migration-cli-version/v1",
				"version":               version.Version,
				"commit":                version.GitCommit,
				"goos":                  goruntime.GOOS,
				"goarch":                goruntime.GOARCH,
				"protocol":              "v1",
				"homeAssistant":         migration.SupportedHomeAssistantVersions()[0],
				"homeAssistantVersions": migration.SupportedHomeAssistantVersionsText(),
				"archiveFormat":         "metadata-v2/securetar-v3/gzip-tar",
			})
		},
	}
	cmd.Flags().StringVar(&output, "output", "json", "Output format (json)")
	return cmd
}
