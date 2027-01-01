package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/przemekhys/homeassistant-operator/internal/cli"
)

func newDoctorCommand(factory cli.ClientFactory) *cobra.Command {
	opts := cli.NewOptions()
	cmd := &cobra.Command{
		Use:   "doctor NAME",
		Short: "Run read-only checks for permissions, dependencies, secrets, HA, versions, mounts and restore blockers",
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := opts.Validate(args)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), opts.RequestTimeout)
			defer cancel()
			session, err := factory(ctx, opts)
			if err != nil {
				return err
			}
			report, err := cli.RunDoctor(ctx, session.Client, session.Namespace, name, session.Context)
			if err != nil {
				return err
			}
			cli.WriteDoctor(cmd.OutOrStdout(), report)
			if report.ExitCode() != 0 {
				return &cli.ExitError{Code: 1}
			}
			return nil
		},
	}
	cli.AddFlags(cmd, &opts)
	return cmd
}
