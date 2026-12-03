package app

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/probe"
)

const tailPoll = 200 * time.Millisecond

// newChecker builds the readiness checker of process name. A log checker reads the process log file, which the
// in-pane supervisor writes, for the length of its readiness timeout.
func newChecker(logDir, name string, p config.Process, port int, table probe.PortTable) (probe.Checker, error) { //nolint:ireturn // the interface is the API
	d := probe.Deps{Table: table}
	if p.Ready.Kind == "log" {
		d.Lines = tailLines(filepath.Join(logDir, name+".log"), cmpTimeout(p.Ready.Timeout))
	}

	return probe.NewChecker(p.Ready, port, d)
}

func cmpTimeout(t time.Duration) time.Duration {
	if t > 0 {
		return t
	}

	return defaultTimeout
}

// tailLines streams lines appended to path for d, starting at the beginning of the file (the supervisor
// truncates it on start). The channel closes when d elapses.
func tailLines(path string, d time.Duration) <-chan string {
	ch := make(chan string, 256)
	go func() {
		defer close(ch)
		deadline := time.Now().Add(d)
		var off int64
		var partial string
		for time.Now().Before(deadline) {
			if f, err := os.Open(path); err == nil {
				if st, err := f.Stat(); err == nil && st.Size() < off {
					off, partial = 0, ""
				}
				if _, err := f.Seek(off, io.SeekStart); err == nil {
					r := bufio.NewReader(f)
					for {
						s, err := r.ReadString('\n')
						off += int64(len(s))
						if err != nil {
							partial += s

							break
						}
						select {
						case ch <- partial + s[:len(s)-1]:
						case <-time.After(time.Until(deadline)):
							f.Close()

							return
						}
						partial = ""
					}
				}
				f.Close()
			}
			time.Sleep(tailPoll)
		}
	}()

	return ch
}
