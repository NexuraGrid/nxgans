# Templates

`templates` writes files whose content is rendered **on your machine** from a template, with variables and
secrets, and uploaded over stdin. Use it for `.env` files, web server configs, `authorized_keys`, any text
file. The template language is described in [Templating](../templating.md).

```yaml
templates:
  - path: /srv/app/app.env            # where it goes on the server
    src: templates/app.env.tmpl       # relative to state.yaml
    owner: root
    group: app
    mode: "0640"
    vars: {env: prod, port: "8080"}   # .Vars inside the template
```

```
# templates/app.env.tmpl
APP_ENV={{ .Vars.env }}
PORT={{ .Vars.port }}
SERVER={{ .Host.Name }}
DB_PASSWORD={{ secret "db.password" }}
```

| Field | Default | Meaning |
|-------|---------|---------|
| `path` | | absolute destination path |
| `src` | | template file, relative to the state file |
| `owner` | left as is (new file: the writing user) | file owner |
| `group` | left as is | file group |
| `mode` | `0600` | octal, quoted |
| `vars` | | variables for this entry (`.Vars`) |

## How it works

1. Rendered for every selected host **before connecting** to any of them. A missing variable or secret
   stops the run with nothing touched.
2. Compared with the file on the host by **SHA-256**. Contents are never printed, not even with `-v`.
3. When different, uploaded over stdin to a temporary file next to the target (restrictive umask), then
   renamed over it: the file is never half-written.
4. Owner, group and mode are fixed separately when only they differ.

```
  ~ template[/srv/app/app.env]: create from template templates/app.env.tmpl (231 bytes)
  ~ template[/srv/app/app.env]: update content from template templates/app.env.tmpl (240 bytes)
  ~ template[/srv/app/app.env]: set group/mode app 0640
```

## Rules

- The same symlink and parent-directory rules as [files](files.md#safety-rules), and the same
  [user-folder rule](files.md#paths-below-a-users-folder): below `/home/<user>/...` the file is inspected and
  written as `<user>`, owned by it.
- The directory must exist. When a `files` entry with `state: directory` creates **exactly** that directory,
  `plan` shows `(after its directory is created)` and `apply` creates the directory first.
- A path can be managed by `files` or `templates`, not both.

## Templates inside a git repo

A `path` inside a [`repos`](repos.md) working tree (the deepest one) is written **as the repo `owner`**:

- `owner` must be empty or that user, and `group` a group it belongs to.
- Only the directories above the repo are checked, with the repos rule (owned by root or by the repo owner).
- A path inside `.git` is an error.
- The file is listed in the repo's `.git/info/exclude` (a `# BEGIN nxgans templates` block; other lines are
  kept), so git ignores it and the project is not changed.
- A file the repo **tracks** cannot be a template: `plan` fails, and `apply` refuses to check out a `ref`
  that tracks one.
- `plan` shows `(after the repo is cloned)` on the first run.

```yaml
repos:
  - {path: /srv/shop, url: https://github.com/acme/shop.git, ref: v1.4.2, owner: deploy}
templates:
  - path: /srv/shop/.env
    src: templates/shop.env.tmpl
    mode: "0640"
```

## Windows

On Windows `templates` takes `path`, `src`, `vars` and `owner` (no `mode`/`group`), and writes bytes as they
are (no BOM or line-ending change). See [Windows hosts](../windows.md#templates).

## Errors

| You see | Fix |
|---------|-----|
| `map has no entry for key "x"` | the variable is missing in `vars` or the inventory |
| `secret not found` | the dotted key is not in any `--secrets` file |
| `template uses secrets but no secrets file was given` | add `--secrets <file>` |
| `refusing: parent directory ... is writable by ...` | fix the directory owner/mode |
| directory missing | add a `files` entry with `state: directory` for exactly that directory |
