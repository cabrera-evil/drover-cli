package orchestrator

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/errs"
	"github.com/cabrera-evil/drover-cli/internal/mux"
	"github.com/cabrera-evil/drover-cli/internal/probe"
	"github.com/cabrera-evil/drover-cli/internal/runner"
	"github.com/cabrera-evil/drover-cli/internal/state"
	"github.com/cabrera-evil/drover-cli/internal/ui"
)

const (
	dirMode       = 0o700
	restartNever  = "never"
	panelInterval = time.Second
)

// CommandRunner runs a shell command in dir; env values travel only through env.
type CommandRunner interface {
	Run(ctx context.Context, dir string, env map[string]string, cmd string) error
}

// Deps are the collaborators of Up and Down.
type Deps struct {
	Mux            mux.Multiplexer
	Store          *state.Store
	Ports          PortChecker
	NewChecker     func(name string, p config.Process, port int) (probe.Checker, error)
	Clock          probe.Clock
	Runner         CommandRunner
	Reporter       io.Writer // readiness panel and status lines
	TTY            bool      // Reporter is a terminal: the panel redraws in place
	SelfBin        string    // drover binary embedded in each pane command
	LogDir         string    // <LogDir>/<process>.log
	EnvDir         string    // env scripts, 0700 dir and 0600 files
	PollInterval   time.Duration
	DefaultTimeout time.Duration // used when a process has no ready timeout
}

// Request selects what Up and Down act on.
type Request struct {
	Config  *config.Config
	Stack   string
	Groups  map[string][]string // group -> process names in pane order
	Restart bool
}

// Result lists group names, each sorted.
type Result struct{ Created, Reused, Closed, NotRunning []string }

// built is a workspace this run created.
type built struct {
	group string
	id    string
	panes map[string]string // process -> pane
}

// Up preflights the selection, reconciles state, reuses or (re)creates one workspace per group, then starts
// processes in dependency waves, each wave only after the previous one is ready. Cancelling ctx closes the
// workspaces this run created and returns DRV-INTERRUPTED.
func Up(ctx context.Context, d Deps, r Request) (Result, error) {
	var res Result
	if err := r.overlap(); err != nil {
		return res, err
	}
	names := r.selected()
	if err := Preflight(r.Config, names, d.Ports); err != nil {
		return res, err
	}
	if err := os.MkdirAll(d.LogDir, dirMode); err != nil {
		return res, &errs.Error{Code: errs.CodeRunFailed, File: d.LogDir, Message: "cannot create log dir"}
	}
	owned, err := reconcile(ctx, d, r.Stack)
	if err != nil {
		return res, err
	}
	var made []built
	fail := func(err error) (Result, error) {
		if ctx.Err() == nil {
			return res, err
		}
		cleanup(d, r.Stack, made)

		return res, &errs.Error{Code: errs.CodeInterrupted, Message: "interrupted; closed the workspaces this run created",
			Exit: errs.ExitInterrupted}
	}
	for _, g := range slices.Sorted(maps.Keys(r.Groups)) {
		if old, ok := owned[g]; ok {
			if !r.Restart {
				if err := d.Mux.FocusWorkspace(ctx, old.WorkspaceID); err != nil {
					return fail(err)
				}
				fmt.Fprintf(d.Reporter, "%s: already running (workspace %s)\n", g, old.WorkspaceID)
				res.Reused = append(res.Reused, g)

				continue
			}
			if err := closeGroup(ctx, d, r.Stack, g, old.WorkspaceID); err != nil {
				return fail(err)
			}
		}
		b, err := build(ctx, d, r, g)
		if b.id != "" {
			made = append(made, b)
		}
		if err != nil {
			return fail(err)
		}
		res.Created = append(res.Created, g)
	}
	if err := startWaves(ctx, d, r, made); err != nil {
		return fail(err)
	}
	if len(made) > 0 {
		if err := d.Mux.FocusWorkspace(ctx, made[0].id); err != nil {
			return fail(err)
		}
	}

	return res, nil
}

