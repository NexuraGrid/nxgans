# Install nxgans

nxgans is a single binary. You do not need the repository, Go or GitHub access to install it.

## Linux and macOS

```sh
curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh
```

The script detects your system (`linux` or `darwin`) and architecture (`amd64` or `arm64`), downloads the
binary, checks it against the published `SHA256SUMS` and installs it:

- as root: to `/usr/local/bin/nxgans`
- otherwise: to `~/.local/bin/nxgans` (it tells you when that folder is not in your `PATH`)

| Variable | Effect |
|----------|--------|
| `NXGANS_INSTALL_DIR` | Install somewhere else, for example `curl -fsSL .../install.sh \| NXGANS_INSTALL_DIR=~/bin sh` |
| `NXGANS_BASE_URL` | Download from another copy of the installer site |

It needs `curl` or `wget`, and `sha256sum` or `shasum`.

## Any platform with Node.js (Windows included)

```sh
npm i -g https://nxgans.nexuragrid.com/download
```

Needs Node.js 18 or newer. The package carries the binaries for Linux, macOS and Windows (`amd64` and
`arm64`) and a small launcher that runs the right one, so it works offline after the download and with
`--ignore-scripts`.

## Check and update

```sh
nxgans -V      # nxgans v1.0.0 (commit 7de591e, 2026-11-25T02:53:29Z)
```

To update, run the same install command again. To uninstall, delete the binary (`install.sh`) or run
`npm rm -g nxgans`.

## Build from source

With a checkout and [Go](https://go.dev/dl/):

```sh
go build -o nxgans ./cmd/nxgans
install -m 755 nxgans ~/.local/bin/nxgans
```

## How the installer site works

`nxgans.nexuragrid.com` is a static site built from [`deploy/installer/`](../deploy/installer/README.md) in this repository:

| Path | Content |
|------|---------|
| `/install.sh` | The shell installer |
| `/download` | The npm tarball |
| `/bin/<os>-<arch>/nxgans[.exe]` | The binaries |
| `/bin/SHA256SUMS` | Their checksums |
| `/version` | The version they were built from |

Everything there is public: the binary holds no secrets. The site is one hardened container (unprivileged
nginx, read-only, no capabilities) published on `127.0.0.1:3100` only. The Cloudflare tunnel forwards the
hostname to it, so nothing on the LAN or the internet reaches the container directly.

To publish a new version, on the server, from an up-to-date checkout:

```sh
docker compose -f deploy/installer/compose.yml up -d --build
curl -s http://127.0.0.1:3100/version
```

The binaries carry the tag and commit of that checkout (`-dev` after a tag, `-dirty` with local edits).
`INSTALLER_PORT` changes the port. A cloudflared that runs in a container needs `network_mode: host` to
reach a loopback port.
