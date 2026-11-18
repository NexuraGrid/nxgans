# nxgans: Windows hosts, files and templates (slice 3)

Objective: `files` and `templates` on Windows hosts, with an owner and permissions inherited from the parent folder; explicit ACL rules come in a later slice. Branch `feat/windows-files`; delivery stacked-to-main PRs (as previous features); runner `go test ./...`, plus a run against the real Windows host (this PC, from WSL).

## Specs

- S1 (paths): on a Windows host, `files` and `templates` paths are absolute Windows paths with a drive letter (`C:\app\config.ini`; `/` is accepted and read as `\`). Relative paths, UNC paths and `..` components are errors. Two entries for the same path in a different letter case are a duplicate (Windows paths are case-insensitive).
- S2 (files): fields `path`, `state` (`directory`: created when missing, missing parents too; otherwise the path must exist) and `owner` (an account, e.g. `Administradores` or `DESKTOP\Usuario`), compared by SID so either spelling matches. An empty `owner` leaves it as is. `mode` and `group` are refused with a clear error. A path that exists but is not a directory, with `state: directory`, is an error.
- S3 (templates): fields `path`, `src`, `vars`, `owner`. The rendered content is written as it is (bytes; no BOM or line-ending change), through stdin, never on a command line, to a temporary file next to the target and then moved into place. Unchanged content gives no change; only a different owner gives an owner change. Permissions are inherited from the parent folder. `mode` and `group` are refused. When the parent directory is missing but a `files` entry with `state: directory` creates exactly that directory, `plan` shows it pending "(after its directory is created)", as on Linux; any other missing parent is an error.
- S4 (safety): the path and each existing parent directory must not be a symlink or junction (reparse point); such a path is refused. Accepted from the proposal: "rechazar symlinks y junctions en el path y en las carpetas padre".
- S5 (scope): permissions are inherited ("owner + permisos heredados ahora, y ACL explícitas después"); explicit ACL rules are not part of this slice. Other sections stay refused on Windows hosts (existing rule).
- S6 (docs): README, ROADMAP and help text describe Windows `files`/`templates` and their limits.

Assumption (not requested): unlike Linux, parent directories are not checked for write access by non-administrators in this slice (that needs ACL reading); documented as a known limit.

## Tasks

- [x] T1 (S1, S2, S4) Windows path rules and the `files` module on Windows; loader mapping; README/ROADMAP for files — inline — 719b898
- [x] T2 (S3, S4) uploads with a module-provided writer in the engine; Windows `templates` module; loader mapping; `-v` shows Windows uploads without a mode — inline — T2 commit
- [x] T3 (S6) docs (README Windows section and example, ROADMAP; the help text does not describe state sections, so it is unchanged) — inline — T2 commit
- [x] T4 (S1-S5) run against the real Windows host (cmd and PowerShell default shell) — inline — evidence L6-L7

Route evidence: one sequential feature; T2 reuses T1's path and safety helpers; no parallel disjoint units and no context backstop → no Writer trigger; parent works inline. Forecast ~700 authored lines → stacked PRs (T1; T2+T3+T4).

## Log

- L1 (2026-11-17, user): "ok arranquemos con eso de los  files y templates en Windows}"
- L2 (2026-11-17): proposal: first slice with `files` (`path`, `state: directory`, `owner`) and `templates` (`path`, `src`, `vars`, `owner`), permissions inherited from the parent folder, `mode`/`group` refused, symlinks and junctions refused in the path and its parents; explicit ACL rules (`access`) in a second slice.
- L3 (2026-11-17, user): "bueno" (proposal accepted). Exploration: `engine.upload` writes with POSIX `umask`/`cat`/`mv` and does not know the host OS, so Windows templates need the module to provide the write command (content still over stdin).
- L4 (2026-11-17): probe on the real host before coding: stdin bytes, `Get-FileHash`, `Get-Acl` owner and SID, `NTAccount.Translate` and the junction attribute work over SSH; `[IO.File]::Replace(tmp, t, $null)` fails on PowerShell 5.1 (`$null` becomes `""`), `[NullString]::Value` works; errors go to stderr as CLIXML when stdin is not a console, also with `-OutputFormat Text`, so the scripts catch and write plain text (the winget scripts share the issue; follow-up).
- L5 (2026-11-17): T1: RED (`modules.WindowsPath`/`WinFile` undefined, loader tests) → GREEN. Real host (default shell cmd): directory created with owner Usuario, an existing file's owner `BUILTIN\Administradores -> Usuario`, second plan clean; refused: a path below the `Mis documentos` junction, an unknown account, a missing file. A path below a file planned "create directory": RED test, then the inspection refuses parents that are files (`parent C:\nxgans-probe\a.txt is not a directory`), confirmed on the host. `go vet ./...`, `go test -race ./...`, `GOOS=windows go vet ./...` pass.
- L6 (2026-11-17): T2: RED (`domain.Upload.Command` unknown, `modules.WinTemplate` undefined, loader tests) → GREEN. Real host (cmd): a template inside a folder a `files` entry creates in the same run is planned "(after its directory is created)" and applied; UTF-8 bytes with CRLF arrive unchanged (SHA-256 equal on both sides), no temporary file is left. Found: after a content update the owner went back to `BUILTIN\Administradores` (`[IO.File]::Replace` keeps permissions, not the owner) and the next plan showed an owner change; RED test, then the owner is set after every write; confirmed on the host (owner stays `Usuario`, plan clean). `-v` on Windows printed `mode 0000`; it now prints `upload <path> (<n> bytes)` (CLI test, RED without the change).
- L7 (2026-11-17): T4: with OpenSSH DefaultShell = Windows PowerShell 5.1, the same runs pass: create folder + template in one apply, plan clean, content update with the owner kept, the four refusals (junction parent, unknown account, missing file, parent is a file). Stdin reaches the script through the PowerShell default shell. DefaultShell restored to cmd. `go vet ./...`, `go test -race ./...`, `GOOS=windows go vet ./...` pass.
