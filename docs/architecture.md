# Architecture

nxgans follows a **hexagonal (ports and adapters)** layout: the core decides *what* to change and never
knows *how* a host is reached or where secrets come from.

```mermaid
flowchart TB
  CLI[internal/cli] --> APP[internal/app]
  TUI[internal/tui] --> APP
  APP --> YAML[adapters/yaml<br/>inventory + state]
  APP --> SEC[adapters/secretsfile<br/>+ agecrypt]
  APP --> ENG[internal/engine]
  ENG --> MOD[internal/modules]
  MOD --> PORTS[(ports.Transport<br/>ports.Resource<br/>ports.Secrets)]
  SSH[adapters/ssh] -.implements.-> PORTS
  BEC[adapters/become] -.wraps.-> SSH
  LOC[adapters/local] -.implements.-> PORTS
  YAML --> TPL[internal/templating]
```

## Packages

| Package | Responsibility |
|---------|----------------|
| `cmd/nxgans/` | entry point; wires the SSH adapter into the CLI |
| `internal/domain/` | `Change` (summary, commands, uploads) and reports |
| `internal/ports/` | interfaces: `Transport` (run a command, with stdin), `Resource` (plan a resource), `Secrets` (look up a key); `porttest` has a fake transport for tests |
| `internal/engine/` | `Plan` and `Apply` over a list of resources; atomic uploads (temp file + rename) |
| `internal/modules/` | one file per resource type: `package`, `flatpak`, `appimage`, `user`, `group`, `repo`, `repo_key(s)`, `file`, `template`, `edit` (`env_files` and `blocks`), `sudoers`, `container`, `compose`, `command`, and Windows `winget`, `winfile`, `winedit` |
| `internal/adapters/ssh/` | `Transport` over SSH: keys, password, `known_hosts`, `proxy_command`, `jump`, POSIX `sh` and PowerShell payloads |
| `internal/adapters/local/` | `Transport` on the machine nxgans runs on (POSIX `sh` or PowerShell, as over SSH); used by the runner of a detached job on the target |
| `internal/adapters/pwsh/` | the PowerShell script preparation and encoding shared by `ssh` and `local` |
| `internal/adapters/bundle/` | the job bundle: the resolved resources of one host as JSON, read only by the runner of the same nxgans version, sealed with age to a key made for that job only |
| `internal/adapters/jobdir/` | the state of detached jobs on the target: job IDs, `status.json`, `log`, `report.json`, the per-host lock (`flock`, stale holders taken over) and the retention of the last 20 jobs |
| `internal/adapters/jobkey/` | the job key off the disk: a `/run` (tmpfs) file on Linux, DPAPI-protected on Windows; read and deleted before the runner does anything else |
| `internal/adapters/launcher/` | starts a detached job on a Linux target over SSH: checks systemd, `flock`, linger and the key directory in RAM before writing anything, then writes the job (sealed bundle, key through stdin) under the host's lock and runs `nxgans runner` as a transient unit, `systemd-run --collect` (system unit for root, `--user` for rootless), with `RuntimeMaxSec` the job's time limit plus 2 minutes; `testdata/lab/run.sh` runs it against real systemd and sshd |
| `internal/adapters/runnerbin/` | the nxgans binary a detached job runs on the target: picks it (the operator's own for the same platform, the installer site's of the same version, or `--runner-binary`), sends it over the host's connection to `/var/lib/nxgans/bin/<version>/nxgans` (`~/.local/lib/...` rootless), reuses it while its SHA-256 matches, checks it with `-V` there and keeps one version |
| `internal/adapters/hooks/` | fires the hooks of a host when its apply ends (webhook, ntfy, Slack, command): from the runner of a detached job, or from this PC for a plain `apply` |
| `internal/adapters/become/` | wraps a transport so commands run through `sudo -n`, with the password on stdin |
| `internal/adapters/yaml/` | loads the inventory and the state, renders per-host values, builds resources in the safe order |
| `internal/adapters/secretsfile/` | `Secrets` from plain or age-encrypted YAML files, layered |
| `internal/adapters/agecrypt/` | age encryption and key handling |
| `internal/templating/` | template rendering (`.Vars`, `.Host`, `secret`, `has`, `missingkey=error`) |
| `internal/app/` | plan/apply orchestration shared by the CLI and the TUI: load, select hosts, render, connect, reconcile; never prints |
| `internal/cli/` | argument parsing, prompts, output, `secrets` subcommands, the hidden `runner` of detached jobs |
| `internal/tui/` | optional terminal UI (Bubble Tea) |

## The ports

```go
type Transport interface {
	Run(ctx context.Context, cmd string) (Output, error)
	RunInput(ctx context.Context, cmd string, stdin []byte) (Output, error)
	Close() error
}

type Resource interface {
	ID() string
	Plan(ctx context.Context, t Transport) ([]domain.Change, error)
}

type Secrets interface {
	Secret(ctx context.Context, key string) (string, error)
}
```

## The contract of a module

A module implements `ports.Resource`:

- `ID()` returns the name shown in the output (`package[nginx]`).
- `Plan(ctx, transport)` **only inspects** the host and returns the `[]domain.Change` needed, each with its
  shell commands and uploads. It must not modify anything.

The engine runs the commands of each change. `apply` calls `Plan` right before applying each resource, so a
resource sees the effects of the previous ones.

Every command costs network round trips, so a module can also implement `ports.Batched`: the engine asks the
first resource of that type to read the state of all of them at once (`package` reads every package in one
command). In `apply`, any change drops what was read ahead and the next resource reads it again.

A module whose plan takes several steps implements `ports.Together` instead (`file`, `template`,
`env_files`, `blocks`, users, groups, memberships and containers; not on Windows hosts): `plan` runs
those plans at the same time and joins the commands they ask for at each step. Each plan keeps its own order,
so the parents of a file are still checked before the file is read. `apply` never does this: a file is checked
right before it is written.

## Adding things

| To add | Do |
|--------|----|
| a capability (a new resource type) | a module in `internal/modules/` implementing `ports.Resource`, a section in `adapters/yaml` (with its place in the order), its kind in `adapters/bundle` (a test fails until it is there), tests with `porttest`, and docs in `docs/state/` |
| a way to reach hosts (for example an agent) | a new `ports.Transport` adapter; modules do not change |
| a secrets backend (SOPS, Vault) | a new `ports.Secrets` adapter |
| a front end (web UI) | call `internal/app` like the CLI and the TUI do |

## Design rules visible in the code

- Commands quote every value (`q(...)`) and contents go over stdin, never in arguments.
- Every user-facing error names the resource and, when possible, the fix.
- Unknown YAML fields are rejected everywhere.
- Rendering happens for every host before connecting to any host.
- Anything that could follow a symlink as root is refused or run as the owning user.

## Development

```sh
go test ./...                 # all tests; CI adds -race
go vet ./...
GOOS=windows go vet ./...     # Unix-only code must stay behind build tags
go build -o nxgans ./cmd/nxgans
```

- Tests use the fake transport in `internal/ports/porttest`: they assert the exact commands and changes a
  module produces.
- Planned work: [ROADMAP.md](../ROADMAP.md).
