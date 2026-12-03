// Package app wires the drover command line.
package app

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/errs"
)

// NewRootCmd builds the CLI.
func NewRootCmd(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "drover",
		Short:         "Supervise a stack of local processes",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(os.Stdout)
	root.CompletionOptions.DisableDefaultCmd = true // newCompletionCmd replaces it
	pf := root.PersistentFlags()
	pf.String("config", "", "path to a drover.yaml (overrides discovery)")
	pf.String("stack", "", "stack name to use when several stack files are discovered")
	pf.CountP("verbose", "v", "log each external call with its duration (repeatable)")
	pf.BoolP("quiet", "q", false, "print errors only")
	pf.Bool("no-color", false, "disable colour (NO_COLOR is honoured too)")
	pf.Bool("json", false, "machine-readable output where supported")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError(err) })
	root.AddCommand(
		newUpCmd(), newDownCmd(), newStatusCmd(), newLogsCmd(),
		newConfigCmd(), newStacksCmd(), newInitCmd(), newDoctorCmd(),
		newVersionCmd(version), newCompletionCmd(), newUpdateCmd(version), newInternalRunCmd(),
	)

	return root
}

func usageError(err error) error {
	return &errs.Error{
		Code: errs.CodeUsage, Message: err.Error(), Fix: "run with --help for usage", Exit: errs.ExitUsage,
	}
}

// Run executes the CLI with the given arguments.
func Run(version string, args []string) error {
	root := NewRootCmd(version)
	root.SetArgs(args)
	err := root.Execute()
	if err != nil && strings.HasPrefix(err.Error(), "unknown command") {
		return usageError(err)
	}

	return err
}
