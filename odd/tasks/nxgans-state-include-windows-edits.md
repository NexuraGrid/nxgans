# nxgans: `include:` in the state, and `env_files`/`blocks` on Windows hosts

Objective: split one state into several files with `include:` (any host OS), and let `env_files` and `blocks` edit existing files on Windows hosts, so a project with many modules (a client project on a Windows Server) can be managed. Branches `feat/state-include` (T1) and `feat/windows-edits` (T2); delivery: one PR to main per feature (independent features, no chain). Test runner: `go test ./...`.

## Specs

- S1 (include): "esta idea me gusta mucho :un include: en el state tendría sentido como feature nueva", asked after "otra cosa se peude hacer los state o ls variables enun archivo aparte y importarlas o algo asi?".
  - S1a (assumption): a top-level `include:` list of YAML file paths. A relative path is relative to the file that holds the `include:`; an absolute path is used as is. An included file has the same sections as a state and may include other files.
  - S1b (assumption): the entries of every section are appended in this order: the file's own entries first, then each included file in the order listed (depth first). Resource order between sections is unchanged.
  - S1c (assumption): a relative `templates.src`, `compose.file` (without `repo`) or `repos.known_hosts` inside an included file is relative to that included file.
  - S1d (assumption): errors: a missing included file, an include cycle, the same file included twice, and an include path with `{{`. Duplicate entries across files are caught by the existing duplicate check.
- S2 (include on every OS): "Ojo eso de include: en el state Seria para todo windows o linux me entiendes". Includes are resolved when the state is read, before the host OS is looked at, so Linux and Windows hosts get the same merged state.
- S3 (Windows edits): "y esto hayq eu ahcer que funcone tambein apra windows : env_files y blocks", for "la idea es poder gestionar [client project] y si es esa la ip del servidor y es un windows server".
  - S3a (assumption): on a Windows host, `env_files` and `blocks` accept absolute Windows paths (same rules as Windows `files`), with the same fields and the same `plan` lines as on Linux. A path in both an edit and `files`/`templates` is an error, compared without letter case.
  - S3b (assumption, safety): the file must exist and be a regular file; the file and its parents must not be a symlink or junction (same check as Windows `files`). Errors match Linux where possible (`does not exist (env_files only edits an existing file; create it with templates)`).
  - S3c (assumption): content is read as bytes. UTF-8 with or without BOM is accepted and the BOM is kept; a UTF-16 file is refused. When the file uses CRLF line endings, edited and new lines use CRLF too; LF files stay LF.
  - S3d (assumption, safety): the write goes through stdin to a temporary file next to the target, then replaces it (keeps the ACL); the owner is set back to the one it had. If the file changed after `plan` read it, the write fails with `<path> changed after plan read it; run apply again`.
- S4 (docs): `docs/state/edits.md`, `docs/windows.md`, `docs/state/` index or README, and the include docs describe both features and their limits.

## Tasks

- [x] T1 — S1, S2, S4 — `include:` in the state, tests and docs. Route: inline (small units, shared `load.go` with T2, no writer trigger). Commit: `aa98d46` on `feat/state-include`. RED: `field include not found in type yaml.stateFile`; GREEN: 4 include tests + `go test ./...`. Risk: item 3 (every state load goes through `decodeState`; suite green). Assess: medium, under_budget.
- [x] T2 — S3, S4 — `env_files`/`blocks` on Windows hosts, tests and docs. Route: inline. Risk: item 1 (overwrites existing files on production hosts) → independent verifier after its checks. Commits: `b19d1f6`, `e79a6e6` on `feat/windows-edits`. RED: `unknown field Windows`, then loader `env_files is not supported on windows hosts yet`; GREEN: winedit + loader tests, `go test ./...`. Verifier: S3b-S3d, S4 PASS; S3a one blocker fixed in `e79a6e6`. RDD: granted, lenses risk+reliability, approved and acknowledged (lineage review-98ecf05e632441dd).

## Log

- L1 (2026-11-23, user, verbatim): "SI la idea es poder gestionar [client project] y si es esa la ip del servidor y es un windows server,   esta idea me gusta mucho :un include: en el state tendría sentido como feature nueva , y esto hayq eu ahcer que funcone tambein apra windows : env_files y blocks"
- L2 (2026-11-23, user, verbatim): "Ojo eso de include: en el state Seria para todo windows o linux me entiendes"
- L3 (2026-11-23): mapping. `decode` uses `KnownFields(true)`; all state-relative reads go through `readLocal`/`relativeTo` against the root state dir; `windowsState` refuses `env_files`/`blocks` (`load.go:518`); `winInspect` returns only a hash, so Windows edits need a new read script; `setEnv`/`setBlock` split on `\n` only (mixed line endings on CRLF files). Plan for S1c: rebase relative paths of an included file onto the root dir, so `readLocal` stays unchanged.
- L4 (2026-11-23): T1 done. The cycle error names only the loop (`include cycle: a.yaml -> b.yaml -> a.yaml`), clearer than the whole chain; S1d unchanged. Next: T2 on `feat/windows-edits` from main.
- L5 (2026-11-23): T2 done. Real pwsh probe (inspection answered from Go): read/write keep BOM+CRLF, second plan has no change, the changed-after-plan guard leaves the file untouched, no `.nxgans-tmp` left. Verifier blocker: Windows `env_files` without `set` was accepted; fixed with `needs set`. Advisory fixed: block names keep their case (only the path ignores case). Advisories left as follow-ups: the fixed `.nxgans-tmp` path is not checked for a pre-planted link (same pattern as WinTemplate); a file without any line break gets LF lines; `\r\n` typed in a quoted block content gives `\r\r\n`. Not verified: `icacls /setowner` and `[IO.File]::Replace` on a real Windows Server ([client project], ). Pending: push/PRs (user decision), nexuradocs docs.
- L6 (2026-11-23): the client project's name and server address were redacted from this document at the user's request (the docs must not show them); quotes are otherwise verbatim.
