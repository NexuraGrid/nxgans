# Handoff (2026-11-17, second session)

Where the work stands, what is waiting, and how to test Windows support from a WSL machine against its own
Windows host. This replaces the handoff on the `docs/handoff-2026-11-17` branch.

## Merged into main

| PR | What |
|----|------|
| #33 | Stray empty file removed; a Unix-only test moved, so `GOOS=windows go vet ./...` passes |
| #34 | `flatpak info` errors other than "not installed" fail the plan instead of planning an install |
| #31 | Windows hosts: `os: windows`, PowerShell transport, per-OS state. Fixed after a real-host test: with OpenSSH's default shell set to PowerShell, every non-zero exit code became 1 (`powershell -c` does that, 5.1 and pwsh 7 alike); the transport now probes the default shell once (`echo %OS%`) and appends `; exit $LASTEXITCODE` under PowerShell |
| #32 | `packages` on Windows through winget |

## Waiting

| Branch | PR | Status |
|--------|----|--------|
| `feat/windows-files` | #35 | `files` and `templates` on Windows (owner by SID, inherited permissions, link guards). Tested on a real host with both default shells; independent verifier PASS after one blocker fix. Ready to merge. Feature document: `odd/tasks/nxgans-windows-files.md`. |

## Next

1. **winget scripts hardening** (small): they still quote values as `'...'` (`psq`), which PowerShell also ends at
   U+2018-U+201B, and an unexpected error reaches stderr as CLIXML. Move them to the base64 values (`psv` in
   `internal/modules/winfile.go`) and plain-text errors, like the files/templates scripts.
2. Explicit ACL rules (`access`) for Windows `files` and `templates`.
3. Local `users` and `groups` on Windows.
4. Open decisions from the previous handoff: wget redirects (recommended: document as a known limit) and a
   separate jump-host password.

## Testing Windows from WSL against the same PC

WSL2 reaches its Windows host at the default gateway (`ip route`, here `172.23.112.1`). One-time setup, already
done on the development PC:

- **Firewall**: the built-in `OpenSSH-Server-In-TCP` rule only covers the Private profile, and the WSL and
  Ethernet interfaces are Public. A rule scoped to the WSL subnet is enough (not every public network):
  ```powershell
  New-NetFirewallRule -Name sshd-wsl -DisplayName "OpenSSH from WSL" -Direction Inbound -Protocol TCP -LocalPort 22 -RemoteAddress 172.16.0.0/12 -Action Allow -Profile Any
  ```
- **Key login** for an administrator: the WSL public key goes in `C:\ProgramData\ssh\administrators_authorized_keys`.
  On a Spanish Windows the group is "Administradores", so set the ACL with SIDs:
  ```powershell
  icacls C:\ProgramData\ssh\administrators_authorized_keys /inheritance:r /grant "*S-1-5-32-544:F" /grant "*S-1-5-18:F"
  ```
- **Elevated commands from WSL** (the user accepts the UAC prompt): write a `.ps1` under the Windows user's temp
  folder and run
  `powershell.exe -NoProfile -Command "Start-Process powershell -Verb RunAs -Wait -ArgumentList '-NoProfile','-ExecutionPolicy','Bypass','-File','<windows path>'"`.
- **Switching the default shell** (elevated) to test both; remove the value to go back to cmd:
  ```powershell
  New-ItemProperty -Path HKLM:\SOFTWARE\OpenSSH -Name DefaultShell -Value C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe -PropertyType String -Force
  Remove-ItemProperty -Path HKLM:\SOFTWARE\OpenSSH -Name DefaultShell
  ```
  Quick check: `ssh <user>@<ip> 'cmd /c exit 4'` exits 4 under cmd and 1 under PowerShell.

Inventory used for the tests:

```yaml
defaults:
  key: ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
hosts:
  - name: win1
    address: 172.23.112.1
    os: windows
    user: Usuario
```

For package tests use a package that is not installed (`jqlang.jq`), never one in daily use: `state: absent`
uninstalls it.

## PowerShell 5.1 behaviour found on the real host

These are not reproducible with pwsh on Linux, so keep them in mind for the next Windows modules:

- `powershell -c` (OpenSSH with a PowerShell default shell) turns a native program's non-zero exit code into 1.
- PowerShell ends a single-quoted string at `'` and also at the curly quotes U+2018-U+201B: never put a user value
  in a script as a string literal; pass it base64-encoded (`psv`).
- With stdin not a console, errors go to stderr as CLIXML (also with `-OutputFormat Text`): catch them and write
  `$_.Exception.Message` with `[Console]::Error.WriteLine`.
- `Get-Item -LiteralPath` returns nothing, without an error, for a missing item below a folder whose name has
  `[ ]`; elsewhere it throws `ItemNotFoundException`. Handle both.
- `[IO.File]::Replace(tmp, target, $null)` fails (`$null` becomes `""`); use `[NullString]::Value`. Replace keeps
  the target's permissions, not its owner.
- `cmd.exe` takes at most 8191 characters per line, and the encoded command is about 8/3 of the script: keep
  scripts small and send content over stdin.
