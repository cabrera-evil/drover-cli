package app

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cabrera-evil/drover-cli/internal/errs"
)

func newCompletionCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "completion bash|zsh|fish",
		Short:     "Print a shell completion script",
		ValidArgs: []string{"bash", "zsh", "fish"},
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(1)(cmd, args); err != nil {
				return usageError(err)
			}

			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			switch args[0] {
			case "bash":
				return cmd.Root().GenBashCompletionV2(out, true)
			case "zsh":
				return cmd.Root().GenZshCompletion(out)
			case "fish":
				return cmd.Root().GenFishCompletion(out, true)
			}

			return &errs.Error{
				Code: errs.CodeUsage, Message: fmt.Sprintf("unsupported shell %q", args[0]),
				Fix: "use one of: bash, zsh, fish", Exit: errs.ExitUsage,
			}
		},
	}
}
