package orchestrator

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/cabrera-evil/drover-cli/internal/runner"
)

// Down reconciles state, then for each requested group drover owns and is live runs every process stop
// command (failures are reported, never returned), closes the workspace and drops its state entry. Groups
// not running are listed in NotRunning; foreign workspaces are never touched.
func Down(ctx context.Context, d Deps, r Request) (Result, error) {
	var res Result
	owned, err := reconcile(ctx, d, r.Stack)
	if err != nil {
		return res, err
	}
	for _, g := range slices.Sorted(maps.Keys(r.Groups)) {
		ws, ok := owned[g]
		if !ok {
			fmt.Fprintf(d.Reporter, "%s: not running\n", g)
			res.NotRunning = append(res.NotRunning, g)

			continue
		}
		for _, n := range r.Groups[g] {
			p := r.Config.Processes[n]
			if p.Stop == "" {
				continue
			}
			env, err := runner.BuildEnv(p)
			if err == nil {
				err = d.Runner.Run(ctx, p.Cwd, env, p.Stop)
			}
			if err != nil {
				fmt.Fprintf(d.Reporter, "%s: stop command failed: %v\n", n, err)
			}
		}
		if err := closeGroup(ctx, d, r.Stack, g, ws.WorkspaceID); err != nil {
			return res, err
		}
		fmt.Fprintf(d.Reporter, "%s: closed workspace %s\n", g, ws.WorkspaceID)
		res.Closed = append(res.Closed, g)
	}

	return res, nil
}
