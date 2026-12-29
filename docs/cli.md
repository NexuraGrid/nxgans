# CLI reference

```
nxgans <plan|apply> -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [--parallel <n>] [--detailed-exitcode] [-v]
nxgans apply --detach -i <inventory.yaml> -s <state.yaml> [--timeout <duration>] [--runner-binary <file>] [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [--parallel <n>]
nxgans run <command>... -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [--parallel <n>] [-v]
nxgans tui -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--ask-ssh-pass] [--ask-become-pass]
nxgans adopt -i <inventory.yaml> -s <state.yaml> [--host <name> | --group <name>] [--secrets <file>]... [--age-key <file>] [--secrets-out <file>] [--project <name> | --project-per-file] [--ask-ssh-pass] [--ask-become-pass]
nxgans jobs <list|status|wait|logs|cancel> -i <inventory.yaml> [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [<job-id>]
nxgans secrets <keygen|encrypt|decrypt|edit|rekey> ...
nxgans -V | -version | --version | version
nxgans init [<directory>]
nxgans validate -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>]
nxgans doctor -i <inventory.yaml> [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass]
```

Running `nxgans` with no arguments prints the usage.

## Build and install

```sh
curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh   # Linux, macOS
npm i -g https://nxgans.nexuragrid.com/download            # any platform with Node.js 18+
```

Run it again to update. To build from a checkout instead, see [Install nxgans](install.md).

To check which build you have, run `nxgans -V` (or `-version`, `--version`, or `version`):

```
nxgans v1.0.0-dev (commit e0a6ef5, 2026-11-20T10:00:00Z)
```

The version is the git tag you built from. `-dev` means the build has commits
after that tag, so it is not exactly that release; a build with no tag before it
shows just `dev`. The commit and date come from the git checkout you built from (`-dirty` means it
had uncommitted changes). Compare the commit with `git log -1 origin/main` to see
whether you are behind. Lowercase `-v` is not a version flag: it means verbose
on `plan` and `apply`.

## `init`, `validate` and `doctor`

```sh
nxgans init                      # or: nxgans init my-project
nxgans validate -i inventory.yaml -s state.yaml --secrets secrets.yaml
nxgans doctor   -i inventory.yaml
```

- `init` writes `inventory.yaml`, `state.yaml`, `templates/app.env.tmpl` and `secrets.yaml` (mode `0600`,
  added to `.gitignore`), all commented examples. A file that already exists is kept and reported.
- `validate` loads and renders the files for every host like `plan`, without connecting; checks that need the host happen in `plan`. Exit `0` valid,
  `1` invalid files, `2` usage error. A state that uses secrets needs `--secrets`.
- `doctor` logs in to every host, checking SSH, the host key and sudo (`become: true`), and prints a fix for
  each failure. It changes nothing. Exit `0` every host works, `1` a host failed, `2` usage or inventory error.

## Editor autocomplete (JSON Schema)

[`schema/`](../schema/) has a JSON Schema for the inventory and one for the state. Editors with the YAML
language server (the VS Code "YAML" extension, `yaml-language-server` in Neovim) complete fields and mark
mistakes while you type. `nxgans init` already adds the first line; add it to files you wrote yourself:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/NexuraGrid/nxgans/main/schema/state.schema.json
```

For the inventory, use `inventory.schema.json`. The editor only checks the shape; `nxgans validate` checks
the rest.

## `plan` and `apply`

| Command | Does |
|---------|------|
| `plan` | shows what would change on each host, without modifying anything |
| `apply` | applies the changes needed to reach the desired state |
| `run <command>...` | runs the named [manual commands](state/commands.md#manual-commands-nxgans-run) (`manual: true`) now, and nothing else |

| Flag | Meaning |
|------|---------|
| `-i <file>` | inventory file (**required**) |
| `-s <file>` | desired state file (**required**); `src`, `file` and `known_hosts` paths inside it are relative to it |
| `--secrets <file>` | secrets file: plain YAML (mode `0600`) or age-encrypted. Repeatable; later files override earlier ones |
| `--age-key <file>` | age private key for encrypted secrets (default: `$NXGANS_AGE_KEY_FILE`, then `~/.config/nxgans/age.key`) |
| `--host <name>` | run only against this inventory host |
| `--group <name>` | run only against the hosts of this inventory group (cannot be combined with `--host`) |
| `--ask-ssh-pass` | prompt once for an SSH login password used for every selected host; the key is still tried first ([password login](connection/password-login.md)) |
| `--ask-become-pass` | prompt once for the sudo password of hosts with `become: true` ([sudo](connection/sudo.md)) |
| `--detailed-exitcode` | `plan` only: exit `0` when nothing would change, `2` when changes are pending, `1` on any error ([exit codes](#plan---detailed-exitcode)) |
| `--parallel <n>` | run up to `n` hosts at once (default `1`: one after another, printed live). With `n` > 1 each host is printed whole when it finishes, in the order hosts finish, then `== summary` lists every host in inventory order. Passwords are still asked once, before any host runs |
| `-v` | print the shell commands and uploads of each change (not with `--detach`: the job prints on the host, in its log) |
| `--detach` | `apply` only: each host runs its apply as a job of its own, which finishes even if the connection or this PC goes away ([`apply --detach`](#apply---detach)) |
| `--timeout <duration>` | with `--detach`: the time limit of each job (default `2h`; `45m`, `3h`). When it runs out the job stops and its state is `timeout` |
| `--runner-binary <file>` | with `--detach`: the nxgans binary the hosts run their job with, instead of this one or the installer site's (offline use, another platform) |

Examples:

```sh
# The everyday cycle
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age -v
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age   # must print: no changes

