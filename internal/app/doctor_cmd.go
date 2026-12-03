package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/errs"
	"github.com/cabrera-evil/drover-cli/internal/state"
)

// doctorEnv holds the injectable system access doctor uses.
type doctorEnv struct {
	goos     string
	home     string
	getenv   func(string) string
	lookPath func(string) (string, error)
	run      func(ctx context.Context, name string, args ...string) error
}

func defaultDoctorEnv() doctorEnv {
	home, _ := os.UserHomeDir()

	return doctorEnv{
		goos: runtime.GOOS, home: home, getenv: os.Getenv, lookPath: exec.LookPath,
		run: func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run() //nolint:gosec // fixed herdr invocation, no shell.
		},
	}
}

func newDoctorCmd() *cobra.Command { return newDoctorCmdWith(defaultDoctorEnv()) }

func newDoctorCmdWith(env doctorEnv) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check herdr, ss, configs, state and log directories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			problems := 0
			report := func(name, detail, fix string) {
				if fix == "" {
					fmt.Fprintf(out, "ok      %s: %s\n", name, detail)

					return
				}
				problems++
				fmt.Fprintf(out, "problem %s: %s\n        fix: %s\n", name, detail, fix)
			}
			doctorTools(env, report)
			logDirs := doctorConfigs(cmd, report)
			doctorState(env, report)
			if len(logDirs) == 0 {
				logDirs = []string{filepath.Join(state.Dir(env.getenv, env.home), "logs")}
			}
			for _, d := range logDirs {
				if err := writable(d); err != nil {
					report("log dir", d+": "+err.Error(), "make "+d+" (or its nearest parent) writable")
				} else {
					report("log dir", d+" is writable", "")
				}
			}
			if problems > 0 {
				return &errs.Error{
					Code: errs.CodeRunFailed, Message: fmt.Sprintf("doctor found %d problem(s)", problems),
					Fix: "apply the fixes above and run drover doctor again",
				}
			}

			return nil
		},
	}
}

func doctorTools(env doctorEnv, report func(name, detail, fix string)) {
	path, err := env.lookPath("herdr")
	if err != nil {
		report("herdr", "not found on PATH", "install herdr and make sure it is on PATH")
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err = env.run(ctx, path, "workspace", "list"); err != nil {
			report("herdr", path+" is not reachable (herdr workspace list failed)", "start herdr and run drover from inside it")
		} else {
			report("herdr", path+" is reachable", "")
		}
	}
	if env.goos != "linux" {
		return
	}
	if p, err := env.lookPath("ss"); err != nil {
		report("ss", "not found on PATH", "install iproute2 (provides ss)")
	} else {
		report("ss", p, "")
	}
}

// doctorConfigs validates every discovered config and returns their log dirs.
func doctorConfigs(cmd *cobra.Command, report func(name, detail, fix string)) []string {
	srcs, err := discover(cmd)
	if err != nil {
		report("configs", err.Error(), "check the --config path")

		return nil
	}
	if len(srcs) == 0 {
		report("configs", "no drover.yaml found", "run drover init or add a stack under ~/.config/drover/stacks/")

		return nil
	}
	var dirs []string
	for _, s := range srcs {
		c, err := config.Load(s.Path)
		if err != nil {
			fix := "fix the config and run drover config check"
			var e *errs.Error
			if errors.As(err, &e) && e.Fix != "" {
				fix = e.Fix
			}
			report("config", err.Error(), fix)

			continue
		}
		report("config", s.Path+" is valid", "")
		dirs = append(dirs, c.LogDir)
	}

	return dirs
}

func doctorState(env doctorEnv, report func(name, detail, fix string)) {
	dir := state.Dir(env.getenv, env.home)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		report("state dir", dir+" does not exist yet (created on first up)", "")

		return
	}
	if _, err := state.Open(dir).Load(); err != nil {
		report("state dir", err.Error(), "fix permissions on "+dir+" or remove a corrupt state.json")

		return
	}
	if f, err := os.OpenFile(filepath.Join(dir, "state.lock"), os.O_RDWR, 0); err == nil {
		defer f.Close()
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			report("state lock", "held by another process", "stop any running drover, or kill the process holding "+dir+"/state.lock")

			return
		}
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}
	report("state dir", dir+" is readable and unlocked", "")
}

// writable checks dir, or its nearest existing parent when dir is not created yet.
func writable(dir string) error {
	for {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			f, err := os.CreateTemp(dir, ".drover-doctor-*")
			if err != nil {
				return err
			}
			_ = f.Close()

			return os.Remove(f.Name())
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return errors.New("no existing parent directory")
		}
		dir = parent
	}
}
