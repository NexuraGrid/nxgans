# nxgans: Podman review, compose provider selection, more state values

Objective: planned work recorded in `ROADMAP.md` (Next), not started. Branch: one per task when implemented. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "revisar podman y su funcionalidad": review Podman support end to end on a real host (containers, compose stacks from a repo, rootless vs rootful, `plan` output after `apply`). Docker is the runtime already used in production ("lo de los comandos ya funciona asi que eso podria correr lo de docker").
- S2: "poder selecionar un provedor de compose esto porque muchos utilizan podman pero utilizan docker compose como gestor de compose": choose the compose tool separately from the container runtime.
  - S2a (assumption): an inventory option such as `compose_provider: docker-compose|podman-compose`; today `podman compose` picks `docker-compose` or `podman-compose` on its own (`internal/modules/compose.go`). To evaluate: pass it through `PODMAN_COMPOSE_PROVIDER` or call the provider directly.
  - S2b (assumption): `plan` refuses a provider that is missing on the host.
- S3: "asi como existe  state: absent debemos agregar asi en stae creo oras funcionaldaides que serian de utilidad no deberia ser la unica": add more `state` values besides `absent`.
  - S3a (assumption, candidates to evaluate per resource): `compose` `state: stopped` (down without removing the stack directory) and a forced rebuild/recreate when the repo commit did not move (`state: restarted` or a `--recreate` flag); `containers` `state: stopped`; `packages` `state: latest`; `repos` pinned to the current commit (stop following `ref`).

## Tasks

- [ ] T1 (S1) Podman end-to-end review on a real host, findings to ROADMAP/fixes — route: inline (no writer reason) — pending
- [ ] T2 (S2, S2a, S2b) compose provider selection — route: inline — pending (needs product decision on the option name and mechanism)
- [ ] T3 (S3, S3a) more state values — route: inline — pending (needs product decision on which values per resource)
- [x] T0 (S1-S3) record the items in `ROADMAP.md` — inline — commit 261eb16 "docs(roadmap): podman review, compose provider selection and more state values" (PR #71)

## Log

- L1 (2026-11-25, user): "Bueno esa bien, otra cosa lo de los comandos ya funciona asi que eso podria correr lo de docker, pero hay que hacer algo asi que anota revisar podman y su funcionalidad, poder selecionar un provedor de compose esto porque muchos utilizan podman pero utilizan docker compose como gestor de compose espero me entiendas anota eso, tambein agrega que asi como existe  state: absent debemos agregar asi en stae creo oras funcionaldaides que serian de utilidad no deberia ser la unica anota todo eso y subelo al repo por favor"
- L2 (2026-11-25, user): "Puedes escribirlo en el roadmap y el odd"
- L3: Checked before writing: none of `compose_provider`, `PODMAN_COMPOSE_PROVIDER`, `state: stopped|latest|restarted` exist in `internal/`. `container_runtime: docker|podman|nerdctl` already exists (ROADMAP Done), so PR #39 (design-only runtime selection) is outdated. ROADMAP items merged in PR #71.
- L4: Next step: T1 (review Podman on a real host); T2 and T3 start with one product question each.
