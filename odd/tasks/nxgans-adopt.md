# nxgans: `adopt` variables and lines added by hand on the server

Objective: when someone adds variables to a `.env` or lines to a `.htaccess` on the server, `plan` reports them without stopping, and `nxgans adopt` lets the team pick which ones to manage: names go to the state, values go to `secrets.yaml`. Branch: one `feat/adopt-*` branch per task from main; delivery: ask-on-risk (forecast above 400 authored lines). Test runner: `go test ./...`.

## Specs

- S1 (plan reports, never stops): "si se detecta un cambio se preguntara si se quiere gestionar". Decided (L5): option A, `plan` only reports, for example `C:\app\.env: 2 variables are not managed (run nxgans adopt)` and `C:\app\.htaccess: 3 lines are not managed (run nxgans adopt)`. It never stops `plan` or `apply`.
  - S1a (assumption): a variable is unmanaged when it is in a file listed in `env_files` but not in its `set:` or `ignore:`. A line is unmanaged when it is in a file listed in `blocks`, outside every nxgans block, and not in `ignore:`. Blank lines and comments are never reported.
  - S1b (assumption): works on Linux and Windows hosts.
- S2 (`nxgans adopt`): "se preguntaran si sequiere gestionar esa variable o si son varias esas variables y se podra escoger cuales se quieren gerstionar". `nxgans adopt -i <inventory> -s <state> [--secrets <file>]...` reads every host of the inventory that the state applies to, lists the unmanaged variables and lines per file, and lets the user mark all or some of them (reuse the existing TUI).
  - S2a: reading every host is required: adopting a value from one host only would make the next `apply` on the other hosts fail with "secret not found" (L9).
- S3 (`.env`): "las que se elijan ya sean todas o algunas se agregaran al state pero solo el nombre de la variable y se creara el archivo de secrets.yaml en el cual estara la viariable con el valor de esta". A chosen variable goes to the entry's `set:` as a secret reference, for example `MAIL_PORT: '{{ secret (printf "%s.MAIL_PORT" .Host.Name) }}'`, and its value goes to `secrets.yaml`.
- S4 (`.htaccess`): "lo que mas agregamos es : RewriteEngine On / RewriteRule ^api/(.*)$ index.php [L] / SetEnv APP_MODE produccion en el caso de .htaccess". Chosen directives (`RewriteEngine`, `RewriteRule`, ...) go to a block of the state as written. In a chosen `SetEnv NAME value`, the name stays in the block and the value goes to `secrets.yaml`: `SetEnv APP_MODE {{ secret (printf "%s.APP_MODE" .Host.Name) }}`.
  - S4a (security): values are sensitive: "Si son valores como contrasenias, tokens, api keys, nombre de base de datos, usaurios de base de datos puertos y demas". Today `{{ secret }}` is refused in block content (`errSecretOutsideEnv`, `internal/adapters/yaml/state_render.go:18`). It must be allowed **only in the value of a `SetEnv` line** of a block, and the block content must never be printed in `plan`, in commands or in errors. High risk (item 2): its own commit and an independent verifier.
- S5 (`ignore:`): "Uff si me parece super bien asi como lo dices y me gusta la idea" (L8). What the user does not mark in `adopt` is written to the entry's `ignore:` list, so `plan` only reports what is really new. To manage an ignored item later, remove it from `ignore:` and run `adopt` again.
- S6 (secret keys): grouped by server, with an optional project level (L10-L13):
  ```yaml
  # secrets.yaml: one file for everything
  [client]-prod:          # server with two projects: one level per project
    [client]:
      MAIL_PORT: "587"
      APP_MODE: produccion
    [client-b]:
      MAIL_PORT: "2525"
      APP_MODE: produccion
  [client]-staging:       # server with one project: no extra level
    MAIL_PORT: "2525"
    APP_MODE: pruebas
  ```
  - S6a: the project level is optional ("hacelo obligatorio no me parece"):

    | Run | Keys |
    |---|---|
    | `nxgans adopt` | `<host>.MAIL_PORT` |
    | `nxgans adopt --project [client-b]` | `<host>.[client-b].MAIL_PORT` (one state per project) |
    | `nxgans adopt --project-per-file` | each entry uses the name of the state file that holds it (`[client].yaml` → `[client]`), for one state that includes both projects |
  - S6b: the level is written into the reference in the state (`printf "%s.[client-b].MAIL_PORT" .Host.Name`), so `plan` and `apply` need no new field.
  - S6c: when two files of the same project have the same variable with different values, the key gets the folder (`[client-b].api.DB_PASSWORD`, `[client-b].web.DB_PASSWORD`); only then.
  - S6d: today the team uses one state per project; one state for both must also work: "en caso de que se quiere hacer 1 solo state para los 2 se debe poder hacerlo".
