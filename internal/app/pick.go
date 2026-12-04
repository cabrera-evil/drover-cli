package app

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/errs"
	"github.com/cabrera-evil/drover-cli/internal/selection"
)

const (
	pickAll       = "all"
	fzfCancelled  = 130
	gitTimeout    = 2 * time.Second
	previewFormat = "%-16s :%-5s %s  %s\n"
)

// option is one picker row; preview is shown beside it.
type option struct{ value, label, preview string }

// picker chooses one option with fzf when it is on PATH, else with a numbered menu.
type picker struct {
	in       io.Reader
	out      io.Writer
	lookPath func(string) (string, error)
	// fzf runs fzf with args and env, feeding input; it returns the selected line.
	fzf func(args, env []string, input string) (string, error)
}

func newPicker(cmd *cobra.Command) picker {
	return picker{in: cmd.InOrStdin(), out: cmd.ErrOrStderr(), lookPath: exec.LookPath, fzf: runFzf}
}

func runFzf(args, env []string, input string) (string, error) {
	c := exec.Command("fzf", args...)
	c.Env = env
	c.Stdin = strings.NewReader(input)
	c.Stderr = os.Stderr // fzf draws its UI on the terminal through stderr/tty
	out, err := c.Output()

	return strings.TrimRight(string(out), "\n"), err
}

// pick asks for a group (or all) and, for up, a preset; it returns the chosen groups and preset.
func pick(cmd *cobra.Command, cfg *config.Config, up bool) ([]string, string, error) {
	p := newPicker(cmd)
	groups := slices.Sorted(maps.Keys(cfg.Groups))
	opts := []option{{pickAll, "all groups", previewOf(cfg, groups, "")}}
	for _, g := range groups {
		opts = append(opts, option{g, cmp.Or(cfg.Groups[g].Label, g), previewOf(cfg, []string{g}, "")})
	}
	g, err := p.choose("group", opts)
	if err != nil {
		return nil, "", err
	}
	chosen := groups
	if g != pickAll {
		chosen = []string{g}
	}
	preset, _ := cmd.Flags().GetString(flagPreset)
	if !up || preset != "" || len(cfg.Presets) == 0 {
		return chosen, preset, nil
	}
	preset, err = p.choose("preset", presetOptions(cfg, chosen))

	return chosen, preset, err
}

// presetOptions lists "every process" then each preset, skipping the builtin `all` it duplicates.
func presetOptions(cfg *config.Config, groups []string) []option {
	opts := []option{{"", "every process", previewOf(cfg, groups, "")}}
	for _, name := range slices.Sorted(maps.Keys(cfg.Presets)) {
		if name != pickAll {
			opts = append(opts, option{name, name, previewOf(cfg, groups, name)})
		}
	}

	return opts
}

func (p picker) choose(label string, opts []option) (string, error) {
	if _, err := p.lookPath("fzf"); err == nil {
		return p.chooseFzf(label, opts)
	}

	return p.chooseMenu(label, opts)
}

func (p picker) chooseFzf(label string, opts []option) (string, error) {
	dir, err := os.MkdirTemp("", "drover-pick-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	var input strings.Builder
	for i, o := range opts {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), []byte(o.preview), 0o600); err != nil {
			return "", err
		}
		fmt.Fprintf(&input, "%d\t%s\n", i, o.label)
	}
	bash, err := p.lookPath("bash")
	if err != nil {
		bash = "/bin/bash"
	}
	args := []string{
		"--height=~16", "--layout=reverse", "--border=rounded", "--no-multi", "--cycle", "--info=hidden",
		"--delimiter=\t", "--with-nth=2", "--border-label= " + label + " ", "--header=enter to select · esc to quit",
		"--preview=cat " + filepath.Join(dir, "{1}"), "--preview-window=right,55%,border-left",
	}
	// The preview runs through $SHELL; force bash so fish or other shells cannot break it.
	env := append(slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "SHELL=") }),
		"SHELL="+bash)
	line, err := p.fzf(args, env, input.String())
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == fzfCancelled || err == nil && line == "" {
		return "", cancelled()
	}
	if err != nil {
		return "", err
	}
	i, err := strconv.Atoi(strings.SplitN(line, "\t", 2)[0])
	if err != nil || i < 0 || i >= len(opts) {
		return "", fmt.Errorf("unexpected fzf output %q", line)
	}

	return opts[i].value, nil
}

func (p picker) chooseMenu(label string, opts []option) (string, error) {
	for i, o := range opts {
		fmt.Fprintf(p.out, "  %d) %s\n", i+1, o.label)
	}
	sc := bufio.NewScanner(p.in)
	for {
		fmt.Fprintf(p.out, "%s [1-%d]: ", label, len(opts))
		if !sc.Scan() {
			return "", cancelled()
		}
		if i, err := strconv.Atoi(strings.TrimSpace(sc.Text())); err == nil && i >= 1 && i <= len(opts) {
			return opts[i-1].value, nil
		}
	}
}

func cancelled() error {
	return &errs.Error{Code: errs.CodeInterrupted, Message: "cancelled", Exit: errs.ExitInterrupted}
}

// previewOf lists the processes the groups and preset select: name, port, cwd and git branch.
func previewOf(cfg *config.Config, groups []string, preset string) string {
	names, err := selection.Select(cfg, selection.Options{Groups: groups, Preset: preset})
	if err != nil {
		return err.Error()
	}
	var b strings.Builder
	for _, n := range names {
		p := cfg.Processes[n]
		port := "-"
		if p.Port.Value != 0 {
			port = strconv.Itoa(p.Port.Value)
		}
		fmt.Fprintf(&b, previewFormat, n, port, p.Cwd, gitBranch(p.Cwd))
	}

	return b.String()
}

func gitBranch(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "branch", "--show-current").Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}
