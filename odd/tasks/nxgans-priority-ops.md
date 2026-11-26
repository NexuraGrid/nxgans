# nxgans: top priority, CI, parallel hosts and ssh-agent, plan exit codes, compose up timeout

Objective: planned work at the top of `ROADMAP.md` ("Priority"), not started. Order: T1, T2, T3, T4. Branch: one per task when implemented. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "CI. Hoy ningún PR corre checks. Mergeaste el #85 confiando solo en tests locales. Es lo más barato y lo más importante." Today the repo has no `.github/` and PRs show "no checks reported".
  - S1a (assumption): a GitHub Actions workflow that runs `go vet ./...` and `go test ./...` on every pull request and on pushes to `main`.
- S2: "--parallel y ssh-agent. Con más de 5 o 10 hosts, aplicar uno por uno y sin agente se vuelve molesto." Today hosts run one by one, and keys are read from files only (no `SSH_AUTH_SOCK` support in `internal/`).
  - S2a: `--parallel` for `plan` and `apply` (L5): default 1, output exactly as today. With `--parallel N` (N > 1) up to N hosts run at once; the output of each host is kept and printed whole when that host finishes, in the order hosts finish; a final summary lists every host in inventory order. N < 1 is a usage error. Assumption: `nxgans run` takes the flag too (same code path); the TUI stays one host at a time.
  - S2b: ssh-agent support (and encrypted keys, already listed under "Improvements").
- S3: "plan --detailed-exitcode. Es lo que permite usarlo en pipelines y detectar drift automáticamente."
  - S3a (assumption, Terraform convention): exit 0 = no changes, 2 = changes pending, 1 = error.
- S4: "Timeout en compose up. Un healthcheck que nunca pasa deja apply colgado para siempre. Eso es un riesgo en producción." Today `internal/modules/compose.go` has no timeout (ROADMAP "Podman review follow-ups", L7 (e) of `nxgans-podman-compose-states.md`).

## Tasks

- [x] T1 (S1, S1a) CI workflow: vet and tests on PRs and `main` (Risk: item 5, CI) — inline — branch `ci/go-checks`
- [ ] T2 (S2, S2a, S2b) — inline (no writer reason) — T2a `--parallel` done (9d8661e, verifier PASS), T2b ssh-agent pending — `--parallel` hosts, then ssh-agent; starts with one product question (default value of `--parallel`, output order) (Risk: item 4, concurrency)
- [ ] T3 (S3, S3a) `plan --detailed-exitcode`
- [ ] T4 (S4) timeout for `compose up`; starts with one product question (default value, configurable per stack)

## Log

- L1 (2026-11-25, user): "Ok por favor, anotame en el ODD como prioridad mayor esto: 1. CI. Hoy ningún PR corre checks. Mergeaste el #85 confiando solo en tests locales. Es lo más barato y lo más importante. 2. --parallel y ssh-agent. Con más de 5 o 10 hosts, aplicar uno por uno y sin agente se vuelve molesto. 3. plan --detailed-exitcode. Es lo que permite usarlo en pipelines y detectar drift automáticamente. 4. Timeout en compose up. Un healthcheck que nunca pasa deja apply colgado para siempre. Eso es un riesgo en producción. creo que es hora de encarar esos ya que son de mucha mucha utilidad asi que ponlos como prioridad"
- L2 (2026-11-25): Checked before writing: no `.github/` directory; no `parallel`, `SSH_AUTH_SOCK`, `ssh-agent` or `detailed-exitcode` in the Go code; no timeout in `internal/modules/compose.go`. The four items moved from ROADMAP "Next" and "Improvements to the current version" to a new "Priority" section at the top.
- L3: Next step: T1 (CI).
- L4 (2026-11-26, user): "Si por favor" (merge #86 and start T1). #86 merged (main e0f1478). T1: `.github/workflows/ci.yml` (pull_request, push to main; read-only token; Go from `go.mod`; `actions/checkout@v7`, `actions/setup-go@v7`, latest releases checked with `gh api`; 15 min timeout). No RED test applies (workflow file); local `go vet ./...` and `go test ./...` pass; tests that need `pwsh` or root skip themselves. Proof: the workflow run on its own PR.
- L5 (2026-11-26, user): "si" (merge #89, start T2). #89 merged (main 2de3538). Product question for `--parallel` answered: "Default 1, bloque al terminar (Recommended)" — without the flag everything stays as today (one by one, live); with --parallel N each host output is kept and printed whole when that host finishes, in the order they finish; the final summary comes in inventory order. Checked: passwords are prompted before any host runs (`cli.go:119`), proxy_command stderr is captured per connection, no shared mutable package state in `internal/`.
- L6 (2026-11-26): T2a `--parallel` inline on `feat/parallel-hosts`. RED: 5 new tests in `internal/cli/parallel_test.go` failed (flag undefined), the baseline test (no flag: one by one, live, no summary) passed before and after. GREEN: `app.ExecuteParallel` (bounded workers, events serialized with one mutex, results in host order; `Execute` = n 1, same code path as before); CLI buffers each host block and writes it in one call from HostDone, then `== summary` in inventory order. `go vet ./...`, `go test -race` on app and cli, `go test ./...` pass. Real dialer (`cmd/nxgans/main.go`) keeps no shared state per host. Docs: README, `docs/cli.md`, usage. Risk: item 4 (concurrency) → independent verifier.
- L7 (2026-11-26): Independent verifier (baseline 2de3538, candidate 9d8661e, scratch worktrees, `-race`): S2a PASS, 0 blockers. Default output byte-identical to baseline (plan, -v, apply with failures, dial errors, run, --host); at most N at once for N 1-10; each block one write, in finish order; summary in inventory order equals printReport last line (864 combinations); --parallel 0/-1/-3 exit 2 without dialing; no overlap of callbacks, per-host event order kept, cancelled context returns without deadlock. Advisories: summary line for a dial error omits the error text (shown in the block); hosts still start after cancel (as before); `porttest.FakeTransport` is not goroutine-safe (one fake per host in tests).
