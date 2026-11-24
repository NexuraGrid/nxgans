# nxgans adopt: manage what was added by hand

Someone logs into a server and adds `MAIL_PORT=587` to an app's `.env`, or `SetEnv APP_MODE produccion` to its
`.htaccess`. nxgans did not write those lines, so it leaves them alone, and `plan` tells you about them:

```
  ? env-file[/srv/shop/.env]: 2 variables are not managed: MAIL_PORT, SENTRY_DSN (run nxgans adopt)
  ? block[/srv/shop/public/.htaccess#cache]: 3 lines are not managed (run nxgans adopt)
```

`plan` and `apply` never stop for this. When you want the state to manage those items, run `nxgans adopt`: it
asks you, item by item, what to do, and then writes

- the **name** of each variable to the state, as a reference to a secret;
- its **value** to a secrets file, one value per server;
- the `.htaccess` lines to a block of the state, wrapped **where they already are** in the file.

`adopt` only reads the servers. It writes your local files, and only after you confirm. The server changes on
the next `apply`, which you see first in `plan`.

## Quick path

1. `nxgans plan -i inventory.yaml -s state.yaml` shows `... not managed (run nxgans adopt)`.
2. `nxgans adopt -i inventory.yaml -s state.yaml`: answer the questions, check the summary, type `y`.
3. `nxgans plan -i inventory.yaml -s state.yaml --secrets secrets.yaml` shows what apply will do.
4. `nxgans apply ...` with the same flags. A second `plan` shows no changes.
5. Commit the state. Keep the secrets file out of git, or encrypt it ([Secrets](secrets.md)).

`adopt` asks questions in the terminal (no TUI needed). Without a terminal it stops with
`nxgans adopt asks questions; run it in a terminal`, so it never hangs a script or a CI job.

## A complete example

Two servers, `prod` and `staging`, run the same shop. The state already manages the shop's `.env` and a
`cache` block of its `.htaccess`:

```yaml
# state.yaml
env_files:
  - path: /srv/shop/.env
    set:
      APP_ENV: production
blocks:
  - path: /srv/shop/public/.htaccess
    name: cache
    content: |
      ExpiresActive On
```

Someone added lines by hand on both servers:

| File | On `prod` | On `staging` |
|---|---|---|
| `/srv/shop/.env` | `MAIL_PORT=587`, `SENTRY_DSN=https://...` | `MAIL_PORT=2525` |
| `/srv/shop/public/.htaccess` | `RewriteEngine On`, `RewriteRule ^api/(.*)$ index.php [L]`, `SetEnv APP_MODE produccion` | the same, with `SetEnv APP_MODE pruebas` |

`SENTRY_DSN` is only on `prod`, on purpose: staging does not report errors.

### The session

```
$ nxgans adopt -i inventory.yaml -s state.yaml
reading prod (10.0.0.1)
reading staging (10.0.0.2)

/srv/shop/.env (env_files in state.yaml), read on prod, staging:
  MAIL_PORT on prod, staging, values differ
    manage, ignore or skip? [m/i/s]: m
  SENTRY_DSN on prod only (not on staging)
    every host, only prod, ignore or skip? [e/o/i/s]: o

/srv/shop/public/.htaccess (blocks in state.yaml), read on prod, staging:
  line "RewriteEngine On" on prod, staging
    manage, ignore or skip? [m/i/s]: m
  line "RewriteRule ^api/(.*)$ index.php [L]" on prod, staging
    manage, ignore or skip? [m/i/s]: m
  SetEnv APP_MODE on prod, staging, values differ
    manage, ignore or skip? [m/i/s]: m

Changes:
  state.yaml:
    /srv/shop/.env: set MAIL_PORT on every host (key <host>.MAIL_PORT)
    /srv/shop/.env: set SENTRY_DSN only on prod (key <host>.SENTRY_DSN)
    /srv/shop/public/.htaccess: add block adopted in place, 3 lines, on every host: RewriteEngine, RewriteRule, SetEnv APP_MODE
  secrets.yaml: add 5 keys: prod.MAIL_PORT, staging.MAIL_PORT, prod.SENTRY_DSN, prod.APP_MODE, staging.APP_MODE
Write these changes? [y/N]: y
Wrote secrets.yaml (5 keys added).
Wrote state.yaml.
Pass secrets.yaml with --secrets to plan and apply.
```

Values never appear: not in the questions, not in the summary, not in errors. `values differ` or `same value`
is all you see.

### What it wrote

The state gets names and references. It is safe to commit:

```yaml
# state.yaml
env_files:
  - path: /srv/shop/.env
    set:
      APP_ENV: production
      MAIL_PORT: '{{ hostSecret "MAIL_PORT" }}'
      SENTRY_DSN: '{{ hostSecret "SENTRY_DSN" }}'
    only:
      SENTRY_DSN: [prod]          # staging keeps not having it
blocks:
  - path: /srv/shop/public/.htaccess
    name: cache
    content: |
      ExpiresActive On
  - path: /srv/shop/public/.htaccess
    name: adopted
    position: in-place            # wrap the lines where they are
    content: |
      RewriteEngine On
      RewriteRule ^api/(.*)$ index.php [L]
      SetEnv APP_MODE {{ hostSecret "APP_MODE" }}
```

