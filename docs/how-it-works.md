# How nxgans works

nxgans is declarative configuration management for servers, inspired by Ansible and written in Go. You
describe **what must exist** on your servers in YAML; nxgans connects over SSH, compares that with what is
really there, and changes **only what differs**.

## The two files

| File | Answers | Contains |
|------|---------|----------|
| **Inventory** (`inventory.yaml`) | *Where* and *how*? | hosts, SSH user, key, proxy or bastion, sudo, OS, container runtime, variables, groups |
| **State** (`state.yaml`) | *What*? | packages, users, groups, files, templates, edits of existing files, git repos, sudo rules, containers, compose stacks, commands |

Optional extras next to them:

| File | Contains |
|------|----------|
| `templates/*.tmpl` | files rendered per host with variables and secrets (`.env`, nginx configs, ...) |
| `*.secrets.yaml.age` | encrypted secrets (passwords, tokens, deploy keys), safe to commit |
| `.age-recipients` | public keys of everyone allowed to decrypt the secrets |
| `stacks/<name>/compose.yaml` | compose files for the `compose` section |

A typical project folder (keep it outside the nxgans repository):

```
my-infra/
├── inventory.yaml
├── state.yaml
├── templates/
│   └── app.env.tmpl
├── stacks/
│   └── shop/compose.yaml
├── .age-recipients
└── prod.secrets.yaml.age
```

## Agentless

nxgans runs **on your machine**. Nothing is installed on the server (only `apply --detach` copies the nxgans
binary there, see [service mode](service-mode.md)): it only needs an SSH server (OpenSSH on
Linux, the Windows OpenSSH server on Windows) and the usual system tools (`sh`, `sudo`, `useradd`, the package
manager, `git`, `docker`...).

- On Linux every command is sent as a base64 payload run by POSIX `sh`, so the login shell does not matter
  (bash, zsh, fish, csh).
- On Windows every command is sent as `powershell -NoProfile -NonInteractive -EncodedCommand <base64>`.
- File contents travel over **stdin**, never on a command line, and are written to a temporary file next to
  the target and then renamed over it (atomic write).

## A run, step by step

```mermaid
flowchart LR
  A[Load inventory] --> B[Load secrets]
  B --> C[Check state file]
  C --> D[Select hosts<br/>--host / --group]
  D --> E[Render every host's<br/>resources and templates]
  E --> F{For each host}
  F --> G[Connect over SSH<br/>proxy / jump / key / password]
  G --> H[Check sudo password once]
  H --> I[Plan or apply<br/>resource by resource]
  I --> F
```

1. **Load the inventory.** Unknown fields are rejected, so typos fail loudly. Defaults, groups and host values
   are merged ([inventory reference](inventory.md)).
2. **Load the secrets** from every `--secrets` file (later files win). Encrypted files are decrypted in memory.
3. **Check the state file** for everything that does not depend on a host: syntax, unknown fields,
   duplicates, referenced files.
4. **Select hosts:** all of them, one (`--host`) or one group (`--group`).
5. **Render** the state and all templates for **every selected host before connecting to any of them**. A
   variable or secret missing on one host stops the whole run with nothing touched.
6. **For each host** (one after another, or up to `n` at once with `--parallel <n>`): connect, verify the host key, check the sudo password once (when
   `become` and a password are used), then plan or apply. A host that cannot be reached is reported and the
   run continues with the next host.

## plan and apply

| Command | Does |
|---------|------|
| `nxgans plan` | Inspects each resource on the host and lists the changes it **would** make. Changes nothing. |
| `nxgans apply` | Plans each resource **right before** applying it, then runs its changes. |

Because `apply` plans each resource right before applying it, it sees the effect of earlier resources (a
group created earlier in the same run). `plan` cannot, so it may list a change that `apply` then finds
already done (for example a membership already added by `useradd -G`).

A failing resource is reported and the run continues with the next resource.

**Idempotency:** running `apply` twice is safe. The second run, and any `plan` after it, prints
`<host>: no changes`. That is your proof that the server matches the state.

> Golden rule: always run `plan` first and read it. `apply` only does what `plan` shows.

### Speed over slow links

Every command costs at least one round trip to the server, which adds up behind a proxy, a bastion or a distant
network. nxgans joins the commands that only read:

| Read together | `plan` | `apply` |
|---------------|--------|---------|
| System `packages` | yes | yes, and read again after any change |
| `files`, `templates`, `env_files`, `blocks`, `users`, `groups`, `containers` | yes | no: each one is checked right before it is changed |
| Everything else, and Windows hosts | no | no |

Measured over SSH with 50 ms of added delay, on hosts with nothing to change:

| `plan` with | v1.6.0 | v1.7.0 |
|-------------|-----------------|-----|
| 30 packages | 7.4 s | 0.9 s |
| 30 files and 30 templates | 20.9 s | 1.6 s |

