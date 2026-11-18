# Roadmap

Items deliberately left out of the first version (agentless MVP), roughly in suggested order.

## Done

- **`package` module**: install, remove and pin versions of system packages with apt, dnf, yum, zypper, pacman or apk (detected per host), system-wide Flatpak apps (`manager: flatpak`), and AppImages checked by sha256 (`appimages`).
- **`containers` and `compose` modules**: declarative containers and compose stacks; env values sent over stdin into 0600 files.
- **Templates and local secrets**: `.env`, `.htaccess` and any file rendered from templates with vars and secrets from local YAML files.
- **Per-host template variables**: `.Host.Name`, `.Host.Address`, `.Host.Vars` from the inventory.
- **Encrypted secrets (age)**: `*.age` secrets files committed to git, `nxgans secrets keygen|encrypt|decrypt`.
- **`nxgans secrets edit` and `rekey`**: edit encrypted files in `$EDITOR` and re-encrypt them for the current recipients.
- **Host groups**: inventory `groups` with vars, `--group` selection, `.Host.Groups` and `has` in templates.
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
- **Guide to try it on a real server**: `docs/try-on-your-server.md` and `examples/demo-server/`.

## Next

- **Windows hosts, next slices**: explicit ACL rules for `files` and `templates`, then local `users` and `groups`;
  errors of the winget scripts still reach stderr as PowerShell CLIXML when a script fails unexpectedly.
- **Follow-ups from the first real trial** (roadmap 5, `odd/tasks/nxgans-roadmap-5.md`):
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
- <a id="container-runtime-selection-planned"></a>**Container runtime selection (planned, design only)**:
  `docker` is hardcoded in `internal/modules/container.go` and `internal/modules/compose.go`; the team uses Docker
  and Podman.
  - Proposed: choose it per host in the inventory (`container_runtime: docker|podman|nerdctl`, default `docker`,
    settable in `defaults`), so one `state.yaml` targets hosts with different runtimes. Not confirmed yet; the
    alternative is choosing it in `state.yaml`.
  - containerd is driven through `nerdctl` (Docker-like CLI, includes `nerdctl compose`); `ctr` is too low level.
  - Each runtime needs its own command dialect, not just another binary name: the `name=^/<name>$` filter relies
    on Docker's leading `/` (Podman names have none), `{{.Label "nxgans.spec"}}` must be checked on Podman, and
    `podman compose` needs `podman-compose` or `docker-compose` on the server.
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

- SSH: encrypted keys and ssh-agent support; `--parallel` hosts.
- `plan --detailed-exitcode` (exit 2 when changes are pending) for CI.
- Host groups and per-host variables in the inventory.
- Exact group membership mode (remove every member not listed).
- Integration test suite against a container with `sshd` in CI.
- `not_members`: detect users whose primary group is the target group; LDAP/SSSD members.
- `sudoers`: opt-in `args: none` (render `""` so a command allows no arguments) and a warning for bare paths.
- `files`: resolve root-owned symlinked ancestors (e.g. `/var/run -> /run`) instead of refusing them.
- `users.shell`: validate it is an absolute path present in `/etc/shells`.