// selected returns every requested process once, in declaration order.
func (r Request) selected() []string {
	want := map[string]bool{}
	for _, ns := range r.Groups {
		for _, n := range ns {
			want[n] = true
		}
	}

	return slices.DeleteFunc(slices.Clone(r.Config.Order), func(n string) bool { return !want[n] })
}

// overlap rejects a process selected by two groups: it would get a pane in each but run in only one.
func (r Request) overlap() error {
	owner := map[string]string{}
	for _, g := range slices.Sorted(maps.Keys(r.Groups)) {
		for _, n := range r.Groups[g] {
			if first, ok := owner[n]; ok {
				return preflightErr(errs.CodeGroupOverlap, n,
					fmt.Sprintf("process %q is selected by groups %q and %q", n, first, g),
					"start the groups separately, or narrow one with --preset or its tags")
			}
			owner[n] = g
		}
	}

	return nil
}

// reconcile drops state entries whose workspace is gone and returns the stack's owned groups.
func reconcile(ctx context.Context, d Deps, stack string) (map[string]state.Group, error) {
	live, err := d.Mux.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	var owned map[string]state.Group
	err = d.Store.Update(func(s *state.State) error {
		s.Reconcile(live)
		owned = maps.Clone(s.Stacks[stack])

		return nil
	})

	return owned, err
}

func closeGroup(ctx context.Context, d Deps, stack, group, id string) error {
	if err := d.Mux.CloseWorkspace(ctx, id); err != nil {
		return err
	}

	return d.Store.Update(func(s *state.State) error {
		delete(s.Stacks[stack], group)
		if len(s.Stacks[stack]) == 0 {
			delete(s.Stacks, stack)
		}

		return nil
	})
}

// cleanup closes the given workspaces with a context that ignores the cancellation and drops their state.
func cleanup(d Deps, stack string, made []built) {
	ctx := context.WithoutCancel(context.Background())
	for _, b := range made {
		if err := closeGroup(ctx, d, stack, b.group, b.id); err != nil {
			fmt.Fprintf(d.Reporter, "%s: could not close workspace %s: %v\n", b.group, b.id, err)
		}
	}
}

// build creates the group workspace, splits one pane per process, renames the panes and records state.
func build(ctx context.Context, d Deps, r Request, g string) (b built, err error) {
	cfg := r.Config
	procs := r.Groups[g]
	b = built{group: g, panes: map[string]string{}}
	defer func() {
		// A cancelled run closes b through Up's cleanup; any other failure must not leave an unowned workspace.
		if err != nil && b.id != "" && ctx.Err() == nil {
			if cerr := d.Mux.CloseWorkspace(context.WithoutCancel(ctx), b.id); cerr != nil {
				fmt.Fprintf(d.Reporter, "%s: could not close workspace %s: %v\n", g, b.id, cerr)
			}
			b.id = ""
		}
	}()
	label := cmp.Or(cfg.Groups[g].Label, g)
	created, err := d.Mux.CreateWorkspace(ctx, cfg.Processes[procs[0]].Cwd, label)
	if err != nil {
		return b, err
	}
	b.id = created.WorkspaceID
	panes := []string{created.RootPaneID}
	layout := cfg.Groups[g].Layout
	if layout.Name == "" && layout.Tree == nil {
		layout = cfg.Layout
	}
	for i, op := range PlanLayout(layout, len(procs)) {
		id, err := d.Mux.SplitPane(ctx, panes[op.Pane], op.Dir, cfg.Processes[procs[i+1]].Cwd)
		if err != nil {
			return b, err
		}
		panes = append(panes, id)
	}
	now := d.Clock.Now()
	group := state.Group{WorkspaceID: b.id, Label: label, CreatedByDrover: true}
	for i, n := range procs {
		b.panes[n] = panes[i]
		if err := d.Mux.RenamePane(ctx, panes[i], n); err != nil {
			return b, err
		}
		group.Processes = append(group.Processes, state.Process{Name: n, PaneID: panes[i], StartedAt: now})
	}
	err = d.Store.Update(func(s *state.State) error {
		if s.Stacks == nil {
			s.Stacks = map[string]map[string]state.Group{}
		}
		if s.Stacks[r.Stack] == nil {
			s.Stacks[r.Stack] = map[string]state.Group{}
		}
		s.Stacks[r.Stack][g] = group

		return nil
	})

	return b, err
}

