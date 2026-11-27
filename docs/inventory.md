# Inventory reference

The inventory says **where** to connect, **how** to log in and **which variables** each host gets. It has
three top-level keys: `defaults`, `groups` and `hosts`. Unknown fields are rejected.

## Complete example

```yaml
defaults:                    # applied to every host unless the host overrides it
  user: admin                # SSH user (default: root; Administrator on windows)
  port: 22                   # SSH port (default: 22)
  key: ~/.ssh/id_ed25519     # private key (default shown); with a passphrase, ssh-add it
  known_hosts: ~/.ssh/known_hosts
  become: true               # run commands with sudo
  os: linux                  # linux (default) or windows
  container_runtime: docker  # docker (default), podman or nerdctl
  vars: {env: prod}          # variables for every host
  # proxy_command: ...       # a default route for every host (rare)
  # jump: ...

groups:                      # optional; a host can only use groups defined here
  web:
    vars: {force_https: "true"}
  eu: {}

hosts:
  - name: web1                             # any name; used by --host and in templates
    address: 10.0.0.5                      # IP or DNS name
    groups: [web, eu]
    vars: {server_name: web1.example.com}  # overrides group and default vars

  - name: home
    address: ssh.example.com
    proxy_command: cloudflared access ssh --hostname %h   # Cloudflare Access

  - name: db1
    address: 10.0.1.7
    jump: ops@bastion.example.com:22       # through a bastion, like ssh -J
    container_runtime: podman
    compose_provider: docker-compose       # podman with docker-compose (default: auto)

  - name: desk
    address: 10.0.1.8
    user: ana
    become: true
    container_runtime: podman
    podman_user: ana                       # rootless: containers run under ana's Podman

  - name: win1
    address: 10.0.2.9
    os: windows
    user: Usuario
    become: false                          # required if defaults.become is true
```

## `hosts`

