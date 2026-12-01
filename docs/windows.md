# Windows hosts

A host with `os: windows` is managed over SSH (the Windows OpenSSH server) with PowerShell.

```yaml
hosts:
  - name: win1
    address: 10.0.2.9
    os: windows
    user: Usuario             # default: Administrator
    become: false             # become is not supported on Windows
```

## How it works

- Every command is sent as `powershell -NoProfile -NonInteractive -EncodedCommand <base64>`, so it works
  whether OpenSSH's default shell is `cmd` (the Windows default) or PowerShell, and neither shell interprets
  anything in it.
- The default shell is probed once per connection; under PowerShell, exit codes are preserved.
- Windows PowerShell 5.1 ships with every supported Windows (10, 11, Server 2016 and later).
- Commands longer than cmd's 8191-character limit are refused; contents travel over stdin.

## Requirements

| On the Windows host | How |
|---------------------|-----|
| OpenSSH Server installed and running | *Settings → Optional features → OpenSSH Server*, then `Start-Service sshd; Set-Service sshd -StartupType Automatic` |
| Firewall allows port 22 from your machine | the built-in rule only covers the Private profile |
| Your key authorized for an administrator | `C:\ProgramData\ssh\administrators_authorized_keys` with the right ACL |
| winget (App Installer), for `packages` | from the Microsoft Store |

For an administrator, the key goes in `administrators_authorized_keys`, not in the user's profile. Set its
ACL with SIDs, which work in any Windows language:

```powershell
icacls C:\ProgramData\ssh\administrators_authorized_keys /inheritance:r /grant "*S-1-5-32-544:F" /grant "*S-1-5-18:F"
```

