# nxgans TUI

Objective: optional terminal UI to run plan/apply and edit the inventory; the existing CLI keeps working unchanged. Branches: `feat/tui-app-service` (PR1: T1+T2), `feat/tui-command` (PR2: T3), `feat/tui-inventory-edit` (PR3: T4+T5), each based on the previous. Delivery: ask-on-risk, chain `stacked-to-main`. Test runner: `go test ./...`.

## Specs

- S1: "que las cosas siguan funcionando como esta y que si la persona quiere seguirlo utilziando como esta lo haga" → `plan`, `apply` and `secrets` keep their flags, output and exit codes; existing CLI tests stay green unchanged.
- S2: "si quiere la ui la utilize pero que no sea obligatorio utilziar la UI solo que sea otro medio un agregado" → the TUI is a separate command (`nxgans tui`) and a separate driving adapter; nothing else depends on it.
- S3: "para ver y ejecutar plan/apply" → from the TUI the user picks hosts (all, one host, or a group), runs plan, sees each host's changes and errors, confirms and runs apply, and sees per-resource progress while it runs.
- S4: "también para editar inventarios" → the TUI opens the inventory in `$VISUAL`/`$EDITOR` (fallback `vi`), validates it after saving, shows errors and offers to edit again; a valid inventory is reloaded into the TUI.
- S5: Plan/apply orchestration (load inventory, secrets, state, host selection, render, dial, run) lives in one application service shared by the CLI and the TUI (no duplicated logic).

## Tasks

- [x] T1 (S1, S5) extract `internal/app` service; CLI uses it — inline — 602f49b
- [ ] T2 (S3, S5) per-resource progress callback in engine/app (optional, CLI unaffected) — inline — commit "feat(engine): report each resource as it finishes"
- [x] T3 (S2, S3) `nxgans tui` command with Bubble Tea: host selection, plan, review, confirm, apply — inline — commit "feat(tui): add optional terminal UI for plan and apply"
- [x] T4 (S4) inventory edit from the TUI with `$EDITOR` + validation + reload — inline — commit "feat(tui): edit the inventory from the terminal UI"
- [x] T5 (S1-S4) README/help docs — inline — commit "docs(tui): document the optional terminal UI"

Route evidence: single sequential feature, no parallel disjoint units, no context backstop → no Writer trigger; parent works inline. Forecast ~900 authored lines → over 400; chain strategy to be asked before the slice that crosses it.

## Log

- L1 (2026-11-16, user): "Hola como estas espero que bien, mira como para seguir con lo que tenemos no se si podamos hacer una interfaz  Ui en terminal para utilizar lo hecho me entiendes no se que opinas de la idea ?"
- L2 (2026-11-16, user): "Si claramente la idea es que las cosas siguan funcionando como esta y que si la persona quiere seguirlo utilziando como esta lo haga o si quiere la ui la utilize pero que no sea obligatorio utilziar la UI solo que sea otro medio un agregado,  la quiero por ahora para :  para ver y ejecutar plan/apply,  también para editar inventarios"
- L3 (2026-11-16, user): accepted recommendation "$EDITOR + validación" over forms for inventory editing: "Ok vamos con eso que me recomiendas".
- L4: Exploration: engine.Plan/Apply already return `domain.HostReport` (no printing); orchestration lives in `cli.Run` (internal/cli/cli.go:45-140). `runEditor` exists in internal/cli/secrets_edit.go:225.
- L5: Decision: TUI takes the same `-i -s --secrets --age-key --ask-ssh-pass --ask-become-pass` flags; passwords are prompted before the TUI starts. Dependency added: Bubble Tea (Risk item 5).
- L6: T1: RED (build failure, no internal/app) → GREEN; `go vet ./...` clean; `go test -count=1 ./...` all ok; CLI tests unchanged. Commit 602f49b. Assess (untracked `.atl/` excluded): medium, review_due false (under_budget).
- L7: T2: RED (PlanNotify/ApplyNotify and Events.Resource undefined) → GREEN; full suite ok. Running count 532 + T2 > 400 → ask-on-risk: chain strategy asked before committing T2.
- L8 (2026-11-16, user): "vamos con tu recomendacion" → chain strategy `stacked-to-main`. Slices: PR1 T1+T2 (~600 lines; T1 alone is ~530 and cohesive, ~110 of them moved code → `size:exception` recommended), PR2 T3, PR3 T4+T5. Branch `feat/tui` renamed to `feat/tui-app-service`.
- L9: T3 on `feat/tui-command`: Bubble Tea v2.1.1 + Lip Gloss v2.1.1 (`charm.land/...`). internal/tui model tested through `Update()`/`View()`: targets list, plan without applying, connection failure, confirm decline/accept, nothing to apply, quit, esc back. CLI `tui` tests: flags required, hosts+passwords handed over without dialing, TUI error → exit 1. RED exception: TUI tests and model were written in one step, so no separate RED run was observed. `go vet ./...` clean; `go test -count=1 -race ./...` all ok. PTY smoke run of the binary with examples: list rendered, `j` moves, `q` exits 0.
- L10: T4 on `feat/tui-inventory-edit`: RED observed (tui.New signature, EditorCommand undefined) → GREEN. Edit runs on a copy next to the inventory (relative paths resolve the same), validated with LoadInventory; valid+changed → renamed over the inventory keeping its mode, session reloaded; invalid → error screen (inventory untouched), `e` reopens the same copy, `esc` discards; no changes / editor failure leave the file. CLI loader reuses passwords on reload (prompted once). `go test -count=1 -race ./...` all ok; PTY smoke with a fake $VISUAL: cache1 added, "Inventory saved and reloaded.", no copies left. Advisory: a symlinked inventory is replaced by a regular file on save.
- L11: T5: README "Terminal UI (optional)" section and architecture entries; `nxgans` usage already lists `tui` (T3).
- L12: Independent verifier (whole feature, baseline main): S1-S5 PASS, 0 blockers. S1: 14 usage/error cases byte-identical vs baseline except the usage text listing `tui`. Advisories: A1 ctrl+c during apply quits without cancelling the run; A2 run goroutine blocks after quit (process exits); A3 running screen does not scroll; A4 `nxgans tui` exits 0 even after a failed apply; A5 failed reload keeps old host list (notice shown); A6 editor failure on re-edit discards pending changes; A7 save replaces the file (owner, hard links, symlink not kept). Pending: user decision on advisories; native review of PR3 (assess high, review_due).
- L13 (2026-11-16, user): granted native review of PR3 ("1"). Lenses risk, resilience, reliability → approved, acknowledged, authority burned (lineage review-0e8c61f06d1e6de5). 8 non-blocking findings: reload commits the file before the full app.Open check (R3/R4); editor failure on re-edit drops the pending copy (R3/R4, = A6); rename drops owner/links/symlink (R1, = A7); become-password reuse on reload untested, and a become host added by an edit gets no sudo password if none was asked at start (R3); one shared password per reload (R1, matches existing single-prompt design); reload test ignores a WriteFile error (R3). Pending: user decides which advisories to fix; push/PRs are user decisions.
