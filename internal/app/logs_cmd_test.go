//nolint:testpackage // exercises unexported wiring
package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cabrera-evil/drover-cli/internal/errs"
)

// logsProject writes a stack with a custom logdir, and one log file per entry of logs.
func logsProject(t *testing.T, logs map[string]string) {
	t.Helper()
	ld := t.TempDir()
	project(t, "version: 1\nname: demo\nlogdir: "+ld+`
groups:
  be: {tags_any: [backend]}
processes:
  api: {cmd: run-api, tags: [backend]}
  worker: {cmd: run-worker, tags: [backend]}
  web: {cmd: run-web, tags: [frontend]}
`)
	for n, c := range logs {
		if err := os.WriteFile(filepath.Join(ld, n+".log"), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func runLogs(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, errb bytes.Buffer
	cmd := newLogsCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs(args)
	err := cmd.Execute()

	return out.String(), errb.String(), err
}

// AC44: aligned prefixes; filter by tag/group/name limits output; no ANSI off a TTY.
func TestLogsAlignedAndFiltered(t *testing.T) {
	logsProject(t, map[string]string{"api": "a1\n", "worker": "w1\n", "web": "x1\n"})
	out, _, err := runLogs(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"api   │ a1\n", "worker│ w1\n", "web   │ x1\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("ANSI in non-TTY output: %q", out)
	}
	for _, f := range []string{"frontend", "web"} {
		out, _, err = runLogs(t, f)
		if err != nil || out != "web│ x1\n" {
			t.Errorf("filter %s: err=%v out=%q", f, err, out)
		}
	}
	out, _, _ = runLogs(t, "be")
	if strings.Contains(out, "web") || !strings.Contains(out, "api") {
		t.Errorf("group filter: %q", out)
	}
}

func TestLogsLastN(t *testing.T) {
	logsProject(t, map[string]string{"api": "1\n2\n3\n", "worker": "", "web": ""})
	out, _, _ := runLogs(t, "api", "-n", "2")
	if out != "api│ 2\napi│ 3\n" {
		t.Errorf("got %q", out)
	}
}

func TestLogsUnknownFilter(t *testing.T) {
	logsProject(t, map[string]string{"api": "1\n"})
	_, _, err := runLogs(t, "nope")
	if errs.ExitCode(err) != errs.ExitUsage || !strings.Contains(err.Error(), "api") {
		t.Errorf("err=%v", err)
	}
}

func TestLogsMissingFileWarnsAndNoneErrors(t *testing.T) {
	logsProject(t, map[string]string{"api": "1\n"})
	out, stderr, err := runLogs(t)
	if err != nil || out != "api│ 1\n" || !strings.Contains(stderr, "worker") {
		t.Errorf("err=%v out=%q stderr=%q", err, out, stderr)
	}
	_, _, err = runLogs(t, "web")
	if err == nil || !strings.Contains(err.Error(), "no log files") {
		t.Errorf("err=%v", err)
	}
}

// R66: -f streams appended lines and stops cleanly on cancel.
func TestLogsFollowStopsOnCancel(t *testing.T) {
	logsProject(t, map[string]string{"api": "old\n"})
	ctx, cancel := context.WithCancel(context.Background())
	cfg, _ := loadActive(newLogsCmd())
	var out syncWriter
	cmd := newLogsCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"api", "-f"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	time.Sleep(400 * time.Millisecond)
	f, _ := os.OpenFile(filepath.Join(cfg.LogDir, "api.log"), os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString("appended\n")
	_ = f.Close()
	for range 40 {
		if strings.Contains(out.String(), "appended") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(out.String(), "appended") {
		t.Fatalf("no appended line: %q", out.String())
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("err=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not stop")
	}
}

type syncWriter struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncWriter) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }
