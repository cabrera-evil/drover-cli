//go:build unix

package runner

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
)

const (
	keyBuffer = 4096
	ctrlC     = 0x03
	// stopWindow is how long after Ctrl+C a failing exit still counts as the user stopping the child.
	stopWindow = 10 * time.Second
)

// console connects the pane's terminal to the pty of whichever child is currently running.
type console struct {
	term  *os.File
	child atomic.Pointer[os.File] // pty master; nil between runs
	pump  sync.Once
	ctrlC atomic.Int64 // unix nanoseconds of the last Ctrl+C sent to the current child; 0 = none
}

// forward copies keystrokes to the current child. It runs once for the whole supervisor, so that a
// restart never leaves two readers competing for the terminal.
func (c *console) forward() {
	buf := make([]byte, keyBuffer)
	for {
		n, err := c.term.Read(buf)
		if child := c.child.Load(); child != nil && n > 0 {
			if bytes.IndexByte(buf[:n], ctrlC) >= 0 {
				c.ctrlC.Store(time.Now().UnixNano())
			}
			_, _ = child.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// start runs cmd as the session leader of a new pty, with the pane's terminal in raw mode so that every
// key, Ctrl+C included, reaches the child. The returned wait blocks until exit and restores the terminal.
func (c *console) start(cmd *exec.Cmd, out io.Writer) (func() error, error) {
	mode, err := term.MakeRaw(c.term.Fd())
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller replaces it with a typed error.
	}
	restore := func() { _ = term.Restore(c.term.Fd(), mode) }
	// A session leader is already a group leader, so killing the group needs no Setpgid (which would fail).
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	size, _ := pty.GetsizeFull(c.term) // nil keeps the default size.
	master, err := pty.StartWithSize(cmd, size)
	if err != nil {
		restore()

		return nil, err //nolint:wrapcheck // the caller replaces it with a typed error.
	}
	resize := make(chan os.Signal, 1)
	signal.Notify(resize, syscall.SIGWINCH)
	resized := make(chan struct{})
	go func() {
		defer close(resized)
		for range resize {
			_ = pty.InheritSize(c.term, master)
		}
	}()
	c.ctrlC.Store(0)
	c.child.Store(master)
	c.pump.Do(func() { go c.forward() })

	guard := &guardedWriter{w: out}
	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(guard, master) // ends with EIO once the child side is closed.
		close(copied)
	}()

	return func() error {
		werr := cmd.Wait()
		select {
		case <-copied:
		case <-time.After(waitDelay): // a background process still holds the pty.
			guard.stop()
		}
		c.child.Store(nil)
		signal.Stop(resize)
		close(resize)
		<-resized // never resize a closed pty.
		_ = master.Close()
		restore()

		return werr //nolint:wrapcheck // the caller inspects the exec error.
	}, nil
}

// interrupted reports whether the child failed because the user pressed Ctrl+C. The keypress decides, not
// the exit status: a service may catch SIGINT and exit with any code.
func (c *console) interrupted(state *os.ProcessState) bool {
	at := c.ctrlC.Load()

	return !state.Success() && at != 0 && time.Since(time.Unix(0, at)) < stopWindow
}

// guardedWriter drops writes made after stop, so a late reader cannot race the caller.
type guardedWriter struct {
	mu      sync.Mutex
	w       io.Writer
	stopped bool
}

func (g *guardedWriter) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return len(p), nil
	}

	return g.w.Write(p) //nolint:wrapcheck // pass-through.
}

func (g *guardedWriter) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped = true
}
