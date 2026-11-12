# nxgans roadmap 3: dnf, per-host template vars, encrypted secrets

Objective: next three ROADMAP items. Branches: `feat/dnf-packages`, `feat/host-vars`, `feat/encrypted-secrets` (merged in order). Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "soporte para dnf, la familia RHEL": the `packages` section works on RHEL-family hosts (dnf, falling back to yum) with the same YAML; the package manager is detected per host.
- S2: "variables por servidor en las plantillas": inventory hosts (and defaults) can declare `vars`; templates see `{{ .Host.Name }}`, `{{ .Host.Address }}`, `{{ .Host.Vars.x }}`; templates are rendered per host.
- S3: "secretos cifrados dentro del repositorio (age/SOPS)": encrypted secrets files committed to git, decrypted locally with a key. Format pending user decision.
- S4: "cuando se ponga lo de los secretos cifraatos podremos segui manejando secretos y variables desde archivos locales?" → yes: encrypted files are one more source behind `ports.Secrets`; plain local files and layering keep working.

## Tasks

- [x] T1 (S1) dnf/yum support in package module — inline — commit "feat(modules): support dnf and yum"
- [x] T2 (S2) per-host vars in inventory and templates — inline — commit "feat(templates): per-host variables"
- [ ] T3 (S3, S4) encrypted secrets — blocked on format decision

Route evidence: sequential units, no parallel writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "ok vamos con esos tres : - secretos cifrados dentro del repositorio (age/SOPS); - variables por servidor en las plantillas; - soporte para dnf, la familia RHEL., auqnue tengo una preunga  cuando se ponga lo de los secretos cifraatos podremos segui manejando secretos y variables desde archivos locales?"
- L2: T1 evidence: RED observed (7 tests); `go test -count=1 ./...` 8 pkgs ok. E2E Rocky Linux 9: install tree + remove telnet via dnf → plan "no changes". E2E Debian 12 regression: same via apt → "no changes" (Debian `telnet` is transitional; /usr/bin/telnet comes from inetutils-telnet).
- L3: T2 evidence: RED observed (vet: Render/LoadState signatures, new tests); `go test -count=1 ./...` 8 pkgs ok; CLI test proves per-host rendering and that a missing host var exits 2 before dialing any host. E2E Debian: `.Host.Name/.Address/.Vars` (defaults + host) rendered, plan "no changes".
