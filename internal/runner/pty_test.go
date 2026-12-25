//go:build unix

package runner_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/cabrera-evil/drover-cli/internal/runner"
)

// withTerminal gives the harness a real terminal and returns its keyboard side.
func withTerminal(t *testing.T, h *harness) *os.File {
	t.Helper()
	keyboard, tty, err := pty.Open()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	t.Cleanup(func() { _ = keyboard.Close(); _ = tty.Close() })
	h.opts.Terminal = tty

	return keyboard
}

func waitForLog(t *testing.T, h *harness, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if b, _ := os.ReadFile(h.log); strings.Contains(string(b), want) {
			return
		}
	}
	t.Fatalf("log never contained %q", want)
}

func TestRunTerminalGivesChildATTY(t *testing.T) {
	h := newHarness(t, `[ -t 0 ] && [ -t 1 ] && [ -t 2 ] && echo is-tty`)
	withTerminal(t, h)
	if _, err := runner.Run(t.Context(), h.opts); err != nil {
		t.Fatal(err)
	}
	if got := h.logText(t); got != "is-tty\n" {
		t.Fatalf("log = %q", got)
	}
	if !strings.Contains(h.stdout.String(), "is-tty") {
		t.Fatalf("stdout = %q", h.stdout.String())
	}
}

func TestRunTerminalForwardsTyping(t *testing.T) {
	h := newHarness(t, `read -r x; echo "got-$x"`)
	keyboard := withTerminal(t, h)
	if _, err := keyboard.WriteString("hello\r"); err != nil {
		t.Fatal(err)
	}
	code, err := runner.Run(t.Context(), h.opts)
	if err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if got := h.logText(t); !strings.Contains(got, "got-hello\n") {
		t.Fatalf("log = %q", got)
	}
}

func TestRunTerminalCtrlCStopsWithoutRestart(t *testing.T) {
	h := newHarness(t, `echo x >> $COUNT; echo ready; sleep 30`)
	h.opts.Restart = policyOnFailure
	keyboard := withTerminal(t, h)
	done := make(chan int, 1)
	go func() {
		code, _ := runner.Run(t.Context(), h.opts)
		done <- code
	}()
	waitForLog(t, h, "ready")
	if _, err := keyboard.WriteString("\x03"); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 || h.runs(t) != 1 {
			t.Fatalf("code = %d, runs = %d", code, h.runs(t))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Ctrl+C did not stop the run")
	}
}

func TestRunTerminalStillRestartsFailures(t *testing.T) {
	h := newHarness(t, `echo x >> $COUNT; exit 3`)
	h.opts.Restart, h.opts.Max = policyOnFailure, 2
	withTerminal(t, h)
	code, err := runner.Run(t.Context(), h.opts)
	if err != nil || code != 3 || h.runs(t) != 3 {
		t.Fatalf("code = %d, runs = %d, err = %v", code, h.runs(t), err)
	}
}

// A service may catch Ctrl+C and exit with an error of its own; that is still the user stopping it.
func TestRunTerminalCtrlCWithHandlerExitingNonZero(t *testing.T) {
	h := newHarness(t, `echo x >> $COUNT; trap 'exit 1' INT; echo ready; sleep 30`)
	h.opts.Restart, h.opts.Max = policyOnFailure, 2
	keyboard := withTerminal(t, h)
	done := make(chan int, 1)
	go func() {
		code, _ := runner.Run(t.Context(), h.opts)
		done <- code
	}()
	waitForLog(t, h, "ready")
	if _, err := keyboard.WriteString("\x03"); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 || h.runs(t) != 1 {
			t.Fatalf("code = %d, runs = %d", code, h.runs(t))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Ctrl+C did not stop the run")
	}
}

// Without a keypress, exit 130 is an ordinary failure.
func TestRunTerminalExit130WithoutCtrlCRestarts(t *testing.T) {
	h := newHarness(t, `echo x >> $COUNT; exit 130`)
	h.opts.Restart, h.opts.Max = policyOnFailure, 1
	withTerminal(t, h)
	code, err := runner.Run(t.Context(), h.opts)
	if err != nil || code != 130 || h.runs(t) != 2 {
		t.Fatalf("code = %d, runs = %d, err = %v", code, h.runs(t), err)
	}
}