# Only one host, sudo with password
nxgans apply -i inventory.yaml -s state.yaml --host web1 --ask-become-pass

# Only a group, secrets layered (later wins)
nxgans apply -i inventory.yaml -s state.yaml --group web \
  --secrets base.secrets.yaml.age --secrets prod.secrets.yaml.age

# Many hosts, 10 at a time
nxgans apply -i inventory.yaml -s state.yaml --parallel 10

# A one-off action declared with manual: true (restart, rebuild...)
nxgans run rebuild-shop -i inventory.yaml -s state.yaml --host web1

# A brand-new server whose key is not installed yet
nxgans apply -i inventory.yaml -s bootstrap.state.yaml --host new1 --ask-ssh-pass --ask-become-pass
```

> Write every argument out in full. A variable such as `$ARGS` is not split into words by zsh or fish, so
> nxgans would receive all of them as one argument (`flag provided but not defined: -i inventory.yaml ...`).

## `apply --detach`

`apply --detach` does the same checks as `apply` (it loads and renders the files, connects to each host and
checks sudo), then starts on each host a job that applies that host's state there, and exits. The job keeps
running to the end if the SSH connection drops or this PC turns off. Without `--detach`, every command works
exactly as before. The [service mode guide](service-mode.md) explains how jobs run, where they can run and how
secrets are kept on the host.

```sh
nxgans apply --detach -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --timeout 3h
```

It prints one line per host, as each one is launched:

```
web1: job 20261127T130000Z-3fa9c1 launched; follow it with: nxgans jobs status -i inventory.yaml --host web1 20261127T130000Z-3fa9c1
web2: not launched: service mode needs linger for deploy on web2: ask an administrator to run "loginctl enable-linger deploy"
```

Exit codes: `0` every host was launched, `1` a host could not be launched (the others still are), `2` usage
or file error. `--parallel <n>` launches up to `n` hosts at once.

- **Which hosts.** Linux hosts with systemd. A host with `user: root` or `become: true` runs its job as a
  transient system unit as root; the sudo password is used once, at launch, and never written anywhere. Any
  other host runs it as a user unit of its SSH user, which needs linger (`loginctl enable-linger <user>`, done
  by an administrator; nxgans never enables it). A host without systemd is refused before anything is
  written: plain `apply` still works there. Windows hosts run their job as a one-shot Scheduled Task as
  SYSTEM and need an administrator login ([Windows: service mode](windows.md#service-mode-apply---detach)).
- **Only one job per host.** While a host's job runs, `apply --detach`, a plain `apply`, `run` and an apply
  from `tui` all refuse that host with `<host>: job <id> is running (nxgans jobs status)`, so nothing races the
  job; the other hosts go on. `plan` only reads and is not refused.
- **The binary.** The job runs the same nxgans version. This PC sends it over the same SSH connection to
  `/var/lib/nxgans/bin/<version>/nxgans` (`~/.local/lib/nxgans/bin/...` for a user unit,
  `C:\ProgramData\nxgans\bin\<version>\nxgans.exe` on Windows) and reuses it while
  its SHA-256 matches; the host never needs internet for it. For a host of another platform (`linux/arm64`
  from an `amd64` PC), the binary is downloaded from the installer site (or `NXGANS_BASE_URL`) when the site
  publishes this same version, checked against its `SHA256SUMS`. Otherwise the host is refused with
  `no nxgans <version> binary for linux/arm64: pass --runner-binary`; `--runner-binary <file>` gives the binary
  (it is checked by running it with `-V` on the host).
- **Hooks.** The host's [hooks](inventory.md#hooks-and-notifiers) go with the job and fire from the host
  when it ends (also when it is cancelled, as a failure). A plain `apply` fires them from this PC.
- **Secrets.** What the job applies is sent encrypted with a key made for that job only. The key is kept in
  RAM on the host (`/run`) and deleted by the job when it starts; nothing secret stays on the host's disk
  except the files the state itself writes. On Windows the key is protected with DPAPI for that machine
  (`key.dpapi` in the job directory, which only SYSTEM and Administrators can open) and deleted the same way.

## `jobs`

`nxgans jobs` reads the jobs that `apply --detach` started. It connects to the selected hosts the way `plan`
does (same inventory, `--host`, `--group`, `--ask-ssh-pass` and `--ask-become-pass`; no state or secrets
file) and reads the job directories there, so it works from any PC that can reach the hosts, and again
after this PC was off.

```sh
nxgans jobs list   -i inventory.yaml --host web1
nxgans jobs status -i inventory.yaml --host web1 20261127T130000Z-3fa9c1
nxgans jobs wait   -i inventory.yaml --group web
nxgans jobs logs   -i inventory.yaml --host web1
nxgans jobs cancel -i inventory.yaml --host web1
```

Without a job ID, each command uses the host's latest job. A job ID belongs to one host, so it needs a single
host selected (`--host`, or an inventory with one host). The ID can go before or after the flags.

| Command | What it does |
|---------|--------------|
| `list` | The host's jobs, newest first: ID, state, started, finished (the host keeps its last 20) |
| `status` | One job's state, with its start and end and, once it ended, its counts |
| `wait` | Reads the job until it is no longer `running`, then prints its status. When the connection drops it reconnects (2 s, doubled up to 30 s) and gives up when the host stays unreachable for 15 minutes. A rejected SSH or sudo password stops it at once, so a wrong password never piles up failed logins |
| `logs` | The job's log: what `apply` printed for that host |
| `cancel` | Stops a running job: its unit is stopped, the runner ends the job as `failed (cancelled)` (or `succeeded`, when every resource had already gone through), cleans up, and `cancel` prints that status. On Windows `cancel` leaves a `cancel` file in the job directory that the runner watches for; a runner that has not stopped after 60 seconds has its task stopped by force, and the job then reads as `interrupted` |

```
== web1 (10.0.0.5)
  job 20261127T130000Z-3fa9c1: failed (cancelled)
  started 2026-11-27 13:00:00 +0000, finished 2026-11-27 13:04:10 +0000
  2 changed, 5 unchanged, 1 failed
