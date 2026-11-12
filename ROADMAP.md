# Roadmap

Items deliberately left out of the first version (agentless MVP), roughly in suggested order.

## Done

- **`package` module** (apt): install, remove and pin versions of system packages.
- **`containers` and `compose` modules**: declarative containers and compose stacks; env values sent over stdin into 0600 files.

## Next

- **`package` module for dnf/yum** (RHEL family).

- **Docker follow-ups**: image pull policy (detect moved tags), networks, upload the whole stack directory
  (relative files, build contexts), healthcheck-aware apply, detect manual `docker` edits.
- **App config templates**: render `.env`, Apache vhosts and `.htaccess` from templates plus per-host variables, with secrets kept out of the repo.
- **`chattr +i` (immutable) option on `files`**: protect files even from users who own the parent directory.
- **File and directory creation** (`state: present` with content), and recursive permissions for directories.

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
- SSH: set `HostKeyAlgorithms` from known_hosts so servers with several key types connect.
- `files`: resolve root-owned symlinked ancestors (e.g. `/var/run -> /run`) instead of refusing them.
- `users.shell`: validate it is an absolute path present in `/etc/shells`.
