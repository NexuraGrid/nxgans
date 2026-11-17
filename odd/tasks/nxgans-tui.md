# nxgans TUI

Objective: optional terminal UI to run plan/apply and edit the inventory; the existing CLI keeps working unchanged. Branch: `feat/tui`. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "que las cosas siguan funcionando como esta y que si la persona quiere seguirlo utilziando como esta lo haga" → `plan`, `apply` and `secrets` keep their flags, output and exit codes; existing CLI tests stay green unchanged.
- S2: "si quiere la ui la utilize pero que no sea obligatorio utilziar la UI solo que sea otro medio un agregado" → the TUI is a separate command (`nxgans tui`) and a separate driving adapter; nothing else depends on it.
- S3: "para ver y ejecutar plan/apply" → from the TUI the user picks hosts (all, one host, or a group), runs plan, sees each host's changes and errors, confirms and runs apply, and sees per-resource progress while it runs.
- S4: "también para editar inventarios" → the TUI opens the inventory in `$VISUAL`/`$EDITOR` (fallback `vi`), validates it after saving, shows errors and offers to edit again; a valid inventory is reloaded into the TUI.
- S5: Plan/apply orchestration (load inventory, secrets, state, host selection, render, dial, run) lives in one application service shared by the CLI and the TUI (no duplicated logic).

## Tasks

- [ ] T1 (S1, S5) extract `internal/app` service; CLI uses it — inline
- [ ] T2 (S3, S5) per-resource progress callback in engine/app (optional, CLI unaffected) — inline
- [ ] T3 (S2, S3) `nxgans tui` command with Bubble Tea: host selection, plan, review, confirm, apply — inline
- [ ] T4 (S4) inventory edit from the TUI with `$EDITOR` + validation + reload — inline
- [ ] T5 (S1-S4) README/help docs — inline

Route evidence: single sequential feature, no parallel disjoint units, no context backstop → no Writer trigger; parent works inline. Forecast ~900 authored lines → over 400; chain strategy to be asked before the slice that crosses it.

## Log

- L1 (2026-11-16, user): "Hola como estas espero que bien, mira como para seguir con lo que tenemos no se si podamos hacer una interfaz  Ui en terminal para utilizar lo hecho me entiendes no se que opinas de la idea ?"
- L2 (2026-11-16, user): "Si claramente la idea es que las cosas siguan funcionando como esta y que si la persona quiere seguirlo utilziando como esta lo haga o si quiere la ui la utilize pero que no sea obligatorio utilziar la UI solo que sea otro medio un agregado,  la quiero por ahora para :  para ver y ejecutar plan/apply,  también para editar inventarios"
- L3 (2026-11-16, user): accepted recommendation "$EDITOR + validación" over forms for inventory editing: "Ok vamos con eso que me recomiendas".
- L4: Exploration: engine.Plan/Apply already return `domain.HostReport` (no printing); orchestration lives in `cli.Run` (internal/cli/cli.go:45-140). `runEditor` exists in internal/cli/secrets_edit.go:225.
- L5: Decision: TUI takes the same `-i -s --secrets --age-key --ask-ssh-pass --ask-become-pass` flags; passwords are prompted before the TUI starts. Dependency added: Bubble Tea (Risk item 5).
