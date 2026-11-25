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
- **`state`** is `present` (the default) or `absent`. `files` also accepts `directory`; `containers` and `compose`
  also accept `stopped` (they exist but do not run).
- **Duplicates are rejected:** two entries for the same package, user, group, path, sudo rule, container or
  stack.
- **Order does not matter** inside the file: resources always run in the
  [fixed order](../how-it-works.md#resource-order).
- **Relative paths** (`templates.src`, `compose.file`, `repos.known_hosts`) are relative to the state file
  that holds the entry (an [included file](#splitting-the-state-include) too); `compose.file` is relative to
  the repo when the stack has `repo`.
- **Per-host values:** any string value containing `{{` is rendered per host
  ([templating](../templating.md#per-host-values-in-the-state)). A literal `{{` must be written
  `{{"{{"}}`.
- **Empty fields are left as they are** on the host (for example a `files` entry without `mode`).

## Splitting the state: `include`

A big project (one app with many modules, each with its own `.env` and `.htaccess`) can keep its state in
several files. `include` lists other state files; nxgans reads them all as one state:

```text
deploy/
├── state.yaml
└── modules/
    ├── api.yaml
    ├── web.yaml
    └── web/
        └── web.env.tmpl
```

```yaml
# state.yaml
include:
  - modules/api.yaml
  - modules/web.yaml
packages:
  - name: git
```

```yaml
# modules/web.yaml: any section of a state
env_files:
  - path: /srv/shop/web/.env
    set:
      API_URL: https://api.shop.example.com
templates:
  - path: /srv/shop/web/config/app.env
    src: web/web.env.tmpl        # relative to modules/web.yaml
```

- An included file has the same sections as a state, and may include other files.
- A relative `include` path, and the relative files an included file uses (`templates.src`, `compose.file`,
  `repos.known_hosts`), are relative to the file that holds them.
- The entries of each section are added in order: the file's own entries first, then each included file in
  the order listed. Resources still run in the [fixed order](../how-it-works.md#resource-order).
- It works the same for Linux and Windows hosts: the files are joined when the state is read, before nxgans
  looks at the host.
- Errors: a missing file (`include modules/x.yaml: ... no such file or directory`), a loop
  (`include cycle: a.yaml -> b.yaml -> a.yaml`), a file included twice (`modules/web.yaml is included more
  than once`), and a path with `{{` (`include paths cannot use {{ }}`). Two entries for the same resource in
  different files are a duplicate, as in one file.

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

A Windows host (`os: windows`) accepts only `packages` (winget), `files`, `templates`, `env_files` and
`blocks`, with different rules. Use a separate state file for Windows hosts; `include` works the same for
both. See [Windows hosts](../windows.md).
