# Roadmap

Items deliberately left out of the first version (agentless MVP), roughly in suggested order.

## Priority

The next work, in this order:

1. **CI**: done. `.github/workflows/ci.yml` runs `go vet ./...` and `go test ./...` on every pull request and on pushes to `main`.
2. **`--parallel` hosts and ssh-agent support** (done: `--parallel` and keys from ssh-agent via `SSH_AUTH_SOCK`): with more than 5 or 10 hosts, applying one by one and without an
   agent gets in the way.
3. **`plan --detailed-exitcode`** (done: 0 no changes, 2 changes pending, 1 any error): needed to run `plan` in pipelines and detect drift.
4. **Timeout for `compose up`** (done: 10 minutes by default, `timeout:` per stack): a healthcheck that never passes (`depends_on: condition: service_healthy`) leaves
   `apply` waiting forever (any runtime).

## Done

- **`package` module**: install, remove and pin versions of system packages with apt, dnf, yum, zypper, pacman or apk (detected per host), system-wide Flatpak apps (`manager: flatpak`), and AppImages checked by sha256 (`appimages`).
- **`containers` and `compose` modules**: declarative containers and compose stacks; env values sent over stdin into 0600 files.
- **Container runtime per host**: `container_runtime: docker|podman|nerdctl` in the inventory; containers and compose stacks use that CLI (containerd through nerdctl), with the differences checked on Podman 6.2 and nerdctl 2.4.2.
- **Compose stacks built from a repo**: `compose` with `repo:` runs the compose file of a `repos` working tree (build contexts work) and rebuilds it with `up -d --build` when the repo moves to another commit (README "Stacks built from a repo").
- **Compose provider on Podman hosts**: `compose_provider: auto|docker-compose|podman-compose` in the inventory picks the tool `podman compose` runs (docker-compose is found in `PATH` or the docker `cli-plugins` directories), and `plan` fails when the provider is missing, does not work, or docker-compose cannot reach the Podman socket (`odd/tasks/nxgans-podman-compose-states.md`, T2).
- **`state: stopped`** for `containers` and `compose`: the container or stack exists but does not run (`docker create`, `up --no-start` then `stop`); switching to `present` starts the same containers (`odd/tasks/nxgans-podman-compose-states.md`, T3a).
- **Manual commands**: `commands` with `manual: true` never run in `plan`/`apply`; `nxgans run <name>...` runs them on the selected hosts for one-off actions such as a restart or `docker compose up -d --build` (`odd/tasks/nxgans-podman-compose-states.md`, T3b).
- **Editing existing files**: `env_files` sets only the listed variables of an existing `.env`; `blocks` keeps a marked block in an existing file such as `.htaccess`. The rest of the file is never touched (README "Editing existing files").
- **`include` in the state**: one state file lists other state files (one per module of a project); relative files are relative to the file that lists them, for Linux and Windows hosts (`docs/state/README.md` "Splitting the state").
- **`env_files` and `blocks` on Windows hosts**: edit existing UTF-8 files (BOM and CRLF kept) with the same rules as Linux (`docs/windows.md` "Editing existing files").
- **Commands**: `commands` runs a shell command only when another resource of the run changed (`on_change`), when a check fails (`unless`), or on every apply (`always: true`) (README "Commands").
- **Templates and local secrets**: `.env`, `.htaccess` and any file rendered from templates with vars and secrets from local YAML files.
- **Per-host template variables**: `.Host.Name`, `.Host.Address`, `.Host.Vars` from the inventory; a host can keep its variables in a file of its own (`vars_file`, docs/inventory.md).
- **Encrypted secrets (age)**: `*.age` secrets files committed to git, `nxgans secrets keygen|encrypt|decrypt`.
- **`nxgans secrets edit` and `rekey`**: edit encrypted files in `$EDITOR` and re-encrypt them for the current recipients.
- **Host groups**: inventory `groups` with vars, `--group` selection, `.Host.Groups` and `has` in templates.
- **Per-host values in the state**: any state value with `{{` is rendered per host (`.Host.Vars`, `.Host.Name`, ...), so one state serves several servers running the same service with different values; per-host secrets with `{{ secret }}` only in `containers`/`compose` env values (README "Per-host values in the state", `docs/setup-guide.md` step 8.4).
- **Any login shell** (fish, zsh, csh): commands run through POSIX `sh`.
- **sudo with password**: `--ask-become-pass` / `NXGANS_BECOME_PASS`, checked once per host.
- **Password SSH login**: `--ask-ssh-pass` / `NXGANS_SSH_PASS`, a fallback offered after the key while it is not installed.
- **SSH `proxy_command` and `jump`** (Cloudflare Access, bastions), and host key types chosen from `known_hosts`.
- **Directory creation** in `files` (`state: directory`).
- **`repos` module**: clone or update public and private (deploy key) git repositories at a tag, branch or commit, templates inside a repo written as its owner, repos under folders owned by the repo owner (`odd/tasks/nxgans-repos.md`).
- **`plan` on a fresh host**: a template whose directory a `files` entry creates in the same run is shown as pending, not failed.
- **Package availability in `plan`**: a package no repository has fails in `plan` (apt, dnf, zypper, pacman, apk).
- **AppImage downloads**: stalled downloads time out, the temporary file is removed on hangup, and the file owner is checked.
- **SSH password sent once**: a wrong password counts as one failure for `MaxAuthTries` and fail2ban, and an unusable key is reported when the password is used instead.
- **`flatpak info` errors**: only "not installed" plans an install; other errors fail the entry.
- **Files and templates in a user's folder**: below a folder owned by one regular user (a home, or `/srv/app` owned by `deploy`) they are written as that user with `runuser`, also when only its private group can write the folder (Ubuntu's umask 0002) (`odd/tasks/nxgans-user-owned-paths.md`).
- **Windows hosts (base + winget)**: `os: windows`, PowerShell over SSH (with cmd or PowerShell as the default shell), `packages` with winget (`odd/tasks/nxgans-windows.md`), `files` and `templates` with an owner and inherited permissions (`odd/tasks/nxgans-windows-files.md`).
- **Terminal UI** (`nxgans tui`, optional): pick hosts, plan, review, apply with progress, and edit the inventory in `$EDITOR` (`odd/tasks/nxgans-tui.md`).
- **Faster `plan` over slow links** (2026-12-23, PRs #116, #117, #118): the commands that only read are joined, so the time
  barely grows with each package, file, user or container (`docs/how-it-works.md` "Speed over slow links").
- **CRLF files on Linux hosts** (2026-12-23, PR #119): `env_files` and `blocks` keep the line endings of the file.
- **Guide to try it on a real server**: `docs/try-on-your-server.md` and `examples/demo-server/`.

## Next

- **Release v1.7.0** (faster `plan`, CRLF fix):
  - Before it: run `plan` against a server with real containers. The joined container queries were only checked with a
    stand-in `docker` command, and the joined package queries only with apt on a real system (dnf, yum, zypper, pacman and
    apk with stand-ins or not at all).
  - With it: update the nxgans pages of the documentation site.
- **Performance follow-ups**:
  - Merge the two ways of reading together (`ports.Batched` for packages, `ports.Together` for the rest) into one.
  - Resources still read one by one: `sudoers`, `repos` and their keys, `compose`, flatpaks, AppImages, and Windows hosts.
  - Install several packages with one command in `apply` (today one command per package).
- **CI**: run `go test -race` (plans now run concurrently) and `govulncheck`; use `t.Parallel()` in the slow tests that
  start PowerShell.
- **Windows hosts, next slices**: explicit ACL rules for `files` and `templates`, then local `users` and `groups`;
  errors of the winget scripts still reach stderr as PowerShell CLIXML when a script fails unexpectedly.
- **Follow-ups from the first real trial** (roadmap 5):
  - The SSH password is shared by a `jump` host and the target; allow a separate one.
  - The `wget` fallback for AppImages does not pin https on redirects (the sha256 still guards the content);
    `--https-only` does not help: GNU wget only applies it in recursive mode, BusyBox wget lacks it.


- **Docker follow-ups**: image pull policy (detect moved tags), networks, upload the whole stack directory
  (relative files, build contexts), healthcheck-aware apply, detect manual `docker` edits.
  - One-shot compose services (migrations, init jobs) are reported as stopped on every plan; allow marking them.
  - Containers in a `restarting` (crash) loop get a "start" change on every plan; report them as unhealthy instead.
  - Warn before replacing a container with the declared name that nxgans did not create (no `nxgans.spec` label).
  - Use a keyed hash (HMAC) for `nxgans.spec`: the label includes env values and a weak secret could be brute-forced
    by anyone able to run `docker inspect`.
  - Normalize empty lists (`ports: []` vs omitted) so they do not trigger a one-time recreate.
- **Podman review follow-ups**:
  - Reviewed end to end (2026-11-25, Podman 6.2 with docker-compose 5.7 and podman-compose 1.6, rootful): containers,
    uploaded stacks and repo stacks converge, a second `plan` shows no changes, manual drift (stopped container,
    removed service) is repaired, `state: absent` cleans up (named volumes are kept, as documented). Follow-ups:
    - Rootless Podman: done with `podman_user` (2026-11-26): nxgans stays root, only the podman commands run as
      the user. Left: a clear `plan` error when the SSH user is not root and `become` is off (rootful hosts).
    - After a failed `up`, the next `plan` says `update stack (compose file or env changed)` for a stack that was
      never created (the stack directory already exists from the upload, so `plan` takes it as an update).
    - A failed `compose up` is summarized by its first output line (`Network web_default Creating`), not by the error.
- **More `state` values** (beyond `stopped` for containers and compose, done): `packages: latest` (upgrade to the
  newest repository version on every apply), and keeping a `repos` clone without following `ref` (today: set `ref` to
  a commit or tag). Not chosen for now (2026-11-25).
- **More secrets backends** behind `ports.Secrets`: SOPS, Vault, Bitwarden.
- rpm packages: versions with an epoch (`1:2.3`), virtual/provides names (`vim` → `vim-enhanced`), and yum downgrades
  that exit 0 without downgrading.
- A TOML loader for inventory, state and secrets.
- Nested groups (groups of groups) and selecting several groups at once.
- **Template diff in `plan -v`** for files marked as non-secret.
- Templates: chown the temporary file before the rename, so the target never has the wrong owner for an instant.
- Secrets files: also require them to be owned by the current user (like ssh), and make `index .Vars "x"` fail on missing keys.
- **`chattr +i` (immutable) option on `files`**: protect files even from users who own the parent directory.
- **File creation** (`state: present` with content), and recursive permissions for directories.

## Later

- **Agent mode**: an `AgentTransport` adapter plus a small daemon (same Go binary) that applies state and reports drift.
  The `ports.Transport` interface already isolates modules from the transport.
- **Web UI / API** on top of the engine.
- **Drift audit**: report sudo rules, group members and files not managed by nxgans.

## Improvements to the current version

- SSH: passphrase-protected keys read from the file itself (today they work through ssh-agent).
- Host groups and per-host variables in the inventory.
- Exact group membership mode (remove every member not listed).
- Integration test suite against a container with `sshd` in CI.
- `not_members`: detect users whose primary group is the target group; LDAP/SSSD members.
- `sudoers`: opt-in `args: none` (render `""` so a command allows no arguments) and a warning for bare paths.
- `files`: resolve root-owned symlinked ancestors (e.g. `/var/run -> /run`) instead of refusing them.
- `users.shell`: validate it is an absolute path present in `/etc/shells`.