```

A job's state is `running`, `succeeded`, `failed` (a resource failed, or it was cancelled), `timeout` (its
`--timeout` ran out) or `interrupted`: the job is marked running but its unit (its task, on Windows) is gone, so its runner stopped
without writing its end (the host rebooted, or the process was killed).

Exit codes: `0` the job succeeded (for `status`, also while it still runs; for `list`, `logs` and `cancel`,
the command did what it was asked), `1` the job failed, timed out or was interrupted, a host could not be
reached, or `cancel` found no running job, `2` usage error, an inventory that could not be loaded, or an
unknown job ID. With several hosts, the highest code wins.

## `adopt`

Manage variables and lines someone added on the servers by hand: `plan` reports them as
`? ... not managed (run nxgans adopt)`. adopt reads every selected server, asks per item (manage, only on the
servers that have it, ignore, skip), and after a summary and `[y/N]` writes the names to the state and the
values to a secrets file. It only reads the servers; the next `apply` does the rest. Needs an interactive
terminal. See [nxgans adopt](adopt.md).

```sh
nxgans adopt -i inventory.yaml -s state.yaml
nxgans adopt -i inventory.yaml -s shop-b.yaml --project shop-b --secrets prod.secrets.yaml.age
```

Same `-i`, `-s`, `--host`, `--group`, `--secrets`, `--age-key`, `--ask-ssh-pass` and `--ask-become-pass` as
`plan`, plus `--secrets-out <file>` (where the values go), `--project <name>` and `--project-per-file` (a
project level in the secret keys).

## `tui`

Optional terminal UI: pick hosts, review the plan and apply it. Same flags as `plan`/`apply` except `--host`,
`--group` and `-v` (you pick hosts inside the UI). Needs an interactive terminal. See [Terminal UI](tui.md).

```sh
nxgans tui -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass
```

Exits `1` if an apply failed or was interrupted, `0` otherwise.

## `secrets`

Manage age-encrypted secrets files. Full workflow in [Secrets](secrets.md).

| Command | Does |
|---------|------|
| `nxgans secrets keygen [-o <key file>]` | creates an age private key (default `~/.config/nxgans/age.key`, mode `0600`) and prints its public key (`age1...`) |
| `nxgans secrets encrypt (-r <age1...> \| -R <recipients file>)... -o <out.age> <plain.yaml>` | validates a plain secrets file and encrypts it for the recipients |
| `nxgans secrets decrypt [--age-key <key file>] <file.age>` | prints the decrypted file to stdout |
| `nxgans secrets edit [--age-key <key file>] [-r ... \| -R ...]... <file.age>` | decrypts into a private temp file, opens `$VISUAL`/`$EDITOR`, validates and re-encrypts if changed |
| `nxgans secrets rekey [--age-key <key file>] [-r ... \| -R ...]... <file.age>...` | re-encrypts files for the current recipients (after adding or removing a person) |

- `-r` takes one public key, `-R` a file with one public key per line; both are repeatable.
- `edit` and `rekey` default to the `.age-recipients` file next to each encrypted file.
- `rekey` stops at the first file it cannot rekey; the files before it are already rekeyed (each one is reported).

```sh
nxgans secrets keygen > .age-recipients
nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml
nxgans secrets decrypt prod.secrets.yaml.age
nxgans secrets edit prod.secrets.yaml.age
nxgans secrets rekey *.age
```

## Environment variables

| Variable | Used by | Meaning |
|----------|---------|---------|
| `NXGANS_SSH_PASS` | `plan`, `apply`, `run`, `tui`, `adopt`, `jobs` | SSH login password, instead of `--ask-ssh-pass` |
| `NXGANS_BECOME_PASS` | `plan`, `apply`, `run`, `tui`, `adopt`, `jobs` | sudo password, instead of `--ask-become-pass` |
| `NXGANS_AGE_KEY_FILE` | all | age private key, when `--age-key` is not given |
| `NXGANS_BASE_URL` | `apply --detach` | installer site runner binaries for other platforms are downloaded from (default `https://nxgans.nexuragrid.com`) |
| `VISUAL`, `EDITOR` | `secrets edit`, `tui` (`e`) | editor to open; run through `sh` (`EDITOR="code --wait"` works); falls back to `vi` |

