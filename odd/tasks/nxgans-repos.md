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
- S3: "se podria fijar o un tag, commit o una rama ya que aveces solo toman una rama como ejemplo la main o el nombre que ellos tengan".
  - S3a (assumption): `ref` accepts a tag, a full commit hash, or a branch. A tag or commit pins the code: `apply` never moves it on its own. A branch follows its latest commit: each `plan` fetches and shows "update <old> -> <new>" when the branch moved.
  - S3b (assumption): `plan` resolves the ref with `git ls-remote` (read-only, nothing written to the host).
- S4: "si los archivos que se podrian generar serian .htaccess, .env , .yaml y otros".
  - Open decision D2 (generated files inside the working tree); see `## Decisions`.
  - S4a (assumption): a template whose path is a file tracked by the repo is an error in `plan` (the next update would overwrite it or conflict).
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

## Tasks

- [x] T1 (S1, S1a-c, S3, S3a-b) `modules.Repo` for public repos: clone, update to tag/commit/branch, owner, parent checks, ordering in the loader, docs — inline; tests `internal/modules/repo_test.go`, loader order/duplicate tests; commit: cbd9281
- [ ] T2 (S2, S2a, D1) private repos per D1, host key verification for the git host — inline, high risk (credentials) → independent verifier
- [ ] T3 (S4, S4a, D2) generated files inside the working tree per D2 — inline
- [ ] T4 (S5, D3) host edits detection and refusal — inline
- [ ] T5 (S6, D4) `state: absent` — inline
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
