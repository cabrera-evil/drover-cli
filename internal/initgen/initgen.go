// Package initgen detects runnable entries in a project directory and renders a proposed drover.yaml.
package initgen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Entry is one proposed process.
type Entry struct {
	Name string
	Cmd  string
}

var (
	makeTarget = regexp.MustCompile(`(?m)^(run|dev|serve):`)
	badName    = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// Detect finds package.json dev/start scripts, compose services and Makefile run/dev/serve targets in dir.
func Detect(dir string) []Entry {
	var out []Entry
	if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(b, &pkg) == nil {
			for _, s := range []string{"dev", "start"} {
				if _, ok := pkg.Scripts[s]; ok {
					cmd := "npm run " + s
					if s == "start" {
						cmd = "npm start"
					}
					out = append(out, Entry{"npm-" + s, cmd})
				}
			}
		}
	}
	for _, f := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		var c struct {
			Services map[string]yaml.Node `yaml:"services"`
		}
		if yaml.Unmarshal(b, &c) == nil {
			svcs := make([]string, 0, len(c.Services))
			for s := range c.Services {
				svcs = append(svcs, s)
			}
			slices.Sort(svcs)
			for _, s := range svcs {
				out = append(out, Entry{"compose-" + Sanitize(s), "docker compose up " + s})
			}
		}

		break
	}
	if b, err := os.ReadFile(filepath.Join(dir, "Makefile")); err == nil {
		seen := map[string]bool{}
		for _, m := range makeTarget.FindAllStringSubmatch(string(b), -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, Entry{"make-" + m[1], "make " + m[1]})
			}
		}
	}

	return out
}

// Sanitize makes s a valid drover name (letters, digits, dot, underscore, dash).
func Sanitize(s string) string {
	s = strings.Trim(badName.ReplaceAllString(s, "-"), "-._")
	if s == "" {
		return "app"
	}

	return s
}

// Render returns the drover.yaml text. With no entries it returns a commented example process.
func Render(name string, entries []Entry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "version: 1\nname: %s\n", quote(Sanitize(name)))
	if len(entries) == 0 {
		b.WriteString("# Add your processes here, for example:\n# processes:\n#   api:\n#     cmd: npm run dev\n#     cwd: .\n")

		return b.String()
	}
	b.WriteString("processes:\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "  %s:\n    cmd: %s\n    cwd: .\n", e.Name, quote(e.Cmd))
	}

	return b.String()
}

func quote(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return `""`
	}

	return strings.TrimSpace(string(out))
}
