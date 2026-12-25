package app

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/errs"
	"github.com/cabrera-evil/drover-cli/internal/runner"
)

// newInternalRunCmd is the in-pane supervisor that `up` runs in every pane (see runner.PaneCommand).
func newInternalRunCmd() *cobra.Command {
	var o runner.Options
	c := &cobra.Command{
		Use:    "internal-run --name N --log FILE [--env-script FILE] [--restart P] [--max N] -- CMD",
		Short:  "Supervise one process inside a pane (used by up)",
		Hidden: true,
		Args:   cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Cmd = strings.Join(args, " ")
			o.Stdout = cmd.OutOrStdout()
			if term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
				o.Terminal = os.Stdin
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			code, err := runner.Run(ctx, o)
			if err != nil {
				return err
			}
			if code != 0 && ctx.Err() == nil {
				return &errs.Error{Code: errs.CodeRunFailed, Exit: code,
					Message: fmt.Sprintf("%s exited with code %d", o.Name, code),
					Fix:     "drover up --restart to start it again"}
			}

			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&o.Name, "name", "", "process name")
	f.StringVar(&o.LogPath, "log", "", "log file (ANSI-stripped copy of the output)")
	f.StringVar(&o.EnvScript, "env-script", "", "script sourced before the command")
	f.StringVar(&o.Restart, "restart", "never", "never or on-failure")
	f.IntVar(&o.Max, "max", 0, "on-failure restarts; 0 is unlimited")
	_ = c.MarkFlagRequired("name")
	_ = c.MarkFlagRequired("log")

	return c
}
