// Package logs prints and follows process log files with an aligned, optionally coloured name prefix.
package logs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Source is one process log file.
type Source struct{ Name, Path string }

// Options controls Run. Last is the number of trailing lines printed per file.
type Options struct {
	Last   int
	Follow bool
	Color  bool
	Poll   time.Duration // follow poll interval; default 200ms
}

var palette = []string{"36", "33", "32", "35", "34", "31"}

type line struct {
	idx  int
	text string
}

// Run prints the tail of each source and, with Follow, keeps printing appended lines until ctx is cancelled.
// Cancellation is a clean stop (nil error); every follower goroutine has exited when Run returns.
func Run(ctx context.Context, w io.Writer, srcs []Source, o Options) error {
	width := 0
	for _, s := range srcs {
		width = max(width, utf8.RuneCountInString(s.Name))
	}
	prefix := func(i int) string {
		name := srcs[i].Name + strings.Repeat(" ", width-utf8.RuneCountInString(srcs[i].Name))
		if o.Color {
			name = "\x1b[" + palette[i%len(palette)] + "m" + name + "\x1b[0m"
		}

		return name + "│ "
	}
	emit := func(l line) error { _, err := fmt.Fprintf(w, "%s%s\n", prefix(l.idx), l.text); return err }

	offsets := make([]int64, len(srcs))
	for i, s := range srcs {
		data, err := os.ReadFile(s.Path)
		if err != nil {
			return err
		}
		offsets[i] = int64(len(data))
		for _, t := range tail(string(data), o.Last) {
			if err := emit(line{i, t}); err != nil {
				return err
			}
		}
	}
	if !o.Follow {
		return nil
	}

	poll := o.Poll
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan line)
	var wg sync.WaitGroup
	for i := range srcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			follow(ctx, srcs[i].Path, i, offsets[i], poll, ch)
		}()
	}
	go func() { wg.Wait(); close(ch) }()
	for {
		select {
		case <-ctx.Done():
			cancel()
			wg.Wait()

			return nil
		case l, ok := <-ch:
			if !ok {
				return nil
			}
			if err := emit(l); err != nil {
				cancel()
				for range ch { // drain so followers can exit
				}

				return err
			}
		}
	}
}

func tail(s string, n int) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" || n <= 0 {
		return nil
	}
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}

	return ls
}

// follow polls path like `tail -F`: a smaller size means truncation, so reading restarts at 0.
// Only complete lines are sent; a trailing partial line waits for its newline.
func follow(ctx context.Context, path string, idx int, off int64, poll time.Duration, ch chan<- line) {
	var partial []byte
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		fi, err := os.Stat(path)
		if err != nil {
			continue // file may be recreated by a restart
		}
		if fi.Size() < off {
			off, partial = 0, nil
		}
		if fi.Size() == off {
			continue
		}
		data := readFrom(path, off, fi.Size())
		off += int64(len(data))
		partial = append(partial, data...)
		for {
			i := bytes.IndexByte(partial, '\n')
			if i < 0 {
				break
			}
			select {
			case ch <- line{idx, strings.TrimSuffix(string(partial[:i]), "\r")}:
			case <-ctx.Done():
				return
			}
			partial = partial[i+1:]
		}
	}
}

func readFrom(path string, off, size int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, size-off)
	n, _ := f.ReadAt(buf, off)

	return buf[:n]
}
