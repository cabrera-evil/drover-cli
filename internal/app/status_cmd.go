package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/probe"
)

const (
	statusProbeTimeout = time.Second
	statusProbePoll    = 100 * time.Millisecond
	readyYes           = "ready"
	readyNo            = "not ready"
	readyNA            = "n/a"
	restartMarker      = "--- restart "
)

type procStatus struct {
	Name      string    `json:"name"`
	Group     string    `json:"group"`
	Workspace string    `json:"workspace"`
	Pane      string    `json:"pane"`
	Port      int       `json:"port,omitempty"`
	Ready     string    `json:"ready"`
	StartedAt time.Time `json:"started_at"`
	UptimeS   int64     `json:"uptime_seconds"`
	Restarts  int       `json:"restarts"`
}

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the processes drover is running for the stack",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadActive(cmd)
			if err != nil {
				return err
			}
			d, closeDiag, err := newDeps(cmd, cfg)
			if err != nil {
				return err
			}
			defer closeDiag()
			live, err := d.Mux.ListWorkspaces(cmd.Context())
			if err != nil {
				return err
			}
			st, err := d.Store.Load()
			if err != nil {
				return err
			}
			st.Reconcile(live) // read-only view: up and down persist reconciliation
			groups := st.Stacks[cfg.Name]
			rows := []procStatus{}
			now := time.Now()
			for _, g := range slices.Sorted(maps.Keys(groups)) {
				for _, p := range groups[g].Processes {
					proc := cfg.Processes[p.Name]
					s := procStatus{
						Name: p.Name, Group: g, Workspace: groups[g].WorkspaceID, Pane: p.PaneID,
						Port: proc.Port.Value, StartedAt: p.StartedAt, UptimeS: int64(now.Sub(p.StartedAt).Seconds()),
						Restarts: countRestarts(filepath.Join(cfg.LogDir, p.Name+".log")), Ready: readyNA,
					}
					if _, known := cfg.Processes[p.Name]; known && proc.Ready.Kind != "none" && proc.Ready.Kind != "delay" {
						s.Ready = readyNo
						if c, err := d.NewChecker(p.Name, proc, proc.Port.Value); err == nil &&
							probe.Wait(cmd.Context(), c, statusProbeTimeout, statusProbePoll, probe.RealClock{}).Ready {
							s.Ready = readyYes
						}
					}
					rows = append(rows, s)
				}
			}
			if asJSON(cmd) {
				return writeJSON(cmd, map[string]any{"stack": cfg.Name, "processes": rows})
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s: nothing running (drover up)\n", cfg.Name)

				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "PROCESS\tGROUP\tPORT\tPANE\tREADY\tUPTIME\tRESTARTS")
			for _, r := range rows {
				port := "-"
				if r.Port != 0 {
					port = strconv.Itoa(r.Port)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%d\n", r.Name, r.Group, port, r.Pane, r.Ready,
					(time.Duration(r.UptimeS) * time.Second).String(), r.Restarts)
			}

			return tw.Flush()
		},
	}
}

func countRestarts(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}

	return bytes.Count(b, []byte("\n"+restartMarker)) + boolInt(bytes.HasPrefix(b, []byte(restartMarker)))
}

func boolInt(b bool) int {
	if b {
		return 1
	}

	return 0
}

func asJSON(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("json")

	return v
}

// writeJSON prints v as one JSON object carrying "schema": 1 (R72).
func writeJSON(cmd *cobra.Command, v map[string]any) error {
	out := map[string]any{"schema": 1}
	maps.Copy(out, v)
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")

	return enc.Encode(out)
}