The values go to the secrets file, grouped by server. Keep it out of git, or encrypt it:

```yaml
# secrets.yaml (mode 0600)
prod:
  MAIL_PORT: "587"
  SENTRY_DSN: "https://..."
  APP_MODE: "produccion"
staging:
  MAIL_PORT: "2525"
  APP_MODE: "pruebas"
```

`{{ hostSecret "MAIL_PORT" }}` reads `prod.MAIL_PORT` on prod and `staging.MAIL_PORT` on
staging: one state, a different value per server.

### The next plan and apply

```
$ nxgans plan -i inventory.yaml -s state.yaml --secrets secrets.yaml
== prod (10.0.0.1)
  ~ block[/srv/shop/public/.htaccess#adopted]: wrap 3 lines in block adopted
prod: 1 change(s) pending
== staging (10.0.0.2)
  ~ block[/srv/shop/public/.htaccess#adopted]: wrap 3 lines in block adopted
staging: 1 change(s) pending
```

The `.env` files need nothing: they already have those values. The `.htaccess` lines only get markers
around them, in the same place, so the order of the `RewriteRule` lines does not change:

```apache
# BEGIN nxgans cache
ExpiresActive On
# END nxgans cache
# BEGIN nxgans adopted
RewriteEngine On
RewriteRule ^api/(.*)$ index.php [L]
SetEnv APP_MODE produccion
# END nxgans adopted
```

After `apply`, `plan` shows no changes. From now on, change `MAIL_PORT` in the secrets file, run `apply`, and
every server gets its own value.

## The answers

Answer with the letter or the whole word. Anything else is asked again. If the input ends (Ctrl-D), adopt
stops and writes nothing.

| The item is... | You can answer |
|---|---|
| on every server that has the file | `m` manage, `i` ignore, `s` skip |
| only on some servers | `e` every host, `o` only those hosts, `i` ignore, `s` skip |
| impossible to manage (see below) | `i` ignore, `s` skip |

| Answer | What happens |
|---|---|
| **manage** | The state manages it on every server, with each server's own value. |
| **every host** | Like manage, and the servers that lack it get it on the next `apply`. adopt asks the value for each of them (`value of DEBUG for staging (hidden):`), without showing what you type. A plain line needs no value. |
| **only those hosts** | The state manages it only where it already is (`only:`). The other servers are never touched. |
| **ignore** | It goes to the entry's `ignore:` list and `plan` stops reporting it. A `SetEnv` line is ignored as `SetEnv NAME`, never with its value. |
| **skip** | Nothing changes. `plan` keeps reporting it, and you can decide next time. |

To manage later something you ignored, remove it from `ignore:` and run adopt again.

Nothing is written until the last answer and `y` at `Write these changes? [y/N]`. Any other answer there
leaves every file as it was.

## Common cases

### A variable that only one server needs

`DEBUG=true` exists on staging only, and prod must never get it: answer `o` (only staging). The state gets
`only: {DEBUG: [staging]}` and `apply` never adds it to prod.

If instead every server should have it (a new setting that was only added to one server so far), answer `e`
and type the value for the others when asked.

### Something you never want nxgans to manage

A temporary `Header set X-Debug 1` on staging, or a variable the app writes itself: answer `i`. It goes to
`ignore:` and `plan` stops reporting it.

### Two projects on one server

The same app runs twice on one server, in `/srv/shop` and `/srv/shop-b`, with different values, and maybe a
variable only one of them has. Name each state file after its project (`shop.yaml`, `shop-b.yaml`) and run
adopt with `--project-per-file`: the project comes from the file name, so you never type it.

```
$ nxgans adopt -i inventory.yaml -s shop-b.yaml --project-per-file
...
    /srv/shop-b/.env: set MAIL_PORT on every host (key <host>.shop-b.MAIL_PORT)
  secrets.yaml: add 2 keys: prod.shop-b.MAIL_PORT, staging.shop-b.MAIL_PORT
```

```yaml
# shop-b.yaml: the same line works in shop.yaml, where it reads <host>.shop.MAIL_PORT
      MAIL_PORT: '{{ projectSecret "MAIL_PORT" }}'
```

```yaml
# secrets.yaml: one file for both projects
prod:
  shop:
    MAIL_PORT: "587"
  shop-b:
    MAIL_PORT: "2525"
```

