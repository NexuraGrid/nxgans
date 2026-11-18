# nxgans: Windows hosts (base + winget)

Objective: manage Windows hosts over SSH with PowerShell (also when OpenSSH's default shell is cmd), starting with the base and `packages` through winget. Branch `feat/windows-hosts`; delivery stacked-to-main PRs (as previous features); runner `go test ./...`.

## Specs

- S1 (base, inventory): a host (or `defaults`) sets `os: windows`; the default stays `linux`, and any other value is an error. Windows hosts default to user `Administrator`. `become: true` is an error on Windows hosts (connect as an Administrator instead).
- S2 (base, transport): on Windows hosts every command runs as `powershell -NoProfile -NonInteractive -EncodedCommand <base64 UTF-16LE>`, which works whether OpenSSH's default shell is cmd or PowerShell (user: "ya sea con powershell y si no tiene cmd"). Exit codes and stdout/stderr pass through. Linux hosts are unchanged.
- S3 (base, state): on a Windows host, a state section that has no Windows support yet is refused with a clear error naming the section; like any render error, it stops the run before any connection (existing rule). Linux hosts are unchanged.
- S4 (winget): `packages` entries on Windows hosts are winget package IDs (for example `Git.Git`), installed, upgraded to a pinned `version`, or removed (`absent`) with winget, non-interactively. `manager: flatpak` is an error there. Before an install, `plan` fails when winget is sure no source has the ID (same conservative rule as Linux packages); winget missing is a clear error.
- S5 (docs): README, ROADMAP and help text describe Windows hosts and their limits.

Assumption (not requested, needed for safety): verification uses PowerShell 7 in a Linux container plus a fake `winget`; a run against a real Windows host is pending until the user has one.

## Tasks

- [x] T1 (S1) inventory `os`, Windows defaults, `become` refused — inline — 9977bd2
- [x] T2 (S2) PowerShell transport wrapper — inline — 9977bd2
- [x] T3 (S3) per-OS state loading, unsupported sections refused — inline — 9977bd2
- [x] T4 (S4) winget package module — inline — winget commit
- [x] T5 (S5) docs — inline — winget commit
- [x] T6 (S2) keep exit codes when the OpenSSH default shell is PowerShell — inline — 2149a4f

Route evidence: one sequential feature, units depend on each other (T3/T4 need T1/T2), no parallel disjoint units and no context backstop → no Writer trigger; parent works inline. Forecast ~800 authored lines → stacked PRs.

## Log

- L1 (2026-11-17, user): "Me gustaria hacer que sea funcional para windows ya sea con powershell y si no tiene cmd"
- L2 (2026-11-17): proposal: PowerShell only, sent as `-EncodedCommand` so cmd as OpenSSH default shell also works; slices 1 base, 2 winget, 3 files/templates, 4 users/groups; real Windows host needed for a final test.
- L3 (2026-11-17, user): "Ok vamos con el punto 1 y 2". Feature document created; branch `feat/windows-hosts`.
- L4 (2026-11-17): T1-T3 done. T1: RED (Host.OS undefined) → GREEN. T2: `powershell -NoProfile -NonInteractive -EncodedCommand` with UTF-16LE base64, progress off, UTF-8 output; refused above 8191 characters (cmd.exe limit). Round trip through a real pwsh behind a `powershell` shim via the fake SSH server: exit code 3, UTF-8 stdout/stderr, stdin read. T3: `templating.Host.OS`; Windows hosts accept only `packages`, other sections refused (S3 adjusted: render errors stop the run before connecting, the existing rule). `go vet ./...`, `go test -race ./...` pass.
- L5 (2026-11-17): T4: `modules.WinPackage` (detect winget, installed version from `winget export --include-versions` JSON, `winget show` exit -1978335212 = not found → plan error, install/`--version`/`--force`/uninstall with `--silent --accept-package-agreements --accept-source-agreements --disable-interactivity`). Test-first exception: the module was written before its tests; the loader mapping was RED first; a mutation of the not-found code makes the tests fail. End-to-end through real pwsh + fake SSH server + engine + fake winget: plan install, apply, plan clean, pin 2.46.1 with --force, absent, plan clean. T5: README "Windows hosts", inventory example, `.Host.OS` (test), ROADMAP. Binary smoke: users on Windows and become on Windows give exit 2 with the documented errors. `go vet ./...`, `go test -race ./...`, `GOOS=windows go build` pass. Pending: a run against a real Windows host (winget over OpenSSH, real exit codes, export format).
- L6 (2026-11-17, real Windows host, this PC from WSL, OpenSSH + winget v1.29.380 + Windows PowerShell 5.1): with the default shell cmd, handoff steps 1-5 and 7 pass (`jqlang.jq`: install, pin 1.7.1 shown as `change version 1.8.2 -> 1.7.1`, absent; plan clean after each apply; `Nope.Nope` exit 1; `users` exit 2). Step 6 fails: with DefaultShell = PowerShell every package not installed gives `list installed packages: exited 1:`. Cause: sshd runs `powershell -c <line>`, and `-c` turns any non-zero exit code of a native program into 1 (`ssh host 'cmd /c exit 4'` gives 1; with `; exit $LASTEXITCODE` it gives 4). pwsh 7 does the same, so S2 was not met.
- L7 (2026-11-17, user): "Si" (fix it on `feat/windows-base`). T6: on connect a Windows transport runs `echo %OS%` once (cmd prints `Windows_NT`, PowerShell prints it unchanged); under PowerShell it appends `; exit $LASTEXITCODE` to every line. The fake SSH server takes a login shell; RED with real pwsh as login shell (`ExitCode:1`), GREEN after. A cmd shim keeps the old tests on the cmd path. `go vet ./...`, `go test -race ./...`, `GOOS=windows go build` pass.
- L8 (2026-11-17): real Windows host after T6, binary from `feat/windows-winget` rebased on the fix: handoff steps 1-5 and 7 pass with DefaultShell cmd and with DefaultShell Windows PowerShell 5.1 (same output and exit codes: Git.Git no changes 0, Nope.Nope 1, users 2, jq install/pin 1.8.2 -> 1.7.1/absent with a clean plan after each apply). DefaultShell restored to unset (cmd), jq uninstalled.
