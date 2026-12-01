# Service mode: applies that finish on their own

`nxgans apply --detach` hands each host's apply to the host itself. Once launched, the job runs to the end
there: it does not care if the SSH connection drops, your PC goes to sleep or the power goes out at your
desk. You read the result later with `nxgans jobs`, or a [hook](inventory.md#hooks-and-notifiers) tells you.

## Quick path

```sh
# 1. Launch: one job per host, then nxgans exits
nxgans apply --detach -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age

# 2. Follow it (now, or tomorrow from another session)
nxgans jobs wait -i inventory.yaml --host web1

# 3. Read what it did
nxgans jobs logs -i inventory.yaml --host web1
```

`apply --detach` prints one line per host, `web1: job 20261127T130000Z-3fa9c1 launched; follow it with: ...`,
and `jobs wait` ends with the job's state: `succeeded`, `failed`, `timeout` or `interrupted`. Every flag and
exit code is in the [CLI reference](cli.md#apply---detach).

A complete project, with notifications per group, a rootless host, a Windows host, cancel, timeout and CI,
is [cookbook example 17](examples.md#17-long-deploys-that-finish-on-their-own-with-notifications)
([`examples/service-mode/`](../examples/service-mode/)).

## When to use it

| Use `--detach` when... | Keep plain `apply` when... |
|------------------------|----------------------------|
| the apply is long (image pulls, builds, package upgrades) | it takes seconds and you want the output now |
| the connection is unreliable (Wi-Fi, VPN, a tunnel) | you are watching it run |
| you want to close the laptop and get a message at the end | the host cannot run jobs (see [unsupported hosts](#unsupported-hosts)) |

Both do exactly the same changes: the job runs the same engine, with the same resources, on the host.

## How a job runs

1. **Checks first, on your PC.** `apply --detach` loads and renders everything and connects like `apply`.
   It refuses a host before writing anything there when the host cannot run jobs, or already runs one.
2. **Upload.** Your PC sends the host a sealed bundle (what `apply` would do there, secrets included) and a
   runner binary of your nxgans version. The binary is checked by SHA-256 and reused while it matches, so the
   host never needs internet for it.
3. **Start.** The job starts as a system service that is not tied to your SSH session, then nxgans exits.
4. **Run and end.** The job applies, writes its status and log, fires its hooks, deletes its bundle and key,
   and removes itself. The files the state manages stay: they are the desired state.

Only one job runs per host. While it runs, `apply --detach`, a plain `apply`, `run` and `tui` refuse that
host with `<host>: job <id> is running (nxgans jobs status)`.

## Where it runs

| Host | The job is... | Needs |
|------|---------------|-------|
| Linux, `user: root` or `become: true` | a transient system unit (`systemd-run`) | systemd, `flock` (util-linux); the sudo password is used once, at launch |
| Linux, rootless (`become: false`, a non-root user) | a transient **user** unit | systemd and **linger** for that user; the job can only change what that user can |
| Windows (`os: windows`) | a one-shot Scheduled Task run as SYSTEM | an elevated administrator login; see [Windows: service mode](windows.md#service-mode-apply---detach) |

Without linger, a user unit would be killed about 10 seconds after your last session ends, so nxgans refuses
the host instead: `service mode needs linger for deploy on web1: ask an administrator to run "loginctl
enable-linger deploy"`. nxgans never turns linger on by itself.

Each job has a time limit, `--timeout` (default `2h`). When it runs out the job is stopped and its state
is `timeout`.

## Following a job: pull and push

A PC that is off cannot receive anything. So there are two ways to learn how a job ended:

| Channel | How | When it reaches you |
|---------|-----|---------------------|
| **Pull** | `nxgans jobs list\|status\|wait\|logs` connects and reads the job's files on the host | whenever you ask, also days later (the host keeps its last 20 jobs) |
| **Push** | [hooks](inventory.md#hooks-and-notifiers): a webhook, ntfy, Slack or a command, fired by the host when the job ends | right away, even while your PC is off |

`jobs wait` survives your own connection problems: when the network drops it notices within about a
minute (SSH keepalives every 15 s, given up after 45 s without an answer), reconnects with backoff, and
gives up only after 15 minutes without reaching the host. A rejected SSH or sudo password stops it at once.

**The one limit of push:** a job that ends `interrupted` (the host rebooted or lost power mid-job, so its
runner was killed) cannot fire its hooks. `nxgans jobs` shows it the next time you look. Since `apply` is
idempotent, launching again finishes the work.

To stop a running job: `nxgans jobs cancel -i inventory.yaml --host web1`. The job ends as
`failed (cancelled)`, cleans up and fires its `failure` hooks.

## Secrets at rest

SSH already encrypts the transfer; service mode also protects the copy that waits on the host.

| What | Protection |
|------|------------|
| The bundle (resources, rendered files, secrets) | encrypted with [age](https://age-encryption.org) to a key made for that job only |
| The job key, Linux | written only to RAM (`/run/nxgans/jobs/<id>.key`, a tmpfs, `0600`); the runner reads it and deletes it before anything else |
| The job key, Windows | protected with DPAPI for that machine, then deleted the same way |
| Job status, log, report and hook payloads | never hold secrets, as `apply -v` never prints them |
| After the job | the bundle and key are deleted whatever the outcome; after a power loss the key is gone with the RAM, and the next launch deletes the leftover bundle |

The job directories are root's only: `/var/lib/nxgans/jobs/<id>/` (`0700`, files `0600`), or
`~/.local/state/nxgans/jobs/<id>/` for a rootless job. The details are in the
[security model](security.md#service-mode-apply---detach).

## What it never changes on the system

- Nothing is installed or enabled at boot: jobs are transient units and one-shot tasks that remove
  themselves.
- No system setting changes: not `logind`, `sshd`, polkit, linger, the Task Scheduler's settings, or
  PowerShell's execution policy outside the job's own process.
- nxgans writes only under its own folders: `/var/lib/nxgans`, `/run/nxgans` (`~/.local/...` and
  `/run/user/<uid>/nxgans` rootless) and `C:\ProgramData\nxgans`.
- A job takes no one else's lock. A package manager that is busy makes it wait or fail exactly as `apply`
  would.

## Unsupported hosts

A host that cannot run jobs is refused before anything is written, and plain `apply` still works there.
There is no fallback to `nohup`, `screen` or `tmux`: they die on hosts with `KillUserProcesses=yes`.

| Message | Why |
|---------|-----|
| `service mode is not supported on web1: no systemd` | Alpine/OpenRC, BusyBox, containers without systemd |
| `service mode is not supported on web1: no flock (util-linux)` | the job lock needs `flock` |
| `service mode is not supported on win1: no ScheduledTasks module ...` | Windows older than 8 / Server 2012 |
| `web1: not launched: no nxgans <version> binary for linux/arm64: pass --runner-binary` | no binary of your version for that platform: build one and pass it |

More messages and their fixes are in [Troubleshooting](troubleshooting.md#service-mode-apply---detach).