- S7 (protection): when a key already exists in `secrets.yaml` with another value, `adopt` stops and says which key, instead of overwriting it.
- S8 (`secrets.yaml`): "si el archivo ya existe solo es agregar la variable si no existe se crea el archivo y se ponene las variables". A new plain file is created with mode `0600`. An age-encrypted file (`*.secrets.yaml.age`) is decrypted in memory, the keys are added, and it is encrypted again with `.age-recipients`.
- S9 (state edits): the state files are edited keeping comments, order and formatting; each change goes to the entry in the file that holds it (an included file too).
- S10 (docs): `docs/` and nexuradocs describe `adopt`, `ignore:` and secrets in `SetEnv`, with an example. No real client name in docs, tests or this document.

## Open questions (decide before the task that needs them)

- Q1 (T5): adopted `.htaccess` lines: wrap them in a block **where they are** (order matters for `RewriteRule`), or move them into a block at the end? Recommendation: where they are, when they are contiguous.
- Q2 (T5): a variable or line present on one host only (for example on prod, not on staging): the state is shared, so adopting it would add it to the other hosts on the next `apply`. Options: adopt only what every host has, or ask per item.
- Q3 (T5): the name of the block adopted lines go to (assumption: `adopted`, or asked in `adopt`).
- Q4 (settled in T1, L16): without recipients an age file is refused (`no recipients to encrypt it again for (create .age-recipients next to it)`).

## Tasks

