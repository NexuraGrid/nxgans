# nxgans installer site

A static site, built from this repository, that lets anyone install nxgans without a checkout:

```sh
curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh   # Linux, macOS
npm i -g https://nxgans.nexuragrid.com/download            # any platform with Node.js 18+
```

| Path | Content |
|------|---------|
| `/` | Plain-text install instructions |
| `/install.sh` | Shell installer: detects OS and architecture, downloads the binary, checks it against `SHA256SUMS`, installs it |
| `/download` | npm tarball with every binary and a launcher (`bin/nxgans.js`) that runs the one for this platform |
| `/bin/<os>-<arch>/nxgans[.exe]` | The binaries: `linux`, `darwin`, `windows` × `amd64`, `arm64` |
| `/bin/SHA256SUMS` | Their checksums |
| `/version` | The version the files were built from |
| `/healthz` | `ok`, for the container health check |

Everything is public on purpose: the binary holds no secrets.

## Files

- `Dockerfile`: builds the binaries (Go), packs the npm tarball (Node) and serves both from an unprivileged
  nginx. The build context is the repository root; `.git` is included so the binaries carry the tag and
  commit, exactly like a local `go build` (`nxgans -V`). Build from a clean checkout, or the version says
  `-dirty`.
- `compose.yml`: the container, hardened (read-only root, no capabilities, `no-new-privileges`, memory
  and pid limits) and published on **127.0.0.1 only**.
- `nginx.conf`, `install.sh`, `npm/`: what the site serves.

## Deploy

On the server, from the checkout:

```sh
docker compose -f deploy/installer/compose.yml up -d --build
curl -s http://127.0.0.1:3100/version
```

The port is `3100`; set `INSTALLER_PORT` to use another one. It listens on loopback only, so the
Cloudflare tunnel is the only way in. Add the hostname to the tunnel, for example in the cloudflared
`config.yml`:

```yaml
ingress:
  - hostname: nxgans.nexuragrid.com
    service: http://localhost:3100
  # ... existing rules, ending with the catch-all
  - service: http_status:404
```

When cloudflared runs in a container, it needs host networking (`network_mode: host`), as for the other
loopback-only services on the server: from any other network `localhost` is the cloudflared container
itself, and a port published on `127.0.0.1` is not reachable through `host.docker.internal` either.

To publish a new version, pull the new commit or tag and run the same `up -d --build`.
