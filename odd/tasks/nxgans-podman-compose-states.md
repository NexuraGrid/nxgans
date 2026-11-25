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

- [x] T1 (S1) Podman end-to-end review on a real host, findings to ROADMAP/fixes — route: inline (no writer reason) — done on a disposable Podman lab; findings in `ROADMAP.md` (branch `docs/podman-review`); no code fixes yet (each follow-up needs its own decision)
- [ ] T2 (S2, S2a, S2b) compose provider selection — route: inline — pending (needs product decision on the option name and mechanism)
- [ ] T3 (S3, S3a) more state values — route: inline — pending (needs product decision on which values per resource)
- [x] T0 (S1-S3) record the items in `ROADMAP.md` — inline — commit 261eb16 "docs(roadmap): podman review, compose provider selection and more state values" (PR #71)

## Log

- L1 (2026-11-25, user): "Bueno esa bien, otra cosa lo de los comandos ya funciona asi que eso podria correr lo de docker, pero hay que hacer algo asi que anota revisar podman y su funcionalidad, poder selecionar un provedor de compose esto porque muchos utilizan podman pero utilizan docker compose como gestor de compose espero me entiendas anota eso, tambein agrega que asi como existe  state: absent debemos agregar asi en stae creo oras funcionaldaides que serian de utilidad no deberia ser la unica anota todo eso y subelo al repo por favor"
- L2 (2026-11-25, user): "Puedes escribirlo en el roadmap y el odd"
- L3: Checked before writing: none of `compose_provider`, `PODMAN_COMPOSE_PROVIDER`, `state: stopped|latest|restarted` exist in `internal/`. `container_runtime: docker|podman|nerdctl` already exists (ROADMAP Done), so PR #39 (design-only runtime selection) is outdated. ROADMAP items merged in PR #71.
- L4: Next step: T1 (review Podman on a real host); T2 and T3 start with one product question each.
- L5 (2026-11-25, user): "Ok vamos con el T1"; host chosen: "Disposable container (Recommended)" (privileged `quay.io/podman/stable` with sshd via local Docker, root = rootful, user `podman` = rootless).
- L6 (2026-11-25): T1 results with Podman 6.2, docker-compose 5.7.1 and podman-compose 1.6.0. Works (rootful, and user `podman` with `become: true`): containers (env file values with `$`, `#`, quotes kept), uploaded stacks, repo stacks (`dockersamples/example-voting-app`, `docker-compose.images.yml`), second `plan` = no changes, drift repaired (stopped container -> start; removed service -> `start stopped services cache`; spec change -> recreate/update), `state: absent` removes containers, networks, `/opt/nxgans/compose/<name>`, env files (named volumes kept, documented). podman-compose: same, and the documented limit confirmed (a service removed from the file keeps running, `plan` shows no changes).
- L7 (2026-11-25): T1 findings (recorded in ROADMAP): (a) rootless not supported: without become, `/etc/nxgans` and `/opt/nxgans` uploads fail with Permission denied and repos fail with `runuser: may not be used by non-root users`; with become the containers land in root's Podman; (b) `plan` does not detect a missing `podman.socket` or a missing provider (`looking up compose provider failed`), only `apply` fails (ties to S2b); (c) after a failed `up`, `plan` says `update stack (compose file or env changed)` because the stack dir exists from the upload (`compose.go:137`; `.nxgans-spec` is written only after `up`, `compose.go:166`); (d) failed `compose up` summary is its first output line (progress), not the error; (e) no timeout on `compose up`: a healthcheck that never passes hangs `apply`. Not Podman-specific: a repo without `owner` also reports a confusing `repo-key[...]: invalid user name ""`.
- L8 (2026-11-25): lab-only issues, not nxgans: no systemd (healthchecks needed a manual `podman healthcheck run` loop, socket started with `podman system service`), nested netavark nftables (`firewall_driver="none"`), lock mismatch after restarting the lab (`podman system renumber`), example app's redis healthcheck in the nested network. Lab container, image and scratch removed.
- L9: Next: decide which T1 follow-ups to fix (rootless: document rootful-only vs support), then T2 (its plan check covers finding b) and T3.
- L10 (2026-11-25, user): "ok vamos con  Te recomiendo documentarlo como solo rootful ahora" (docs only; the clear `plan` error stays as a ROADMAP idea). Done: `docs/state/containers.md` (runtime table + "Podman is rootful only" note), `docs/setup-guide.md` step 6.3, `docs/troubleshooting.md` row for `Permission denied` / `runuser`; ROADMAP item rewritten as "documented as rootful-only", rootless support kept as a separate future feature.
- L11 (2026-11-25, user): "Haslo por favor y lugo pushea y abres pr". nexuradocs mirror on `docs/nxgans-podman-rootful` (commit f956e6b: containers, setup-guide, troubleshooting, roadmap gets the PR #71 items + follow-ups; `npm run build` OK, 70 pages). PRs: NexuraGrid/nxgans#78, NexuraGrid/nexuradocs#18 (created through the REST API: `gh pr create` failed with GraphQL 502).
