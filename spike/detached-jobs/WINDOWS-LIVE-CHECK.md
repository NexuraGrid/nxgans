# Windows service mode: live check

T5 (the Windows launcher) was written without a Windows host. Its tests check the PowerShell scripts
(order, stdin, answers, syntax with pwsh) and run the lock and file logic with pwsh on Linux; what only
Windows has (Task Scheduler, DPAPI, ACLs) is checked here, on a real host, before the release.

Use a Windows 10/11 or Server 2016+ host with OpenSSH and an administrator key
([docs/windows.md](../../docs/windows.md#requirements)). Run everything from the operator's PC.

## Setup

```sh
# The runner binary for the host (the installer site does not have this dev version)
GOOS=windows GOARCH=amd64 go build -o /tmp/nxgans.exe ./cmd/nxgans
go build -o /tmp/nxgans ./cmd/nxgans
```

`inventory.yaml` (adjust address and user):

```yaml
hosts:
  - name: win1
    address: 10.0.2.9
    user: Administrator
    os: windows
```

`quick.state.yaml`, next to a `hello.tmpl` holding `hello from a detached job`:

```yaml
files:
  - path: C:\nxgans-check
    state: directory
templates:
  - path: C:\nxgans-check\hello.txt
    src: hello.tmpl
```

`slow.state.yaml` (a winget install takes minutes, long enough for the disconnect, cancel and time-limit
checks):

```yaml
packages:
  - name: Microsoft.VisualStudioCode
```

Shortcut used below: `N="/tmp/nxgans"`, `R="--runner-binary /tmp/nxgans.exe"`.

## Checks

Mark each one; write what you saw next to any that fails.

1. [ ] **Launch.** `$N apply --detach -i inventory.yaml -s quick.state.yaml $R`
   prints `win1: job <id> launched; follow it with: ...` and exits 0.
2. [ ] **It ran.** `$N jobs wait -i inventory.yaml --host win1` ends with `succeeded`;
   `C:\nxgans-check\hello.txt` exists on the host.
3. [ ] **It cleaned up.** On the host (PowerShell as administrator):
   - `Get-ScheduledTask -TaskPath \nxgans\` lists no `nxgans-job-<id>` (the runner deleted its task)
   - `Test-Path C:\ProgramData\nxgans\jobs\<id>\key.dpapi` and `...\job.age` are `False`
   - `Test-Path C:\ProgramData\nxgans\jobs\lock` is `False`
4. [ ] **Permissions.** `icacls C:\ProgramData\nxgans` shows only `NT AUTHORITY\SYSTEM` and
   `BUILTIN\Administrators` with `(OI)(CI)(F)`, no `(I)` (not inherited), and
   `(Get-Acl C:\ProgramData\nxgans).Owner` is Administrators, SYSTEM or your admin user.
5. [ ] **Logs and status.** `$N jobs logs -i inventory.yaml --host win1` prints what apply printed;
   `$N jobs list ...` shows the job; `$N jobs status ...` exits 0.
6. [ ] **Binary reused.** Launch quick again: it succeeds, and
   `(Get-Item C:\ProgramData\nxgans\bin\*\nxgans.exe).LastWriteTime` did not change (no second upload).
7. [ ] **winget as SYSTEM.** Launch slow and `jobs wait`. winget is installed per user (App Installer), so
   SYSTEM may not find it: if the job fails with winget not found, write down the exact error. Service mode
   then cannot manage `packages` on Windows yet (only files, templates, env_files and blocks), and checks
   8-11 need another slow job.
8. [ ] **Survives the disconnect.** Launch slow, then immediately cut this PC's network (or kill the
   ssh client). Reconnect later: `jobs wait` ends with `succeeded`.
9. [ ] **One job at a time.** While slow runs: `apply --detach` and a plain `apply` both say
   `win1: job <id> is running (nxgans jobs status)`.
10. [ ] **Cancel.** Launch slow, then `$N jobs cancel -i inventory.yaml --host win1`: within a few seconds it
   prints `failed (cancelled)` (the runner saw the `cancel` file), and check 3 holds again.
11. [ ] **Time limit.** Launch slow with `--timeout 1m` (it must take longer): the job ends as `timeout`.
12. [ ] **Not an administrator.** With a standard user in the inventory, `apply --detach` prints
    `win1: not launched: service mode on win1 needs an administrator: ...` and writes nothing.
13. [ ] **Unsafe folder.** On the host, move `C:\ProgramData\nxgans` aside and create it again plainly
    (`New-Item -ItemType Directory C:\ProgramData\nxgans`, which inherits ProgramData's permissions).
    `apply --detach` refuses with `... C:\ProgramData\nxgans inherits its permissions; an administrator should
    check it and delete it`. Delete it and put the original back.
14. [ ] **A plain apply still works** on the host with no job running (`$N apply -i inventory.yaml -s quick.state.yaml`).

## What the code assumes and only Windows can confirm

If a check fails, one of these is the likely cause:

- `[IO.Directory]::CreateDirectory(path, DirectorySecurity)` exists in Windows PowerShell 5.1
  (.NET Framework); it does not in PowerShell 7 (checks 1, 4).
- A directory an elevated administrator creates is owned by Administrators or by that user (check 4).
- `Get-ScheduledTask ... .State` reads `Running` while the runner runs and `Ready` after it ends;
  `Get-ScheduledTaskInfo .LastTaskResult` is 267011 (0x41303) before the first run (check 1).
- Deleting the task from inside its own running instance (`Unregister-ScheduledTask`, the runner's last
  step) does not stop it before that step ends (check 3).
- The runner, as SYSTEM, can open `key.dpapi` protected with `DataProtectionScope.LocalMachine` by the
  administrator's session (checks 1-2: otherwise the job ends `failed` with a DPAPI error in `jobs status`).
- winget is on SYSTEM's PATH and works in its context (check 7).
- Reading the log while the runner writes it works with `FileShare ReadWrite` (check 5 during check 8).
