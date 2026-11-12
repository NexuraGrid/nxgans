# nxgans roadmap: package, docker, templates

Objective: next ROADMAP items after the MVP. Branches: `feat/package-module`, then `feat/docker-modules` stacked on it. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "el módulo package (instalaciones)": install/remove system packages so installs stay centralized. apt (Debian/Ubuntu) first; optional exact version.
- S2: "el módulo docker" — user answer: "todo esto: contenedores sueltos (imagen, puertos, volúmenes, variables, como un docker run), o stacks de docker compose (un compose.yaml por app que nxgans sube y levanta)".
  - S2a: `containers`: image, ports, volumes, env (variables), restart, command; recreate when the desired spec changes; start when stopped; `absent` removes.
  - S2b: `compose`: one `compose.yaml` per app, uploaded by nxgans and brought up (`docker compose up -d`); re-applied when the file or its env changes; starts stopped services; `absent` runs `down`.
  - S2c (assumption, security): env values must never appear in command lines (visible in `ps`): sent over stdin into 0600 files.
- S3: "las plantillas de .env y .htaccess": scope pending user decision (secrets handling).

## Tasks

- [x] T1 (S1) package module (apt) + YAML `packages` section + docs — inline — commit "feat(modules): add apt package module"
- [x] T2 (S2c) transport stdin uploads (port + ssh + become + engine) — inline — commit "feat(core): upload files over stdin"
- [ ] T3 (S2a) containers module — inline
- [ ] T4 (S2b) compose module — inline
- [ ] T5 (S3) templates — blocked on product decision

Route evidence: sequential units, no parallel disjoint writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "haslo sube lo hehco a github y continuemos con lo siguiente en el roadmap - Lo siguiente está en ROADMAP.md: el módulo package (instalaciones), el módulo docker y las plantillas de .env y .htaccess."
- L2: Pushed `main` (fast-forward to MVP, was empty on GitHub) and `feat/mvp-agentless` to origin.
- L3: T1 evidence: RED observed (modules, yaml); `go test -count=1 ./...` 6 pkgs ok. E2E Debian 12 container with apt lists deleted: plan shows install nginx + remove telnet → apply ok (retry after apt-get update worked) → plan "no changes"; dpkg: nginx installed, telnet not-installed. Packages run first (installing can create users/groups).
- L4 (2026-11-11, user): "todo esto: contenedores sueltos (imagen, puertos, volúmenes, variables, como un docker run), o stacks de docker compose (un compose.yaml por app que nxgans sube y levanta)?," → both. Branch feat/docker-modules stacked on feat/package-module (not merged yet).
- L5: T2 evidence: RED (vet: undefined domain.Upload / RunInput); GREEN `go test -count=1 ./...` 6 pkgs ok; engine test asserts secret never appears in any command line.
