# nxgans roadmap: package, docker, templates

Objective: next ROADMAP items after the MVP. Branch: `feat/package-module` (one branch per module). Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "el módulo package (instalaciones)": install/remove system packages so installs stay centralized. apt (Debian/Ubuntu) first; optional exact version.
- S2: "el módulo docker": scope pending user decision.
- S3: "las plantillas de .env y .htaccess": scope pending user decision (secrets handling).

## Tasks

- [x] T1 (S1) package module (apt) + YAML `packages` section + docs — inline — commit "feat(modules): add apt package module"
- [ ] T2 (S2) docker module — blocked on product decision
- [ ] T3 (S3) templates — blocked on product decision

Route evidence: sequential units, no parallel disjoint writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "haslo sube lo hehco a github y continuemos con lo siguiente en el roadmap - Lo siguiente está en ROADMAP.md: el módulo package (instalaciones), el módulo docker y las plantillas de .env y .htaccess."
- L2: Pushed `main` (fast-forward to MVP, was empty on GitHub) and `feat/mvp-agentless` to origin.
- L3: T1 evidence: RED observed (modules, yaml); `go test -count=1 ./...` 6 pkgs ok. E2E Debian 12 container with apt lists deleted: plan shows install nginx + remove telnet → apply ok (retry after apt-get update worked) → plan "no changes"; dpkg: nginx installed, telnet not-installed. Packages run first (installing can create users/groups).
