package main

import (
	"fmt"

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
			ctx := cmd.Context()
			session, err := factory(ctx, opts)
			if err != nil {
				return err
			}
			report, err := cli.RunDoctor(ctx, session.Client, session.Namespace, name, session.Context)
			if err != nil {
				return err
			}
			if opts.Output == cli.OutputJSON {
				if err := cli.WriteJSON(cmd.OutOrStdout(), report); err != nil {
					return fmt.Errorf("write doctor report: %w", err)
				}
			} else if err := cli.WriteDoctor(cmd.OutOrStdout(), report); err != nil {
				return fmt.Errorf("write doctor report: %w", err)
			}
			if report.ExitCode() != 0 {
				return &cli.ExitError{Code: 1}
			}
			return nil
		},
	}
	cli.AddFlags(cmd, &opts)
	return cmd
}
