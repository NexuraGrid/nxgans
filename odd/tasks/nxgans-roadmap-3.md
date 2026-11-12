# nxgans roadmap 3: dnf, per-host template vars, encrypted secrets

Objective: next three ROADMAP items. Branches: `feat/dnf-packages`, `feat/host-vars`, `feat/encrypted-secrets` (merged in order). Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "soporte para dnf, la familia RHEL": the `packages` section works on RHEL-family hosts (dnf, falling back to yum) with the same YAML; the package manager is detected per host.
- S2: "variables por servidor en las plantillas": inventory hosts (and defaults) can declare `vars`; templates see `{{ .Host.Name }}`, `{{ .Host.Address }}`, `{{ .Host.Vars.x }}`; templates are rendered per host.
- S3: "secretos cifrados dentro del repositorio (age/SOPS)" — user decision: "Ok vamos con age".
  - S3a: `--secrets` accepts age-encrypted files (`*.age`), decrypted in memory only, layered with plain files.
  - S3b: the private key comes from `--age-key`, `NXGANS_AGE_KEY_FILE` or `~/.config/nxgans/age.key`; it must not be readable by others.
  - S3c (assumption): built-in `nxgans secrets keygen|encrypt|decrypt` so the `age` CLI is not required.
- S4: "cuando se ponga lo de los secretos cifraatos podremos segui manejando secretos y variables desde archivos locales?" → yes: encrypted files are one more source behind `ports.Secrets`; plain local files and layering keep working.

## Tasks

- [x] T1 (S1) dnf/yum support in package module — inline — commit "feat(modules): support dnf and yum"
- [x] T2 (S2) per-host vars in inventory and templates — inline — commit "feat(templates): per-host variables"
- [x] T3 (S3a, S3b, S4) age decryption in secrets loader + `--age-key` — inline — commit "feat(secrets): decrypt age-encrypted secrets files"
- [x] T4 (S3c) `nxgans secrets` subcommands + docs — inline — commit "feat(cli): add nxgans secrets"

Route evidence: sequential units, no parallel writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "ok vamos con esos tres : - secretos cifrados dentro del repositorio (age/SOPS); - variables por servidor en las plantillas; - soporte para dnf, la familia RHEL., auqnue tengo una preunga  cuando se ponga lo de los secretos cifraatos podremos segui manejando secretos y variables desde archivos locales?"
- L2: T1 evidence: RED observed (7 tests); `go test -count=1 ./...` 8 pkgs ok. E2E Rocky Linux 9: install tree + remove telnet via dnf → plan "no changes". E2E Debian 12 regression: same via apt → "no changes" (Debian `telnet` is transitional; /usr/bin/telnet comes from inetutils-telnet).
- L3: T2 evidence: RED observed (vet: Render/LoadState signatures, new tests); `go test -count=1 ./...` 8 pkgs ok; CLI test proves per-host rendering and that a missing host var exits 2 before dialing any host. E2E Debian: `.Host.Name/.Address/.Vars` (defaults + host) rendered, plan "no changes".
- L4 (2026-11-11, user): "Ok vamos con age" → filippo.io/age v1.2.1. Branch feat/encrypted-secrets stacked on feat/host-vars.
- L5: T3 evidence: RED observed (agecrypt build, secretsfile LoadWith undefined, 3 CLI key-resolution tests); `go test -count=1 ./...` 9 pkgs ok. Encrypted file detected by content; key read only when an encrypted file is given; plain+encrypted layering covered.
- L6: T4 evidence: RED observed (5 tests); `go test -count=1 ./...` 9 pkgs ok. Also fixed pre-existing duplicated "Flags:" in `plan -h` (test added). E2E Debian: keygen at default path (0600) → encrypt (armored, no plaintext) → apply with plain base + encrypted prod via default key: DB_HOST from plain, DB_PASSWORD from encrypted → plan "no changes"; without key → clear error. `age.key` added to .gitignore.
- L7: Verifier (high risk, items 2/3/5): S1, S2, S3a-c, S4 PASS on substance; 1 blocker: host-independent state errors got a `host <name>:` prefix and were reported after host selection (unrequested output change). Correction: `nxyaml.CheckState` validates once before host selection with the baseline format; only per-host template render errors carry the host prefix (inherent to S2). Also fixed: `secrets decrypt` on a plain file no longer echoes its first line; BOM-prefixed armored files detected; `encrypt -o` cannot overwrite its input; apt lowercase rule now tested on an apt host. rpm epoch/provides/yum downgrade → ROADMAP. RED observed (4 tests); `go test -count=1 ./...` 9 pkgs ok.
- L8: Verifier recheck: blocker FIXED (stderr + exit code identical to main for bad YAML, missing state file + bad host, missing compose/template file, duplicates; only per-host template render errors carry the host prefix, intended). `go test -count=1 ./...` 9 pkgs ok. Delivery: push, PRs merged in order, branches deleted (user: "si en caso de que todo este bien has eso").
