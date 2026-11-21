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

Only `packages`, `files` and `templates`. Any other section is refused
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

## Not supported yet

Explicit ACL rules (`access`), local users and groups, and a few winget script hardening items. See the
[roadmap](../ROADMAP.md).
