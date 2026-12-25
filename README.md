# drover

Start, stop and inspect a stack of local processes, one [herdr](https://github.com/ogulcancelik/herdr) workspace per group and one pane per process. Everything comes from a YAML stack file: there is no project-specific code.

## Requirements

- Go 1.25+ to build (or use `mise`)
- `herdr` on `PATH`
- Linux (with `ss` or `/proc/net/tcp`), macOS or WSL2

Run `drover doctor` to check the environment.

## Quick start

```bash
cd my-project
drover init          # proposes a drover.yaml from package.json, compose files and Makefile targets
drover up            # pick a group (fzf or a numbered menu), start it, wait for readiness
drover status        # process, group, port, pane, readiness, uptime, restarts
drover logs -f api   # follow merged logs; filter by group, tag or process name
drover down          # run stop commands and close the workspaces drover created
```

## Stack file

drover reads, in order: `--config FILE`, `drover.yaml` in the current directory or a parent, then `~/.config/drover/stacks/*.yaml`. `drover stacks` lists what it found, and `--stack NAME` picks one by name.

```yaml
version: 1
name: shop
defaults:
  ready: { timeout: 60s }

templates:
  node:
    cmd: npm run dev
    ready: { http: /health, timeout: 90s }   # http | tcp | log | delay | none

processes:
  db:
    cmd: docker compose up postgres
    cwd: ./infra
    ready: { tcp: "127.0.0.1:5432" }
    stop: docker compose stop postgres
    tags: [backend]
  api:
    use: node
    cwd: ./api                                  # ~, ${VAR}; relative paths resolve against this file
    env_file: ./api/.env                        # also relative to this file, not to cwd
    env: { LOG_LEVEL: debug }
    port: { from_env_file: ./api/.env, key: PORT }  # or a literal: port: 3000
    depends_on: [db]                            # starts only after db is ready
    restart: { on-failure: { max: 3 } }         # or never | on-failure
    tags: [backend]
  web:
    use: node
    cwd: ./web
    port: 5173
    tags: [frontend]

groups:                    # one workspace each
  backend: { label: Backend, tags_any: [backend], layout: rows }
  frontend: { processes: [web] }

presets:                   # tag filters applied on top of a group: drover up backend --preset ...
  backend-only: { tags_all: [backend] }       # `all` is built in
```

- Layouts: `default` (first pane left, the rest stacked right), `main-vertical`, `columns`, `rows`, or a split tree (`split: columns|rows`, `children: [...]`).
- Panes: each process runs on its own terminal, so colour, typing and dev-server shortcuts work as in any pane. Ctrl+C stops the process without restarting it and leaves you at the pane's shell.
- Logs: an ANSI-stripped copy of every process's output goes to `logdir` (default `~/.local/state/drover/logs/<stack>/`).
- Env values are never printed. They reach the process through a `0600` script that is sourced before the command.
- A stack without `groups` is started as one workspace named after the stack.

`drover config check` validates the file and `drover config show` prints the resolved stack (env key names only).

## Commands

| Command | What it does |
|---|---|
| `up [group...] [--preset P] [--restart]` | Preflight (cwd, env files, free ports, dependency cycles), then create one workspace per group and start processes in dependency order. A running group is focused, not restarted, unless you pass `--restart`. |
| `down [group...]` | Run each `stop` command, then close the workspaces drover created. Workspaces drover did not create are never touched. |
| `status [--json]` | Running processes with readiness, uptime and restart count. |
| `logs [filter...] [-f] [-n N]` | Merged logs with an aligned, coloured name prefix. |
| `stacks`, `config check\|show\|migrate` | Discovery and validation. |
| `init`, `doctor`, `version`, `completion bash\|zsh\|fish`, `update` | Setup and maintenance. |

Global flags: `--config`, `--stack`, `-v` (log each herdr call with its duration; `DROVER_LOG=debug` also writes `debug.log` in the state dir), `-q`, `--no-color` (or `NO_COLOR`), `--json`.

Exit codes: `0` ok, `1` runtime error, `2` usage, `3` invalid config, `4` preflight failed, `5` readiness timeout, `130` interrupted. Ctrl-C during `up` closes the workspaces that run created.

## Updating

Release builds can update themselves from GitHub Releases:

```bash
drover update --check          # report current vs latest, change nothing
drover update                  # interactive: spinner, "Update X -> Y? [y/N]", progress, result
drover update --yes            # skip the prompt; required when stdin is not interactive
drover update --version v1.2.3 # install a specific release
```

Dev and dirty builds refuse to update. Set `GITHUB_TOKEN` for private repos or rate limits.

## Development

```bash
make test            # unit tests; e2e tests build drover and a fake herdr (skip them with -short)
make run
```

See `DEVELOPMENT.md` for details.
