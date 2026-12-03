package app

import (
	"context"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/diag"
	"github.com/cabrera-evil/drover-cli/internal/errs"
	"github.com/cabrera-evil/drover-cli/internal/mux"
	"github.com/cabrera-evil/drover-cli/internal/orchestrator"
	"github.com/cabrera-evil/drover-cli/internal/probe"
	"github.com/cabrera-evil/drover-cli/internal/selection"
	"github.com/cabrera-evil/drover-cli/internal/state"
)

const (
	pollInterval   = 500 * time.Millisecond
	defaultTimeout = 60 * time.Second
	flagPreset     = "preset"
	flagRestart    = "restart"
)

func newUpCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "up [group...]",
		Short: "Start groups of processes, one multiplexer workspace per group",
		Long: "Start the given groups (all groups when none are given and stdin is not a terminal; a picker otherwise).\n" +
			"A group already running is focused, unless --restart recreates it.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runOrchestrated(cmd, args, true)
		},
		ValidArgsFunction: completeGroups,
	}
	c.Flags().String(flagPreset, "", "only start processes matching this preset")
	c.Flags().Bool(flagRestart, false, "recreate groups that are already running")

	return c
}

func newDownCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "down [group...]",
		Short:             "Run stop commands and close the workspaces drover started",
		RunE:              func(cmd *cobra.Command, args []string) error { return runOrchestrated(cmd, args, false) },
		ValidArgsFunction: completeGroups,
	}
}

func runOrchestrated(cmd *cobra.Command, args []string, up bool) error {
	cfg, err := loadActive(cmd)
	if err != nil {
		return err
	}
	preset, _ := cmd.Flags().GetString(flagPreset)
	if len(args) == 0 && len(cfg.Groups) > 0 && interactive(cmd) {
		args, preset, err = pick(cmd, cfg, up)
		if err != nil {
			return err
		}
	}
	groups, err := resolveGroups(cfg, args, preset)
	if err != nil {
		return err
	}
	d, closeDiag, err := newDeps(cmd, cfg)
	if err != nil {
		return err
	}
	defer closeDiag()
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	restart, _ := cmd.Flags().GetBool(flagRestart)
	req := orchestrator.Request{Config: cfg, Stack: cfg.Name, Groups: groups, Restart: restart}
	if up {
		_, err = orchestrator.Up(ctx, d, req)
	} else {
		_, err = orchestrator.Down(ctx, d, req)
	}

	return err
}

// resolveGroups maps each requested group (every group when none) to its selected processes. A stack
// without groups is one implicit group named after the stack.
func resolveGroups(cfg *config.Config, groups []string, preset string) (map[string][]string, error) {
	if len(cfg.Groups) == 0 {
		if len(groups) > 0 {
			return nil, &errs.Error{Code: errs.CodeUsage, Exit: errs.ExitUsage,
				Message: "this stack defines no groups", Fix: "run without group arguments"}
		}
		names, err := selection.Select(cfg, selection.Options{Preset: preset})

		return map[string][]string{cfg.Name: names}, err
	}
	if len(groups) == 0 {
		groups = slices.Sorted(maps.Keys(cfg.Groups))
	}
	out := map[string][]string{}
	for _, g := range groups {
		names, err := selection.Select(cfg, selection.Options{Groups: []string{g}, Preset: preset})
		if err != nil {
			return nil, err
		}
		if len(names) > 0 {
			out[g] = names
		}
	}
	if len(out) == 0 {
		return nil, &errs.Error{Code: errs.CodeUsage, Exit: errs.ExitUsage,
			Message: "the selection matches no process", Fix: "check the group and preset names with drover config show"}
	}

	return out, nil
}

func newDeps(cmd *cobra.Command, cfg *config.Config) (orchestrator.Deps, func(), error) {
	nop := func() {}
	home, err := os.UserHomeDir()
	if err != nil {
		return orchestrator.Deps{}, nop, err
	}
	stateDir := state.Dir(os.Getenv, home)
	bin, err := exec.LookPath("herdr")
	if err != nil {
		return orchestrator.Deps{}, nop, &errs.Error{Code: errs.CodeHerdrNotFound, Message: "herdr is not on PATH",
			Fix: "install herdr, then run drover doctor"}
	}
	verbose, _ := cmd.Flags().GetCount("verbose")
	logger, err := diag.New(diag.Options{
		Verbose: verbose > 0, Stderr: cmd.ErrOrStderr(), StateDir: stateDir, Getenv: os.Getenv,
	})
	if err != nil {
		return orchestrator.Deps{}, nop, err
	}
	table, err := probe.NewTable(runtime.GOOS, probe.OSExec, probe.OSReadFile)
	if err != nil {
		return orchestrator.Deps{}, nop, err
	}
	self, err := os.Executable()
	if err != nil {
		return orchestrator.Deps{}, nop, err
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	var reporter io.Writer = cmd.OutOrStdout()
	if quiet, _ := cmd.Flags().GetBool("quiet"); quiet {
		reporter = io.Discard
	}

	return orchestrator.Deps{
		Mux:   mux.NewHerdr(bin, mux.WithDiag(logger)),
		Store: state.Open(stateDir),
		Ports: probe.NewPortChecker(table),
		NewChecker: func(name string, p config.Process, port int) (probe.Checker, error) {
			return newChecker(cfg.LogDir, name, p, port, table)
		},
		Clock:          probe.RealClock{},
		Runner:         shellRunner{},
		Reporter:       reporter,
		TTY:            isTerminal(cmd.OutOrStdout()),
		SelfBin:        self,
		LogDir:         cfg.LogDir,
		EnvDir:         filepath.Join(stateDir, "env", cfg.Name),
		PollInterval:   pollInterval,
		DefaultTimeout: defaultTimeout,
	}, func() { _ = logger.Close() }, nil
}

// shellRunner runs stop commands with sh -c, inheriting the environment plus env.
type shellRunner struct{}

func (shellRunner) Run(ctx context.Context, dir string, env map[string]string, cmd string) error {
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Dir = dir
	c.Env = os.Environ()
	for k, v := range env {
		c.Env = append(c.Env, k+"="+v)
	}
	if out, err := c.CombinedOutput(); err != nil {
		return &errs.Error{Code: errs.CodeRunFailed, Message: "stop command failed: " + err.Error(),
			Fix: "run it by hand to see why: " + cmd + "\n" + lastLine(out)}
	}

	return nil
}

func lastLine(b []byte) string {
	lines := slices.DeleteFunc(strings.Split(string(b), "\n"), func(s string) bool { return s == "" })
	if len(lines) == 0 {
		return ""
	}

	return lines[len(lines)-1]
}

func interactive(cmd *cobra.Command) bool {
	return isTerminal(cmd.InOrStdin()) && isTerminal(cmd.OutOrStdout())
}

func completeGroups(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	cfg, err := loadActive(cmd)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	return slices.Sorted(maps.Keys(cfg.Groups)), cobra.ShellCompDirectiveNoFileComp
}
