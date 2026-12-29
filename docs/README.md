# nxgans documentation

Everything nxgans does, how it works, and how to use it, with examples. Start with the path that matches
what you want to do; every page links to the next one.

## Pick your path

| I want to... | Read |
|--------------|------|
| Install nxgans without the repository | [Install](install.md) |
| Understand what nxgans is and how a run works | [How it works](how-it-works.md) |
| Start a project and check it (`init`, `validate`, `doctor`, editor autocomplete) | [Quickstart](quickstart.md) |
| Set up my first server, step by step | [Setup guide](setup-guide.md) |
| Try the demo on a real server behind Cloudflare | [Try it on your server](try-on-your-server.md) |
| Copy a complete, working setup for my case | [Examples (cookbook)](examples.md) |
| Look up a command or flag | [CLI reference](cli.md) |
| Run a long apply that keeps going if the connection or my PC goes away | [Service mode](service-mode.md) |
| Manage a variable or line someone added on the server by hand | [nxgans adopt](adopt.md) |
| Look up an inventory field | [Inventory reference](inventory.md) |
| Look up a state section (packages, users, repos, containers, commands...) | [State reference](state/README.md) |
| Fix an error | [Troubleshooting](troubleshooting.md) |

## How do I connect to my server?

Connection setups are documented separately. Find your case and read only that page:

| My server is reached... | Page |
|-------------------------|------|
| Directly by IP or DNS name (`ssh user@server` works with no extra config) | [Direct SSH](connection/direct.md) |
| Through **Cloudflare Access** (`ProxyCommand cloudflared access ssh ...` in `~/.ssh/config`) | [Cloudflare Access (cloudflared)](connection/cloudflared.md) |
| Through a bastion / jump host (`ProxyJump` or `ssh -J`) | [Bastion (jump host)](connection/bastion.md) |
| Only with a password for now (the key is not installed yet) | [Password login (bootstrap)](connection/password-login.md) |
| With a key that has a passphrase (or several keys, or from CI) | [Keys with a passphrase: ssh-agent](connection/ssh-agent.md) |

Then, for any of them: [sudo and privileges (`become`)](connection/sudo.md). The overview with a decision
table is in [connection/README.md](connection/README.md).

## Full map

**Getting started**

- [How it works](how-it-works.md): inventory, state, `plan`, `apply`, resource order, output, idempotency.
- [Setup guide](setup-guide.md): a first server, with a check after every step.
- [Try it on your server](try-on-your-server.md): the demo in `examples/demo-server/` on a real host.
- [Examples (cookbook)](examples.md): complete inventory + state + secrets for common scenarios.

**Connecting**

- [Connection overview](connection/README.md)
- [Direct SSH](connection/direct.md)
- [Cloudflare Access (cloudflared)](connection/cloudflared.md)
- [Bastion (jump host)](connection/bastion.md)
- [Password login (bootstrap)](connection/password-login.md)
- [Keys with a passphrase: ssh-agent](connection/ssh-agent.md)
- [sudo and privileges (`become`)](connection/sudo.md)

**Reference**

- [Service mode](service-mode.md): `apply --detach` jobs that finish on the host, `nxgans jobs`, hooks, secrets at rest.
- [CLI reference](cli.md): `plan`, `apply`, `run`, `tui`, `adopt`, `jobs`, `secrets`, flags, environment variables, exit codes.
- [Inventory reference](inventory.md): hosts, `defaults`, `groups`, `vars`, `os`, `container_runtime`.
- [State reference](state/README.md), one page per section:
  [packages, Flatpak and AppImages](state/packages.md) ·
  [users and groups](state/users-and-groups.md) ·
  [files and directories](state/files.md) ·
  [templates](state/templates.md) ·
  [editing existing files](state/edits.md) ·
  [git repositories](state/repos.md) ·
  [sudo rules](state/sudoers.md) ·
  [containers and compose](state/containers.md) ·
  [commands](state/commands.md)
- [Templating language](templating.md): `.Vars`, `.Host`, `secret`, `has`, per-host values in the state.
- [Secrets](secrets.md): plain and age-encrypted files, `nxgans secrets`, team workflow.
- [Adopting hand-made changes](adopt.md): `nxgans adopt`, for variables and lines added on the server by hand.
- [Windows hosts](windows.md): `os: windows`, winget, files and templates.
- [Terminal UI](tui.md): `nxgans tui`.

**Operating it safely**

- [Security model](security.md): what nxgans protects and what it cannot.
- [Security policy](../SECURITY.md): how to report a vulnerability.
- [Troubleshooting](troubleshooting.md): every known error, grouped by area.

**Developing nxgans**

- [Architecture](architecture.md): hexagonal layout, ports, how to add a module or a transport, tests.
- [Roadmap](../ROADMAP.md): what is done and what comes next.
- [Changelog](../CHANGELOG.md): what each version changed.
