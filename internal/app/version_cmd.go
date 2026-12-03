package app

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

// Commit and Date are injected at build time:
// -ldflags "-X github.com/cabrera-evil/drover-cli/internal/app.Commit=... -X github.com/cabrera-evil/drover-cli/internal/app.Date=...".
var (
	Commit = "unknown"
	Date   = "unknown"
)

func newVersionCmd(version string) *cobra.Command {
	c := &cobra.Command{
		Use:   "version",
		Short: "Print the version, commit and build date",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				b, err := json.Marshal(struct {
					Schema  int    `json:"schema"`
					Version string `json:"version"`
					Commit  string `json:"commit"`
					Date    string `json:"date"`
				}{1, version, Commit, Date})
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(b))

				return err
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "drover %s\ncommit: %s\ndate:   %s\n", version, Commit, Date)

			return err
		},
	}
	c.Flags().Bool("json", false, "print machine-readable JSON")

	return c
}
