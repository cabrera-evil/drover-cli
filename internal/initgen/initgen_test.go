package initgen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/initgen"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetectAndRenderLoads(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(t.TempDir(), "my app")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "package.json", `{"scripts":{"dev":"vite","start":"node .","build":"x"}}`)
	write(t, dir, "compose.yaml", "services:\n  db:\n    image: postgres\n  cache:\n    image: redis\n")
	write(t, dir, "Makefile", "build:\n\tgo build\nrun:\n\tgo run .\nserve: run\n")

	es := initgen.Detect(dir)
	var names []string
	for _, e := range es {
		names = append(names, e.Name)
	}
	want := "npm-dev npm-start compose-cache compose-db make-run make-serve"
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("names = %q, want %q", got, want)
	}

	out := initgen.Render(filepath.Base(dir), es)
	p := filepath.Join(dir, "drover.yaml")
	write(t, dir, "drover.yaml", out)
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("generated config invalid: %v\n%s", err, out)
	}
	if cfg.Name != "my-app" || len(cfg.Processes) != 6 {
		t.Errorf("name=%q processes=%d", cfg.Name, len(cfg.Processes))
	}
}

func TestEmptyRendersCommentedExample(t *testing.T) {
	dir := t.TempDir()
	if es := initgen.Detect(dir); len(es) != 0 {
		t.Fatalf("detected %v", es)
	}
	out := initgen.Render("x", nil)
	if !strings.Contains(out, "# ") || !strings.Contains(out, "version: 1") {
		t.Errorf("out=%s", out)
	}
	write(t, dir, "drover.yaml", out)
	// Minimal example has no active processes; it is documentation, not a loadable stack.
}
