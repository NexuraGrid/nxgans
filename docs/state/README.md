# State reference

The state file (`state.yaml`) says **what** must exist on every selected host. nxgans compares it with each
host and changes only what differs.

## Sections

| Section | Manages | Page |
|---------|---------|------|
| `packages` | system packages (apt, dnf, yum, zypper, pacman, apk, winget) and Flatpak apps | [packages.md](packages.md) |
| `appimages` | single-file apps downloaded and checked by sha256 | [packages.md](packages.md#appimages) |
| `groups` | OS groups and their members | [users-and-groups.md](users-and-groups.md) |
| `users` | OS users, shell, supplementary groups | [users-and-groups.md](users-and-groups.md) |
| `repos` | git working trees at a tag, branch or commit, with deploy keys | [repos.md](repos.md) |
| `files` | owner, group, mode of files; directory creation | [files.md](files.md) |
| `templates` | files rendered from templates with vars and secrets | [templates.md](templates.md) |
| `env_files` | listed variables of an existing `.env` | [edits.md](edits.md#env_files) |
| `blocks` | a marked block inside an existing file (`.htaccess`, ini) | [edits.md](edits.md#blocks) |
| `sudoers` | sudo rules in `/etc/sudoers.d/` | [sudoers.md](sudoers.md) |
| `containers` | declarative `docker run` (docker, podman, nerdctl) | [containers.md](containers.md) |
| `compose` | compose stacks, uploaded or built from a repo | [containers.md](containers.md#compose) |
| `commands` | shell commands run on change, unless a check passes, or always | [commands.md](commands.md) |

Every section is optional. A complete example is [`examples/state.yaml`](../../examples/state.yaml).

## Rules for every section

- **Unknown fields are rejected**, so a typo fails loudly instead of being ignored.
- **`state`** is `present` (the default) or `absent`. `files` also accepts `directory`.
- **Duplicates are rejected:** two entries for the same package, user, group, path, sudo rule, container or
  stack.
- **Order does not matter** inside the file: resources always run in the
  [fixed order](../how-it-works.md#resource-order).
- **Relative paths** (`templates.src`, `compose.file`, `repos.known_hosts`) are relative to the state file;
  `compose.file` is relative to the repo when the stack has `repo`.
- **Per-host values:** any string value containing `{{` is rendered per host
  ([templating](../templating.md#per-host-values-in-the-state)). A literal `{{` must be written
  `{{"{{"}}`.
- **Empty fields are left as they are** on the host (for example a `files` entry without `mode`).

## Minimal state

```yaml
packages:
  - name: curl
```

Start with one resource, run `plan`, then add the rest one by one.

## Full example

```yaml
packages:
  - name: nginx
  - name: telnet
    state: absent

groups:
  - name: developers
  - name: docker
    not_members: [juan]          # docker membership is equivalent to root

users:
  - name: juan
    shell: /bin/bash
    groups: [developers]

repos:
  - path: /srv/shop
    url: https://github.com/acme/shop.git
    ref: v1.4.2
    owner: juan

files:
  - path: /var/www/app
    state: directory
    owner: root
    group: www-data
    mode: "0755"

templates:
  - path: /var/www/app/.env
    src: templates/app.env.tmpl
    owner: root
    group: www-data
    mode: "0640"
    vars: {env: prod}

sudoers:
  - name: juan-restart-nginx
    user: juan
    nopasswd: true
    commands: [/usr/bin/systemctl restart nginx]

containers:
  - name: web
    image: nginx:1.27
    restart: unless-stopped
    ports: ["127.0.0.1:8080:80"]

compose:
  - name: shop
    file: stacks/shop/compose.yaml
    env:
      DB_PASSWORD: '{{ secret "shop.db_password" }}'
```

## Linux and Windows

A Windows host (`os: windows`) accepts only `packages` (winget), `files` and `templates`, with different
rules. Use a separate state file for Windows hosts. See [Windows hosts](../windows.md).