`apply` also installs consecutive packages with one command on apt, dnf and pacman
([details](state/packages.md#one-command-for-several-installs)).

Nothing to configure. The result of the reads is the same as reading one by one: the parent directories of a file are still
checked before the file is read, and a host where the joined command does not work is read one command at a time.
With many hosts, `--parallel` also runs several of them at once.

## Resource order

Resources always run in this order, whatever order you write them in, so each one can rely on the previous
ones:

| # | Resources | Why here |
|---|-----------|----------|
| 1 | `packages` (system) | installing a package may create users and groups, or install git, curl, docker, flatpak |
| 2 | `packages` with `manager: flatpak` | `flatpak` itself may be a system package |
| 3 | `appimages` | `curl` or `wget` may be a system package |
| 4 | `groups` to create | users may join them |
| 5 | `users` | |
| 6 | group memberships (`members`, `not_members`) | the users exist now |
| 7 | repo deploy keys | git needs the key before it can clone |
| 8 | `repos` | the owner exists; files and templates may write into the working tree |
| 9 | `files` | directories that templates write into |
| 10 | `templates` | |
| 11 | `env_files` and `blocks` | edit files the repos and templates above may have written |
| 12 | `sudoers` | |
| 13 | `containers` | can mount files and templates written above |
| 14 | `compose` | a stack built from a repo runs after the repo is updated |
| 15 | `commands` | can react to any resource above (`on_change`) |
| 16 | `groups` to remove (`state: absent`) | after the users that referenced them |

## Reading the output

```
== web1 (10.0.0.5)
  ~ package[nginx]: install package
  ~ user[deploy]: create user
  ~ template[/srv/app/app.env]: create from template templates/app.env.tmpl (412 bytes)
  ! file[/var/www/app]: refusing: parent directory /var/www is writable by ...
web1: 3 change(s) pending, 1 resource(s) failed
```

| Line | Means |
|------|-------|
| `== <name> (<address>)` | connected to that host (proxy, key, host key and sudo all worked) |
| `  ~ <resource>: <summary>` | a change (pending in `plan`, applied in `apply`) |
| `  ! <resource>: <error>` | that resource failed; the others still ran |
| `  ? <resource>: <note>` | worth knowing, not a change and not counted: variables or lines of an edited file that the state does not manage ([`ignore`](state/edits.md#variables-and-lines-the-state-does-not-manage)) |
| `  ! connection failed: <error>` | the host could not be reached; nothing ran on it |
| `<host>: no changes` | the host matches the state |
| `<host>: N change(s) pending` / `applied` | summary of the host |

With `-v`, every change also lists its shell commands (`$ ...`) and uploads (`upload <path> (<n> bytes, mode 0640)`).
Rendered contents and secrets are **never** printed: templates are compared by SHA-256.

Resource names in the output:

| Name | Section |
|------|---------|
| `package[<name>]` | `packages` (system and winget) |
| `flatpak[<id>]` | `packages` with `manager: flatpak` |
| `appimage[<name>]` | `appimages` |
| `group[<name>]`, `membership[<group>]` | `groups` |
| `user[<name>]` | `users` |
| `repo-key[<path>]` | deploy keys of `repos` |
| `repo[<path>]` | `repos` |
| `file[<path>]` | `files` |
| `template[<path>]` | `templates` |
| `env-file[<path>]` | `env_files` |
| `block[<path>#<name>]` | `blocks` |
| `sudoers[<name>]` | `sudoers` |
| `container[<name>]` | `containers` |
| `compose[<name>]` | `compose` |
| `command[<name>]` | `commands` |

## Exit codes

| Code | Means |
|------|-------|
| `0` | success (plan computed, or everything applied) |
| `1` | a host could not be reached or a resource failed |
| `2` | usage error or a file could not be loaded (inventory, state, secrets, template) |

`plan --detailed-exitcode` uses other codes: see the [CLI reference](cli.md#plan---detailed-exitcode).

## What nxgans writes on the server

| Path | What | Mode |
|------|------|------|
| your `files` / `templates` paths | what you declared | as declared (`templates` default `0600`) |
| `/etc/nxgans/containers/<name>.env` | env values of a container | `0600` |
| `/opt/nxgans/compose/<name>/compose.yaml`, `.env`, `.nxgans-spec` | a compose stack | `.env` `0600` |
| `/etc/nxgans/repos/<id>/deploy_key` | the deploy key of a private repo | `0600`, owned by the repo `owner` |
| `/etc/sudoers.d/nxgans-<name>` | a sudo rule, validated with `visudo` | `0440` |
| `/opt/appimages/<name>.AppImage` | an AppImage | `0755` |
| `<repo>/.git/info/exclude` | a `# BEGIN nxgans templates` block | |

`apply --detach` also writes these on Linux (Windows uses `C:\ProgramData\nxgans`, see
[Windows hosts](windows.md#service-mode-apply---detach)):

| Path (root job) | Path (rootless job) | What |
|-----------------|---------------------|------|
| `/var/lib/nxgans/jobs/<id>/` | `~/.local/state/nxgans/jobs/<id>/` | status, log and report of the last 20 jobs; the encrypted bundle until the job ends |
| `/run/nxgans/jobs/<id>.key` | `/run/user/<uid>/nxgans/jobs/<id>.key` | the job key, in RAM, deleted when the job starts |
| `/var/lib/nxgans/bin/<version>/nxgans` | `~/.local/lib/nxgans/bin/<version>/nxgans` | the binary that runs the job |

## Next

- Connect to your server: [connection overview](connection/README.md).
- Describe the hosts: [inventory reference](inventory.md).
- Describe what must exist: [state reference](state/README.md).
