package app

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/errs"
	"github.com/cabrera-evil/drover-cli/internal/logs"
	"github.com/cabrera-evil/drover-cli/internal/selection"
)

func newLogsCmd() *cobra.Command {
	var (
		last   int
		follow bool
	)
	cmd := &cobra.Command{
		Use:   "logs [group|tag|process...]",
		Short: "Show merged process logs with a coloured name prefix",
		RunE: func(cmd *cobra.Command, filters []string) error {
			cfg, err := loadActive(cmd)
			if err != nil {
				return err
			}
			names, err := matchFilters(cfg, filters)
			if err != nil {
				return err
			}
			var srcs []logs.Source
			for _, n := range names {
				p := filepath.Join(cfg.LogDir, n+".log")
				if _, err := os.Stat(p); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: no log file for %s (%s)\n", n, p)

					continue
				}
				srcs = append(srcs, logs.Source{Name: n, Path: p})
			}
			if len(srcs) == 0 {
				return &errs.Error{
					Code: errs.CodeNotFound, Message: "no log files found in " + cfg.LogDir,
					Fix: "run drover up first",
				}
			}

			return logs.Run(cmd.Context(), cmd.OutOrStdout(), srcs, logs.Options{
				Last: last, Follow: follow, Color: logsColor(cmd),
			})
		},
	}
	cmd.Flags().IntVarP(&last, "lines", "n", 20, "lines to show per process")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep streaming appended lines")

	return cmd
}

// logsColor implements R70: colour only on a TTY with NO_COLOR unset; honours a --no-color flag if one is defined.
func logsColor(cmd *cobra.Command) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if f := cmd.Flags().Lookup("no-color"); f != nil && f.Value.String() == "true" {
		return false
	}
	f, ok := cmd.OutOrStdout().(*os.File)

	return ok && isatty.IsTerminal(f.Fd())
}

// matchFilters resolves group names, tags and process names to process names in declaration order.
// No filters means every process.
func matchFilters(cfg *config.Config, filters []string) ([]string, error) {
	if len(filters) == 0 {
		return cfg.Order, nil
	}
	want := map[string]bool{}
	tags := map[string]bool{}
	for _, p := range cfg.Processes {
		for _, t := range p.Tags {
			tags[t] = true
		}
	}
	for _, f := range filters {
		switch {
		case hasGroup(cfg, f):
			members, err := selection.Select(cfg, selection.Options{Groups: []string{f}})
			if err != nil {
				return nil, err
			}
			for _, m := range members {
				want[m] = true
			}
		case hasProcess(cfg, f):
			want[f] = true
		case tags[f]:
			for _, n := range cfg.Order {
				if slices.Contains(cfg.Processes[n].Tags, f) {
					want[n] = true
				}
			}
		default:
			valid := slices.Concat(slices.Sorted(maps.Keys(cfg.Groups)), slices.Sorted(maps.Keys(tags)), slices.Clone(cfg.Order))

			return nil, &errs.Error{
				Code: errs.CodeUsage, Exit: errs.ExitUsage,
				Message: fmt.Sprintf("unknown filter %q (valid: %s)", f, strings.Join(valid, ", ")),
				Fix:     "use a group, tag or process name from the stack",
			}
		}
	}

	return slices.DeleteFunc(slices.Clone(cfg.Order), func(n string) bool { return !want[n] }), nil
}

func hasGroup(cfg *config.Config, n string) bool { _, ok := cfg.Groups[n]; return ok }

func hasProcess(cfg *config.Config, n string) bool { _, ok := cfg.Processes[n]; return ok }
