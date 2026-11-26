# nxgans: rootless Podman per host (`podman_user`)

Objective: run a host's Podman containers and compose stacks under one user's rootless Podman (the one Podman Desktop shows) while the rest of nxgans keeps running as root. Branch: `feat/podman-rootless`. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "el usuario dice que no quiere utilizar podman con sudo , y que no correra esos comandos porque no es la idea y el podman el lo tiene abierto pues utiliza la interfaz": a host can run its `containers` and `compose` under a user's rootless Podman instead of root's.
- S2 (accepted proposal, L3): inventory field per host (and in `defaults`):
  ```yaml
  runtime: podman
  podman_user: inre   # rootless: podman runs as this user
  ```
  (the existing field is `container_runtime: podman`). Without `podman_user` everything stays rootful as today.
- S3 (accepted, L4): "solo toca la parte de podman": only the podman/compose commands of the `container` and `compose` modules run as that user (`runuser`, with the user's `HOME`, `XDG_RUNTIME_DIR` and session bus), and the files their Podman reads (`/opt/nxgans/compose/<stack>/`, `/etc/nxgans/containers/`) are readable by that user (env files keep `0600`, owned by the user). Paths stay the same; everything else (files, packages, services, docker, nerdctl, rootful podman) is unchanged.
- S4 (assumption): `podman_user` requires `container_runtime: podman` and root on the host (`user: root` or `become: true`, since `runuser` needs root); the loader refuses it otherwise.
- S5 (assumption): plan fails with a clear message when the user has no runtime directory (`/run/user/<uid>`: not logged in and no `loginctl enable-linger`), and the docker-compose socket hint names the user's socket (`systemctl --user -M <user>@ enable --now podman.socket`).
- S6 (assumption): switching a stack between rootful and rootless re-applies it (the spec hash includes the user only when it is set, so existing hashes do not change).
- S7: docs: `docs/inventory.md`, `docs/state/containers.md` (rootless section replacing "Rootless Podman is not supported"), troubleshooting, and the nexuradocs mirror.

## Tasks

- [x] T1 (S1-S6) `podman_user` in loader + container/compose modules + tests — route: inline (one unit, no writer reason) — commit 01eb330. RED: `c.User undefined`, `PodmanUser undefined`; GREEN: `go test ./...` rc=0, `go vet` clean; lab (Fedora 43, Podman, docker-compose, podman-compose, sshd): runtime-dir error, socket hint, create/update/absent as root and as `inre` with `become`, second plan "no changes", env values reach both containers, nothing in root's Podman, perms 0711/0755 dirs root-owned and 0600 files owned by inre. Risk: item 2 (privilege boundary: root writes files a non-root user reads)
- [x] T2 (S7) docs + nexuradocs mirror — route: inline — commit 9cef512 (inventory, containers "Rootless Podman", troubleshooting, setup guide, ROADMAP); nexuradocs 634eb54 on `docs/nxgans-podman-rootless`, site build OK, `#rootless-podman` anchor and its links resolve

## Log

- L1 (2026-11-26): "en este caso que paso: nxgans plan ... ! compose[cloudflared-stack]: docker-compose cannot reach the Podman API (systemctl enable --now podman.socket): Cannot connect to the Docker daemon at unix:///run/podman/podman.sock."
- L2 (2026-11-26): "el usuario dice que no quiere utilizar podman con sudo , y que no correra esos comandos porque no es la idea y el podman el lo tiene abierto pues utiliza la interfaz"
- L3 (2026-11-26): "Como asi osea que si vamos con la opcion 2 perdemos el poder escribir en /etc/nxgans y /opt/nxgans?" -> answered: paths stay, only the podman commands run as the user.
- L4 (2026-11-26): "Aaa ok osea solo toca la parte de podman" / "Si".
- Design: the stack and env directories stay root-owned (`0755` stack dir, `0711` parents); only the files podman reads (`compose.yaml`, `.env`, `<name>.env`) are chowned to the user. Root never writes through a user-owned directory, so the user cannot redirect root's writes with symlinks.
- L5 (2026-11-26): the lab caught what fakes could not: under sudo the working directory is root's home, and `runuser` as the user fails with `cannot chdir to /root: Permission denied`; the podman commands now start with `cd /`.
- L6 (2026-11-26): independent verifier (Risk item 2): no blockers, S1-S7 met, 464-scenario differential vs main byte-identical for hosts without podman_user. Notes fixed in 898a2a8: `.nxgans-spec` of rootless stacks kept 0600 (dir is 0755), `podman_user: root` refused, docs no longer suggest `rm -rf` of the shared stack dir (nexuradocs 8a79761).
- L7 (2026-11-26): RDD native review (risk, reliability), consent granted: approved and acknowledged (lineage review-5509bf3d7537e333). Advisory: R1/R3-002 stale ownership after switching back to rootful (refuted: the hash changes and uploads replace files with new root-owned inodes via tmp+mv, now pinned by a test); R3-001 `cd / &&` prefix would misbehave under `!` or as an `&&`/`||` operand (no such call site today; keep in mind); R3-003 untested branches (tests added).
