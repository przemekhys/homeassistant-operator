package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/przemekhys/homeassistant-operator/internal/cli"
)

func newStatusCommand(factory cli.ClientFactory) *cobra.Command {
	opts := cli.NewOptions()
	cmd := &cobra.Command{
		Use:   "status NAME",
		Short: "Show conditions, workload, storage, API, synchronization and backup readiness",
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
			report, err := cli.CollectStatus(ctx, session.Client, session.Namespace, name, session.Context)
			if err != nil {
				return err
			}
			if opts.Output == cli.OutputJSON {
				if err := cli.WriteJSON(cmd.OutOrStdout(), report); err != nil {
					return fmt.Errorf("write status report: %w", err)
				}
			} else if err := cli.WriteStatus(cmd.OutOrStdout(), report); err != nil {
				return fmt.Errorf("write status report: %w", err)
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
