package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/przemekhys/homeassistant-operator/internal/cli"
)

func main() {
	os.Exit(runCommand(context.Background(), os.Args[1:], os.Stdout, os.Stderr, cli.NewSession))
}

func newRootCommand(factory cli.ClientFactory) *cobra.Command {
	root := &cobra.Command{
		Use:           "kubectl-ha",
		Short:         "Read-only status and diagnostics for Home Assistant operator instances",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newStatusCommand(factory), newDoctorCommand(factory))
	return root
}

func runCommand(ctx context.Context, args []string, out, errOut io.Writer, factory cli.ClientFactory) int {
	root := newRootCommand(factory)
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err != nil {
		if message := cli.ReportError(err); message != "" {
			_, _ = fmt.Fprintln(errOut, message)
		}
		return cli.ExitCode(err)
	}
	return 0
}
