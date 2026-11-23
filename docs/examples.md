# Examples (cookbook)

Complete setups you can copy and adapt. Each one gives the inventory, the state, the secrets and the
commands. Replace names, addresses and versions with yours, and always run `plan` before `apply`.

| # | Scenario | Connection | Shows |
|---|----------|------------|-------|
| 1 | [A VPS with a static site](#1-a-vps-with-a-static-site-direct-ssh) | direct | packages, files, templates, containers |
| 2 | [A home server behind Cloudflare](#2-a-home-server-behind-cloudflare-private-repo--env--container) | **cloudflared** | sudo password, private repo in a home folder, `.env`, container |
| 3 | [A fleet behind a bastion](#3-a-fleet-behind-a-bastion-groups-and-per-host-values) | jump host | groups, per-host values and secrets |
| 4 | [Cloudflare and direct hosts together](#4-cloudflare-and-direct-hosts-in-one-inventory) | mixed | default route + `none` |
| 5 | [Running from CI through Cloudflare](#5-running-from-ci-through-cloudflare) | **cloudflared** (service token) | non-interactive runs |
| 6 | [A new server with only a password](#6-a-new-server-with-only-a-password) | direct + password | bootstrap the key |
| 7 | [A Windows workstation](#7-a-windows-workstation) | direct | winget, files, templates |
| 8 | [A Podman host with a compose stack](#8-a-podman-host-with-a-compose-stack) | direct | `container_runtime`, compose |

Working examples in the repository: [`examples/`](../examples/) and [`examples/demo-server/`](../examples/demo-server/).

---

## 1. A VPS with a static site (direct SSH)

Root login is allowed on the VPS, no proxy.

```yaml
# inventory.yaml
defaults:
  user: root
hosts:
  - name: vps1
    address: vps1.example.com
    vars: {domain: example.com}
```

```yaml
# state.yaml
packages:
  - name: curl
  - name: docker.io

files:
  - path: /srv/site
    state: directory
    owner: root
    group: root
    mode: "0755"

templates:
  - path: /srv/site/index.html
    src: templates/index.html.tmpl
    mode: "0644"
    vars: {title: "Welcome"}

containers:
  - name: site
    image: nginx:1.27
    restart: unless-stopped
    ports: ["80:80"]
    volumes: ["/srv/site:/usr/share/nginx/html:ro"]
```

```
<!-- templates/index.html.tmpl -->
<h1>{{ .Vars.title }} to {{ .Host.Vars.domain }}</h1>
```

```sh
ssh-keyscan vps1.example.com >> ~/.ssh/known_hosts   # compare the fingerprint first
nxgans plan  -i inventory.yaml -s state.yaml -v
nxgans apply -i inventory.yaml -s state.yaml
nxgans plan  -i inventory.yaml -s state.yaml          # vps1: no changes
```

---

## 2. A home server behind Cloudflare: private repo + .env + container

The server is reached through Cloudflare Access, the user `<user>` has sudo with a password, and the app
lives in the user's own folders. Full connection guide: [connection/cloudflared.md](connection/cloudflared.md).

```yaml
# inventory.yaml
defaults:
  user: <user>
  key: ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
  become: true
  vars: {env: prod}

hosts:
  - name: sshhouse
    address: sshhouse.example.com            # the Cloudflare hostname
    port: 22
    proxy_command: cloudflared access ssh --hostname %h
```

```yaml
# state.yaml
packages:
  - name: git

repos:
  - path: /home/<user>/Documentos/Containers/Proyects/my-app
    url: git@github.com:acme/my-app.git
    ref: main
    owner: <user>
    deploy_key: my_app.deploy_key

templates:
  - path: /home/<user>/Documentos/Containers/Proyects/my-app/.env   # written as <user>, ignored by git
    src: templates/my-app.env.tmpl
    mode: "0640"

containers:
  - name: my-app
    image: ghcr.io/acme/my-app:1.0.0
    restart: unless-stopped
    ports: ["127.0.0.1:3000:3000"]
    volumes: ["/home/<user>/Documentos/Containers/Proyects/my-app/.env:/app/.env:ro"]
```

```
# templates/my-app.env.tmpl
APP_ENV={{ .Host.Vars.env }}
DATABASE_URL={{ secret "my_app.database_url" }}
```

```yaml
# prod.secrets.yaml (encrypt it, then delete it)
my_app:
  database_url: postgres://app:s3cr3t@db.internal/app
  deploy_key: |
    -----BEGIN OPENSSH PRIVATE KEY-----
    ...
    -----END OPENSSH PRIVATE KEY-----
```

```sh
# once
cloudflared access login https://sshhouse.example.com
ssh sshhouse true                                   # save the host key (check the fingerprint)
nxgans secrets keygen > .age-recipients
nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml && rm prod.secrets.yaml

# every time
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass -v
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass
```

The first `plan` shows `install deploy key for <user>`, `clone ... (deploy key is installed first)` and the
template `(after the repo is cloned)`. Deploy key setup: [repos](state/repos.md#private-repositories-deploy-keys).

---

## 3. A fleet behind a bastion: groups and per-host values

Three API servers in a private network, one service definition, different values per server.

```yaml
# inventory.yaml
defaults:
  user: admin
  become: true
  jump: ops@bastion.example.com
  vars: {env: prod, api_tag: "1.4.0"}

groups:
  api:    {vars: {port: "8080"}}
  canary: {vars: {api_tag: "1.5.0"}}

hosts:
  - {name: api1, address: 10.0.1.11, groups: [api]}
  - {name: api2, address: 10.0.1.12, groups: [api]}
  - {name: api3, address: 10.0.1.13, groups: [api, canary], vars: {port: "9090"}}
```

```yaml
# state.yaml
containers:
  - name: api
    image: "ghcr.io/acme/api:{{ .Host.Vars.api_tag }}"
    restart: unless-stopped
    ports: ["127.0.0.1:{{ .Host.Vars.port }}:8080"]
    env:
      APP_ENV: "{{ .Host.Vars.env }}"
      DB_PASSWORD: '{{ secret (printf "%s.db.password" .Host.Name) }}'
```

```yaml
# secrets: one key per host
api1: {db: {password: "..."}}
api2: {db: {password: "..."}}
api3: {db: {password: "..."}}
```

| Host | image tag | port |
|------|-----------|------|
| api1 | 1.4.0 | 8080 |
| api2 | 1.4.0 | 8080 |
| api3 | 1.5.0 (canary group) | 9090 (host var) |

```sh
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass --group canary   # canary first
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass                  # then all
```

---

## 4. Cloudflare and direct hosts in one inventory

```yaml
defaults:
  user: admin
  become: true
  proxy_command: cloudflared access ssh --hostname %h   # most hosts are behind Cloudflare

groups:
  home: {}
  cloud: {}

hosts:
  - {name: nas,   address: nas.example.com,   groups: [home]}
  - {name: media, address: media.example.com, groups: [home]}
  - {name: vps1,  address: 203.0.113.10, groups: [cloud], proxy_command: none}   # direct
```

| Host | Route | Save its host key with |
|------|-------|------------------------|
| `nas`, `media` | cloudflared | `ssh <alias> true` (through `ProxyCommand` in `~/.ssh/config`) |
| `vps1` | direct | `ssh-keyscan 203.0.113.10 >> ~/.ssh/known_hosts` |

```sh
nxgans plan -i inventory.yaml -s state.yaml --group home --ask-become-pass
```

---

## 5. Running from CI through Cloudflare

Same inventory as example 2. In CI there is no browser, so use a Cloudflare Access **service token** and
environment variables. Every credential comes from the CI secret store.

```sh
# CI job (bash)
set -euo pipefail
umask 077
mkdir -p ~/.ssh ~/.config/nxgans
printf '%s\n' "$SSH_PRIVATE_KEY"  > ~/.ssh/id_ed25519
printf '%s\n' "$SSH_KNOWN_HOSTS"  > ~/.ssh/known_hosts          # the line(s) from ssh-keygen -lF / your known_hosts
printf '%s\n' "$NXGANS_AGE_KEY"   > ~/.config/nxgans/age.key    # a CI-only age key listed in .age-recipients

export TUNNEL_SERVICE_TOKEN_ID="$CF_ACCESS_CLIENT_ID"           # read by cloudflared
export TUNNEL_SERVICE_TOKEN_SECRET="$CF_ACCESS_CLIENT_SECRET"
export NXGANS_BECOME_PASS="$SUDO_PASSWORD"                      # not passed to cloudflared

nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age
```

Requirements: `cloudflared` installed in the CI image, a **Service Auth** policy for that token on the SSH
application, and the CI's age public key in `.age-recipients` (then `nxgans secrets rekey`).

---

## 6. A new server with only a password

Your key is not installed and you cannot run `ssh-copy-id`. Install it with nxgans, then drop the password.

```yaml
# inventory.yaml
hosts:
  - {name: new1, address: 192.168.1.50, user: admin, become: true}
```

```yaml
# bootstrap.state.yaml
files:
  - path: /home/admin/.ssh
    state: directory
    mode: "0700"
templates:
  - path: /home/admin/.ssh/authorized_keys
    src: templates/authorized_keys.tmpl
    mode: "0600"
```

```sh
ssh-keyscan 192.168.1.50 >> ~/.ssh/known_hosts      # compare the fingerprint
cp ~/.ssh/id_ed25519.pub templates/authorized_keys.tmpl
nxgans apply -i inventory.yaml -s bootstrap.state.yaml --ask-ssh-pass --ask-become-pass
ssh -o BatchMode=yes admin@192.168.1.50 echo ok
```

The template replaces the whole `authorized_keys`: list every key that must keep access.

---

## 7. A Windows workstation

```yaml
# inventory.yaml
defaults:
  key: ~/.ssh/id_ed25519
groups:
  windows: {}
hosts:
  - {name: desk1, address: 192.168.1.30, os: windows, user: Usuario, groups: [windows]}
```

```yaml
# windows.state.yaml
packages:
  - name: Git.Git
  - name: Microsoft.VisualStudioCode
  - name: Microsoft.PowerShell
    version: 7.4.6.0
files:
  - path: C:\tools
    state: directory
    owner: BUILTIN\Administrators
templates:
  - path: C:\tools\settings.ini
    src: templates/settings.ini.tmpl
    vars: {theme: dark}
```

```sh
nxgans plan  -i inventory.yaml -s windows.state.yaml --group windows
nxgans apply -i inventory.yaml -s windows.state.yaml --group windows
```

Details: [Windows hosts](windows.md).

---

## 8. A Podman host with a compose stack

```yaml
# inventory.yaml
hosts:
  - {name: pod1, address: pod1.example.com, user: admin, become: true, container_runtime: podman}
```

```yaml
# state.yaml
packages:
  - name: podman
  - name: podman-compose

compose:
  - name: shop
    file: stacks/shop/compose.yaml
    env:
      DB_PASSWORD: '{{ secret "shop.db_password" }}'
```

```yaml
# stacks/shop/compose.yaml
services:
  web:
    image: docker.io/library/nginx:1.27
    ports: ["127.0.0.1:8081:80"]
  db:
    image: docker.io/library/postgres:16
    environment:
      POSTGRES_PASSWORD: ${DB_PASSWORD}
    volumes: ["shop-db:/var/lib/postgresql/data"]   # a named volume survives state: absent
volumes:
  shop-db: {}
```

```sh
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass
```

With `podman-compose`, services you delete from the file are not removed by `up`: remove them by hand.
Details: [containers and compose](state/containers.md).
