//nolint:testpackage // exercises unexported constructors
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cabrera-evil/drover-cli/internal/errs"
)

func fakeDoctor(t *testing.T, herdr bool) doctorEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DROVER_STATE_DIR", "")

	return doctorEnv{
		goos: "linux", home: home, getenv: os.Getenv,
		lookPath: func(n string) (string, error) {
			if n == "herdr" && !herdr {
				return "", errors.New("not found")
			}

			return "/bin/" + n, nil
		},
		run: func(context.Context, string, ...string) error { return nil },
	}
}

func TestDoctorHerdrMissing(t *testing.T) {
	env := fakeDoctor(t, false)
	out, err := runCmd(t, newDoctorCmdWith(env), "")
	if err == nil || errs.ExitCode(err) != 1 {
		t.Fatalf("err=%v", err)
	}
	if !strings.Contains(out, "problem") || !strings.Contains(out, "fix:") || !strings.Contains(out, "herdr") {
		t.Errorf("out=%s", out)
	}
}

func TestDoctorAllOK(t *testing.T) {
	env := fakeDoctor(t, true)
	cfg := filepath.Join(t.TempDir(), "drover.yaml")
	if err := os.WriteFile(cfg, []byte("version: 1\nname: x\nprocesses:\n  a:\n    cmd: echo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, newDoctorCmdWith(env), "", "--config", cfg)
	if err != nil || strings.Contains(out, "problem") {
		t.Errorf("err=%v out=%s", err, out)
	}
}

func TestDoctorInvalidConfigAndUnreachable(t *testing.T) {
	env := fakeDoctor(t, true)
	env.run = func(context.Context, string, ...string) error { return errors.New("boom") }
	cfg := filepath.Join(t.TempDir(), "drover.yaml")
	if err := os.WriteFile(cfg, []byte("version: 1\nbogus: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, newDoctorCmdWith(env), "", "--config", cfg)
	if err == nil || strings.Count(out, "problem") < 2 {
		t.Errorf("err=%v out=%s", err, out)
	}
}

func TestDoctorMacNeedsNoSS(t *testing.T) {
	env := fakeDoctor(t, true)
	env.goos = "darwin"
	env.lookPath = func(n string) (string, error) {
		if n == "ss" {
			return "", errors.New("nope")
		}

		return "/bin/" + n, nil
	}
	cfg := filepath.Join(t.TempDir(), "drover.yaml")
	_ = os.WriteFile(cfg, []byte("version: 1\nname: x\nprocesses:\n  a:\n    cmd: echo\n"), 0o600)
	out, err := runCmd(t, newDoctorCmdWith(env), "", "--config", cfg)
	if err != nil {
		t.Errorf("err=%v out=%s", err, out)
	}
}
