# nxgans: short secret references (`hostSecret`, `projectSecret`)

Objective: write `{{ hostSecret "MAIL_PORT" }}` and `{{ projectSecret "MAIL_PORT" }}` instead of `{{ secret (printf "%s.MAIL_PORT" .Host.Name) }}`, the project taken from the name of the state file that holds the line, so the files of two projects that share a repo stay identical. Branch `feat/project-secrets` from main; delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1 (`hostSecret`): "no podemos hacer algo para que ese print no se ponga p osea que se vea mas limpio todo" (L1). `{{ hostSecret "KEY" }}` is exactly `{{ secret "<host name>.KEY" }}`. KEY may hold dots (`hostSecret "shop-b.MAIL_PORT"`).
- S2 (`projectSecret`): "osea desde el secret no se peude llamar el proyecto ? osea para que quede proyecto y variable osea para no copiar literalmente el nombre del proyecto en el stage" (L3). `{{ projectSecret "KEY" }}` is `{{ secret "<host name>.<project>.KEY" }}`, where project is the base name without extension of the state file that holds the line (`shop-b.yaml` gives `shop-b`), also for entries of included files and for template files rendered for a `templates` entry of that file.
  - S2a: it must serve both setups: "habra casos en que cada proyecto tenga su stage ... pero tambien peude que haya un solo stage el cual sea para [client] y [client-b]" (L2) — one state per project, or one state that includes both.
  - S2b: a state file name that is not a valid project name (letters, digits, `_`, `-`) fails when `projectSecret` is used in it, naming the file.
- S3 (same rules as `secret`): both functions are allowed exactly where `{{ secret }}` is (container/compose `env`, `env_files` `set`, templates, the whole value of a `SetEnv` line in a block) and refused elsewhere with the same error; the T4 SetEnv rules apply unchanged. Values are never printed.
- S4 (compatible): `{{ secret (printf ...) }}` keeps working; nothing existing changes.
- S5 (`adopt`): `nxgans adopt` writes the short form: `hostSecret "KEY"` by default and with `--project p` (`hostSecret "p.KEY"`), `projectSecret "KEY"` with `--project-per-file`; the S6c folder level stays inside KEY. The secret keys it writes do not change.
- S6 (docs): `docs/` and nexuradocs use the short form in examples and explain both functions, with the one-state-per-project and the one-state-for-both cases. No real client name.

## Tasks

- [x] T1 — S1-S5 — template functions, the per-entry project in the loader, adopt writing the short form. Route: one writer (context backstop). Risk: item 3 (the loader renders every state value; templating is shared). Commits: `d1cd1ef feat(templating): hostSecret and projectSecret ...`, `c3f7722 fix(templating): templates do not see the state file in .Host`. Verifier: one blocker, fixed (L5).
- [x] T2 — S6 — docs and nexuradocs mirror. Route: inline. Commit `0605ea9 docs(secrets): ...`; nexuradocs branch `docs/nxgans-project-secrets`. The Windows modules example now reads each module's group with `projectSecret` (keys unchanged, its tests pass). Links checked; site build: 69 pages.

## Log

- L1 (2026-11-24, user, verbatim): "Tengo algunas preguntas, osea para el caso de .env tambien se utilizara eso de {{ secret (printf "%s.MAIL_PORT" .Host.Name) }}  osea la forma en la que se optiene lo de .htaccess y lo del .env se utilizara siempr esi asi? otra cosa osea la variable se agrega en el satage y si el secreto se guarda en el archivo de secret verdad? no podriamos hacer algo para  que esto no quedara asi : {{ secret (printf "%s.APP_MODE" .Host.Name) }}  osea esta parte printf "%s.APP_MODE"  no podemos hacer algo para que ese print no se ponga p osea que se vea mas limpio todo me entiendes, ojo todo estolo solo son preguntas que tengo"
- L2 (2026-11-24, user, verbatim): "Ok pregunta eso que estas hablando si soporta lo que hablamos que habra casos en que cada proyecto tenga su stage  osea [client]stage [client-b]stague pero tambien peude que haya un solo stage el cual sea para [client] y [client-b]  tomo estos  como ejemplo listo, ahora con eso que me dices necesito que me digas como seria mejor implementar eso" (client names replaced).
- L3 (2026-11-24, user, verbatim): "osea desde el secret no se peude llamar el proyecto ? osea para que quede proyecto y variable osea para no copiar literalmente el nombre del proyecto en el stage me entiendes"
- L4 (2026-11-24): proposed `hostSecret` and `projectSecret` (project from the state file name; renaming the file changes the keys, and plan then stops with `secret not found` naming the key, never silently). The user: "Si me parece bien la verdad".
- L5 (2026-11-24): T1 built by a writer: `templating.Host` carries the state file (unexported, `WithStateFile`); the loader records the file of every entry while including (`origins`) and renders each value and each template with it. Independent verifier (item 3): S1, S2, S2a, S5 PASS, S2b PASS, S3 PASS except advisory 1; S4 FAIL on one blocker: printing `{{ .Host }}` whole showed the state file. Fixed in `c3f7722` (templates get the inventory fields only; a test pins the exact base output); recheck passed. Advisories kept: (1) with a bad file name, projectSecret in a refused field reports the file-name error instead of the refusal text (still fails, nothing leaks); (2) CheckState does not catch a bad file name (plan does); (3) "letters" means ASCII letters.
- L6 (2026-11-24): native review (base main, committed-only, lenses risk and reliability, item 3 escalated): consent granted by the user, approved, acknowledged. Informational: adopt `--project-per-file` computes the project name itself while `projectSecret` computes it at render (they must stay the same rule; the plan-after-adopt tests cover it); CheckState does not check the file name.
- L7 (2026-11-24, user, verbatim): "Si por favor" (push). Pushed as nxgans PR #68 and nexuradocs PR #13.
- Next: merge #68, then nexuradocs #13 with the release.
