# nxgans

Declarative configuration management for servers, inspired by Ansible and written in Go.
You describe the desired state in YAML; nxgans connects over SSH, shows what differs, and fixes only that.

Current scope: system packages (apt), OS users, groups, file ownership/permissions, and sudo rules.

## Quick start

```sh
go build -o nxgans ./cmd/nxgans

./nxgans plan  -i examples/inventory.yaml -s examples/state.yaml   # show changes, touch nothing
./nxgans apply -i examples/inventory.yaml -s examples/state.yaml   # apply them
```

| Flag | Meaning |
|------|---------|
| `-i` | Inventory file (required) |
| `-s` | Desired state file (required) |
| `--host <name>` | Run only against one inventory host |
| `-v` | Print the shell commands of each change |

Exit codes: `0` success, `1` a host or resource failed, `2` usage or file error.

Running `apply` twice is safe: the second run reports `no changes`.

## Inventory

```yaml
defaults:                 # applied to every host unless overridden
  user: admin             # SSH user (default: root)
  key: ~/.ssh/id_ed25519  # private key, unencrypted (default shown)
  known_hosts: ~/.ssh/known_hosts
  become: true            # run commands with "sudo -n" (needs NOPASSWD for the SSH user)
hosts:
  - name: web1
    address: 10.0.0.5
    port: 22
```

Host keys are always verified against `known_hosts`. Add a new server first with
`ssh-keyscan <host> >> ~/.ssh/known_hosts` (and check the fingerprint).

## Desired state

See [`examples/state.yaml`](examples/state.yaml). Unknown fields are rejected, so typos fail loudly.

| Section | Fields | Notes |
|---------|--------|-------|
| `packages` | `name`, `state`, `version` | apt (Debian/Ubuntu). `version` pins an exact version. Package lists are refreshed only when an install fails. `absent` runs `apt-get remove` (config files are kept). |
| `groups` | `name`, `state`, `members`, `not_members` | Users listed in neither set are left untouched. |
| `users` | `name`, `state`, `shell`, `groups` | `groups` are added, never removed; use `not_members` on the group to remove. `absent` runs `userdel` and keeps the home directory. |
| `files` | `path`, `owner`, `group`, `mode` | Manages existing files and directories only. Empty fields are left as is. Refuses symlinks, and refuses any path whose parent directories are not root-owned and root-writable only (otherwise a user could swap the file for a symlink). |
| `sudoers` | `name`, `state`, `user` or `group`, `commands`, `nopasswd` | Writes `/etc/sudoers.d/nxgans-<name>`, validated with `visudo` before install. Commands must be absolute paths; `,` `:` `=` `\` `#` are escaped. |

`state` is `present` (default) or `absent`. Two entries for the same package, user, group, file path or sudo rule are rejected.

Sudo command arguments follow sudoers rules: a bare path (`/usr/bin/systemctl`) allows **any** arguments,
and `*`, `?`, `[...]` are wildcards. Always list the exact arguments you want to allow.

Resources run in this order: packages, groups to create, users, group memberships, files, sudo rules, groups to remove.
`apply` plans each resource right before applying it, so it sees earlier changes; `plan` cannot, so it may list
a change that `apply` will find already done (for example a membership added by `useradd -G`).

### Security notes

- Membership in the `docker` group is equivalent to root (`docker run -v /:/host ...`). Keep normal users out of it.
- Granting `sudo` on package managers (`apt`, `dnf`) or editors is also equivalent to root.
- A user who owns a directory can delete or rename files inside it even when they cannot write them.
  Make application directories owned by root; nxgans refuses to manage files under directories other users can write.
- `not_members` only sees supplementary members: a user whose *primary* group is `docker` still has access.

## Architecture

Hexagonal layout: the core never knows how a host is reached.

```
cmd/nxgans/             entry point, wires the SSH adapter
internal/domain/        changes and reports
internal/ports/         Transport and Resource interfaces
internal/engine/        plan / apply over a list of resources
internal/modules/       user, group, file, sudoers
internal/adapters/ssh/  Transport over SSH
internal/adapters/become/  runs commands through sudo
internal/adapters/yaml/ inventory and state loading
internal/cli/           argument parsing and output
```

A module implements `ports.Resource`: `Plan` inspects the host and returns the changes (with their commands);
the engine runs them. Adding a capability means adding a module. Adding an agent means adding a `Transport` adapter.

## Development

```sh
go test ./...
```

Planned work lives in [`ROADMAP.md`](ROADMAP.md).
