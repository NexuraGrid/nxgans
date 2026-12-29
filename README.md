# nxgans

Declarative configuration management for servers, inspired by Ansible and written in Go.
You describe the desired state in YAML; nxgans connects over SSH, shows what differs, and fixes only that.
Nothing is installed on the server, except when you use `apply --detach`, which copies the nxgans binary there.

## What it manages

| Area | Sections of the state |
|------|-----------------------|
| [Packages](docs/state/packages.md) | `packages` (apt, dnf, yum, zypper, pacman, apk, winget, Flatpak), `appimages` |
| [Users and groups](docs/state/users-and-groups.md), [sudo rules](docs/state/sudoers.md) | `users`, `groups`, `sudoers` |
| [Files](docs/state/files.md) and [templates](docs/state/templates.md) | `files`, `templates` with variables and [age-encrypted secrets](docs/secrets.md) |
| [Parts of existing files](docs/state/edits.md) | `env_files` (variables of a `.env`), `blocks` (a marked block, for example in an `.htaccess`) |
| [Git repositories](docs/state/repos.md) | `repos`, public or private with a deploy key |
| [Containers](docs/state/containers.md) | `containers` and `compose`, on Docker, Podman or nerdctl |
| [Commands](docs/state/commands.md) | `commands`, run on a change, when a check fails, always, or by hand |

Linux hosts support every section. [Windows hosts](docs/windows.md) support `packages` (winget), `files`,
`templates`, `env_files` and `blocks`.

## Install

```sh
# Linux and macOS: installs to /usr/local/bin as root, ~/.local/bin otherwise
curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh

# any platform with Node.js 18+, Windows included
npm i -g https://nxgans.nexuragrid.com/download
```

Run either again to update. From a checkout, `go build -o nxgans ./cmd/nxgans` works too.
More options: [Install](docs/install.md).

## Quick start

`nxgans init` writes a commented example project (inventory, state, a template and a git-ignored
`secrets.yaml`) in the current folder, or in `nxgans init <directory>`. It never overwrites a file.
`nxgans validate` checks the files offline and `nxgans doctor` checks the connection to every server.

Or write the two files yourself:

The host key of the server must already be in `known_hosts` ([direct SSH](docs/connection/direct.md)).

```yaml
# inventory.yaml: where and how to connect
hosts:
  - name: web1
    address: 10.0.0.5
    user: admin
    key: ~/.ssh/id_ed25519
    become: true            # use sudo; add --ask-become-pass if it asks for a password
```

```yaml
# state.yaml: what must exist
packages:
  - name: nginx
files:
  - path: /srv/app
    state: directory
    owner: root
    group: root
    mode: "0755"
```

```sh
nxgans plan  -i inventory.yaml -s state.yaml   # show changes, touch nothing
nxgans apply -i inventory.yaml -s state.yaml   # apply them
nxgans plan  -i inventory.yaml -s state.yaml   # must print: web1: no changes
```

Running `apply` twice is safe: the second run reports `no changes`. Unknown fields are rejected, so typos
fail loudly. Larger files to copy from: [`examples/`](examples/) and the [cookbook](docs/examples.md).

## Commands

| Command | Does |
|---------|------|
| `nxgans init` | writes example inventory, state and secrets files; never overwrites |
| `nxgans validate` | checks the files without connecting to any host |
| `nxgans doctor` | checks SSH, host key, login and sudo on every host and says how to fix what fails |
| `nxgans plan` | shows what would change, without modifying anything |
| `nxgans apply` | applies the changes; with `--detach` each host finishes on its own, even if your connection drops ([service mode](docs/service-mode.md)) |
| `nxgans jobs` | lists, follows and cancels detached jobs |
| `nxgans run <name>` | runs a [manual command](docs/state/commands.md#manual-commands-nxgans-run) of the state |
| `nxgans adopt` | brings variables and lines added by hand on a server into the state ([adopt](docs/adopt.md)) |
| `nxgans secrets` | creates keys, encrypts and edits [secrets files](docs/secrets.md) |
| `nxgans tui` | optional [terminal UI](docs/tui.md) to plan, review and apply |

Flags such as `--host`, `--group`, `--parallel` and `--detailed-exitcode`, environment variables and exit
codes are in the [CLI reference](docs/cli.md).

## Documentation

Start at [`docs/`](docs/README.md). The pages most people need first:

| I want to... | Read |
|--------------|------|
| Understand a run, the resource order and the output | [How it works](docs/how-it-works.md) |
| Set up a first server, step by step | [Setup guide](docs/setup-guide.md) |
| Connect directly, through Cloudflare Access or a bastion | [Connecting](docs/connection/README.md) |
| Look up an inventory or a state field | [Inventory](docs/inventory.md), [State](docs/state/README.md) |
| Use one state for servers with different values | [Templating](docs/templating.md#per-host-values-in-the-state) |
| Fix an error | [Troubleshooting](docs/troubleshooting.md) |

## Security

Host keys are always verified, secrets never appear on a command line or in the output, and nxgans refuses
paths another user could redirect. Some things stay your responsibility: for example, membership in the
`docker` group is equivalent to root. Read the [security model](docs/security.md) before using it in production.

To report a vulnerability, see [`SECURITY.md`](SECURITY.md). Do not open a public issue.

## Development

```sh
go vet ./...
go test ./...
```

The code follows a hexagonal layout: [Architecture](docs/architecture.md) explains it and how to add a
module or a transport. Planned work is in the [roadmap](ROADMAP.md), and what each
version changed in the [changelog](CHANGELOG.md).

## License

Copyright 2026 NexuraGrid. Licensed under the [Apache License, Version 2.0](LICENSE): you may use, modify
and distribute nxgans, also commercially, under its terms. The license does not grant the use of the
NexuraGrid or nxgans names and marks. See also [`NOTICE`](NOTICE).
