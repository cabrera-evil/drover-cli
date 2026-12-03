//nolint:testpackage // exercises unexported constructors
package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/errs"
)

func initDir(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestInitWritesOnlyAfterConfirmation(t *testing.T) {
	dir := initDir(t)
	out, err := runCmd(t, newInitCmd(), "n\n", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "npm-dev") || !strings.Contains(out, "Write drover.yaml? [y/N]") {
		t.Errorf("out=%s", out)
	}
	if _, err = os.Stat(filepath.Join(dir, "drover.yaml")); err == nil {
		t.Fatal("written without confirmation")
	}
	if _, err = runCmd(t, newInitCmd(), "yes\n", dir); err != nil {
		t.Fatal(err)
	}
	if _, err = config.Load(filepath.Join(dir, "drover.yaml")); err != nil {
		t.Errorf("generated config invalid: %v", err)
	}
}

func TestInitYesAndOverwrite(t *testing.T) {
	dir := initDir(t)
	if _, err := runCmd(t, newInitCmd(), "", dir, "--yes"); err != nil {
		t.Fatal(err)
	}
	_, err := runCmd(t, newInitCmd(), "", dir, "--yes")
	if err == nil || errs.ExitCode(err) != errs.ExitUsage {
		t.Fatalf("expected refusal, got %v", err)
	}
	if _, err = runCmd(t, newInitCmd(), "", dir, "--yes", "--force"); err != nil {
		t.Errorf("force: %v", err)
	}
}

func TestInitNothingDetected(t *testing.T) {
	dir := t.TempDir()
	out, err := runCmd(t, newInitCmd(), "y\n", dir)
	if err != nil || !strings.Contains(out, "# processes:") {
		t.Errorf("err=%v out=%s", err, out)
	}
}
