# Commands

`commands` runs shell commands for what no other section covers: migrations, cache clears, a project's own
script. Each command must say **when** it runs, so `plan` keeps showing only what will really happen.

```yaml
commands:
  - name: migrate
    run: docker compose -p notes exec -T app node dist-server/migrate.js
    dir: /srv/notes
    on_change:                       # IDs exactly as plan prints them
      - compose[notes]
  - name: seed
    run: ./scripts/seed.sh && touch .seeded
    dir: /srv/shop
    user: deploy                     # runuser; needs become
    unless: test -f .seeded          # skipped while this succeeds
  - name: warm-cache
    run: curl -fsS http://127.0.0.1:3000/ >/dev/null
    always: true                     # every apply
  - name: rebuild-shop
    run: docker compose -p shop -f /opt/nxgans/compose/shop/compose.yaml up -d --build --force-recreate
    manual: true                     # only with: nxgans run rebuild-shop
```

| Field | Meaning |
|-------|---------|
| `name` | command name: letters, digits, `_`, `.` and `-` |
| `run` | the shell command |
| `dir` | absolute working directory |
| `user` | run as this user (with `runuser`; needs `become`) |
| `unless` | a check; the command runs only when it exits non-zero |
| `on_change` | resource IDs; the command runs only when one of them changed earlier in the same run |
| `always` | `true` to run on every apply |
| `manual` | `true` to run it only when asked, with `nxgans run <name>` |

## When a command runs

| Field | Runs when | `plan` shows |
|-------|-----------|--------------|
| `on_change` | one of these resources changed earlier in the same run (in `plan`: has pending changes; in `apply`: was applied) | `run (compose[notes] changed)` |
| `unless` | the check exits non-zero | `run (unless check failed)` |
| both | a resource changed **and** the check fails | `run (<id> changed)` |
| `always: true` | every apply | `run (always)` |
| `manual: true` | only with `nxgans run <name>` | nothing (`nxgans run` prints `run (manual)`) |

- A command with none of them is an error. `always` and `manual` cannot be combined with the others.
- `on_change` takes resource IDs as `plan` prints them: `repo[/srv/app]`, `compose[shop]`,
  `env-file[/srv/app/.env]`, `template[/etc/app.conf]`, `command[other]`. An unknown ID, or one that runs
  later, is an error.
- In YAML, write `on_change` as a block list or quoted (`["compose[shop]"]`): `[compose[shop]]` is not valid
  YAML.

## Manual commands: `nxgans run`

One-off actions (restart a container, rebuild a stack now, clear a cache) are not a state, so they do not belong
in `apply`. Declare them with `manual: true` and run them when you want:

```sh
nxgans run rebuild-shop -i inventory.yaml -s state.yaml --host web1
nxgans run -i inventory.yaml -s state.yaml --group web restart-api rebuild-shop   # several, in state order
```

```text
== web1 (10.0.0.5)
  ~ command[rebuild-shop]: run (manual)
web1: 1 change(s) applied
```

- `nxgans run` takes the same flags as `apply` (`--host`, `--group`, `--secrets`, `--ask-become-pass`, `-v`) and
  runs only the named commands: nothing else of the state is planned or applied.
- The names are commands with `manual: true`; another name is an error (`no command "x" in the state`, or
  `command "x" is not manual`).
- `on_change` cannot point to a manual command: it never runs during `apply`.
- On a Podman host with `compose_provider`, run the same provider in the command
  (`PODMAN_COMPOSE_PROVIDER=podman-compose podman compose ...`): another provider names the containers
  differently and creates a second copy of the stack.

## Rules

- `run` and `unless` go through `sh` (not the login shell), in `dir`, as `user` when set.
- `unless` also runs during `plan`, so it must only read. It sees the host as it is before `apply`: when an
  earlier resource of the same run changes what it checks (a container `apply` starts), `apply` can run a
  command `plan` did not show.
- `run` and `unless` are [templates](../templating.md) like every state value with `{{`, so a docker or podman
  `--format` must escape its braces: `podman inspect -f '{{"{{"}}.State.Status}}' api` reaches the host as
  `podman inspect -f '{{.State.Status}}' api`. Without the escape the state fails to load
  (`can't evaluate field State in type templating.Data`).
- Do not stop or remove with a command what another section manages: `containers` starts the container again on
  the next `apply`, and the command stops it again, every run. Use `state: stopped` (or `absent`) on the
  container or stack instead ([containers](containers.md)).
- Commands run after every other resource (before groups are removed), in file order, so one may react to an
  earlier one.
- A failing command is reported like any failed resource; the next resources still run. A command whose
  `on_change` resource failed does not run.
- `run` and `unless` appear in commands and in `plan -v`, so `{{ secret }}` is refused there. Read secrets
  from a file the state manages ([templates](templates.md), [env_files](edits.md)) instead.
- Not supported on Windows hosts yet.

## Errors

| You see | Fix |
|---------|-----|
| `needs unless, on_change, always: true or manual: true (a command that runs on every apply must say so)` | add one of them |
| `manual cannot be combined with always, unless or on_change` | keep only `manual` |
| `on_change "command[x]" is a manual command (...)` | a manual command only runs with `nxgans run`; react to another resource |
| `no command "x" in the state` / `command "x" is not manual (...)` | `nxgans run` only runs commands with `manual: true` |
| `always cannot be combined with unless or on_change` | keep only `always`, or drop it |
| `needs run` | add `run` |
| `dir must be absolute and canonical` | use an absolute path without `..` or a trailing `/` |
| `on_change "x" is not a resource in this state (...)` | copy the ID from `plan` output |
| `on_change "x" runs after it` | a command can only react to resources that run before it, or to an earlier command |
| `cannot run the unless check: ...` | fix the check or its `dir`/`user` |
