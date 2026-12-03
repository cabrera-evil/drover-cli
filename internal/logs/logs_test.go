package logs_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cabrera-evil/drover-cli/internal/logs"
)

func write(t *testing.T, dir, name, content string) logs.Source {
	t.Helper()
	p := filepath.Join(dir, name+".log")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return logs.Source{Name: name, Path: p}
}

func TestAlignedPrefixAndLastN(t *testing.T) {
	dir := t.TempDir()
	srcs := []logs.Source{write(t, dir, "api", "a1\na2\na3\n"), write(t, dir, "worker", "w1\n")}
	var out bytes.Buffer
	if err := logs.Run(context.Background(), &out, srcs, logs.Options{Last: 2}); err != nil {
		t.Fatal(err)
	}
	want := "api   │ a2\napi   │ a3\nworker│ w1\n"
	if out.String() != want {
		t.Errorf("got %q want %q", out.String(), want)
	}
}

func TestNoANSIWithoutColorAndColorWhenOn(t *testing.T) {
	dir := t.TempDir()
	srcs := []logs.Source{write(t, dir, "api", "x\n")}
	var plain, col bytes.Buffer
	_ = logs.Run(context.Background(), &plain, srcs, logs.Options{Last: 5})
	_ = logs.Run(context.Background(), &col, srcs, logs.Options{Last: 5, Color: true})
	if strings.Contains(plain.String(), "\x1b[") {
		t.Errorf("plain output has ANSI: %q", plain.String())
	}
	if !strings.Contains(col.String(), "\x1b[") {
		t.Errorf("colour output has no ANSI: %q", col.String())
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func waitFor(t *testing.T, b *syncBuf, sub string) {
	t.Helper()
	for range 100 {
		if strings.Contains(b.String(), sub) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %q in %q", sub, b.String())
}

func TestFollowAppendTruncateAndCancel(t *testing.T) {
	dir := t.TempDir()
	src := write(t, dir, "api", "old\n")
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuf{}
	done := make(chan error, 1)
	go func() {
		done <- logs.Run(ctx, out, []logs.Source{src}, logs.Options{Last: 1, Follow: true, Poll: 10 * time.Millisecond})
	}()
	waitFor(t, out, "old")

	f, err := os.OpenFile(src.Path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("new1\npart")
	waitFor(t, out, "new1")
	if strings.Contains(out.String(), "part") {
		t.Error("partial line emitted early")
	}
	_, _ = f.WriteString("ial\n")
	_ = f.Close()
	waitFor(t, out, "partial")

	if err := os.WriteFile(src.Path, []byte("fresh\n"), 0o600); err != nil { // truncation (restart)
		t.Fatal(err)
	}
	waitFor(t, out, "fresh")

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("want clean return, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
