# nxgans repos: clone a project from git and configure it

Objective: a `repos` section that clones or updates a git repository on the host at a chosen tag, commit or branch, so templates (`.htaccess`, `.env`, `.yaml`, ...) and containers configure it in the same `apply`. Branch: `feat/repos-module`. Delivery: ask-on-risk, chain strategy stacked-to-main (each slice PR targets main, merged in order). Test runner: `go test ./...`.

## Specs

- S1: "Pues si tengo el proyecto en github no se puede hacer que lo clone y haga ya la configuraciion de las variables?" / "Si porque eso tambien seria de mucha utilidad la verdad, si construye el modulo de repos es algo de mucha mucha utiliddad".
  - S1a (assumption): new state section `repos` with `path` (absolute, canonical), `url`, `ref`, `owner`, `group`, `state` (present, absent). `plan` shows "clone" or "update <old> -> <new>"; `apply` leaves the working tree at `ref`; a second `plan` shows no changes.
  - S1b (assumption): repos run after `packages` (git can be installed there) and `users`/`groups` (the owner must exist), and before `files`, `templates`, `containers` and `compose`, so those can write into or use the cloned folders.
  - S1c (assumption): git runs as `owner` (not as root) so the files belong to the app user and git's `safe.directory` check passes; the parent directories get the same root-owned check as `files`.
