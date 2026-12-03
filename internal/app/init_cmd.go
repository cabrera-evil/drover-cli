package app

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/errs"
	"github.com/cabrera-evil/drover-cli/internal/initgen"
)

func newInitCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "init [dir]",
		Short: "Propose a drover.yaml from package.json, compose and Makefile",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			abs, err := filepath.Abs(dir)
			if err != nil {
				return err
			}
			yes, _ := cmd.Flags().GetBool("yes")
			force, _ := cmd.Flags().GetBool("force")
			target := filepath.Join(abs, "drover.yaml")
			if _, statErr := os.Stat(target); statErr == nil && !force {
				return &errs.Error{
					Code: errs.CodeUsage, Message: target + " already exists", File: target,
					Fix: "pass --force to overwrite it", Exit: errs.ExitUsage,
				}
			}
			body := initgen.Render(filepath.Base(abs), initgen.Detect(abs))
			out := cmd.OutOrStdout()
			fmt.Fprint(out, body)
			if !yes {
				fmt.Fprint(out, "Write drover.yaml? [y/N] ")
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
					fmt.Fprintln(out, "not written")

					return nil
				}
			}
			if err = os.WriteFile(target, []byte(body), 0o600); err != nil {
				return &errs.Error{
					Code: errs.CodeRunFailed, Message: "cannot write drover.yaml: " + err.Error(), File: target,
					Fix: "check the directory is writable",
				}
			}
			_, err = fmt.Fprintln(out, "wrote "+target)

			return err
		},
	}
	c.Flags().BoolP("yes", "y", false, "write without asking")
	c.Flags().Bool("force", false, "overwrite an existing drover.yaml")

	return c
}
