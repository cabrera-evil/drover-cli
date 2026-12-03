//nolint:testpackage // exercises unexported constructors
package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func runCmd(t *testing.T, c *cobra.Command, in string, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "drover", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("config", "", "")
	root.AddCommand(c)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(in))
	root.SetArgs(append([]string{c.Name()}, args...))
	err := root.Execute()

	return out.String(), err
}

func TestVersionText(t *testing.T) {
	Commit, Date = "abc123", "2026-01-02"
	t.Cleanup(func() { Commit, Date = "unknown", "unknown" })
	out, err := runCmd(t, newVersionCmd("v1.2.3"), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"v1.2.3", "abc123", "2026-01-02"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in %q", s, out)
		}
	}
}

func TestVersionJSON(t *testing.T) {
	Commit, Date = "abc123", "2026-01-02"
	t.Cleanup(func() { Commit, Date = "unknown", "unknown" })
	out, err := runCmd(t, newVersionCmd("v1.2.3"), "", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err = json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["schema"] != float64(1) || got["version"] != "v1.2.3" || got["commit"] != "abc123" || got["date"] != "2026-01-02" {
		t.Errorf("got %v", got)
	}
}
