# nxgans MVP (agentless)

Objective: first version of an in-house, Ansible-inspired config management tool in Go. Branch: `feat/mvp-agentless`. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: Written in Go. Start agentless (SSH), "dejando la puerta para despues hacer lo del agente": Transport is a port; modules never know how they reach the server.
- S2: Load an inventory (at least one server) and a YAML desired-state file.
- S3: Connect to the server over SSH.
- S4: Module `user`: create users and assign groups.
- S5: Module `file`: owner, group and mode of files such as `.env` and `.htaccess`.
- S6: Module `sudoers`: which commands each user may run with sudo.
- S7: Module `group`: e.g. remove a user from the `docker` group.
- S8: Commands `nxgans plan` (show what would change, touch nothing) and `nxgans apply` (apply changes).
- S9: Idempotent: running apply twice produces no changes the second time.
- S10: "anota lo que dejamos afuera por ahora para saber despues con que seguir" → `ROADMAP.md`.

## Tasks

- [x] T1 (S1, S9) domain + ports + engine (plan/apply) with fake transport — inline — 8ab7d8e
- [x] T2 (S4, S7) modules user, group — inline — c7c0fd2
- [x] T3 (S5, S6) modules file, sudoers — inline — 7b4bc38
- [x] T4 (S3) SSH transport adapter + sudo become — inline — e9df95e
- [x] T5 (S2, S8, S10) YAML loader, CLI plan/apply, README, ROADMAP — inline — commit "feat(cli)" (HEAD of branch)

Route evidence: single sequential feature, no parallel disjoint units, no context backstop → no Writer trigger; parent works inline.

## Log

- L1 (2026-11-11, user): "Ok vamos con esta primera version anota lo que dejamos afuera por ahora para saber despues con que seguir"
- L2: Accepted MVP: inventory + YAML state, SSH, modules user/file/sudoers/group, `plan`/`apply`. Out of scope: agent, web UI, docker module, package module, app config templates.
- L3: Go module path set to `nxgans` (placeholder).
- L4: T1 GREEN: go test ./internal/engine ok (RED was build failure, no engine). YAML loader moved to T5 because it builds module resources.
- L5 (2026-11-11, user): "mira ya cree el repo: https://github.com/NexuraGrid/nxgans.git" → module path renamed to `github.com/NexuraGrid/nxgans`, remote `origin` added locally. No push (not requested).
- L6: Commits blocked: git has no user.name/user.email configured on this machine. All tasks implemented; work-unit commits pending identity.
- L7: Evidence: RED (build failure) observed before each package; `go vet ./...` clean; `go test ./...` 6 packages ok. E2E against Debian 12 sshd container: plan 8 changes → apply 8 applied → plan "no changes" (S9). Verified juan gets "Permission denied" writing .env (root:www-data 640), juan not in docker, sudo -l shows only `/usr/bin/systemctl restart nginx`.
- L8: Next step: configure git identity, create work-unit commits, user decides push. Then pick from ROADMAP.md.
- L9: Independent verifier (high risk, item 2): S1–S10 PASS with 2 blockers. B1 symlink race in file module (stat in plan, chown/chmod later; chmod follows links) → fix: chown/chgrp -h + refuse when any parent dir is writable by non-root. B2 unescaped `#` in sudoers command truncates rule to "any arguments" → escape `#`. Also fixed advisories A1 (SSH handshake deadline + ctx cancel) and A4 (duplicate entries rejected). A2, A3, A5, A6 moved to ROADMAP; A7 documented in README.
- L10: Correction batch GREEN: RED observed for new tests; `go test -count=1 ./...` 6 pkgs ok; E2E rerun: apply 8 → plan "no changes"; with /var/www/app owned by juan, plan refuses the .env entry (exit 1). Recheck limited to B1/B2 requested from verifier.
- L11: Verifier recheck: B1 FIXED, B2 FIXED (`go test -count=1 ./...` 6 pkgs ok). Hardening from its advisory: non-canonical file paths (`..`, `//`, trailing `/`) rejected so the parent check matches the path used. Advisory kept: root-owned symlinked ancestors (e.g. /var/run) are refused (safe false positive) → ROADMAP.
- L12 (2026-11-11, user): "MauricioJC3 a.mauriciojc03@gmail.com" → repo-local git identity set; work-unit commits created on feat/mvp-agentless. Push not requested.