It works the same with one state that includes both projects (`include: [shop.yaml, shop-b.yaml]`): each
entry uses the name of the file that holds it, and each change goes to that file. To give the project another
name than the file, use `--project shop-b` instead: adopt then writes `{{ hostSecret "shop-b.MAIL_PORT" }}`.
More in [hostSecret and projectSecret](templating.md#one-secret-per-server-hostsecret-and-projectsecret).

### An encrypted secrets file

Point adopt at it: `--secrets prod.secrets.yaml.age`. It is decrypted in memory with your age key, the keys
are added, and it is encrypted again for the `.age-recipients` next to it. Without that file adopt stops
before reading any server.

### Only one server

`--host prod` (or `--group web`) reads only those servers. What you manage "on every host" is then written
with `only:` for the servers read, so the other servers never need secrets they do not have. adopt says so
with a `Note:` line.

## Secret keys

| You run | The state gets | The key of `MAIL_PORT` |
|---|---|---|
| `nxgans adopt` | `{{ hostSecret "MAIL_PORT" }}` | `<host>.MAIL_PORT` |
| `nxgans adopt --project shop` | `{{ hostSecret "shop.MAIL_PORT" }}` | `<host>.shop.MAIL_PORT` |
| `nxgans adopt --project-per-file` | `{{ projectSecret "MAIL_PORT" }}` | `<host>.<state file name>.MAIL_PORT` |

When two files of the same project have the same variable with different values on a server, both keys get
the folder of their file, and only then: `/srv/shop/api/.env` and `/srv/shop/web/.env` give
`<host>.shop.api.DB_PASSWORD` and `<host>.shop.web.DB_PASSWORD`.

A key that already exists in the secrets file with another value stops adopt with nothing written: it never
overwrites a value.

The values go to `--secrets-out` if given, else to the last `--secrets` file, else to `secrets.yaml` next to
the state. A new file is created with mode `0600`. Pass it with `--secrets` to `plan` and `apply`.

## What is protected, and what is not

| In the file | Where it ends up | Shown by adopt |
|---|---|---|
| a `.env` value | the secrets file | never |
| the value of a `SetEnv NAME value` line | the secrets file | never |
| any other line (`RewriteRule`, `Header`, `RequestHeader`, `SetEnvIf`, ...) | the state, as written | yes, in the question |

Only `.env` values and `SetEnv` values become secrets. Every other line is copied into the state exactly as it
is, so it ends up in git. If such a line holds a secret, for example
`RequestHeader set Authorization "Bearer ..."`, answer `i` or `s` and move the secret to a `SetEnv` line or a
template first.

## Flags

```
nxgans adopt -i <inventory> -s <state> [--host <name> | --group <name>]
             [--secrets <file>]... [--age-key <file>] [--secrets-out <file>]
             [--project <name> | --project-per-file] [--ask-ssh-pass] [--ask-become-pass]
```

| Flag | Meaning |
|---|---|
| `-i`, `-s` | inventory and state, as for `plan` |
| `--host`, `--group` | read only these servers |
| `--secrets` | secrets files the state already uses (repeatable) |
| `--secrets-out` | where the new values go |
| `--project`, `--project-per-file` | add a project level to the keys |
| `--age-key`, `--ask-ssh-pass`, `--ask-become-pass` | as for `plan` |

Exit codes: `0` written, nothing to adopt, everything skipped, or `N`; `1` refused or a server could not be
read; `2` wrong flags, a file that could not be loaded, no terminal, or missing recipients.

## Errors

Every error leaves every file as it was, unless it says what was written.

| You see | What to do |
|---|---|
| `host <name>: ...; adopt reads every host, so the values it adopts work on all of them; nothing was written` | A server could not be reached or read. Fix it, or leave it out with `--host` / `--group`. |
| `key <key> already exists in <file> with another value; nothing was written` | That key already has another value. Use `--project`, or fix the secrets file. |
| `secret key <key> would hold two different values (<file> and <file>)` | Two files would share a key. Adopt them in separate runs with `--project`. |
| `it cannot be managed: it is written N times in the file on <host>` | Keep one line on the server and run adopt again. Meanwhile, ignore or skip it. |
| `it cannot be managed: its value on <host> cannot be written back as a secret` | The `SetEnv` value has `\`, a control character, or `"` in a value that needs quotes. |
| `the chosen lines are not together and in the same order on <host> and <host>` | One block cannot wrap them on both servers. Choose fewer lines, or make the files match. |
| `block <name> would not render to the lines as they are on <host>` | A value written another way (for example in single quotes), or `{{` in a line. |
| `lines next to each other are managed on every host and only on some` | Give the lines of one block the same answer. |
| `no recipients to encrypt it again for (create .age-recipients next to it)` | The secrets file is encrypted and has no `.age-recipients` next to it. |
| `Written: <file>.` / `Not written: <file>.` | A state file could not be saved after the secrets were. Fix the cause and run adopt again: keys that already have the same value are skipped. |

## See also

- [Editing existing files](state/edits.md): `env_files`, `blocks`, `ignore`, `only`, `position: in-place`.
- [Secrets](secrets.md): plain and encrypted files, `.age-recipients`.
- [Examples](examples.md#10-adopt-what-was-added-by-hand-on-the-server).
