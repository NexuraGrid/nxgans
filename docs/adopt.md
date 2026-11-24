# nxgans adopt

Someone adds `MAIL_PORT=587` to an app's `.env`, or `RewriteEngine On` to its `.htaccess`, on the server by
hand. `plan` reports it (`? ... 2 variables are not managed (run nxgans adopt)`) and never stops. `nxgans adopt`
lets you pick, item by item, what the state manages from now on:

- the **name** of a variable goes to the state, as a secret reference;
- its **value** goes to a secrets file, one value per server;
- lines of an `.htaccess` go to a block of the state, wrapped **where they are** (order matters for `RewriteRule`);
- what you do not want reported again goes to `ignore:`.

adopt only reads the servers. It writes the local state and secrets files, and only after you confirm. The next
`plan` shows what `apply` will do (`wrap 3 lines in block adopted`).

```sh
nxgans adopt -i inventory.yaml -s state.yaml [--host <name> | --group <name>] [--secrets <file>]... [--age-key <file>]
             [--secrets-out <file>] [--project <name> | --project-per-file] [--ask-ssh-pass] [--ask-become-pass]
```

It asks questions, so it needs a terminal: without one it stops with
`nxgans adopt asks questions; run it in a terminal`.

## Example session

```
reading prod (10.0.0.1)
reading staging (10.0.0.2)

/srv/app/.env (env_files in state.yaml), read on prod, staging:
  MAIL_PORT on prod, staging, values differ
    manage, ignore or skip? [m/i/s]: m
  DEBUG on prod only (not on staging)
    every host, only prod, ignore or skip? [e/o/i/s]: o

/srv/app/.htaccess (blocks in state.yaml), read on prod, staging:
  line "RewriteEngine On" on prod, staging
    manage, ignore or skip? [m/i/s]: m
  line "RewriteRule ^api/(.*)$ index.php [L]" on prod, staging
    manage, ignore or skip? [m/i/s]: m
  SetEnv APP_MODE on prod, staging, values differ
    manage, ignore or skip? [m/i/s]: m

Changes:
  state.yaml:
    /srv/app/.env: set MAIL_PORT on every host (key <host>.MAIL_PORT)
    /srv/app/.env: set DEBUG only on prod (key <host>.DEBUG)
    /srv/app/.htaccess: add block adopted in place, 3 lines, on every host: RewriteEngine, RewriteRule, SetEnv APP_MODE
  secrets.yaml: add 5 keys: prod.MAIL_PORT, staging.MAIL_PORT, prod.DEBUG, prod.APP_MODE, staging.APP_MODE
Write these changes? [y/N]: y
Wrote secrets.yaml (5 keys added).
Wrote state.yaml.
Pass secrets.yaml with --secrets to plan and apply.
```

The state gets names and references, never values:

```yaml
env_files:
  - path: /srv/app/.env
    set:
      APP_ENV: production
      MAIL_PORT: '{{ secret (printf "%s.MAIL_PORT" .Host.Name) }}'
      DEBUG: '{{ secret (printf "%s.DEBUG" .Host.Name) }}'
    only:
      DEBUG: [prod]
blocks:
  - path: /srv/app/.htaccess
    name: cache
    content: |
      ExpiresActive On
  - path: /srv/app/.htaccess
    name: adopted
    position: in-place
    content: |
      RewriteEngine On
      RewriteRule ^api/(.*)$ index.php [L]
      SetEnv APP_MODE {{ secret (printf "%s.APP_MODE" .Host.Name) }}
```

## Answers

Answer with the letter or the word. Anything else is asked again; the end of input stops adopt with nothing
written.

| The item is on... | Answers |
|---|---|
| every host that read the file | `m` manage, `i` ignore, `s` skip |
| some hosts only | `e` every host, `o` only those hosts, `i` ignore, `s` skip |

- **every host**: adopt asks the value for each host that lacks it, without echo, so the secrets file is
  complete. A plain line needs no value: the block is added on those hosts too (at the bottom of the file).
- **only**: the other hosts are not touched: `only:` is written for the variable or the block (see
  [Only some hosts](state/edits.md#only-some-hosts-only)).
- **ignore**: the name goes to the entry's `ignore:` (a line: its text; a `SetEnv` line: `SetEnv NAME`,
  never its value), so `plan` stops reporting it. To manage it later, remove it from `ignore:` and run adopt again.
- **skip**: nothing changes; `plan` keeps reporting it.

With `--host` or `--group`, or for a file that only some hosts read, "every host" means the hosts adopt read:
`only:` is written with them, so the other hosts never need these secrets.

Nothing is written until the last answer and `y`. The summary names files, items, hosts and keys, never values.

## Secret keys

| Run | Key in the secrets file |
|---|---|
| `nxgans adopt` | `<host>.MAIL_PORT` |
| `nxgans adopt --project shop` | `<host>.shop.MAIL_PORT` (one state per project) |
| `nxgans adopt --project-per-file` | each entry uses the name of the state file that holds it: `shop.yaml` gives `<host>.shop.MAIL_PORT` |

When two files of the same project have the same name with different values on a server, both keys get the
folder of their file: `/srv/shop/api/.env` and `/srv/shop/web/.env` give `<host>.shop.api.DB_PASSWORD` and
`<host>.shop.web.DB_PASSWORD`. Only then.

The values go to `--secrets-out`, else the last `--secrets`, else `secrets.yaml` next to the state file. A new
file is created with mode `0600`; an age-encrypted file is decrypted in memory and encrypted again for the
`.age-recipients` next to it. Pass the file with `--secrets` to `plan` and `apply`.

## Lines of an `.htaccess`

- The lines you manage that are next to each other on a server become one block: `adopted`, then `adopted-2`,
  `adopted-3`, ... for the next ones, with `position: in-place`, so the next `apply` puts the markers around
  them where they are.
- In a `SetEnv NAME value` line, the value becomes a secret reference.
- Before writing, adopt checks that each new block, rendered for every server that has its lines, is exactly
  those lines, and that they are once in the file.

## Errors

Every error leaves every file as it was, unless it says what was written.

| Message | Why |
|---|---|
| `host <name>: ...; adopt reads every host, so the values it adopts work on all of them; nothing was written` | A server could not be reached or read. Fix it, or leave it out with `--host`/`--group`. |
| `key <key> already exists in <file> with another value; nothing was written` | The secrets file has that key with another value. Choose another `--project`, or fix the file. |
| `secret key <key> would hold two different values (<file> and <file>)` | Two files would share a key, even with their folders. Adopt them in separate runs with `--project`. |
| `it cannot be managed: it is written N times in the file on <host>` | Leave one and run adopt again. Ignore or skip it meanwhile. |
| `it cannot be managed: its value on <host> cannot be written back as a secret` | The `SetEnv` value has `\`, a control character, or `"` in a value that needs quotes. |
| `the chosen lines are not together and in the same order on <host> and <host>` | One block cannot wrap them on both. Choose fewer lines, or adopt them by hand. |
| `block <name> would not render to the lines as they are on <host>` | A value written another way (for example in single quotes), or `{{` in a line. |
| `lines next to each other are managed on every host and only on some` | Give lines of one block the same answer. |
| `no recipients to encrypt it again for (create .age-recipients next to it)` | The output file is age-encrypted and has no `.age-recipients` next to it. |
