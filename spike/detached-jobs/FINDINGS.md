# Spike: detached jobs survive an SSH drop

Question: can a job launched over SSH keep running on the target after the operator's SSH
session dies abruptly (client killed with SIGKILL), and finish on its own?

Each run launched harmless jobs that only append one timestamp per second for 60 s, killed the
local ssh client 12–15 s in, reconnected 80 s later, read the results and cleaned up.
Every variant includes a control that was expected to die.

## Results (2026-11-26)

| Host | Variant | Ticks | Finished |
|------|---------|-------|----------|
| myserver (Arch, systemd 262, via cloudflared) | A `setsid nohup` | 60/60 | yes |
| | B `systemd-run --user --collect` | 60/60 | yes |
| | C plain `&` (control) | 60/60 | yes |
| Windows 11 host (OpenSSH, PowerShell 5.1) | W1 one-shot Scheduled Task as SYSTEM | 60/60 | yes |
| | W2 `Start-Process` (control) | 60/60 | yes |
| | W3 WMI `Win32_Process.Create` | 60/60 | yes |

Cleanup verified on both hosts: no spike processes, units, tasks or directories left, and no
launcher session left behind (the remote session did close).

### Disposable lab: Fedora 43, systemd 258, `KillUserProcesses=yes` (`container.sh`)

No `--privileged`: private cgroup namespace, only the container's own cgroup remounted
read-write. All three SSH clients killed at 12 s; container removed afterwards.

| Variant | Runs as | Ticks | Finished | Signal |
|---------|---------|-------|----------|--------|
| R `sudo systemd-run` (system unit; sudo password used once at launch) | root | 60/60 | yes | — |
| L `systemd-run --user`, linger on | lingered | 60/60 | yes | — |
| P `systemd-run --user`, no linger | plain | 22/60 | **killed** | TERM ~10 s after the drop (user manager stop delay) |
| N `setsid nohup` (control) | plain | 12/60 | **killed** | TERM at the drop |

These controls died, so this lab does discriminate: it proves both supported mechanisms.

## What this means

- The controls surviving is the key finding: on these two hosts **nothing kills session
  children**, so these results prove the hosts, not the mechanisms.
- Linux: myserver has `KillUserProcesses=no` (Arch's build default). On a host with
  `KillUserProcesses=yes`, or once systemd stops `user@.service` (no linger), A, B and C can
  die. Only a **system** transient unit (`sudo systemd-run --collect`) is independent of the
  login session. Not tested yet: it needs the sudo password.
- Windows: this OpenSSH build does not kill session children, but that depends on the
  OpenSSH version. A Scheduled Task runs under the Task Scheduler service, outside the SSH
  session entirely, and has a built-in execution time limit.

## Recommendation

- Linux, state that needs root (the usual case): `systemd-run --collect -p RuntimeMaxSec=…` as
  a system unit via `become`; the sudo password is used once, at launch, and never stored.
- Linux, rootless (only that user's things, e.g. rootless Podman): `systemd-run --user`, and
  only when the user has linger. Without linger nxgans refuses with a clear message; it never
  enables linger itself.
- `setsid nohup` is not a fallback: it dies on hosts with `KillUserProcesses=yes`.
- Windows: one-shot Scheduled Task, deleted when the job ends.

## Notification (design input)

A powered-off PC cannot receive anything, so the design has two channels:

- **Pull**: `nxgans jobs status|wait|logs` reconnects over SSH and reads the job state the
  target wrote to disk. When the PC comes back, it finds out.
- **Push (hooks)**: the target fires a webhook or an ntfy/Slack notification when the job
  finishes or fails. It reaches a phone even while the PC is off.

## Still open

1. ~~`sudo systemd-run`~~ and ~~`KillUserProcesses=yes`~~: covered by the lab above.
2. Hosts without systemd (Alpine/OpenRC, BusyBox): no supported mechanism yet; service mode
   would be refused there.
3. A true power cut (no TCP FIN): only changes how long sshd takes to notice; jobs are
   expected to behave the same.