- [x] T1 — S7, S8 — secrets file writer: add keys (nested by server/project), refuse a key with another value, create a plain file `0600`, decrypt and re-encrypt an age file with `.age-recipients`. Route: inline (one unit, no writer trigger). Risk: item 1 (rewrites the team's secrets file); no command calls it yet, so the independent verifier runs at T5, over the whole adopt flow. Branch `feat/adopt-secrets-writer`. RED: `undefined: secretsfile.Entry`; GREEN: `add_test.go` (9 tests) + `go test ./...`. Commit: `feat(secrets): add keys to a secrets file, plain or age-encrypted`. Assess: medium, under_budget (no review yet; the slice stays open).
- [x] T2 — S9 — state editor: add `set:` entries, `ignore:` items and blocks to an entry in the file that holds it, keeping comments and order. Route: inline (one unit). Risk: none (the state files are in git; nothing calls it until T5). Branch `feat/adopt-state-editor` (stacked on T1). RED: `undefined: nxyaml.StateFile`; GREEN: `state_edit_test.go` (10 tests) + `go test ./...`. Commit: `feat(state): edit state files in place for adopt`.
- [x] T3 — S1, S1a, S1b, S5 — `ignore:` in `env_files` and `blocks`, unmanaged detection, the `plan` report (Linux and Windows). Route: inline (one unit). Risk: item 3 (the engine plans every resource through the new `plan` helper; `printReport` is shared by plan and apply). Branch `feat/adopt-ignore-notes` (stacked on T2). RED: `undefined: Notes / Ignore / PlanNotes`; GREEN: 10 new tests (modules Linux+Windows, engine, cli, loader) + `go test ./...`. Commit: `feat(plan): note variables and lines the state does not manage`. Verifier: no blockers (L21). Native review: declined by the user (L22).
- [ ] T4 — S4, S4a — `{{ secret }}` only in `SetEnv` values of blocks, never printed. Route: inline, own commit, independent verifier. Risk: item 2.
- [ ] T5 — S2, S2a, S3, S4, S6, S6a-S6d — `nxgans adopt` command and TUI: reads every host, builds the keys, uses T1 and T2. Needs Q1-Q4. Route: inline. Risk: item 1.
- [ ] T6 — S10 — docs, a cookbook example, nexuradocs mirror.

## Log

- L1 (2026-11-23, user, verbatim): "Ok cambio de planes se quiere implementar algo mejor , osea en este caso si se detecta un cambio se preguntara si se quiere gestionar osea que si en el servidor agregan una variable y se agrega algo en el .env se preguntaran si sequiere gestionar esa variable o si son varias esas variables y se podra escoger cuales se quieren gerstionar  y las que se elijan ya sean todas o algunas se agregaran al state pero solo el nombre de la variable y se creara el archivo de secrets.yaml en el cual estara la viariable con el valor de esta me entiendes osea si el archivo ya existe solo es agregar la variable si no existe se crea el archivo y se ponene las variables , esto porque cuando pase ese caso cuando se vayan a gestionar las cosas la idea es que de una ves podamos tener esas variables  , espero me haya hecho entender"
- L2 (2026-11-23, user, verbatim): "Ojo el .env es un ejemplo puede ser tambien un .htaccess me entiendes"
- L3 (2026-11-23, user, verbatim): "Hago enfasis en eso porque en nuestro caso nosotros gestionamos cosas como SetEnv DATABASE o SetEnv PROYECT_NAME y demas las cuales no sayudan con nuestros proyectos, osea loque mas agregamos es : RewriteEngine On RewriteRule ^api/(.*)$ index.php [L] SetEnv APP_MODE produccion  en el caso de .htaccess"
- L4 (2026-11-23, user, verbatim): "Si son valores como contrasenias, tokens, api keys, nombre de base de datos, usaurios de base de datos puertos y demas"
- L5 (2026-11-23, user, verbatim): "Ok si vamso con la A, quiere decir que al hacer el plan me mostrara que hay variables o bloques por gestionar y con el adopt elijo las que quiero gestionar y demas no?" (option A: a separate command; B was asking in the middle of `apply`, which would hang scripts and CI).
- L6 (2026-11-23): context. This replaces the earlier ideas noted in Engram (duplicate variables, `unset`, `repos` host_edits). Already merged the same day: mixed line endings normalized (#56), lines appended as UTF-16 repaired (#58). `env_files` already accepts `{{ secret }}` in `set:` (`secretField`, `state_render.go:96`); secrets files nest keys with dots and per-host groups are documented (`docs/secrets.md`).
- L7 (2026-11-23): an `.htaccess` has no variables, only directives; nxgans manages it with blocks (`# BEGIN nxgans <name>` / `# END nxgans <name>`) and never touches lines outside them.
- L8 (2026-11-23, user, verbatim): "Uff si me parece super bien asi como lo dices y me gusta la idea" (about `ignore:`).
- L9 (2026-11-23): the same state can apply to several hosts (staging and prod), each with its own values, so `adopt` reads every host.
- L10 (2026-11-23, user, verbatim): "Si me parece bien hacerlo asi ya que de esa forma en un solo archivo tendriamos las cosas, pregunta y cuando el proyecto sea [client-b] que? porque acuerdate que [client-b] es [client] pero con differentes variables"
- L11 (2026-11-23, user, verbatim): "Pues en el servidor [client] esta en su carpeta y [client-b] en otra pero son el mismo repo el unico que cambia es los valores en las variables me entiendes , osea estan en el mismo servidor pero diferentres carpetaws"
- L12 (2026-11-23, user, verbatim): "Pues es que actualmente nosotros ya tomamos la ruta del proyecto no la var root que es donde va la url del proyecto otra cosa hacelo obligatorio no me parece  , de hecho en el state ya no habiamos hecho algo para estos casos que son el mismo proyecto pero con diferentes variables osea lo que muestras me gusta mucho" (with the secrets example of S6).
- L13 (2026-11-23, user, verbatim): "Pues por ahora lo pensado es un state por proyecto osea uno de [client] otro de [client-b] y ya otro para mas adelante pero en caso de que se quiere hacer 1 solo state para los 2 se debe poder hacerlo me entiendes"
- L14 (2026-11-23, user, verbatim): "Arranca por ahora apor documentar todo en un archivo y dejar esto anotado" ... "ese archivo se subira al github por si se necesita trabajar en otro pc en otras palabras subiremos (odd/tasks/ que es donde estaran las cosas y se iran chuliando lo que quede echo". Only this document for now; no implementation yet. The client's name and servers are written as `[client]`, `[client-b]` (docs and this file must not show them).
- L15 (2026-11-23, user, verbatim): "Ok arranca con el t1"
- L16 (2026-11-23): T1 done. `secretsfile.Add(path, []Entry{Key: segments, Value}, AddOptions{AgeKeyFile, Recipients})` returns how many keys it added. Keys are segments (a host name may hold dots) nested in the file and read back joined with dots. Values are written double-quoted, so `0587` stays `0587`. The file keeps comments and order (yaml.Node, indent 2); the result is parsed again and every key checked before writing. A key already there with the same value is skipped (the file is not rewritten); another value, a key given twice, or a value where a group is needed stop with nothing written, and errors name the key, never the value. Q4 settled as assumed: the caller passes the recipients (T5 reuses `recipientsFor`, which defaults to `.age-recipients`), and `Add` refuses without them. Reused: `checkPlainMode` now serves `LoadWith` too, and `cli.writeAtomic` delegates to `secretsfile.WriteAtomic`.
- L17 (2026-11-23, user, verbatim): "sube la rama y despues sigue con el t2". T1 pushed as PR #60 (open).
- L18 (2026-11-23): T2 done. A probe showed yaml.v3 re-encoding keeps comments but drops blank lines and normalizes spacing (`APP_ENV:   production` → `APP_ENV: production`), so the editor does not re-encode: it uses the parsed nodes only to find where to insert, and inserts lines into the text as written; a map or list written on one line (`{A: "1"}`, `[DEBUG]`) has only that line rewritten. After every edit the text is parsed again and compared with the original plus the expected change; any other difference refuses with `cannot edit it safely (...); add it by hand`, and nothing is written until `Save`. API in `internal/adapters/yaml/state_edit.go`: `OpenStateFile`, `SetEnv(path, key, value)`, `Ignore(section, path, items...)`, `AddBlock(path, name, content)`, `Save` (keeps the file mode), `FindStateFile(root, section, path)` (follows `include`). Paths are matched as written in the file (a path with `{{ }}` too). Refused: CRLF state files, values written on several lines with `>`, entries written on one line. Note: `ignore:` is written by the editor but the loader only accepts it after T3.
- L19 (2026-11-23, user, verbatim): "si" (push T2 and go on with T3). T2 pushed as PR #61, stacked on #60.
- L20 (2026-11-23): T3 done. A resource may implement `ports.Noted` (`PlanNotes`); the engine uses it in plan and apply and keeps the notes in `ResourceReport.Notes`, which never count as changes. `printReport` prints them as `  ? <resource>: <note>` (the S1 example had no resource name; the line follows the other report lines). Notes come from the read `plan` already does, so they add no command on the host. `.env`: variables in neither `set` nor `ignore`, sorted, at most five named (`6 variables are not managed: B, C, D, E, F and 1 more (run nxgans adopt)`). `.htaccess`: lines outside **every** nxgans block (any name), not blank, not comments, not in `ignore` (trimmed), only counted because they may hold secrets; the first `blocks` entry of a file reports them with the `ignore` lists of all entries of that file (paths compared without case on Windows). Loader refuses an empty item and a variable both set and ignored. Docs: `docs/state/edits.md` (new section), `docs/how-it-works.md` (the `?` line). The TUI does not show notes yet. The note names `nxgans adopt`, which T5 adds: release T3 together with T5.
- L21 (2026-11-23): T3 independent verifier (item 3): no blockers; S1, S1a, S1b, S5 PASS. Differential base vs head: engine plan/apply (with triggers), `printReport` without notes, `EnvFile`/`Block` plans on 11 inputs (Linux and Windows) and the loader on `examples/*` are identical. Parent spot check: `go test ./...` green. Advisories kept as follow-ups: (a) an unclosed BEGIN marker of another block hides the lines after it from the count (count too low, nothing leaks); (b) the note accepts indented markers, `setBlock` does not; (c) `blocks` `ignore: [""]` loads while `env_files` refuses it; (d) ignore items are not trimmed, so T5 must write trimmed lines; (e) Linux CRLF content, same at the baseline.
- L22 (2026-11-23): T3 native review: assess high (item 3 escalated), review due; consent asked, the user chose "Skip this time" (declined for this candidate only; RDD stays on). Delivery follows ordinary repository policy.
- Next: T4 (`{{ secret }}` in `SetEnv` values of blocks).
