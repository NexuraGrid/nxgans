# Editing existing files

Servers already in production often have a configured `.env` or `.htaccess`. `env_files` and `blocks` change
only the part you declare and leave the rest of the file as it is, so nxgans can manage a new variable or a
block of rules without owning the whole file. To own the whole file, use [templates](templates.md).

```yaml
env_files:
  - path: /srv/shop/.env
    set:
      MAIL_HOST: smtp.example.com
      MAIL_PASSWORD: '{{ secret "shop.mail_password" }}'
blocks:
  - path: /var/www/site/.htaccess
    name: cache                # markers: # BEGIN nxgans cache / # END nxgans cache
    position: top              # where a new block goes: top or bottom (default)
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
| `content` | | lines between the markers; cannot use `{{ secret }}` |
| `comment` | `#` | marker prefix (`;` for ini files, `//` for others) |
| `position` | `bottom` | where a **new** block goes: `top` or `bottom` |

```
  ~ block[/var/www/site/.htaccess#cache]: add block cache
  ~ block[/var/www/site/.htaccess#cache]: update block cache
```

- Only the lines between `# BEGIN nxgans <name>` and `# END nxgans <name>` are replaced.
- Broken markers (a `BEGIN` without `END`, repeated, out of order) are an error, never guessed.
- One file may have several blocks.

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
- Not supported on Windows hosts yet.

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
