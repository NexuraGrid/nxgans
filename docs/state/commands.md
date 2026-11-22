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

## When a command runs

| Field | Runs when | `plan` shows |
|-------|-----------|--------------|
| `on_change` | one of these resources changed earlier in the same run (in `plan`: has pending changes; in `apply`: was applied) | `run (compose[notes] changed)` |
| `unless` | the check exits non-zero | `run (unless check failed)` |
| both | a resource changed **and** the check fails | `run (<id> changed)` |
| `always: true` | every apply | `run (always)` |

- A command with none of them is an error. `always` cannot be combined with the others.
- `on_change` takes resource IDs as `plan` prints them: `repo[/srv/app]`, `compose[shop]`,
  `env-file[/srv/app/.env]`, `template[/etc/app.conf]`, `command[other]`. An unknown ID, or one that runs
  later, is an error.
- In YAML, write `on_change` as a block list or quoted (`["compose[shop]"]`): `[compose[shop]]` is not valid
  YAML.

## Rules

- `run` and `unless` go through `sh` (not the login shell), in `dir`, as `user` when set.
- `unless` also runs during `plan`, so it must only read.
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
| `needs unless, on_change or always: true (a command that runs on every apply must say so)` | add one of them |
| `always cannot be combined with unless or on_change` | keep only `always`, or drop it |
| `needs run` | add `run` |
| `dir must be absolute and canonical` | use an absolute path without `..` or a trailing `/` |
| `on_change "x" is not a resource in this state (...)` | copy the ID from `plan` output |
| `on_change "x" runs after it` | a command can only react to resources that run before it, or to an earlier command |
| `cannot run the unless check: ...` | fix the check or its `dir`/`user` |
