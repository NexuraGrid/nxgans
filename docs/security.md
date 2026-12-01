# Security model

What nxgans protects, how, and what stays your responsibility.

## Connection

| Protection | How |
|------------|-----|
| No impostor servers | host keys are **always** verified against `known_hosts`; there is no "accept new" mode |
| Keys over passwords | key login by default; a password is an explicit, one-shot bootstrap ([password login](connection/password-login.md)) |
| No brute-force amplification | a rejected SSH password is not retried; a rejected sudo password stops that host |
| No shell injection through the proxy | an `address` or `user` with shell characters is refused when `%h`/`%r` would expand it (like OpenSSH, CVE-2023-51385) |
| Proxy cleanup | the whole `proxy_command` process group is stopped when the connection ends |
| Passwords stay private | never on a command line, in output or in files; not passed to `proxy_command` |

## Data in transit and at rest

| Data | Protection |
|------|------------|
| Secrets files | plain files must be `0600`; age files decrypted in memory only |
| Template contents | uploaded over stdin, compared by SHA-256, never printed |
| Container and stack env | over stdin into `0600` files, never on a command line (`ps` cannot see them) |
| Deploy keys | over stdin into `/etc/nxgans/repos/<id>/deploy_key` (`0600`, owned by the repo owner) |
| Sudo rules | validated with `visudo` before install |
| `{{ secret }}` in the state | only in `env` values; anywhere else is refused |
| File writes | temporary file + rename: never half-written |

## Service mode (`apply --detach`)

A detached job keeps working after you disconnect, so what it needs waits on the host. That copy is
protected; the [service mode guide](service-mode.md) explains how a job runs.

| Data | Protection |
|------|------------|
| Job bundle (resources, rendered files, secrets) | encrypted with age to a key made for that job only; deleted when the job ends, whatever the outcome |
| Job key on Linux | only in RAM: `/run/nxgans/jobs/<id>.key` (tmpfs, `0600`; `/run/user/<uid>/nxgans/...` rootless); a host where that path is not a tmpfs is refused; the runner deletes the key before anything else |
| Job key on Windows | protected with DPAPI for the machine before it is written (`key.dpapi`), and deleted the same way |
| sudo password | used once at launch, while connected; never written on the host |
| Job directory | `/var/lib/nxgans/jobs/<id>/`, root only (`0700`, files `0600`); status, log, report and hook payloads hold no secrets |
| Runner binary | uploaded by your PC, checked by SHA-256 and by running it with `-V` before use |
| Hook URLs | may hold tokens: rendered from your secrets, masked in every message, and sent to the host inside the sealed bundle |
| Windows folder | `C:\ProgramData\nxgans` is created for SYSTEM and Administrators only; an existing one with another owner, inherited or wider permissions, or a link, is refused |

After a power loss the key is gone with the RAM, so the bundle left behind cannot be opened; the next
launch on that host deletes it.

## Filesystem: no symlink tricks

A user who owns or can write a directory can replace a file in it with a symlink and make root write
somewhere else. nxgans prevents that:

- symlinks are refused as targets;
- parents writable by a group other than root's, or by everyone, are refused;
- below a folder owned by a regular user (a home, a repo owned by `deploy`), every command runs **as that
  user** (`runuser`), never as root;
- parents owned by two different regular users are refused.

## Your responsibility

- **The `docker` group is root.** `docker run -v /:/host ...` gives full access. Keep normal users out of it
  (`groups: - {name: docker, not_members: [...]}`).
- **sudo on package managers, editors, shells or `docker` is root.** A bare path in `sudoers` allows any
  arguments: list exact arguments.
- **A directory owner can delete or rename files inside it**, even ones it cannot write. Make application
  directories owned by root.
- **`not_members` only sees supplementary members**: a user whose primary group is `docker` still has access.
- **Mounting `/var/run/docker.sock` or `/`** into a container gives it root on the host.
- **Deploy keys are readable by the repo owner**: give each one read access to a single repository.
- **Whoever runs `apply` sees every secret of the selected hosts**: split secrets files per environment with
  different age recipients.
- **Protect your SSH key and `age.key`**: a key without passphrase is the credential itself; for SSH you can keep a
  passphrase and load the key in ssh-agent instead (`ssh-add`).
- **Rotate secrets after removing a recipient**: they may keep the old decrypted values.
- **Compose `state: absent` deletes relative bind mounts**: keep data in named volumes or absolute paths.

## Known gaps (tracked in the roadmap)

- The `nxgans.spec` container label hashes env values; a weak secret could be brute-forced by anyone who can
  run `docker inspect` (HMAC planned).
- The `wget` fallback for AppImages does not pin https on redirects (the sha256 still guards the content).
- Windows: parent folders are not checked for write access by other users yet.
- Templates: the temporary file is chowned after the rename, so the target may have the wrong owner for an
  instant.
