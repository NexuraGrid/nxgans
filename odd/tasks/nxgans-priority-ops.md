# nxgans: top priority, CI, parallel hosts and ssh-agent, plan exit codes, compose up timeout

Objective: planned work at the top of `ROADMAP.md` ("Priority"), not started. Order: T1, T2, T3, T4. Branch: one per task when implemented. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "CI. Hoy ningún PR corre checks. Mergeaste el #85 confiando solo en tests locales. Es lo más barato y lo más importante." Today the repo has no `.github/` and PRs show "no checks reported".
  - S1a (assumption): a GitHub Actions workflow that runs `go vet ./...` and `go test ./...` on every pull request and on pushes to `main`.
- S2: "--parallel y ssh-agent. Con más de 5 o 10 hosts, aplicar uno por uno y sin agente se vuelve molesto." Today hosts run one by one, and keys are read from files only (no `SSH_AUTH_SOCK` support in `internal/`).
  - S2a: `--parallel` for `plan` and `apply`.
  - S2b: ssh-agent support (and encrypted keys, already listed under "Improvements").
- S3: "plan --detailed-exitcode. Es lo que permite usarlo en pipelines y detectar drift automáticamente."
  - S3a (assumption, Terraform convention): exit 0 = no changes, 2 = changes pending, 1 = error.
- S4: "Timeout en compose up. Un healthcheck que nunca pasa deja apply colgado para siempre. Eso es un riesgo en producción." Today `internal/modules/compose.go` has no timeout (ROADMAP "Podman review follow-ups", L7 (e) of `nxgans-podman-compose-states.md`).

## Tasks

- [ ] T1 (S1, S1a) CI workflow: vet and tests on PRs and `main` (Risk: item 5, CI)
- [ ] T2 (S2, S2a, S2b) `--parallel` hosts, then ssh-agent; starts with one product question (default value of `--parallel`, output order) (Risk: item 4, concurrency)
- [ ] T3 (S3, S3a) `plan --detailed-exitcode`
- [ ] T4 (S4) timeout for `compose up`; starts with one product question (default value, configurable per stack)

## Log

- L1 (2026-11-25, user): "Ok por favor, anotame en el ODD como prioridad mayor esto: 1. CI. Hoy ningún PR corre checks. Mergeaste el #85 confiando solo en tests locales. Es lo más barato y lo más importante. 2. --parallel y ssh-agent. Con más de 5 o 10 hosts, aplicar uno por uno y sin agente se vuelve molesto. 3. plan --detailed-exitcode. Es lo que permite usarlo en pipelines y detectar drift automáticamente. 4. Timeout en compose up. Un healthcheck que nunca pasa deja apply colgado para siempre. Eso es un riesgo en producción. creo que es hora de encarar esos ya que son de mucha mucha utilidad asi que ponlos como prioridad"
- L2 (2026-11-25): Checked before writing: no `.github/` directory; no `parallel`, `SSH_AUTH_SOCK`, `ssh-agent` or `detailed-exitcode` in the Go code; no timeout in `internal/modules/compose.go`. The four items moved from ROADMAP "Next" and "Improvements to the current version" to a new "Priority" section at the top.
- L3: Next step: T1 (CI).