`NXGANS_SSH_PASS` and `NXGANS_BECOME_PASS` are **not** passed to a `proxy_command` (for example
`cloudflared`). Keep them out of your shell history (for example, read them from a password manager in a
script).

## Exit codes

| Code | `plan` / `apply` / `run` | `adopt` | `tui` | `secrets` |
|------|--------------------------|---------|-----|-----------|
| `0` | success | written, nothing to adopt, all skipped, or answered `N` | no failed or interrupted apply | success |
| `1` | a host was unreachable or a resource failed | refused, a host could not be read, or input ended | an apply failed or was interrupted | the operation failed |
| `2` | usage error, or a file could not be loaded | usage error, a file could not be loaded, no terminal, or missing recipients | usage error | usage error |

### `plan --detailed-exitcode`

For pipelines and drift checks, `plan --detailed-exitcode` uses the Terraform convention instead:

| Code | Meaning |
|------|---------|
| `0` | no host has changes pending (notes such as `? ... not managed` are not changes) |
| `1` | any error: a host was unreachable, a resource failed, or a usage or file error |
| `2` | at least one host has changes pending, and nothing failed |

The flag is only for `plan`; with `apply` or `run` it is a usage error. Without it the codes above stay as they are.

```sh
nxgans plan -i inventory.yaml -s state.yaml --detailed-exitcode
case $? in 0) echo "in sync" ;; 2) echo "drift: changes pending" ;; *) echo "plan failed"; exit 1 ;; esac
```

## Output

See [How it works: reading the output](how-it-works.md#reading-the-output).
