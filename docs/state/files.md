# Files and directories

`files` manages the **owner, group and permissions** of existing files and directories, and creates
directories. To write file **contents**, use [templates](templates.md).

```yaml
files:
  - path: /var/www/app              # must exist
    owner: root
    group: www-data
    mode: "0755"
  - path: /srv/app/data
    state: directory                # created when missing, like mkdir -p
    owner: deploy
    group: deploy
    mode: "0750"
```

| Field | Meaning |
|-------|---------|
| `path` | absolute path |
| `owner` | user name; empty = left as is |
| `group` | group name; empty = left as is |
| `mode` | octal, quoted (`"0640"`); empty = left as is |
| `state` | `present` (default: the path must exist) or `directory` (created when missing) |

## Directories

With `state: directory`:

- A missing directory is created, with its missing parents (like `mkdir -p`). With `become`, new parents
  belong to root with mode `0755` (or to the folder's user below a user's folder).
- A path that exists but is not a directory is an error.
- Templates that write into a directory created in the same run are shown in `plan` as
  `(after its directory is created)` instead of failing.

## Safety rules

nxgans refuses situations where someone else could redirect it to another file:

| Refused | Why |
|---------|-----|
| the path is a symlink | it could point anywhere |
| a parent directory is writable by a group other than root's, or by everyone | another user could swap the file for a symlink (`refusing: parent directory ... is writable by ...`) |
| parents owned by two different regular users | there is no single safe user to act as |
| the same path in `files` and in `templates` | one owner per path |

Fix a refused parent directory with `sudo chown root:root <dir> && sudo chmod 755 <dir>`.

## Paths below a user's folder

Below a folder owned by a **regular user** (a home such as `/home/<user>`, or `/srv/app` owned by `deploy`),
that user could swap anything there. So nxgans runs **every command as that user** (`runuser`), never as
root:

- `owner` must be empty or that user, and `group` one of that user's groups.
- The path must belong to that user.
- A folder of that user that only its own private group can also write (mode 775 from Ubuntu's SSH umask
  0002) is accepted when that group has no other members.
- `runuser` needs root: connect as root or use `become`.

```yaml
files:
  - path: /home/<user>/Documentos/Containers/app
    state: directory
    mode: "0750"                    # owner left empty: it will be <user>
```

Known limits: `plan` does not say which user will write; below a root-owned subfolder inside a user's folder,
`plan` says "create" and `apply` fails safely with `Permission denied`; a parent that is a symlink is
reported as "writable by group/everyone".

## Inside a git repo

`files` entries inside a [`repos`](repos.md) working tree are refused; use `templates` there.

## Windows

On Windows `files` takes `path`, `owner` and `state` only (permissions are inherited). See
[Windows hosts](../windows.md#files).

## Changes you will see

```
  ~ file[/var/www/app]: owner deploy:deploy -> root:www-data
  ~ file[/var/www/app]: mode 777 -> 0755
  ~ file[/srv/app/data]: create directory
```
