package main

import (
	"context"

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
			ctx, cancel := context.WithTimeout(cmd.Context(), opts.RequestTimeout)
			defer cancel()
			session, err := factory(ctx, opts)
			if err != nil {
				return err
			}
			report, err := cli.CollectStatus(ctx, session.Client, session.Namespace, name, session.Context)
			if err != nil {
				return err
			}
			cli.WriteStatus(cmd.OutOrStdout(), report)
			if report.ExitCode() != 0 {
				return &cli.ExitError{Code: 1}
			}
			return nil
		},
	}
	cli.AddFlags(cmd, &opts)
	return cmd
}
