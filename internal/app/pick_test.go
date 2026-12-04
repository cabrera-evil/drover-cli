//nolint:testpackage // exercises unexported wiring
package app

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/errs"
)

var opts = []option{{"a", "Alpha", "pa"}, {"b", "Beta", "pb"}}

// AC42: without fzf the numbered menu is used; invalid answers are asked again.
func TestPickerMenuFallback(t *testing.T) {
	var out bytes.Buffer
	p := picker{
		in: strings.NewReader("9\nx\n2\n"), out: &out,
		lookPath: func(string) (string, error) { return "", errors.New("missing") },
		fzf: func([]string, []string, string) (string, error) {
			t.Fatal("fzf must not run")

			return "", nil
		},
	}
	got, err := p.choose("group", opts)
	if err != nil || got != "b" {
		t.Fatalf("got %q %v", got, err)
	}
	if !strings.Contains(out.String(), "1) Alpha") || !strings.Contains(out.String(), "2) Beta") {
		t.Errorf("menu = %q", out.String())
	}
	p.in = strings.NewReader("")
	if _, err := p.choose("group", opts); errs.ExitCode(err) != errs.ExitInterrupted {
		t.Errorf("EOF must cancel, got %v", err)
	}
}

// AC42: with fzf, the preview runs through bash and the chosen row maps back to its value.
func TestPickerFzfForcesBash(t *testing.T) {
	var gotArgs, gotEnv []string
	var gotInput string
	p := picker{
		lookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		fzf: func(args, env []string, input string) (string, error) {
			gotArgs, gotEnv, gotInput = args, env, input

			return "1\tBeta", nil
		},
	}
	t.Setenv("SHELL", "/usr/bin/fish")
	got, err := p.choose("group", opts)
	if err != nil || got != "b" {
		t.Fatalf("got %q %v", got, err)
	}
	if !slices.Contains(gotEnv, "SHELL=/usr/bin/bash") || slices.Contains(gotEnv, "SHELL=/usr/bin/fish") {
		t.Errorf("SHELL not forced to bash")
	}
	if !slices.ContainsFunc(gotArgs, func(a string) bool { return strings.HasPrefix(a, "--preview=cat ") }) {
		t.Errorf("no preview in %v", gotArgs)
	}
	if gotInput != "0\tAlpha\n1\tBeta\n" {
		t.Errorf("input %q", gotInput)
	}
}

// AC41: every command's --help runs and exits 0.
func TestEveryCommandHelp(t *testing.T) {
	for _, c := range NewRootCmd("v0").Commands() {
		t.Run(c.Name(), func(t *testing.T) {
			root := NewRootCmd("v0")
			root.SetOut(&bytes.Buffer{})
			root.SetArgs([]string{c.Name(), "--help"})
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The builtin `all` preset duplicates "every process": the preset picker lists it once.
func TestPresetOptionsSkipBuiltinAll(t *testing.T) {
	cfg := &config.Config{
		Order:     []string{"a"},
		Processes: map[string]config.Process{"a": {Tags: []string{"x"}}},
		Groups:    map[string]config.Group{"g": {TagsAny: []string{"x"}}},
		Presets:   map[string]config.Preset{"all": {TagsAny: []string{"*"}}, "only-x": {TagsAll: []string{"x"}}},
	}
	got := make([]string, 0, 2)
	for _, o := range presetOptions(cfg, []string{"g"}) {
		got = append(got, o.label)
	}
	if !slices.Equal(got, []string{"every process", "only-x"}) {
		t.Errorf("preset options = %v", got)
	}
}