- S2: "y si es enendible que para repos privados se necesie en el servidor permisos ya sea un SSH keys o algo por el estilo, que eso podria tambien ponerse osea hacer que cuando sea privado en la primera interacion se configure eso y ya se clone o no se hay que ver eso".
  - Open decision D1 (how private repos get access); see `## Decisions`.
  - S2a (assumption, safety): the git host's key is verified (GitHub's published host keys, or a `known_hosts` the user gives); never `StrictHostKeyChecking=no`. No credential ever appears on a command line, in `plan` output, or in the repo.
  - S2b (assumption, T2 design): a repo entry gets `deploy_key: <secret key>` (read from `--secrets`) and optional `known_hosts: <file relative to the state file>`. With `deploy_key` the url must be ssh (`git@host:org/app.git` or `ssh://git@host[:port]/org/app.git`); without it, https only (as T1). `known_hosts` is required unless the host is `github.com` (embedded keys, checked against https://api.github.com/meta on 2026-11-14).
  - S2c (assumption, T2 design): a separate resource `repo-key[<path>]` runs right before its repo and keeps `/etc/nxgans/repos/<id>/deploy_key` (owner, 0600) and `known_hosts` (root, 0644) in dirs root 0711; `<id>` = first 16 hex of sha256(path). It compares sha256 on the host, never prints the key. Without `deploy_key` it removes a leftover key dir. git uses `GIT_SSH_COMMAND` with `-F /dev/null`, `IdentitiesOnly=yes`, `IdentityAgent=none`, `BatchMode=yes`, `StrictHostKeyChecking=yes`, that `UserKnownHostsFile`, and `GIT_ALLOW_PROTOCOL=ssh`.
  - S2d (assumption): while the key on the host is missing or outdated, `plan` cannot run `ls-remote`, so the repo shows "clone/update ... (deploy key is installed first)" and fetches the ref by name; `apply` re-plans after the key is installed.
- S3: "se podria fijar o un tag, commit o una rama ya que aveces solo toman una rama como ejemplo la main o el nombre que ellos tengan".
  - S3a (assumption): `ref` accepts a tag, a full commit hash, or a branch. A tag or commit pins the code: `apply` never moves it on its own. A branch follows its latest commit: each `plan` fetches and shows "update <old> -> <new>" when the branch moved.
  - S3b (assumption): `plan` resolves the ref with `git ls-remote` (read-only, nothing written to the host).
- S4: "si los archivos que se podrian generar serian .htaccess, .env , .yaml y otros".
  - Open decision D2 (generated files inside the working tree); see `## Decisions`.
  - S4a (assumption): a template whose path is a file tracked by the repo is an error in `plan` (the next update would overwrite it or conflict). T3 design: `plan` errors when the checked-out commit tracks it; `apply` refuses to check out a target commit that tracks it (checked after fetch, before checkout, because git overwrites ignored files silently).
  - S4b (assumption, T3 design per D5): a template whose path is inside a `repos` path (deepest repo wins) is written as the repo `owner`: `owner` must be empty or that owner; `group` must be a group the owner belongs to; the read in `plan`, the upload (and the `mkdir -p` of its parents inside the repo), `chgrp` and `chmod` run with `runuser -u <owner>`; the parents above the repo keep the root-owned check; a path inside `.git` is an error. While the repo is not cloned yet, `plan` shows the create. `files` inside a repo are not covered (still refused).
  - S4c (assumption, T3 design per D2): the repo keeps a block between `# BEGIN nxgans templates` and `# END nxgans templates` in `.git/info/exclude` (written as `owner`, 0644) with each such template path anchored (`/public/.htaccess`, glob characters escaped); other lines are kept; a template removed from the state leaves the block.
- S5 (assumption, safety): local edits made on the host inside the working tree are never discarded silently: `plan` reports the repo as "modified on the host" and `apply` refuses to update it (open decision D3 for an explicit override).
- S6 (assumption): `state: absent` — open decision D4.

## Decisions

- D1 (decided 2026-11-13: (b) deploy key as an encrypted secret) access to private repos:
  - (a) Deploy key generated on the host: the first `apply` creates a key pair for `owner`, prints the public key and stops that repo with "add this deploy key to GitHub (read-only), then apply again". Private key never leaves the server; one manual step per repo.
  - (b) Deploy key as an encrypted secret: the private key lives in the age secrets file (`--secrets`), nxgans uploads it 0600 for `owner` and uses it only for that repo (`GIT_SSH_COMMAND` with `IdentitiesOnly`). Reproducible on new servers with no manual step; the key is in the encrypted repo.
  - (c) HTTPS token (fine-grained, read-only) as a secret, sent through a credential helper over stdin. Simple for GitHub; tokens expire.
  - Not considered: SSH agent forwarding (gives the server access to all your keys while connected).
  - Recommendation: (b), with (a) as a later option.
- D2 (decided 2026-11-13: (b) `.git/info/exclude`, plus S4a) generated files (`.htaccess`, `.env`, `.yaml`, ...) inside the working tree:
  - (a) Require them in the project's `.gitignore`; `plan` warns when one is not ignored.
  - (b) nxgans adds every `templates` path inside the repo to `.git/info/exclude` on the host (local to that clone, the project is not touched), so git ignores them automatically.
  - Recommendation: (b), plus S4a for tracked files.
- D3 (decided 2026-11-13: no override; refuse and the user fixes it by hand) override for S5: a `force: true` field that discards host edits on update, or no override at all.
- D4 (decided 2026-11-13: delete the directory, like `compose` absent; refused when S5 detects host edits; removing the entry from the YAML is how to stop managing it) `state: absent`: delete the directory (destructive), or only stop managing it.
  - Note: `git status` does not show ignored files (uploads, `storage/`, sqlite, logs), so S5 does not protect them; `rm -rf` deletes them too.
  - Decided 2026-11-13 (user: "ok me parece bien"): `plan` lists ignored files that are not nxgans `templates`, and `apply` refuses to delete the repo while any exist.

- D5 (decided 2026-11-16: (a) write as the repo `owner`) how templates are written inside a repo: today a `templates` entry inside a repo path is refused by the root-owned parent check (`internal/modules/template.go:46`, the repo dir belongs to `owner`), so S4 does not work at all.
  - (a) Templates inside a repo are written as the repo `owner` (runuser), so a symlink planted by the owner gains nothing; the file belongs to `owner`, `group` must be a group `owner` belongs to, parents inside the repo skip the root-owned check (parents above it keep it).
  - (b) Keep writing as root and require every directory inside the repo on the way to the file to be root-owned (the app user could not write there).
  - Recommendation: (a).

## Tasks

- [x] T1 (S1, S1a-c, S3, S3a-b) `modules.Repo` for public repos: clone, update to tag/commit/branch, owner, parent checks, ordering in the loader, docs — inline; tests `internal/modules/repo_test.go`, loader order/duplicate tests; commit: cbd9281
- [x] T2 (S2, S2a-d, D1) branch `feat/repos-private` (slice 2, from `feat/repos-module`); private repos per D1, host key verification for the git host — inline, high risk (credentials) → independent verifier (no blockers); commit: f3909f7
- [ ] T3 (S4, S4a-c, D2, D5) generated files inside the working tree per D2/D5 — inline
- [ ] T4 (S5, D3) host edits detection and refusal — inline
- [ ] T5 (S6, D4) `state: absent`; also remove key dirs of repos no longer in the state (review warning, L13) — inline
- [ ] T6 E2E: real git server or GitHub public repo in a container, then the user's server — inline

Route evidence: sequential units, no parallel writers yet → inline.

## Log

- L1 (2026-11-13, user): "Pues si tengo el proyecto en github no se puede hacer que lo clone y haga ya la configuraciion de las variables?"
- L2 (2026-11-13, user): "Si porque eso tambien seria de mucha utilidad la verdad, si construye el modulo de repos es algo de mucha mucha utiliddad, y si es enendible que para repos privados se necesie en el servidor permisos ya sea un SSH keys o algo por el estilo, que eso podria tambien ponerse osea hacer que cuando sea privado en la primera interacion se configure eso y ya se clone o no se hay que ver eso, se podria fijar o un tag, commit o una rama ya que aveces solo toman una rama como ejemplo la main o el nombre que ellos tengan si los archivos que se podrian generar serian .htaccess, .env , .yaml y otros, primero necesio que anotes todo esto por favor lo que vamos hacer para que se pueda hacer lo de clonar me entiendes y demas para tener nota de lo que hay que hacer me entiendes"
- L3: context: today no module clones repos or runs arbitrary commands (modules: packages, appimages, groups, users, files, sudoers, templates, containers, compose); compose uploads only compose.yaml. Next step: user decides D1-D4, then T1.
- L4 (2026-11-13, user): D1 = deploy key as encrypted secret; D2 = `.git/info/exclude`; D3 = refuse, no override; D4 = delete the directory ("Ok me aprece bien el 1"), plus the ignored-files guard ("ok me parece bien").
- L5 (2026-11-13): T1 done. RED: `modules.Repo` undefined; GREEN: `go test ./...` passes. Real git check against a public GitHub repo: clone by branch, fetch by commit hash, checkout detached, and `GIT_ALLOW_PROTOCOL=https` rejects `ext::`. Changes to S1a: `group` dropped (git creates files with the owner's primary group; no clear meaning yet); `ref` and `owner` are required; `state: absent` errors until T5. Plan without git installed (it may come from `packages` in the same apply) still shows the clone; apply re-plans with git present. Needs root on the host (`runuser`). Next: T2 (private repos, D1).
- L6 (2026-11-13): T1 commit cbd9281. Native assess (untracked `.atl/` excluded): medium, `under_budget`, no review yet; the slice stays pending. Running count 529 authored lines (> ~400): ask-on-risk asks the chain strategy before the next commit.
- L7 (2026-11-13, user): chain strategy "1" = stacked-to-main. Slice 1 = T1 (commits 2996876..cbd9281) on `feat/repos-module`; T2 starts on a new branch from it.
- L8 (2026-11-13): pushed `feat/repos-module`, PR #16 (slice 1, T1) against main. Stopped for today by the user. Next: T2 on a new branch from `feat/repos-module` (private repos, D1 deploy key secret, host key verification; high risk → independent verifier).
- L9 (2026-11-14, user): "Hola para coninuar con el t2 creo que ibamos de repo". PR #16 still open; branch `feat/repos-private` from `feat/repos-module`. Design written as S2b-S2d (assumptions). Engine re-plans each resource right before applying it (`internal/engine/engine.go:32`), so `repo-key` installs the key before the repo plans again.
- L10 (2026-11-14): T2 implemented inline (uncommitted). RED: `modules.Repo.Key`, `modules.RepoSSHHost`, `RepoKey` undefined; loader rejected `deploy_key`/`known_hosts`. GREEN: `go vet ./...` and `go test ./...` pass. Note: `repo_key.go` was drafted before its test, set aside, then RED observed and restored. Real ssh check against github.com with a throwaway key and the locked-down `GIT_SSH_COMMAND`: built-in host keys → "Permission denied (publickey)" (host verified); wrong known_hosts → "Host key verification failed"; `GIT_ALLOW_PROTOCOL=ssh` rejects `ext::`. Public repos now also get a `repo-key` resource (removes a leftover key dir). Independent verifier running.
- L11 (2026-11-14): independent verifier: S2, S2a-S2d, D1 covered, no blockers; `go vet ./...` and `go test ./...` pass. Fixed advisories: `deploy_key` with an https url now fails with "url must be ssh" in the loader (was a misleading "known_hosts is empty"); `relativeTo` doc comment restored. Open advisories (not in spec): `ls-remote` runs as root (as at baseline for https); a changed `path` or removed repo entry leaves its old key dir (candidate for T5); an outdated key shows an update even when the tree is at the ref (S2d design).
- L12 (2026-11-14): T2 commit f3909f7. Native assess (base `feat/repos-module`, committed-only, untracked `.atl/` excluded): medium, `executable_change`, `under_budget` (648 lines), no review yet. Slice 2 = T2 on `feat/repos-private`. Next: user decides whether to escalate to a native review (item 2, credentials), push and open the slice 2 PR; then T3.
- L13 (2026-11-14, user): "ok arranca" / consent "1". Native review escalated (item 2, credentials), lenses risk, resilience, reliability over `feat/repos-module..ea14a09` (`.atl/` excluded): approved, no blockers, acknowledged (lineage review-5a704895b90225d8). Warnings: leftover key dir when a private repo's `path` changes or its entry is removed (risk + resilience; credential stays readable by the old owner) → T5 must clean key dirs not in the state; key dir creation is done by the upload's `mkdir -p` (`internal/engine/engine.go:46`), so R3-key-dir-creation is not a defect; the others repeat known advisories (dir modes rewritten to 0711, pending update shown, extra probe per plan, loader error paths untested). Next: push `feat/repos-private` and open slice 2 PR (user decision), then T3.
- L14 (2026-11-14, user): "Si acepto el size y abre un solo pr". Pushed `feat/repos-private`; PR #17 (slice 2, T2, 652 lines, size exception accepted) against `feat/repos-module`, retargets to main after #16 merges. Next: T3 on a new branch from `feat/repos-private`.
- L15 (2026-11-14, user): "Ok vamops con el t3". Branch `feat/repos-generated` from `feat/repos-private`. Found: templates inside a repo are refused by the parent check (repo dir owned by `owner`) → open decision D5. Also: the engine continues after a failing resource (`internal/engine/engine.go:24-38`) and `git checkout` overwrites ignored files silently, so S4a needs a check on the template itself and on the target commit before checkout.
- L16 (2026-11-16, user): "si vamos con a" (D5 = (a)). T3 design written as S4a-S4c (assumptions): `domain.Upload` gains `User` (engine runs the upload with `runuser`), `Template` gains its repo, `Repo` gains its generated paths.
