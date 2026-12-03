//nolint:testpackage // exercises unexported constructors
package app

import (
	"strings"
	"testing"

	"github.com/cabrera-evil/drover-cli/internal/errs"
)

func TestCompletionShells(t *testing.T) {
	for shell, marker := range map[string]string{"bash": "bash completion", "zsh": "compdef", "fish": "complete -c drover"} {
		out, err := runCmd(t, newCompletionCmd(), "", shell)
		if err != nil || !strings.Contains(out, marker) {
			t.Errorf("%s: err=%v marker %q missing", shell, err, marker)
		}
	}
}

func TestCompletionInvalidShell(t *testing.T) {
	_, err := runCmd(t, newCompletionCmd(), "", "powershell")
	if errs.ExitCode(err) != errs.ExitUsage {
		t.Errorf("exit = %d, err=%v", errs.ExitCode(err), err)
	}
	_, err = runCmd(t, newCompletionCmd(), "")
	if errs.ExitCode(err) != errs.ExitUsage {
		t.Errorf("no arg exit = %d", errs.ExitCode(err))
	}
}
