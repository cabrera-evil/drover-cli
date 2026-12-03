package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// e2e builds drover and the fake herdr, then drives up, status, logs and down against a generic stack.
type e2e struct {
	t       *testing.T
	bin     string
	project string
	env     []string
	herdrSt string
}

func newE2E(t *testing.T) *e2e {
	t.Helper()
	if testing.Short() {
		t.Skip("e2e builds binaries")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	for pkg, name := range map[string]string{".": "drover", "./internal/testutil/fakeherdr": "herdr"} {
		out, err := exec.Command("go", "build", "-o", filepath.Join(bin, name), pkg).CombinedOutput()
		if err != nil {
			t.Fatalf("build %s: %v\n%s", pkg, err, out)
		}
	}
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	e := &e2e{t: t, bin: filepath.Join(bin, "drover"), project: project, herdrSt: filepath.Join(root, "herdr.json")}
	e.env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+filepath.Join(root, "home"),
		"XDG_CONFIG_HOME="+filepath.Join(root, "home", ".config"),
		"DROVER_STATE_DIR="+filepath.Join(root, "state"),
		"FAKE_HERDR_STATE="+e.herdrSt,
		"NO_COLOR=1",
	)

	return e
}

func (e *e2e) write(name, body string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.project, name), []byte(body), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *e2e) run(args ...string) (string, int) {
	e.t.Helper()
	c := exec.Command(e.bin, args...)
	c.Dir, c.Env = e.project, e.env
	out, err := c.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok { //nolint:errorlint // exec returns it unwrapped
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatal(err)
	}

	return string(out), code
}

// panes returns label -> commands run, from the fake herdr state.
func (e *e2e) panes() map[string][]string {
	e.t.Helper()
	b, err := os.ReadFile(e.herdrSt)
	if err != nil {
		e.t.Fatal(err)
	}
	var st struct {
		Workspaces []struct {
			Panes []struct {
				Label string   `json:"label"`
				Ran   []string `json:"ran"`
			} `json:"panes"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		e.t.Fatalf("fake herdr state: %v\n%s", err, b)
	}
	out := map[string][]string{}
	for _, w := range st.Workspaces {
		for _, p := range w.Panes {
			out[p.Label] = p.Ran
		}
	}

	return out
}

const stack = `version: 1
name: demo
templates:
  worker:
    cwd: .
    ready: { log: "listening", timeout: 5s }
processes:
  api:
    use: worker
    cmd: echo "api listening"; echo "token=$TOKEN" > token.txt
    env: { TOKEN: s3cr3t-e2e }
    stop: touch api.stopped
    tags: [backend]
  web:
    use: worker
    cmd: echo "web listening"
    depends_on: [api]
    tags: [frontend]
groups:
  all:
    label: Demo
    tags_any: ["*"]
    layout: columns
`

// Up creates panes running the in-pane supervisor; running that pane command executes the process with its
// env and writes the log the readiness check and logs read; status reports it; down stops and closes.
func TestE2EUpStatusLogsDown(t *testing.T) {
	e := newE2E(t)
	e.write("drover.yaml", stack)

	// The fake herdr records pane commands without running them, so play the panes as `up` waits.
	done := make(chan struct{})
	go func() {
		defer close(done)
		started := map[string]bool{}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && len(started) < 2; {
			if _, err := os.Stat(e.herdrSt); err == nil {
				for label, ran := range e.panes() {
					if len(ran) > 0 && !started[label] {
						started[label] = true
						c := exec.Command("sh", "-c", ran[0])
						c.Dir, c.Env = e.project, e.env
						_ = c.Run()
					}
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	out, code := e.run("up", "all")
	<-done
	if code != 0 {
		t.Fatalf("up exit %d:\n%s", code, out)
	}
	if strings.Contains(out, "s3cr3t-e2e") {
		t.Errorf("env value leaked into up output:\n%s", out)
	}
	for _, want := range []string{"api ready", "web ready"} {
		if !strings.Contains(out, want) {
			t.Errorf("up output lacks %q:\n%s", want, out)
		}
	}
	panes := e.panes()
	for _, name := range []string{"api", "web"} {
		if len(panes[name]) != 1 || !strings.Contains(panes[name][0], "internal-run") ||
			strings.Contains(panes[name][0], "s3cr3t-e2e") {
			t.Errorf("pane %s ran %v", name, panes[name])
		}
	}
	if b, err := os.ReadFile(filepath.Join(e.project, "token.txt")); err != nil || !strings.Contains(string(b), "s3cr3t-e2e") {
		t.Errorf("process did not receive its env: %q %v", b, err)
	}

	out, code = e.run("up", "all")
	if code != 0 || !strings.Contains(out, "already running") {
		t.Errorf("second up exit %d:\n%s", code, out)
	}

	out, code = e.run("status", "--json")
	var st struct {
		Schema    int `json:"schema"`
		Processes []struct {
			Name  string `json:"name"`
			Ready string `json:"ready"`
		} `json:"processes"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.Schema != 1 || len(st.Processes) != 2 {
		t.Errorf("status exit %d:\n%s", code, out)
	}

	out, code = e.run("logs", "backend")
	if code != 0 || !strings.Contains(out, "api│ api listening") || strings.Contains(out, "web") {
		t.Errorf("logs exit %d:\n%s", code, out)
	}

	out, code = e.run("down", "all")
	if code != 0 || !strings.Contains(out, "closed workspace") {
		t.Errorf("down exit %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.project, "api.stopped")); err != nil {
		t.Errorf("stop command did not run: %v", err)
	}
	if out, _ := e.run("status"); !strings.Contains(out, "nothing running") {
		t.Errorf("status after down:\n%s", out)
	}
}

// Exit codes (R71): usage 2, config 3, preflight 4.
func TestE2EExitCodes(t *testing.T) {
	e := newE2E(t)
	if _, code := e.run("up", "--bogus"); code != 2 {
		t.Errorf("usage: exit %d", code)
	}
	if _, code := e.run("up"); code != 3 {
		t.Errorf("no config: exit %d", code)
	}
	e.write("drover.yaml", "version: 1\nname: x\nprocesses:\n  a: { cmd: run, cwd: ./missing }\n")
	if out, code := e.run("up"); code != 4 || !strings.Contains(out, "DRV-CWD-MISSING") {
		t.Errorf("preflight: exit %d\n%s", code, out)
	}
}
