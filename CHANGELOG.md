# Changelog

What changes for people who use nxgans, newest first. Versions before v1.7.0 are described in their git tags
(`git tag -n`).

## v1.8.0

Start a project with one command, check it before touching a server, and install packages in fewer commands.

### Easier to start

- `nxgans init` writes a commented example project; it never overwrites a file.
- `nxgans validate` checks the inventory and the state without connecting.
- `nxgans doctor` checks SSH, host key, login and sudo on every host and says how to fix what fails.
- JSON Schemas for editor autocomplete ([quickstart](docs/quickstart.md#editor-autocomplete)).

### Faster

- `apply` installs consecutive packages with one command on apt, dnf and pacman. If it fails, they are installed
  one by one, so the error lands on the package that is still missing.

To update, run the [install command](docs/install.md) again.

## v1.7.0

**Update from any earlier version.** The v1.6.0 binaries were built with Go 1.27.2, whose standard library has
six known vulnerabilities in code nxgans uses.

### Security

- Built with Go 1.27.5, which fixes GO-2026-6809, GO-2026-6859, GO-2026-7038, GO-2026-7049, GO-2026-7051 and
  GO-2026-7052 (`net/http`, `crypto/x509` and `encoding/json`).
- A [security policy](SECURITY.md) with a private way to report vulnerabilities.

### Faster

- `plan` reads packages, files, templates, `env_files`, `blocks`, users, groups and containers in joined commands
  instead of one by one; `apply` does it for packages. Over a link with 50 ms of delay, `plan` with 30 packages went
  from 7.4 s to 0.9 s ([details](docs/how-it-works.md#speed-over-slow-links)). There is nothing to configure.

### Fixed

- `env_files` and `blocks` keep CRLF line endings on Linux hosts.

### Project

- nxgans is now under the [Apache License 2.0](LICENSE).
- A shorter README; the details are in [`docs/`](docs/README.md).

To update, run the [install command](docs/install.md) again.
