# nxgans roadmap: package, docker, templates

Objective: next ROADMAP items after the MVP. Branches: `feat/package-module`, then `feat/docker-modules` stacked on it. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "el módulo package (instalaciones)": install/remove system packages so installs stay centralized. apt (Debian/Ubuntu) first; optional exact version.
- S2: "el módulo docker" — user answer: "todo esto: contenedores sueltos (imagen, puertos, volúmenes, variables, como un docker run), o stacks de docker compose (un compose.yaml por app que nxgans sube y levanta)".
  - S2a: `containers`: image, ports, volumes, env (variables), restart, command; recreate when the desired spec changes; start when stopped; `absent` removes.
  - S2b: `compose`: one `compose.yaml` per app, uploaded by nxgans and brought up (`docker compose up -d`); re-applied when the file or its env changes; starts stopped services; `absent` runs `down`.
  - S2c (assumption, security): env values must never appear in command lines (visible in `ps`): sent over stdin into 0600 files.
- S3: "las plantillas de .env y .htaccess" — secrets decision: "Va hacer archivo local ya que la idea es que sea asi, pero se tiene quedejar la puerto a poder utilizar otras formas pero por ahora 1 archivo local o varios archivos locales".
  - S3a: secrets come from one or several local files (YAML); a `Secrets` port allows other backends later.
  - S3b: `templates` resource renders a local template (Go text/template) with vars and `secret "key"` and writes it to the host with owner/group/mode; content travels over stdin; idempotent (content hash + perms).
  - S3c (assumption): later secrets files override earlier ones; a secrets file readable by group/others is refused (like ssh keys); missing secret keys fail the run.

## Tasks

- [x] T1 (S1) package module (apt) + YAML `packages` section + docs — inline — commit "feat(modules): add apt package module"
- [x] T2 (S2c) transport stdin uploads (port + ssh + become + engine) — inline — commit "feat(core): upload files over stdin"
- [x] T3 (S2a) containers module — inline — commit "feat(modules): add docker containers and compose stacks"
- [x] T4 (S2b) compose module — inline — same commit (shared loader/CLI wiring)
- [x] T5 (S3a, S3c) secrets port + local YAML files adapter — inline — commit "feat(secrets)"
- [x] T6 (S3b) templates resource + CLI `--secrets` + docs — inline — commit "feat(templates)"

Route evidence: sequential units, no parallel disjoint writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "haslo sube lo hehco a github y continuemos con lo siguiente en el roadmap - Lo siguiente está en ROADMAP.md: el módulo package (instalaciones), el módulo docker y las plantillas de .env y .htaccess."
- L2: Pushed `main` (fast-forward to MVP, was empty on GitHub) and `feat/mvp-agentless` to origin.
- L3: T1 evidence: RED observed (modules, yaml); `go test -count=1 ./...` 6 pkgs ok. E2E Debian 12 container with apt lists deleted: plan shows install nginx + remove telnet → apply ok (retry after apt-get update worked) → plan "no changes"; dpkg: nginx installed, telnet not-installed. Packages run first (installing can create users/groups).
- L4 (2026-11-11, user): "todo esto: contenedores sueltos (imagen, puertos, volúmenes, variables, como un docker run), o stacks de docker compose (un compose.yaml por app que nxgans sube y levanta)?," → both. Branch feat/docker-modules stacked on feat/package-module (not merged yet).
- L5: T2 evidence: RED (vet: undefined domain.Upload / RunInput); GREEN `go test -count=1 ./...` 6 pkgs ok; engine test asserts secret never appears in any command line.
- L6: T3/T4 evidence: RED observed (modules, yaml, cli); `go test -count=1 ./...` 6 pkgs ok. E2E sshd container + docker 27 CLI/compose plugin over host socket: create (2 changes) → plan no changes; env files 0600 root; APP_SECRET and DB_HOST interpolation correct; manual stop → "start container" / "start stopped services worker"; rotate secrets → recreate/update, new values live; absent → removed incl. env files and stack dir; plan no changes after each step.
- L7: Verifier (high risk, item 2): S2a PASS, S2c PASS, S2b FAIL — blocker: compose .env written unquoted, dotenv parser changed values (`pa$word`→`pa`, ` #` cut, quotes stripped, spaces trimmed). Fix: single-quoted values with `\'` escape; probed `docker compose config`: only `\'` is special inside single quotes, so values ending with `\` or containing `\'` are rejected. Also fixed A4 (regex-escaped name filter) and A3 partial (paused → unpause). A1 documented (absent deletes relative bind-mount data); A2/A3-restarting/A5/A6/A7 → ROADMAP.
- L8: Verifier recheck: S2b FIXED (docker compose config + runtime `env` show literal values incl. `pa$word #x`, `${HOME}`, quotes, tabs, spaces). `go test -count=1 ./...` 6 pkgs ok. T5 (templates) still blocked on secrets-storage decision.
- L9 (2026-11-11, user): "Va hacer archivo local ya que la idea es que sea asi, pero se tiene quedejar la puerto a poder utilizar otras formas pero por ahora 1 archivo local o varios archivos locales, otra cosa he escuchado que se pueden utilizar .yaml o .toml o estoas pero no se si es en la configuracion o que" → explained YAML/TOML are file formats; recommended YAML for everything, TOML possible later as another loader. Branch feat/templates stacked on feat/docker-modules.
- L10: T6 evidence: RED observed (modules, templating, yaml, cli); `go test -count=1 ./...` 8 pkgs ok. E2E Debian sshd: 0644 secrets file refused; .env + .htaccess rendered (vars, layered secrets, `pa$word #prod` literal), root:www-data 640/644; plan again "no changes"; juan "Permission denied" reading .env; manual chmod 666 → only "mode 666 -> 0640"; rotated secret → content update, perms kept, then "no changes". `*.secrets.yaml` gitignored.
- L11: Verifier (high risk, item 2): S3b PASS; S3a/S3c FAIL — B1 secrets decoded via map[string]any changed values (`0123`→`83`, `0x1F`→`31`, `1e6`→`1e+06`, dates); B2 `regular empty file` refused. Correction batch: secrets read from yaml.Node literal scalars, non-string keys and dotted-key collisions rejected, malformed YAML errors no longer quote content (A4, A5); templates accept empty files, hash via `sha256sum < path` (A1), chmod re-applied after chown for setuid/setgid modes (A2). RED observed (9 tests); `go test -count=1 ./...` 8 pkgs ok; E2E: empty .htaccess overwritten, plan again "no changes". A3/A6/A7 → ROADMAP.
- L12: Verifier recheck: B1 FIXED (literal values incl. 0123/0x1F/1e6/dates/blocks; aliases, merge keys, int keys, duplicates rejected; no content echoed), B2 FIXED (empty file accepted, `sha256sum <` hash correct). `go test -count=1 ./...` 8 pkgs ok. Advisory: `!!binary` returns base64 text. All tasks of this feature done; push pending user decision.