Then trust the host key as for any server ([direct SSH](connection/direct.md)). A worked example testing
from WSL against its own Windows host is in the [handoff](handoff.md#testing-windows-from-wsl-against-the-same-pc).

## What the state can contain

Only `packages`, `files`, `templates`, `env_files` and `blocks`. Any other section is refused
(`users is not supported on windows hosts yet`), and so is `manager: flatpak`. Use a **separate state file**
for Windows hosts, and select them with `--group` or `--host`:

```sh
nxgans apply -i inventory.yaml -s windows.state.yaml --group windows
```

## Packages (winget)

```yaml
packages:
  - name: Git.Git                 # winget package ID
  - name: Microsoft.PowerShell
    version: 7.4.6.0              # exact version; a different installed version is reinstalled with --force
  - name: Mozilla.Firefox
    state: absent                 # uninstall
```

- Everything runs with `--silent --accept-package-agreements --accept-source-agreements --disable-interactivity`.
- Before an install, `plan` fails when winget reports that no source has the ID
  (`no winget source has this package ID`); any other lookup error lets the install go ahead.
- Find IDs with `winget search <name>` on the host.

## Files

```yaml
files:
  - path: C:\app\data
    state: directory              # created with its missing parents
    owner: BUILTIN\Administrators
  - path: C:\app\config.ini       # must exist
    owner: DESKTOP\Usuario
```

- Fields: `path`, `owner`, `state` (`present` or `directory`). `mode` and `group` are refused: permissions
  are inherited from the parent folder.
- `path` is an absolute path with a drive letter (`/` is read as `\`). Relative and UNC paths, `..` and a
  bare drive root are refused. Two entries that differ only in letter case are duplicates.
- `owner` is an account (`Usuario`, `DESKTOP\Usuario`, `Administradores`, `BUILTIN\Administrators`),
  compared **by SID**, so any spelling of the same account matches. Set with `icacls /setowner`.
- A path that is, or is below, a symbolic link or junction is refused, and so is a name that ends with a dot
  or a space (Windows drops them).
- Paths and account names reach PowerShell base64-encoded, so any character (quotes included) is literal.
- Unlike on Linux, parent folders are not checked for write access by other users yet.

## Templates

```yaml
templates:
  - path: C:\app\data\app.ini
    src: app.ini.tmpl
    vars: {port: "8080"}
    owner: BUILTIN\Administrators
```

- Fields: `path`, `src`, `vars`, `owner`, with the same path, owner and link rules as `files`. `mode` and
  `group` are refused.
- The rendered bytes are written **as they are**: no BOM, no line-ending change. Put `\r\n` in the template if
  the program needs it.
- Sent over stdin to a temporary file next to the target that then replaces it; an existing file keeps its
  permissions and gets `owner` again.
- The folder must exist, or be created by a `files` entry with `state: directory` in the same state (`plan`
  shows `(after its directory is created)`).

## Editing existing files (`env_files`, `blocks`)

```yaml
env_files:
  - path: C:\inetpub\orbis\api\.env
    set:
      MAIL_HOST: smtp.example.com
      DB_PASSWORD: '{{ secret "orbis.db_password" }}'
blocks:
  - path: C:\inetpub\orbis\.htaccess
    name: security
    position: top
    content: |
      Options -Indexes
```

They work as on Linux ([editing existing files](state/edits.md)): only the listed variables, or the lines
between the block's markers, change, and `plan` prints the same lines (`add MAIL_HOST`, `update block
security`). On Windows:

- `path` follows the same rules as `files` (absolute, drive letter, no symbolic link or junction in it or its
  parents). Two entries that differ only in letter case are duplicates, and a path in `files` or `templates`
  cannot be edited too.
- The file must exist and be a file (`does not exist (env_files only edits an existing file; create it with
  templates)`).
- UTF-8 files are edited, with or without a BOM (the BOM is kept). A UTF-16 file is refused (`is UTF-16; only
  UTF-8 files can be edited (save it as UTF-8 first)`).
- A line appended with `>>` in Windows PowerShell 5.1 is written in UTF-16, which leaves NUL bytes in a UTF-8 file
  and breaks it for the app. Those lines at the end are repaired back to UTF-8, and `plan` says so: `add D, repair
  lines written as UTF-16 (1 line)`. The file is repaired even when nothing else in it changes. Anything less
  certain (NUL bytes in the middle, a character beyond Latin-1 in those lines) is refused: `has NUL bytes that
  nxgans cannot repair (it repairs only lines added at the end in UTF-16, as PowerShell 5.1 ">>" writes them); fix
  the file by hand`. On the server, add lines with `Add-Content`, or better, in the state.
- Line endings are kept: in a CRLF file the changed and new lines get CRLF, an LF file stays LF. A file with both
  (for example a line added on the server with `echo ... >> .env`) is written with the line ending most of its
  lines have (CRLF when there are as many of each), and `plan` says so: `add MAIL_HOST, normalize line endings
  to LF (1 CRLF line)`. Nothing else in the file changes. When the state changes nothing, the file is left as is.
- The new content goes over stdin to a temporary file next to it, which replaces the file, so it keeps its
  permissions, and the owner it had is set back. If someone changed the file after `plan` read it, the write
  fails with `<path> changed after plan read it; run apply again`.

A complete project with five modules, `include` and per-server values is
[example 9 of the cookbook](examples.md#9-a-windows-server-with-a-modular-project-include-env-and-htaccess).

## Complete example

```yaml
# inventory.yaml
defaults:
  key: ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
groups:
  windows: {}
hosts:
  - {name: win1, address: 10.0.2.9, os: windows, user: Usuario, groups: [windows]}
```

```yaml
# windows.state.yaml
packages:
  - name: Git.Git
files:
  - path: C:\app\data
    state: directory
    owner: BUILTIN\Administrators
templates:
  - path: C:\app\data\app.ini
    src: templates/app.ini.tmpl
    vars: {port: "8080"}
```

## Service mode (`apply --detach`)

`apply --detach` works on Windows hosts as on Linux ([`apply --detach`](cli.md#apply---detach)): each host
runs its apply as a job that finishes even if the SSH connection drops or your PC turns off, and
[`nxgans jobs`](cli.md#jobs) reads, waits for and cancels it.

```sh
nxgans apply --detach -i inventory.yaml -s windows.state.yaml --host win1 --timeout 1h
nxgans jobs wait -i inventory.yaml --host win1
```

| What | On Windows |
|------|------------|
| Who may launch | An administrator login with an elevated session (the default for OpenSSH logins of administrators). Otherwise: `service mode on win1 needs an administrator: WIN1\deploy is not one (or its session is not elevated)` |
| The job | A one-shot Scheduled Task `\nxgans\nxgans-job-<id>`, running `nxgans.exe runner <job-dir>` as SYSTEM under the Task Scheduler service, outside the SSH session. Its execution time limit is `--timeout` plus 2 minutes; the runner's own limit fires first. The runner deletes its task when it ends; the tasks of jobs stopped by force are deleted at the next launch |
| Where | `C:\ProgramData\nxgans\jobs\<id>\` (status, log, report) and `C:\ProgramData\nxgans\bin\<version>\nxgans.exe` |
| The key | Protected with DPAPI for that machine (`key.dpapi` in the job directory) and deleted by the runner before it does anything else |
| Cancel | `nxgans jobs cancel` leaves a `cancel` file in the job directory; the runner ends the job as `failed (cancelled)` and cleans up. If it has not stopped after 60 seconds its task is stopped by force (the job then reads as `interrupted`) |
| One job per host | The same lock as on Linux (`C:\ProgramData\nxgans\jobs\lock`): while a job runs, `apply`, `run` and `apply --detach` refuse the host |

**Why an administrator, and why `C:\ProgramData\nxgans` is checked.** The job runs as SYSTEM, so whoever
can write the binary or the job files could run anything as SYSTEM. By default every user may create
folders in `C:\ProgramData`; nxgans therefore creates `C:\ProgramData\nxgans` with permissions for SYSTEM and
Administrators only (not inherited), and refuses a host where that folder already exists with another
owner, inherited or wider permissions, or as a link:

```
win1: not launched: service mode is not supported on win1: C:\ProgramData\nxgans is not safe for jobs that run as SYSTEM: C:\ProgramData\nxgans inherits its permissions; an administrator should check it and delete it
```

A login that is not an administrator cannot read `C:\ProgramData\nxgans`; its plain `apply` does not see
a running job there.

**`packages` in a job.** SYSTEM does not get the `winget` command App Installer gives each user, so a job
uses the newest App Installer's `winget.exe` under `C:\Program Files\WindowsApps` (only Microsoft's, in a
folder only TrustedInstaller writes in). A job installs packages **for the whole machine**
(`--scope machine`): a per-user installer run by SYSTEM would land in SYSTEM's own profile, where no user
sees it. A package with no machine-wide installer fails in a job; install it with a plain `apply`, which
runs as your login.

## Not supported yet

Explicit ACL rules (`access`), local users and groups, and a few winget script hardening items. See the
[roadmap](../ROADMAP.md).
