# Editing existing files

Servers already in production often have a configured `.env` or `.htaccess`. `env_files` and `blocks` change
only the part you declare and leave the rest of the file as it is, so nxgans can manage a new variable or a
block of rules without owning the whole file. To own the whole file, use [templates](templates.md).

Line endings are kept: in a CRLF file the changed and new lines get CRLF, and an LF file stays LF. In a file
with both, new lines get the ending most of its lines have. On Windows hosts such a file is also normalized, see
[windows.md](../windows.md#editing-existing-files-env_files-blocks).

```yaml
env_files:
  - path: /srv/shop/.env
    set:
      MAIL_HOST: smtp.example.com
      MAIL_PASSWORD: '{{ secret "shop.mail_password" }}'
blocks:
  - path: /var/www/site/.htaccess
    name: cache                # markers: # BEGIN nxgans cache / # END nxgans cache
    position: top              # where a new block goes: top, bottom (default) or in-place
    content: |
      <IfModule mod_expires.c>
        ExpiresActive On
      </IfModule>
```

## `env_files`

| Field | Meaning |
|-------|---------|
| `path` | absolute path of a dotenv file that already exists |
| `set` | variables to set; may use `{{ secret }}` |
| `ignore` | variables of the file the state leaves alone and does not report ([below](#variables-and-lines-the-state-does-not-manage)) |
| `only` | variables of `set` that only some hosts get: `{VAR: [host, ...]}` ([below](#only-some-hosts-only)) |

```
  ~ env-file[/srv/shop/.env]: add MAIL_HOST, update MAIL_PASSWORD
```

- A missing variable is appended (`add MAIL_HOST`). A different value is replaced in place, keeping `export `
  and indentation (`update MAIL_HOST`).
- A value that is already equal is left as written, however it is quoted (`'x'`, `"x"`, `x`).
- Comment lines, blank lines, order and other variables are never touched. An inline comment at the end of an
  updated line (`A=old # note`) is dropped with the old value.
- `plan` never shows values.
- New values are written as is when they only use `A-Z a-z 0-9 _ . / : @ % + , = -`, otherwise single-quoted.
  Values with `'` or a line break are refused.
- A variable that appears twice is an error: fix it by hand first.
- Secrets in `set` end up in the file with the mode it already has: check that a `.env` is not world-readable.

## `blocks`

| Field | Default | Meaning |
|-------|---------|---------|
| `path` | | absolute path of a file that already exists |
| `name` | | block name: letters, digits, `_`, `.` and `-` |
| `content` | | lines between the markers; `{{ secret }}` only as the whole value of a `SetEnv` line ([below](#secrets-in-setenv-lines)) |
| `comment` | `#` | marker prefix (`;` for ini files, `//` for others) |
| `position` | `bottom` | where a **new** block goes: `top`, `bottom` or `in-place` ([below](#lines-already-in-the-file-position-in-place)) |
| `ignore` | | lines outside the blocks that the state leaves alone and does not report ([below](#variables-and-lines-the-state-does-not-manage)) |
| `only` | | the only hosts that get the block: `[host, ...]` ([below](#only-some-hosts-only)) |

```
  ~ block[/var/www/site/.htaccess#cache]: add block cache
  ~ block[/var/www/site/.htaccess#cache]: update block cache
```

- Only the lines between `# BEGIN nxgans <name>` and `# END nxgans <name>` are replaced.
- Broken markers (a `BEGIN` without `END`, repeated, out of order) are an error, never guessed.
- One file may have several blocks.

### Lines already in the file: `position: in-place`

When the lines of a block are already in the file, written by hand, `position: in-place` puts the markers
around them where they are, so their order with the other rules (`RewriteRule`) is kept:

```yaml
blocks:
  - path: /var/www/site/.htaccess
    name: adopted
    position: in-place
    content: |
      RewriteEngine On
      RewriteRule ^api/(.*)$ index.php [L]
```

```
  ~ block[/var/www/site/.htaccess#adopted]: wrap 2 lines in block adopted
```

- The lines of `content` must be in the file exactly once, one after the other, and outside every nxgans
  block, whatever its comment marker (spaces and `\r` at the end of a line do not count). Otherwise the block
  is added at the bottom, as with `position: bottom`.
- The wrapped lines are written as in `content`: spaces at their end are dropped.
- Once the markers are there, the block is updated like any other.

### Only some hosts: `only`

A variable or a block that only some servers have (added there by hand, then adopted) is limited to them
with `only`, which lists inventory host names:

```yaml
env_files:
  - path: /srv/shop/.env
    set:
      APP_ENV: production
      MAIL_PORT: '{{ hostSecret "MAIL_PORT" }}'
    only:
      MAIL_PORT: [shop-prod]        # the other hosts do not get MAIL_PORT
blocks:
  - path: /var/www/site/.htaccess
    name: adopted
    only: [shop-prod, shop-staging]  # the other hosts do not get this block
    content: |
      RewriteEngine On
```

- `env_files`: on a host that is not listed, the variable is not set and is treated as in `ignore`, so it is
  not reported either. When no variable of `set` is left for a host, the entry does nothing on it (the file
  is not read there).
- `blocks`: on a host that is not listed, the block is not planned. Its `ignore` lines still count for the
  other blocks of the file.
- Every key of `only` must be in `set`, and every list needs at least one host name.
- What a host does not get is not rendered for it, so a secret that only the listed hosts have is never
  looked up on the others.

### Secrets in `SetEnv` lines

An `.htaccess` often holds values that must not be in git (`SetEnv DB_PASSWORD ...`). In a block, a
`{{ secret }}` may be the **whole value of a `SetEnv` line**, and nowhere else:

```yaml
blocks:
  - path: /var/www/site/.htaccess
    name: app
    content: |
      RewriteEngine On
      RewriteRule ^api/(.*)$ index.php [L]
      SetEnv APP_MODE {{ hostSecret "APP_MODE" }}
      SetEnv DB_PASSWORD {{ hostSecret "DB_PASSWORD" }}
```

- The value is written as it is; a value with a space, or that starts with a quote, is written in double
  quotes (`SetEnv X "two words"`).
- Refused, naming the key and never the value: a value with a line break, a control character or a `\`
  (Apache reads it as an escape, and at the end of a line it joins the next line to the directive), and a
  value that needs quotes and holds `"` (Apache has no escape that works for every value).
- What the secret renders to must be, once, the whole value of a `SetEnv` line. Anywhere else (another
  directive, the name of `SetEnv`, part of a value, a comment, a condition, `slice` or `html` of it) it fails
  with `a secret can only be the whole value of a SetEnv line`.
- The content of a block is never printed: `plan` shows `add block <name>` or `update block <name>`, and it
  reaches the host over stdin. The file keeps the mode it already has: check that it is not world-readable
  when it holds secrets (Apache only needs to read it).

## Several files in one project

A project often has more than one `.env` and `.htaccess`: an API, a web front end, an admin panel. Each file
is its own entry, with its own variables or blocks, so every file gets exactly what it needs.

- `env_files`: one entry per file. The same `path` cannot appear twice; put all the variables of a file in
  its one `set`.
- `blocks`: a block is identified by its `path` and `name`. One file can hold several blocks, and the same
  name (`cache`) can be used in different files.

The examples below use this project:

```text
/srv/shop/
├── api/.env                  # Laravel API
├── web/.env                  # front end
├── web/public/.htaccess
├── admin/.env
├── admin/public/.htaccess
└── php/php.ini               # mounted into the PHP container
```

The same works for a project under a user's home, such as `/home/<user>/Documentos/Containers/Proyects/shop/`:
only the paths change. `<user>` stands for the account that owns the folder.

### Example 1: a different `.env` for each app

Each app needs its own variables, and some names repeat with different values:

```yaml
env_files:
  - path: /srv/shop/api/.env
    set:
      APP_URL: https://api.shop.example.com
      DB_DATABASE: shop
      MAIL_HOST: smtp.example.com
      MAIL_PASSWORD: '{{ secret "shop.api.mail_password" }}'
  - path: /srv/shop/web/.env
    set:
      APP_URL: https://shop.example.com              # same name, another value: each file is separate
      API_URL: https://api.shop.example.com
  - path: /srv/shop/admin/.env
    set:
      APP_URL: https://admin.shop.example.com
      SESSION_LIFETIME: "30"
```

`plan` prints one line per file and only the variables that change, never the values:

```text
== myserver (203.0.113.10)
  ~ env-file[/srv/shop/api/.env]: add MAIL_HOST, add MAIL_PASSWORD
  ~ env-file[/srv/shop/web/.env]: add API_URL, update APP_URL
  ~ env-file[/srv/shop/admin/.env]: add SESSION_LIFETIME
```

Lines follow the order of the state. Only what changes is listed: `api/.env` already had `APP_URL` and
`DB_DATABASE` with these values, and `admin/.env` already had its `APP_URL`. A file where nothing changes does
not appear at all, and the variables you do not list are never touched.

### Example 2: several blocks in one `.htaccess`

The front end needs a redirect at the top and cache rules at the bottom. Two blocks in the same file, each
with its own name:

```yaml
blocks:
  - path: /srv/shop/web/public/.htaccess
    name: redirects
    position: top                       # a new block goes before the existing rules
    content: |
      RewriteEngine On
      RewriteRule ^old-catalog$ /catalog [R=301,L]
  - path: /srv/shop/web/public/.htaccess
    name: cache                         # same file, another block
    content: |
      <IfModule mod_expires.c>
        ExpiresActive On
        ExpiresByType image/webp "access plus 1 month"
      </IfModule>
```

Before, the file only had its own rules:

```apache
Options -Indexes
DirectoryIndex index.php
```

After `apply`, those rules stay as they were, between the two blocks:

```apache
# BEGIN nxgans redirects
RewriteEngine On
RewriteRule ^old-catalog$ /catalog [R=301,L]
# END nxgans redirects
Options -Indexes
DirectoryIndex index.php
# BEGIN nxgans cache
<IfModule mod_expires.c>
  ExpiresActive On
  ExpiresByType image/webp "access plus 1 month"
</IfModule>
# END nxgans cache
```

To change a rule later, edit its `content`: only the lines between that block's markers are replaced.

### Example 3: the same block name in different files

The front end caches images, and the admin panel must never be cached. Both blocks are called `cache`,
because they live in different files:

```yaml
blocks:
  - path: /srv/shop/web/public/.htaccess
    name: cache
    content: |
      <IfModule mod_expires.c>
        ExpiresActive On
        ExpiresByType image/webp "access plus 1 month"
      </IfModule>
  - path: /srv/shop/admin/public/.htaccess
    name: cache
    content: |
      Header set Cache-Control "no-store"
  - path: /srv/shop/php/php.ini
    name: limits
    comment: ";"                        # ini files use ; for comments
    content: |
      upload_max_filesize = 20M
      post_max_size = 20M
```

```text
  ~ block[/srv/shop/web/public/.htaccess#cache]: update block cache
  ~ block[/srv/shop/admin/public/.htaccess#cache]: add block cache
  ~ block[/srv/shop/php/php.ini#limits]: add block limits
```

The `cache` block of the front end already existed and its content changed (`update`); the other two are new
(`add`). In `php.ini` the markers are `; BEGIN nxgans limits` and `; END nxgans limits`.

### Example 4: the same files on several servers, with different values

When the same project runs on more than one server, write the entries once and take the values from the
inventory with `{{ .Host.Vars.x }}` ([per-host values](../templating.md#per-host-values-in-the-state)).
`path`, `set` and `content` can all use them. `{{ secret }}` works only in `set` and in `SetEnv` values of
`content`.

```yaml
# inventory.yaml
hosts:
  - {name: shop-prod,    address: 203.0.113.10, vars: {domain: shop.example.com,         env: production}}
  - {name: shop-staging, address: 203.0.113.20, vars: {domain: staging.shop.example.com, env: staging}}
```

```yaml
# state.yaml
env_files:
  - path: /srv/shop/api/.env
    set:
      APP_ENV: "{{ .Host.Vars.env }}"
      APP_URL: "https://api.{{ .Host.Vars.domain }}"
      DB_PASSWORD: '{{ hostSecret "db_password" }}'
  - path: /srv/shop/web/.env
    set:
      APP_URL: "https://{{ .Host.Vars.domain }}"
blocks:
  - path: /srv/shop/web/public/.htaccess
    name: environment
    content: |
      SetEnv APP_ENV {{ .Host.Vars.env }}
```

```yaml
# secrets: one password per server
shop-prod: {db_password: "..."}
shop-staging: {db_password: "..."}
```

Each server gets its own values in the same run: `shop-prod` writes `APP_ENV=production`, and
`shop-staging` writes `APP_ENV=staging`.

## Variables and lines the state does not manage

Someone may add a variable to a `.env` or a line to an `.htaccess` on the server by hand. nxgans never touches
them, and `plan` says they are there, without counting them as changes or stopping:

```
  ? env-file[/srv/shop/.env]: 2 variables are not managed: MAIL_PORT, MAIL_USER (run nxgans adopt)
  ? block[/var/www/site/.htaccess#cache]: 3 lines are not managed (run nxgans adopt)
web1: no changes
```

- For `env_files`: every variable of the file that is in neither `set` nor `ignore` (at most five are named).
- For `blocks`: every line outside **all** the nxgans blocks of the file that is not blank, not a comment and not
  in `ignore`. Lines are only counted, never shown: they may hold passwords (`SetEnv DB_PASSWORD ...`). The
  first `blocks` entry of a file reports them, and the `ignore` lists of every entry of that file count.
- `ignore` stops the note for what is listed:

```yaml
env_files:
  - path: /srv/shop/.env
    set: {APP_ENV: production}
    ignore: [MAIL_USER, DEBUG]        # variable names
blocks:
  - path: /var/www/site/.htaccess
    name: cache
    content: |
      ExpiresActive On
    ignore:                           # whole lines, as written (spaces around them do not count)
      - RewriteEngine On
      - RewriteRule ^api/(.*)$ index.php [L]
```

- An `ignore` item `SetEnv NAME` (two words) matches every `SetEnv NAME <value>` line, whatever the value, so
  a value never has to be written in the state to ignore it. Other items match whole lines only. An item
  `SetEnv NAME` written before this rule existed now also hides `SetEnv NAME <value>` lines.
- A variable cannot be in `set` and `ignore` at once (`env_files <path>: <name> is in both set and ignore`).

[`nxgans adopt`](../adopt.md) asks, item by item, which of them to manage (names to the state, values to a
secrets file) or to ignore. Only `.env` values and `SetEnv` values become secrets; any other line it adopts is
copied into the state as written ([what is protected](../adopt.md#what-is-protected-and-what-is-not)).

## Rules for both

- The file must exist, be a regular file and not a symlink.
- The write keeps its owner, group and mode, and is atomic (a copy next to it, then `mv`).
- If someone changes the file between `plan` and the write, it fails with
  `<path> changed after plan read it; run apply again`.
- In a folder owned by a user (`/home/deploy/...`) or inside a [`repos`](repos.md) working tree, the file is
  read and written as that user and must belong to it. Its group must be one of that user's groups, because
  the copy would lose it.
- Parents follow the same rules as [files](files.md#safety-rules) and [templates](templates.md).
- Inside a `repos` working tree, a file git tracks is refused: editing it would block the repo update. Change
  it in the repo instead.
- A path can be in `env_files` or `blocks`, not in `files` or `templates` too.
- A [compose stack built from a repo](containers.md#stacks-built-from-a-repo) without `env` reads the host
  `.env`. It notices the edit and is applied again in the same run.
- On Windows hosts they work the same, with Windows paths; the encoding and line-ending rules are in
  [Windows hosts](../windows.md#editing-existing-files-env_files-blocks).

## Errors

| You see | Fix |
|---------|-----|
| `does not exist (env_files only edits an existing file; create it with templates)` | create the file first, or use `templates` |
| `is a symbolic link; refusing to edit it` | point `path` at the real file |
| `owned by <x>, not <user> (...)` | `chown <user> <path>` |
| `has group <g>, and <user> is not in it` | change the file's group, or add the user to it |
| `<file> is tracked by repo <path>; change it in the repo instead` | commit the change in the repo, or untrack the file |
| `the markers of block <name> are incomplete (...)` | fix or remove the markers by hand |
| `the markers of block <name> are out of order or repeated; fix them by hand` | keep one `BEGIN`/`END` pair |
| `invalid block name "x" (letters, digits, _, . and -)` | rename the block |
| `<path> changed after plan read it; run apply again` | run `apply` again |
| `a secret can only be the whole value of a SetEnv line` | write it as `SetEnv NAME {{ secret "key" }}` |
| `the value of secret <key> has a line break or a control character` | keep the value on one line |
| `the value of secret <key> has \, which Apache reads as an escape (...)` | change the value, or move it to a template |
| `the value of secret <key> needs quotes (...) and has "` | change the value, or move it to a template |
| `position must be top, bottom or in-place, got "x"` | use one of those |
| `env_files <path>: only <VAR> is not in set` | add the variable to `set`, or remove it from `only` |
| `only has no hosts`, `only <VAR> has no hosts` | list at least one host, or remove `only` |
| `only has an empty host name`, `only <VAR> has an empty host name` | remove the empty item |