| Field | Required | Default | Meaning |
|-------|----------|---------|---------|
| `name` | yes | | Name used by `--host`, in the output and in templates (`.Host.Name`). |
| `address` | yes | | IP or DNS name. It is also the name looked up in `known_hosts`, **even behind a proxy or bastion**. |
| `port` | | `defaults.port`, then `22` | SSH port. Must match the `known_hosts` entry (`[host]:port` when not 22). |
| `user` | | `defaults.user`, then `root` (`Administrator` on Windows) | SSH login user. |
| `key` | | `defaults.key`, then `~/.ssh/id_ed25519` | Private key, read from the file; it must have no passphrase unless your ssh-agent holds it (keys of the agent are offered after it when `SSH_AUTH_SOCK` is set). `~` is expanded. |
| `known_hosts` | | `defaults.known_hosts`, then `~/.ssh/known_hosts` | File used to verify the host key. |
| `become` | | `defaults.become`, then `false` | Run commands through sudo ([sudo](connection/sudo.md)). Not allowed on Windows. |
| `groups` | | `[]` | Groups the host belongs to; each must be defined under top-level `groups`, and listed once. |
| `vars` | | | String variables for templates and per-host state values. |
| `vars_file` | | | YAML file with more variables for this host, relative to the inventory ([vars_file](#keeping-host-vars-in-their-own-file)). |
| `proxy_command` | | `defaults.proxy_command` | Local command used as the connection, like OpenSSH `ProxyCommand` ([Cloudflare](connection/cloudflared.md)). |
| `jump` | | `defaults.jump` | Bastion, `[user@]host[:port]`, like `ssh -J` ([bastion](connection/bastion.md)). |
| `os` | | `defaults.os`, then `linux` | `linux` or `windows` ([Windows hosts](windows.md)). |
| `container_runtime` | | `defaults.container_runtime`, then `docker` | `docker`, `podman` or `nerdctl` ([containers](state/containers.md)). |
| `compose_provider` | | `defaults.compose_provider`, then `auto` | Podman hosts only: the tool `podman compose` runs, `auto`, `docker-compose` or `podman-compose` ([compose provider](state/containers.md#compose-provider-podman)). Set on a non-podman host it is an error; a value in `defaults` is ignored by docker and nerdctl hosts. |
| `podman_user` | | `defaults.podman_user`, then none (rootful) | Podman hosts only: run the containers and compose stacks under this user's rootless Podman ([rootless Podman](state/containers.md#rootless-podman)). Needs root on the host (`user: root` or `become: true`). Set on a non-podman host it is an error; a value in `defaults` is ignored by docker and nerdctl hosts. |

## `defaults`

Same fields as a host except `name`, `address` and `groups`: `user`, `port`, `key`, `known_hosts`,
`become`, `vars`, `proxy_command`, `jump`, `os`, `container_runtime`, `compose_provider`, `podman_user`.

## `groups`

```yaml
groups:
  web:
    vars: {force_https: "true"}
  staging: {}
```

- Group names use letters, digits, `_` and `-` (up to 64 characters).
- A group is used to **select** hosts (`--group web`), to **share variables**, and to test membership in
  templates (`{{ if has .Host.Groups "web" }}`).
- Groups of groups are not supported yet.

## Variables and precedence

Later wins:

```
defaults.vars  →  each group's vars, in the order the host lists its groups  →  the host's vars_file  →  the host's own vars
```

```yaml
defaults: {vars: {env: prod, region: us}}
groups:
  eu:  {vars: {region: eu}}
  web: {vars: {force_https: "true"}}
hosts:
  - {name: web1, address: 10.0.0.5, groups: [web, eu], vars: {server_name: web1.example.com}}
```

`web1` sees `env=prod`, `region=eu`, `force_https=true`, `server_name=web1.example.com`.

All values are strings (`vars` is a map of strings); quoting values such as `"true"` or `"8080"` keeps the
intent clear when you compare them in templates (`{{ if eq .Host.Vars.force_https "true" }}`).

### Keeping host vars in their own file

With many hosts, keep the connection data in the inventory and each host's variables in a file of its own
with `vars_file`. The path is relative to the inventory file:

```yaml
# inventory.yaml
hosts:
  - {name: web1, address: 10.0.0.5, groups: [web], vars_file: hosts/web1.yaml}
  - {name: web2, address: 10.0.0.6, groups: [web], vars_file: hosts/web2.yaml, vars: {debug: "true"}}
```

```yaml
# hosts/web1.yaml
server_name: web1.example.com
region: us
```

- The file is a map of string variables, like `vars`. An empty file adds nothing.
- Nested maps are allowed, at any depth: `db: {host: db1}` is the variable `db.host`, read as
  `{{ .Host.Vars.db.host }}`. Names keep their case (`DB: {Host: x}` is `.Host.Vars.DB.Host`). Lists are not
  allowed: use one string per key.
- Its variables override `defaults.vars` and the group vars; the host's own `vars` override the file.
- They reach templates and state values like any other host variable (`{{ .Host.Vars.server_name }}`).
- A missing file, one that is not a map, a list value, or a key set twice (`db.host` and `db: {host: ...}`)
  is an error that names the host, the file and the line.
- A name with dots works the same in inline `vars`, groups and `defaults.vars` (`vars: {db.host: db2}`), so
  it overrides the nested value of the file. A variable cannot be a value and a group of values at the same
  time (`db: x` and `db.host: y`): that is an error.
- Do not put secrets here: use the [secrets file](secrets.md) instead.

## Connection route: `proxy_command` and `jump`

| Rule | Detail |
|------|--------|
| One or the other | A host with both `proxy_command` and `jump` is refused (`set either proxy_command or jump, not both`). |
| The host replaces the default | If a host sets `proxy_command` **or** `jump`, the default route (both fields) is ignored for that host. |
| `none` | `proxy_command: none` or `jump: none` turns the default off for that host. |

```yaml
defaults:
  proxy_command: cloudflared access ssh --hostname %h   # every host goes through Cloudflare...
hosts:
  - {name: home1, address: home1.example.com}
  - {name: lan1, address: 192.168.1.10, proxy_command: none}   # ...except this one
```

## Validation errors

| Error | Fix |
|-------|-----|
| `host #N needs name and address` | add both fields |
| `group "x" is not defined (add it under groups:)` | define the group, even as `x: {}` |
| `group "x" is listed twice` | remove the duplicate |
| `invalid group name "x" (letters, digits, _ and -)` | rename the group |
| `os must be linux or windows, got "..."` | fix `os` |
| `container_runtime must be docker, podman or nerdctl, got "containerd"` | containerd is used through `nerdctl` |
| `podman_user only applies to container_runtime: podman` | remove it from that host, or set `container_runtime: podman` |
| `podman_user needs root on the host to run podman as ana` | connect as `root` or set `become: true` |
| `invalid podman_user "..."` | a Linux user name: lowercase letters, digits, `_` and `-` |
| `set either proxy_command or jump, not both` | keep one |
| `become is not supported on windows hosts` | set `become: false` on the Windows host and connect as an administrator |
| `no hosts defined` | add at least one host |

## Next

- How to fill in `address`, `port`, `proxy_command` and `jump`: [connection overview](connection/README.md).
- What to put on the hosts: [state reference](state/README.md).
