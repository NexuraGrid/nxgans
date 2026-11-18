# nxgans: files and templates in folders owned by a user (homes)

Objective: `templates` and `files` below a folder owned by a regular user (for example `/home/inre/Documentos/.env`) are written as that user instead of being refused. Branch `feat/user-owned-paths`; delivery one PR; runner `go test ./...`, plus a run on an Ubuntu container and on sshhouse.

## Specs

- S1 (user request, verbatim): "se necesita que si o si se puedan manejar usuarios asi como el de inre pues me entiendes dentro de home eso tambien debe de ser posible". A colleague's case: an `.env` template with secrets at `/home/inre/Documentos` on an Ubuntu Server. Today `plan`/`apply` refuse it with `refusing: parent directory /home/inre is writable by user inre, so the file could be swapped for a symlink; make it owned by root and not writable by others (a files entry listed before this one can do it)`.
- S2 (templates): when the existing parent directories are owned by root or by one single other user U, and none is writable by a group other than root or by everyone, the template is inspected, written (content over stdin, as before), and given its group and mode as U (`runuser -u U`), like templates inside a `repos` working tree. `owner` must be empty or U; `group` must be one of U's groups; an existing file not owned by U is an error. Unchanged content gives no change.
- S3 (files): the same rule for `files` entries: `state: directory` creates the folder as U; `group`/`mode` are set as U; `owner` must be empty or U; the path must be owned by U.
- S4 (safety, unchanged): parents writable by a group other than root or by everyone, or owned by two different non-root users, are still refused; root-owned paths keep working exactly as before (commands run as root); templates inside `repos` keep their messages and behaviour.
- S5 (docs): README describes writing in folders owned by a user and its rules; the refusal hint no longer suggests making a home owned by root.

Assumption (needed for safety, from the proposal accepted in L3): writing as U is the only safe way, because U can swap anything below a folder it owns; so `owner` cannot be another account there.

## Tasks

- [x] T1 (S2, S4) templates in user-owned folders — inline — 029219e
- [x] T2 (S3, S4) files in user-owned folders — inline — 029219e
- [x] T3 (S5) docs and refusal hint — inline — 029219e
- [x] T4 (S1-S4) run on Ubuntu (container) with `/home/inre/Documentos/.env` and secrets, then on sshhouse — inline — evidence L5-L6

Route evidence: one sequential feature in shared code (`file.go`, `template.go`); no parallel disjoint units, no context backstop → no Writer trigger; parent works inline. High risk (item 2: runs commands as another user, path guards) → independent verifier at the end.

## Log

- L1 (2026-11-17, user): "Bueno ojo te aclaro que el hizo la creacion en un ubunto serve y lo hizo con una ruta asi /home/inre/Documentos"
- L2 (2026-11-17): reproduced on Ubuntu 24.04 (user inre, with and without become): the template is refused in plan and apply with the S1 message; no file is created. On sshhouse `/srv/nxgans-envtest/app.env` gets the secret correctly.
- L3 (2026-11-17, user): "Pero es que se necesita que si o si se puedan manejar usuarios asi como el de inre pues me entiendes  dentro de home eso tambien debe de ser posible"; proposal: write as the folder's owner (runuser), owner must be that user, reuse the repo-template path. User: "Si arranca porque la idea es que eso funcione porque pues la verdad es algo que muchos trabajan asi".
- L4 (2026-11-17): T1-T3: RED (7 new tests in `user_owned_test.go`) → GREEN. `parentsUser` decides from the same `stat` output as before: all root → as before (same commands); one regular user U → everything as U (`runuser -u U`), reusing the repo-template path (`planOwned`; repo messages unchanged); two users → new refusal; group- or world-writable → refused as before. Three existing tests encoded the old refusal of user-owned parents (the rule the user asked to change) and now assert the new behaviour, each keeping a refusal case (world-writable parent; template with `owner: root` below juan's folder). README rows for `files`/`templates` updated. `go vet ./...`, `go test -race ./...` pass.
- L5 (2026-11-17): T4 (Ubuntu 24.04 container, `inre` + sudo, age-encrypted secrets): `/home/inre/apps/conf` created as inre (0750) and two templates written as inre (`/home/inre/Documentos/.env` 0600 with `API_TOKEN=change-me-123`, `apps/conf/app.env` 0640, the second "(after its directory is created)"); next plan clean. Attack: inre replaced `.env` with a symlink to `/etc/passwd` and `apps/conf` with a symlink to `/etc`, secret rotated: all three refused, `/etc/passwd` unchanged, no `/etc/app.env`. Advisory (pre-existing wording): a parent that is a symlink is reported as "writable by group inre".
- L6 (2026-11-17): sshhouse (Ubuntu, `inre` + sudo via cloudflared, fake token): `plan -v` shows `runuser -u 'inre' -- mkdir -p -m 0700 -- '/home/inre/nxgans-envtest'` and the template pending after its directory; apply writes `/home/inre/nxgans-envtest/.env` owned by inre, mode 0600, `API_TOKEN=nxgans-test-token-42`; next plan clean. Test folder and the password file removed.