// startWaves runs the processes of the built workspaces wave by wave, waiting for readiness after each wave.
func startWaves(ctx context.Context, d Deps, r Request, made []built) error {
	pane := map[string]string{}
	for _, b := range made {
		maps.Copy(pane, b.panes)
	}
	names := slices.DeleteFunc(slices.Clone(r.Config.Order), func(n string) bool { return pane[n] == "" })
	waves, err := Levels(r.Config, names)
	if err != nil {
		return err
	}
	for _, wave := range waves {
		for _, n := range wave {
			cmd, err := paneCommand(d, n, r.Config.Processes[n])
			if err != nil {
				return err
			}
			if err := d.Mux.RunInPane(ctx, pane[n], cmd); err != nil {
				return err
			}
		}
		if err := awaitWave(ctx, d, r.Config, wave); err != nil {
			return err
		}
	}

	return nil
}

func paneCommand(d Deps, name string, p config.Process) (string, error) {
	env, err := runner.BuildEnv(p)
	if err != nil {
		return "", err
	}
	script, err := runner.WriteEnvScript(d.EnvDir, name, env)
	if err != nil {
		return "", err
	}

	// Truncate now: the readiness check may poll before the pane's supervisor truncates it.
	logPath := filepath.Join(d.LogDir, name+".log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		return "", &errs.Error{Code: errs.CodeRunFailed, File: logPath, Message: "cannot reset log file"}
	}

	return runner.PaneCommand(d.SelfBin, runner.PaneSpec{
		Name: name, LogPath: logPath, EnvScript: script,
		Restart: cmp.Or(p.Restart, restartNever), Max: p.RestartMax, Cmd: p.Cmd,
	}), nil
}

func (d Deps) timeout(p config.Process) time.Duration {
	if p.Ready.Timeout > 0 {
		return p.Ready.Timeout
	}

	return d.DefaultTimeout
}

// awaitWave waits for every process of the wave concurrently and draws the readiness panel.
func awaitWave(ctx context.Context, d Deps, cfg *config.Config, wave []string) error {
	procs := make([]ui.Proc, 0, len(wave))
	for _, n := range wave {
		procs = append(procs, ui.Proc{Name: n, Timeout: d.timeout(cfg.Processes[n])})
	}
	panel := ui.NewReadiness(procs, d.TTY, d.Clock.Now())
	type result struct {
		name  string
		ready bool
		err   error
	}
	results := make(chan result, len(wave))
	var wg sync.WaitGroup
	for _, n := range wave {
		p := cfg.Processes[n]
		wg.Go(func() {
			c, err := d.NewChecker(n, p, p.Port.Value)
			if err != nil {
				results <- result{name: n, err: err}

				return
			}
			res := probe.Wait(ctx, c, d.timeout(p), d.PollInterval, d.Clock)
			results <- result{name: n, ready: res.Ready}
		})
	}
	go func() { wg.Wait(); close(results) }()
	fmt.Fprint(d.Reporter, panel.Render(d.Clock.Now()))
	var tick <-chan time.Time
	if d.TTY {
		t := time.NewTicker(panelInterval)
		defer t.Stop()
		tick = t.C
	}
	var errList []error
	notReady := map[string]bool{}
	for done := false; !done; {
		select {
		case res, ok := <-results:
			if !ok {
				done = true

				break
			}
			switch {
			case res.err != nil:
				errList = append(errList, res.err)
			case res.ready:
				panel.MarkReady(res.name, d.Clock.Now())
			default:
				notReady[res.name] = true
			}
		case <-tick:
		}
		fmt.Fprint(d.Reporter, panel.Render(d.Clock.Now()))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, n := range wave {
		if notReady[n] {
			errList = append(errList, probe.NotReadyError(n, d.timeout(cfg.Processes[n])))
		}
	}

	return errors.Join(errList...)
}
