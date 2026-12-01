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
| 9 | [A Windows server with a modular project](#9-a-windows-server-with-a-modular-project-include-env-and-htaccess) | direct | `include`, `env_files` and `blocks` on Windows, five modules |
| 10 | [Adopt what was added by hand on the server](#10-adopt-what-was-added-by-hand-on-the-server) | any | `nxgans adopt`, `only`, `position: in-place`, secrets per server |
| 11 | [Two projects from one repo on the same servers](#11-two-projects-from-one-repo-on-the-same-servers) | any | `projectSecret`, one state per project or one for both |
| 12 | [A folder or a repo, then its `.env` with secrets](#12-a-folder-or-a-repo-then-its-env-with-secrets-in-one-run) | any | `files` `state: directory` or `repos`, then `templates` in one `apply` |
| 13 | [A Podman host that uses docker-compose](#13-a-podman-host-that-uses-docker-compose) | direct | `compose_provider`, the Podman socket, a bootstrap state with `include` |
| 14 | [Stop, start again and remove a service](#14-stop-start-again-and-remove-a-service) | any | `state: stopped`, `present`, `absent` on containers and compose |
| 15 | [Commands: automatic and on demand](#15-commands-automatic-and-on-demand) | any | `on_change`, `unless`, `manual: true` and `nxgans run` (restart, rebuild, backup) |
| 16 | [Many hosts, each with its own vars file](#16-many-hosts-each-with-its-own-vars-file) | any | `vars_file`, precedence with groups and inline `vars`, replicas sharing a file, nested maps |
| 17 | [Long deploys that finish on their own, with notifications](#17-long-deploys-that-finish-on-their-own-with-notifications) | any | `apply --detach`, `nxgans jobs`, hooks and a notifiers file, rootless and Windows hosts, cancel, timeout, CI |

Working examples in the repository: [`examples/`](../examples/), [`examples/demo-server/`](../examples/demo-server/), [`examples/windows-modules/`](../examples/windows-modules/) and [`examples/host-vars-files/`](../examples/host-vars-files/) and [`examples/service-mode/`](../examples/service-mode/).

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
      DB_PASSWORD: '{{ hostSecret "db.password" }}'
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

## 9. A Windows server with a modular project: `include`, `.env` and `.htaccess`

A PHP project (`orbis`) runs under Apache on two Windows servers, production and staging. It has five
modules, and each one has its own `.env` and `.htaccess` that already exist on the servers. nxgans only adds
or changes what the state lists: every other variable and rule stays as it is.

The state is split with [`include`](state/README.md#splitting-the-state-include): `state.yaml` keeps what
every module shares, and each module has its own file. Values that change between the two servers live in
the inventory, and the passwords in the secrets, one set per server.

```text
examples/windows-modules/
├── inventory.yaml
├── secrets.example.yaml
├── state.yaml
└── modules/
    ├── billing.yaml
    ├── people.yaml
    ├── contracts.yaml
    ├── helpdesk.yaml
    └── reports.yaml
```

```yaml
# inventory.yaml
# Two Windows servers run the same modular PHP project (orbis) under Apache.
# Values that change between them live here and reach the state as {{ .Host.Vars.x }}.
defaults:
  os: windows
  user: Administrator          # an account in the Administrators group
  key: ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
  vars:
    root: C:\xampp\htdocs\orbis

hosts:
  - name: orbis-prod
    address: 203.0.113.30
    vars:
      env: production
      domain: orbis.example.com
      db_host: 10.0.10.5
  - name: orbis-staging
    address: 203.0.113.31
    vars:
      env: staging
      domain: staging.orbis.example.com
      db_host: 10.0.20.5
```

```yaml
# state.yaml
# orbis: one PHP project with five modules, each with its own .env and .htaccess.
# This file keeps what every module shares; each module has its own file.
#
#   C:\xampp\htdocs\orbis\
#   ├── .env  .htaccess                      shared (this file)
#   ├── billing\api\.env  billing\.htaccess  modules/billing.yaml
#   ├── people\.env  people\uploads\.htaccess modules/people.yaml
#   ├── contracts\backend\api\.env
#   │   contracts\automation\.env
#   │   contracts\automation\storage\.htaccess modules/contracts.yaml
#   ├── helpdesk\.env  helpdesk\tests\.htaccess modules/helpdesk.yaml
#   └── reports\.env  reports\.htaccess      modules/reports.yaml
#
# nxgans only edits files that already exist: every .env keeps the variables
# it has, and every .htaccess keeps its own rules outside the nxgans blocks.
include:
  - modules/billing.yaml
  - modules/people.yaml
  - modules/contracts.yaml
  - modules/helpdesk.yaml
  - modules/reports.yaml

env_files:
  - path: '{{ .Host.Vars.root }}\.env'
    set:
      APP_ENV: "{{ .Host.Vars.env }}"
      APP_URL: "https://{{ .Host.Vars.domain }}"
      DB_HOST: "{{ .Host.Vars.db_host }}"
      DB_PASSWORD: '{{ hostSecret "db_password" }}'

blocks:
  - path: '{{ .Host.Vars.root }}\.htaccess'
    name: security
    position: top
    content: |
      Options -Indexes
      <FilesMatch "^\.env$">
        Require all denied
      </FilesMatch>
  - path: '{{ .Host.Vars.root }}\.htaccess'
    name: https
    content: |
      RewriteEngine On
      RewriteCond %{HTTPS} off
      RewriteRule ^ https://%{HTTP_HOST}%{REQUEST_URI} [R=301,L]
```

```yaml
# modules/billing.yaml
# billing: invoices and payments. Its API has its own .env.
env_files:
  - path: '{{ .Host.Vars.root }}\billing\api\.env'
    set:
      APP_URL: "https://{{ .Host.Vars.domain }}/billing"
      DB_HOST: "{{ .Host.Vars.db_host }}"
      DB_DATABASE: orbis_billing
      PAYMENTS_API_KEY: '{{ projectSecret "payments_key" }}'

blocks:
  - path: '{{ .Host.Vars.root }}\billing\.htaccess'
    name: cache
    content: |
      <IfModule mod_expires.c>
        ExpiresActive On
        ExpiresByType application/pdf "access plus 1 hour"
      </IfModule>
```

```yaml
# modules/people.yaml
# people: staff records. Users upload documents, so the upload folder must
# never run scripts.
env_files:
  - path: '{{ .Host.Vars.root }}\people\.env'
    set:
      UPLOAD_MAX_MB: "20"
      MAIL_FROM: "people@{{ .Host.Vars.domain }}"

blocks:
  - path: '{{ .Host.Vars.root }}\people\uploads\.htaccess'
    name: no-scripts
    content: |
      <FilesMatch "\.(php|phtml|phar|cgi|pl|py)$">
        Require all denied
      </FilesMatch>
      Options -ExecCGI
```

```yaml
# modules/contracts.yaml
# contracts: a backend API plus an automation worker, each with its own .env,
# and a storage folder that must never be served.
env_files:
  - path: '{{ .Host.Vars.root }}\contracts\backend\api\.env'
    set:
      DB_HOST: "{{ .Host.Vars.db_host }}"
      DB_DATABASE: orbis_contracts
      STORAGE_PATH: '{{ .Host.Vars.root }}\contracts\automation\storage'
  - path: '{{ .Host.Vars.root }}\contracts\automation\.env'
    set:
      API_URL: "https://{{ .Host.Vars.domain }}/contracts/api"
      WORKER_TOKEN: '{{ projectSecret "worker_token" }}'

blocks:
  - path: '{{ .Host.Vars.root }}\contracts\automation\storage\.htaccess'
    name: deny-all
    content: |
      Require all denied
```

```yaml
# modules/helpdesk.yaml
# helpdesk: tickets and email. Its tests folder lives in the web root and must
# not be reachable from the internet.
env_files:
  - path: '{{ .Host.Vars.root }}\helpdesk\.env'
    set:
      MAIL_HOST: smtp.example.com
      MAIL_PORT: "587"
      MAIL_PASSWORD: '{{ projectSecret "mail_password" }}'
      TICKETS_URL: "https://{{ .Host.Vars.domain }}/helpdesk"

blocks:
  - path: '{{ .Host.Vars.root }}\helpdesk\tests\.htaccess'
    name: deny-all
    content: |
      Require all denied
```

```yaml
# modules/reports.yaml
# reports: exports to PDF and Excel. Two blocks in the same .htaccess, plus a
# block in the PHP ini that ships with the server (";" is its comment marker).
env_files:
  - path: '{{ .Host.Vars.root }}\reports\.env'
    set:
      EXPORT_PATH: '{{ .Host.Vars.root }}\reports\exports'
      REPORTS_TIMEZONE: America/Bogota

blocks:
  - path: '{{ .Host.Vars.root }}\reports\.htaccess'
    name: downloads
    position: top
    content: |
      <FilesMatch "\.(pdf|xlsx)$">
        Header set Content-Disposition attachment
      </FilesMatch>
  - path: '{{ .Host.Vars.root }}\reports\.htaccess'
    name: cache
    content: |
      Header set Cache-Control "no-store"
  - path: C:\xampp\php\php.ini
    name: reports-limits
    comment: ";"
    content: |
      memory_limit = 512M
      max_execution_time = 120
```

```yaml
# secrets.example.yaml
# Copy to secrets.yaml (ignored by git), fill in the values, and encrypt it:
#   nxgans secrets encrypt -R .age-recipients -o secrets.yaml.age secrets.yaml
# One set of values per server: the state reads them with hostSecret and projectSecret.
orbis-prod:
  db_password: change-me
  billing: {payments_key: change-me}
  contracts: {worker_token: change-me}
  helpdesk: {mail_password: change-me}
orbis-staging:
  db_password: change-me
  billing: {payments_key: change-me}
  contracts: {worker_token: change-me}
  helpdesk: {mail_password: change-me}
```

Try it on staging first:

```sh
cd examples/windows-modules
nxgans plan  -i inventory.yaml -s state.yaml --secrets secrets.yaml.age --host orbis-staging
nxgans apply -i inventory.yaml -s state.yaml --secrets secrets.yaml.age --host orbis-staging
```

`plan` lists one line per file that changes, never the values. On a server where some variables are already
right, it looks like this:

```text
== orbis-staging (203.0.113.31)
  ~ env-file[C:\xampp\htdocs\orbis\.env]: add DB_PASSWORD, update APP_URL
  ~ env-file[C:\xampp\htdocs\orbis\billing\api\.env]: add PAYMENTS_API_KEY
  ~ env-file[C:\xampp\htdocs\orbis\contracts\automation\.env]: add WORKER_TOKEN
  ~ block[C:\xampp\htdocs\orbis\.htaccess#security]: add block security
  ~ block[C:\xampp\htdocs\orbis\people\uploads\.htaccess#no-scripts]: add block no-scripts
  ~ block[C:\xampp\php\php.ini#reports-limits]: update block reports-limits
```

- **Adding a module** is one new file under `modules/` and one line in `include`.
- **The same state serves both servers:** `root`, `env`, `domain` and `db_host` come from the inventory, and
  each server reads its own secrets (`hostSecret "db_password"`), and each module its own group
  (`projectSecret "payments_key"` in `billing.yaml` reads `<host>.billing.payments_key`).
- **Every file must exist** on the server: nxgans edits `.env` and `.htaccess` files, it does not create them
  (use `templates` for that).
- **Windows rules:** UTF-8 files (a BOM is kept), CRLF kept, UTF-16 refused. See
  [Windows hosts](windows.md#editing-existing-files-env_files-blocks).

---

## 10. Adopt what was added by hand on the server

A shop runs on `prod` and `staging`. Someone edited its `.env` and `.htaccess` on the servers by hand, and
`plan` says so:

```
== prod (10.0.0.1)
  ? env-file[/srv/shop/.env]: 2 variables are not managed: MAIL_PORT, SENTRY_DSN (run nxgans adopt)
  ? block[/srv/shop/public/.htaccess#cache]: 3 lines are not managed (run nxgans adopt)
```

The goal: the state manages those items from now on, each server keeps its own values, and nothing on the
servers moves.

```yaml
# inventory.yaml
hosts:
  - name: prod
    address: 10.0.0.1
  - name: staging
    address: 10.0.0.2
```

```yaml
# state.yaml, before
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

```sh
# 1. answer per item: manage MAIL_PORT, SENTRY_DSN only on prod, manage the three .htaccess lines
nxgans adopt -i inventory.yaml -s state.yaml

# 2. see what apply will do: only "wrap 3 lines in block adopted" on each server
nxgans plan -i inventory.yaml -s state.yaml --secrets secrets.yaml

# 3. apply, then encrypt the new secrets file before it goes anywhere
nxgans apply -i inventory.yaml -s state.yaml --secrets secrets.yaml
nxgans secrets encrypt -R .age-recipients -o secrets.yaml.age secrets.yaml && rm secrets.yaml
```

```yaml
# state.yaml, after (commit it: it holds names, not values)
env_files:
  - path: /srv/shop/.env
    set:
      APP_ENV: production
      MAIL_PORT: '{{ hostSecret "MAIL_PORT" }}'
      SENTRY_DSN: '{{ hostSecret "SENTRY_DSN" }}'
    only:
      SENTRY_DSN: [prod]
blocks:
  - path: /srv/shop/public/.htaccess
    name: cache
    content: |
      ExpiresActive On
  - path: /srv/shop/public/.htaccess
    name: adopted
    position: in-place
    content: |
      RewriteEngine On
      RewriteRule ^api/(.*)$ index.php [L]
      SetEnv APP_MODE {{ hostSecret "APP_MODE" }}
```

```yaml
# secrets.yaml (written by adopt, mode 0600)
prod:
  MAIL_PORT: "587"
  SENTRY_DSN: "https://..."
  APP_MODE: "produccion"
staging:
  MAIL_PORT: "2525"
  APP_MODE: "pruebas"
```

- **Values stay out of git and out of the terminal**: adopt only shows `values differ` or `same value`.
- **`only:`** keeps `SENTRY_DSN` on prod; staging never gets it.
- **`position: in-place`** wraps the lines where they are, so the order of the `RewriteRule` lines is kept.
- The full session, every answer and the errors: [nxgans adopt](adopt.md).

---

## 11. Two projects from one repo on the same servers

The same code runs twice on each server: `/srv/shop` and `/srv/shop-b`. Only the values of the variables
change, and `shop-b` has one variable more (`PAYMENTS_KEY`). The goal: write each project once, never type
its name in the state, and choose freely between one state per project or one state for both.

**The trick:** name each state file after its project and use `projectSecret`. The project is the name of the
file that holds the line, so the lines of both files are identical.

The secrets file has three levels, always in this order: **server → project → variable**.
`projectSecret "MAIL_PORT"` in `shop-b.yaml` on `prod` reads `prod.shop-b.MAIL_PORT`.

```yaml
# inventory.yaml
hosts:
  - name: prod
    address: 10.0.0.1
  - name: staging
    address: 10.0.0.2
```

```yaml
# shop.yaml
env_files:
  - path: /srv/shop/.env
    set:
      APP_ENV: production
      MAIL_PORT: '{{ projectSecret "MAIL_PORT" }}'       # reads <host>.shop.MAIL_PORT
      DB_PASSWORD: '{{ projectSecret "DB_PASSWORD" }}'
```

```yaml
# shop-b.yaml: the same lines, its own folder, one variable more
env_files:
  - path: /srv/shop-b/.env
    set:
      APP_ENV: production
      MAIL_PORT: '{{ projectSecret "MAIL_PORT" }}'       # reads <host>.shop-b.MAIL_PORT
      DB_PASSWORD: '{{ projectSecret "DB_PASSWORD" }}'
      PAYMENTS_KEY: '{{ projectSecret "PAYMENTS_KEY" }}'
```

```yaml
# secrets.yaml: one file for both projects
# level 1: the server (host name in the inventory)
# level 2: the project (name of the state file: shop.yaml -> shop)
# level 3: the variables
prod:                    # server
  shop:                  # project (shop.yaml)
    MAIL_PORT: "587"     # variables
    DB_PASSWORD: "..."
  shop-b:                # project (shop-b.yaml)
    MAIL_PORT: "2525"
    DB_PASSWORD: "..."
    PAYMENTS_KEY: "..."
staging:                 # server
  shop:                  # project
    MAIL_PORT: "2525"
    DB_PASSWORD: "..."
  shop-b:
    MAIL_PORT: "2525"
    DB_PASSWORD: "..."
    PAYMENTS_KEY: "..."
```

### Option A: one state per project

Run each file on its own. Each team, or each pipeline, handles only its project:

```
$ nxgans plan -i inventory.yaml -s shop-b.yaml --secrets secrets.yaml
== prod (10.0.0.1)
  ~ env-file[/srv/shop-b/.env]: add DB_PASSWORD, add MAIL_PORT, add PAYMENTS_KEY
prod: 1 change(s) pending
== staging (10.0.0.2)
  ~ env-file[/srv/shop-b/.env]: add DB_PASSWORD, add MAIL_PORT, add PAYMENTS_KEY
staging: 1 change(s) pending
```

### Option B: one state for both

Add a third file that includes the other two, and run that one. `shop.yaml` and `shop-b.yaml` do not change:

```yaml
# state.yaml
include: [shop.yaml, shop-b.yaml]
```

```
$ nxgans plan -i inventory.yaml -s state.yaml --secrets secrets.yaml
== prod (10.0.0.1)
  ~ env-file[/srv/shop/.env]: add DB_PASSWORD, add MAIL_PORT
  ~ env-file[/srv/shop-b/.env]: add DB_PASSWORD, add MAIL_PORT, add PAYMENTS_KEY
prod: 2 change(s) pending
== staging (10.0.0.2)
  ~ env-file[/srv/shop/.env]: add DB_PASSWORD, add MAIL_PORT
  ~ env-file[/srv/shop-b/.env]: add DB_PASSWORD, add MAIL_PORT, add PAYMENTS_KEY
staging: 2 change(s) pending
```

You can switch from A to B, or back, at any time: the keys are the same in both, so the secrets file does not
change.

### Ways to write a secret

All of these work. Pick the shortest one that says what you mean:

| You write | On `prod` it reads | Use it when |
|---|---|---|
| `'{{ secret "smtp.password" }}'` | `smtp.password` | the value is the same on every server |
| `'{{ hostSecret "MAIL_PORT" }}'` | `prod.MAIL_PORT` | each server has its value, one project per server |
| `'{{ projectSecret "MAIL_PORT" }}'` | `prod.shop-b.MAIL_PORT` (in `shop-b.yaml`) | several projects per server, the project from the file name |
| `'{{ hostSecret "shop-b.MAIL_PORT" }}'` | `prod.shop-b.MAIL_PORT` | the same, with the project written by hand (the file has another name) |
| `'{{ secret (printf "%s.MAIL_PORT" .Host.Name) }}'` | `prod.MAIL_PORT` | the long form of `hostSecret`, still valid |

In a `.htaccess` block the same functions go as the whole value of a `SetEnv` line, without quotes:

```yaml
blocks:
  - path: /srv/shop-b/public/.htaccess
    name: app
    content: |
      SetEnv APP_MODE {{ projectSecret "APP_MODE" }}
```

### Adding a variable later

Someone adds `NEW_FLAG=1` by hand to `/srv/shop-b/.env`. `plan` reports it, and `adopt` writes it in the
right file with the short form:

```sh
nxgans adopt -i inventory.yaml -s state.yaml --project-per-file   # option B
nxgans adopt -i inventory.yaml -s shop-b.yaml --project-per-file  # option A
```

Both write `NEW_FLAG: '{{ projectSecret "NEW_FLAG" }}'` in `shop-b.yaml` and the values as
`<host>.shop-b.NEW_FLAG`. `shop.yaml` is not touched.

- **The file name is the project:** letters, digits, `_` and `-` (`shop-b.yaml`, not `shop b.yaml`).
- **Renaming a file** changes its keys: `plan` stops with `secret not found: "prod.<new name>.MAIL_PORT"`
  and touches nothing. Rename the group in the secrets file too.
- More about both functions: [Templating](templating.md#one-secret-per-server-hostsecret-and-projectsecret).

## 12. A folder or a repo, then its `.env` with secrets, in one run

One `apply` can create a folder (or clone a repo) and write a `.env` with its secrets inside it. There is no
step for "insert the credentials": the template is rendered on your machine with the variables and secrets
already in it, and uploaded whole. nxgans orders the work by itself.

```
# templates/app.env.tmpl
APP_ENV=production
DB_PASSWORD={{ hostSecret "db.password" }}
```

```yaml
# secrets.yaml
prod:
  db:
    password: "..."
```

### Case 1: a folder, then the `.env`

```yaml
files:
  - path: /srv/app
    state: directory                 # created when missing, like mkdir -p

templates:
  - path: /srv/app/.env              # exactly inside that folder
    src: templates/app.env.tmpl
    mode: "0640"
```

`plan` on a new server shows the template after the folder:

```
  ~ file[/srv/app]: create directory
  ~ template[/srv/app/.env]: create from template templates/app.env.tmpl (after its directory is created) (<size> bytes)
```

`apply` creates the folder first, then writes the `.env` with every value in it.

### Case 2: clone a repo, then the `.env`

```yaml
repos:
  - path: /srv/app
    url: git@github.com:acme/app.git
    ref: v1.0.0                      # tag, branch or full commit hash
    owner: deploy                    # must exist (create it in users)
    deploy_key: app.deploy_key       # private repo: a read-only deploy key

templates:
  - path: /srv/app/.env
    src: templates/app.env.tmpl
    mode: "0640"
```

Repos run before `files`, `templates` and `env_files`, so the template is written into the fresh working
tree. On the first run `plan` shows `(after the repo is cloned)`:

```
  ~ template[/srv/app/.env]: create from template templates/app.env.tmpl (after the repo is cloned) (<size> bytes)
```

- The `.env` is written **as the repo owner** (`deploy`) and listed in the repo's `.git/info/exclude`, so git
  ignores it without a `.gitignore` entry.
- The repo must **not track** `.env`: `plan` fails if it does. Remove it from git, or write the file elsewhere.

### What not to do

Do not create the file with `templates` and then edit it with `env_files`: a path can be in one or the other,
not both. `templates` owns the whole file; `env_files` only changes some variables of a `.env` that already
exists on the server and leaves the rest alone.

| The `.env`... | Use |
|---------------|-----|
| is created by nxgans | `templates`, with every variable in the template |
| already exists on the server and the rest must stay as is | `env_files` |
- Details: [files](state/files.md), [templates in a repo](state/templates.md#templates-inside-a-git-repo), [repos](state/repos.md), [env_files](state/edits.md#env_files).

## 13. A Podman host that uses docker-compose

Many Podman servers run their stacks with `docker-compose` instead of `podman-compose` (same compose files as
Docker hosts, same container names, `docker-compose` features). nxgans still runs `podman compose`; the
inventory says which tool it must run.

```yaml
# inventory.yaml
hosts:
  - name: pod2
    address: pod2.example.com
    user: admin
    become: true                       # Podman runs rootful: root or sudo
    container_runtime: podman
    compose_provider: docker-compose   # auto (default), docker-compose or podman-compose
```

docker-compose talks to Podman through its API socket, which is off by default. A small bootstrap state
installs the tools and turns the socket on:

```yaml
# bootstrap.state.yaml
packages:
  - name: podman
  - name: docker-compose     # Fedora; the package name depends on the distribution

commands:
  - name: podman-socket
    run: systemctl enable --now podman.socket
    unless: systemctl is-active --quiet podman.socket
```

The real state includes it, so the packages and the socket stay managed afterwards:

```yaml
# state.yaml
include:
  - bootstrap.state.yaml

compose:
  - name: shop
    file: stacks/shop/compose.yaml
    env:
      DB_PASSWORD: '{{ secret "shop.db_password" }}'
```

On a new server, apply the bootstrap first, then the state:

```sh
nxgans apply -i inventory.yaml -s bootstrap.state.yaml --host pod2 --ask-become-pass
nxgans apply -i inventory.yaml -s state.yaml --host pod2 --secrets prod.secrets.yaml.age --ask-become-pass
```

Why two steps: commands run after every other section, so in a single first run `compose` would start the stack
before `podman-socket` turned the socket on. After the first time, one `apply` of `state.yaml` is enough.

`plan` checks the provider on every run, so a broken host fails in `plan`, not halfway through `apply`:

```
== pod2 (pod2.example.com)
  ! compose[shop]: docker-compose cannot reach the Podman API (systemctl enable --now podman.socket): failed to connect to the docker API at unix:///run/podman/podman.sock; check if the path is correct and if the daemon is running: dial unix /run/podman/podman.sock: connect: no such file or directory
pod2: 0 change(s) pending, 1 resource(s) failed
```

| `plan` says | Means | Fix |
|-------------|-------|-----|
| `compose provider docker-compose not found on the host` | not in `PATH` nor in the docker `cli-plugins` directories | install it, or set `compose_provider: podman-compose` |
| `docker-compose cannot reach the Podman API` | the socket is off | `systemctl enable --now podman.socket` (the bootstrap above) |
| `podman compose found no compose provider` | `auto`, and neither tool is installed | install one of them |

- With `compose_provider: podman-compose` no socket is needed: drop the `podman-socket` command and install
  `podman-compose` instead.
- Do not switch the provider of a running stack lightly: the two tools name containers differently
  (`shop-web-1` and `shop_web_1`). Bring the stack down first (`state: absent`), then switch.
- Details: [compose provider](state/containers.md#compose-provider-podman), [`include`](state/README.md).

## 14. Stop, start again and remove a service

A shop runs as a container (`api`) and a compose stack (`shop`). Sometimes it has to stop for a while (a
migration window, a server that should only run the service on demand) without losing its containers, data
or configuration. That is `state: stopped`.

```yaml
# state.yaml
containers:
  - name: api
    image: ghcr.io/acme/api:1.4.0
    restart: unless-stopped            # not "always": see below
    ports: ["127.0.0.1:8080:80"]
    state: stopped                     # exists, does not run

compose:
  - name: shop
    file: stacks/shop/compose.yaml
    state: stopped
```

| Step | Change in the state | `plan` shows |
|------|---------------------|--------------|
| stop it | `state: stopped` | `stop container (was running)` and `stop running services db,web` |
| someone starts it by hand | nothing | the same lines again: `apply` stops it again |
| start it again | `state: present` (or remove the line) | `start container (was exited)` and `start stopped services db,web` |
| remove it | `state: absent` | `remove container` and `bring down and remove stack` |

Stopping it:

```
== web1 (10.0.0.5)
  ~ container[api]: stop container (was running)
  ~ compose[shop]: stop running services db,web
web1: 2 change(s) pending
```

Starting it again: the **same** containers start, nothing is recreated, because `state` is not part of the spec:

```
== web1 (10.0.0.5)
  ~ container[api]: start container (was exited)
  ~ compose[shop]: start stopped services db,web
web1: 2 change(s) pending
```

On a server where it does not exist yet, `stopped` creates it without starting it, ready for later:

```
  ~ container[api]: create container ghcr.io/acme/api:1.4.0, stopped
  ~ compose[shop]: create stack, stopped
```

- `stopped` keeps the containers, networks, volumes and `/opt/nxgans/compose/shop/`. `absent` removes the
  containers and that directory, **including relative bind mounts** (`./data:/var/lib/...`); named volumes are
  kept.
- Changing the image or the compose file while stopped recreates the containers, still stopped
  (`update stack (compose file or env changed), stopped`).
- `restart: always` is refused with `stopped`, because Docker and Podman start those containers again when the
  runtime restarts: `state: stopped with restart: always is started again when the runtime restarts (use
  unless-stopped, on-failure or no)`.
- Do not stop it with a command instead: `containers` would start it again on every `apply`, and the command
  stop it again.
- Details: [containers and compose](state/containers.md).

## 15. Commands: automatic and on demand

Not everything is a state. Migrations, restarts, rebuilds or backups are actions. `commands` runs them in two
ways: **automatic**, when something changed or a check fails, and **on demand**, only when you ask.

```yaml
# state.yaml
compose:
  - name: shop
    file: stacks/shop/compose.yaml
    env:
      DB_PASSWORD: '{{ secret "shop.db_password" }}'

commands:
  # Automatic: right after the stack changed in this apply.
  - name: shop-migrate
    run: docker compose -p shop -f /opt/nxgans/compose/shop/compose.yaml exec -T app ./bin/migrate
    on_change: ["compose[shop]"]

  # Automatic: only while the check fails (it also runs during plan, so it must only read).
  - name: shop-heal-app
    run: docker restart shop-app-1
    unless: test "$(docker inspect -f '{{"{{"}}.State.Health.Status}}' shop-app-1)" = healthy

  # On demand: never in plan or apply, only with nxgans run.
  - name: shop-rebuild
    run: docker compose -p shop -f /opt/nxgans/compose/shop/compose.yaml up -d --build --force-recreate
    manual: true
  - name: shop-restart-app
    run: docker compose -p shop -f /opt/nxgans/compose/shop/compose.yaml restart app
    manual: true
  - name: shop-backup
    run: >-
      mkdir -p /srv/backups &&
      docker compose -p shop -f /opt/nxgans/compose/shop/compose.yaml exec -T db pg_dump -U postgres shop
      | gzip > /srv/backups/shop-$(date +%F).sql.gz
    manual: true
```

A normal `plan` only shows the automatic ones, and only when they would run:

```
== web1 (10.0.0.5)
  ~ compose[shop]: update stack (compose file or env changed)
  ~ command[shop-migrate]: run (compose[shop] changed)
web1: 2 change(s) pending
```

The manual ones run when you name them, on the hosts you choose, and nothing else of the state is applied:

```sh
nxgans run shop-backup -i inventory.yaml -s state.yaml --host web1
nxgans run -i inventory.yaml -s state.yaml --group web shop-rebuild shop-restart-app   # in state order
nxgans run shop-rebuild -i inventory.yaml -s state.yaml --host web1 -v                 # also prints the command
```

```
== web1 (10.0.0.5)
  ~ command[shop-backup]: run (manual)
web1: 1 change(s) applied
```

What to keep in mind:

- **Braces of `--format`**: every state value with `{{` is a template, so docker's and podman's `--format`
  braces are written `{{"{{"}}`: `-f '{{"{{"}}.State.Health.Status}}'` reaches the server as
  `-f '{{.State.Health.Status}}'`.
- **Output**: `nxgans run` reports whether the command worked, not what it printed. Write results to a file
  (like the backup above), or look at them on the server.
- **`unless` and `plan`**: the check runs during `plan`, before `apply` changes anything. If an earlier resource
  of the same run changes what it checks, `apply` may run a command `plan` did not show.
- **Use the stack's own files**: an uploaded stack lives in `/opt/nxgans/compose/<name>/` with its `.env` next
  to `compose.yaml`, so compose finds the env by itself. For a stack [from a repo](state/containers.md#stacks-built-from-a-repo)
  with `env`, add `--env-file /opt/nxgans/compose/<name>/.env`.
- **Same compose provider**: on a Podman host with `compose_provider`, use it in the command too
  (`PODMAN_COMPOSE_PROVIDER=podman-compose podman compose ...`); another provider creates a second copy of the stack.
- **Secrets**: `{{ secret }}` is refused in `run` and `unless` (they appear in `plan -v`). Read them from a file
  the state manages.
- Details: [commands](state/commands.md), [`nxgans run`](state/commands.md#manual-commands-nxgans-run).

## 16. Many hosts, each with its own vars file

A shop runs on four servers: one in the EU, two replicas in the US and a staging box. They all get the same
state (nginx, a vhost, the API container), but each one needs its own domain, image tag, port or worker count.
With everything under `hosts[].vars`, `inventory.yaml` grows into a long file where connection data and
per-host settings are mixed, and two people editing two different hosts touch the same file.

`vars_file` splits it: the inventory keeps **who the hosts are and how to reach them**, and each host's
**non-secret values** go in a file of their own. Templates and state still read them as `{{ .Host.Vars.x }}`.

```
host-vars-files/
├── inventory.yaml          # connection data, groups, shared defaults
├── host_vars/
│   ├── web1.yaml           # one host
│   ├── us-shop.yaml        # shared by web2 and web3
│   └── staging1.yaml
├── templates/shop.conf.tmpl
├── state.yaml              # one state for every host
└── secrets.example.yaml    # passwords: never in host_vars
```

The complete project is in [`examples/host-vars-files/`](../examples/host-vars-files/) and [`examples/service-mode/`](../examples/service-mode/).

### Case 1: the inventory only says how to connect

```yaml
# inventory.yaml
defaults:
  user: admin
  become: true
  vars: {env: prod, api_port: "8080", node: single}

groups:
  web: {vars: {workers: "2"}}
  eu:  {vars: {region: eu}}
  us:  {vars: {region: us}}

hosts:
  - {name: web1, address: 10.0.1.10, groups: [web, eu], vars_file: host_vars/web1.yaml}
  - {name: web2, address: 10.0.2.10, groups: [web, us], vars_file: host_vars/us-shop.yaml, vars: {node: a}}
  - {name: web3, address: 10.0.2.11, groups: [web, us], vars_file: host_vars/us-shop.yaml, vars: {node: b}}
  - {name: staging1, address: 10.0.9.10, groups: [web, eu], vars_file: host_vars/staging1.yaml, vars: {api_tag: "pr-412"}}
```

```yaml
# host_vars/web1.yaml
domain: shop.example.eu
api_tag: "1.8.2"
workers: "4"        # a bigger machine: overrides the web group
```

- The path is **relative to the inventory file**, not to the folder you run nxgans from, so
  `nxgans plan -i deploy/inventory.yaml` finds `deploy/host_vars/web1.yaml`.
- The file is a map, like `vars`: `key: value`, one per line. Quote values such as `"1.8.2"` or `"4"`
  so they stay text. Related values can be nested (case 5).
- The name `host_vars/` is only a convention: any path works.

### Case 2: one state, filled in by each host

```yaml
# state.yaml
packages:
  - name: nginx

templates:
  - path: /etc/nginx/conf.d/shop.conf
    src: templates/shop.conf.tmpl
    mode: "0644"

containers:
  - name: shop-api
    image: "ghcr.io/acme/shop-api:{{ .Host.Vars.api_tag }}"
    restart: unless-stopped
    ports: ["127.0.0.1:{{ .Host.Vars.api_port }}:8080"]
    env:
      APP_ENV: "{{ .Host.Vars.env }}"
      APP_URL: "https://{{ .Host.Vars.domain }}"
      REGION: "{{ .Host.Vars.region }}"
      WORKERS: "{{ .Host.Vars.workers }}"
      NODE: "{{ .Host.Vars.node }}"
      DB_PASSWORD: '{{ hostSecret "db_password" }}'
```

```
# templates/shop.conf.tmpl
server {
    listen 80;
    server_name {{ .Host.Vars.domain }};

    location / {
        proxy_pass http://127.0.0.1:{{ .Host.Vars.api_port }};
        proxy_set_header Host $host;
    }
}
```

The state does not know where a variable came from: `defaults`, a group, the `vars_file` or inline `vars` all
end up in the same `.Host.Vars`.

### Case 3: who wins when a value is in several places

Later wins:

```
defaults.vars  →  group vars (in the order the host lists them)  →  vars_file  →  the host's own vars
```

What each host ends up with:

| Variable | web1 | web2 | web3 | staging1 | Comes from |
|----------|------|------|------|----------|------------|
| `env` | prod | prod | prod | **staging** | defaults; staging1's file overrides it |
| `api_port` | 8080 | 8080 | 8080 | **9090** | defaults; staging1's file overrides it |
| `region` | eu | us | us | eu | group `eu` or `us` |
| `workers` | **4** | 2 | 2 | 2 | group `web`; web1's file overrides it |
| `domain` | shop.example.eu | shop.example.com | shop.example.com | staging.shop.example.eu | the vars_file |
| `api_tag` | 1.8.2 | 1.8.2 | 1.8.2 | **pr-412** | the vars_file; staging1's inline `vars` override it |
| `node` | single | **a** | **b** | single | defaults; inline `vars` on web2 and web3 |

So the vars_file beats `defaults` and groups, and inline `vars` beat the vars_file. That is useful for a
**temporary change**: staging1 tries the image `pr-412` with one inline value, and its file keeps the
release tag. Remove the inline value and it goes back to `1.9.0-rc1`.

### Case 4: replicas share one file

web2 and web3 serve the same site, so they point at the same file and only differ in what they set inline:

```yaml
# host_vars/us-shop.yaml
domain: shop.example.com
api_tag: "1.8.2"
```

Release a new version of the US shop by changing `api_tag` once, in one file, and both replicas pick it up on
the next `apply`. When the values are really shared by many hosts that are not replicas, a
[group](inventory.md#groups) is still the better place.

### Case 5: group related values with nested maps

When a host has many values, nest them by topic, and read them in the template with the same path, one
`.` per level:

```yaml
# host_vars/web1.yaml
domain: shop.example.eu
db:
  host: db1.internal
  port: "5432"
mail:
  from: "shop@example.eu"
  smtp:
    host: smtp.example.eu
    port: "587"
```

| In the file | Variable | In a template |
|-------------|----------|---------------|
| `db:` / `host:` | `db.host` | `{{ .Host.Vars.db.host }}` |
| `db:` / `port:` | `db.port` | `{{ .Host.Vars.db.port }}` |
| `mail:` / `smtp:` / `host:` | `mail.smtp.host` | `{{ .Host.Vars.mail.smtp.host }}` |

```yaml
# state.yaml
containers:
  - name: shop-api
    env:
      DB_HOST: "{{ .Host.Vars.db.host }}"
      DB_PORT: "{{ .Host.Vars.db.port }}"
      SMTP_HOST: "{{ .Host.Vars.mail.smtp.host }}"
```

- **Any depth works**, and the names keep their case:

  ```yaml
  hola:
    como:
      estas:
        si: "Aqui hay un valor"
  ```

  is `{{ .Host.Vars.hola.como.estas.si }}`. With `Hola:` in the file it is `.Host.Vars.Hola...`, and
  `.Host.Vars.hola...` is a different, missing variable: lowercase keys avoid that surprise.
- **The dotted name is the variable**: the file above sets `db.host`, and that name is what counts for
  precedence. An inline `vars: {db.host: db2.internal}` overrides it for one host; a group or `defaults.vars`
  value named `db.host` is overridden by the file. `{{ index .Host.Vars "db.host" }}` reads it too.
- **The same variable twice is an error**, also when one is nested: `db.host: x` and `db: {host: y}` are both
  `db.host`.
- **A variable is a value or a group of values, not both**: `db: x` (from any level) together with
  `db: {host: y}` is an error that names both.
- **Lists are not accepted** (`hosts: [a, b]`): use one key per value, or one string such as `hosts: "a,b"`.

### Case 6: secrets stay out of host_vars

A vars_file is plain text, usually committed to git. Passwords and tokens go in the secrets file, per host:

```yaml
# secrets.yaml (encrypt it: nxgans secrets encrypt -r age1... -o secrets.yaml.age secrets.yaml)
web1:     {db_password: change-me-web1}
web2:     {db_password: change-me-us}
web3:     {db_password: change-me-us}
staging1: {db_password: change-me-staging}
```

The state reads them with `{{ hostSecret "db_password" }}`, as in case 2. Values in a vars_file are not
templates: a `{{ secret ... }}` written there reaches the host as that literal text.

### Running it

Nothing changes on the command line: `--host` and `--group` work as before.

```sh
nxgans plan  -i inventory.yaml -s state.yaml --secrets secrets.yaml.age              # every host
nxgans apply -i inventory.yaml -s state.yaml --secrets secrets.yaml.age --group us   # web2 and web3
nxgans apply -i inventory.yaml -s state.yaml --secrets secrets.yaml.age --host staging1
```

### When something is wrong

nxgans reads every vars_file before connecting to any host, so a mistake stops the run straight away:

```
error: inventory.yaml: host web1: vars_file host_vars/web1.yaml: open host_vars/web1.yaml: no such file or directory
```

```
error: inventory.yaml: host web1: vars_file host_vars/web1.yaml: line 3: db.host is already set on line 1
```

```
error: inventory.yaml: host web1: variable db has a value and also db.host (a variable cannot be a value and a group of values; rename one)
```

| Message | Means | Fix |
|---------|-------|-----|
| `no such file or directory` | wrong path, or it was taken as relative to the current folder | make it relative to the inventory file |
| `want a map of variables (key: value), got a list` | the file is a list (`- value`) | write `key: value` lines |
| `line 2: domains is a list; use one string per key` | a value is a list (`domains: [a, b]`) | one string per key, for example `domains: "a,b"` |
| `db.host is already set on line 1` | the same variable is written twice, maybe once nested (`db.host:` and `db:` / `host:`) | keep only one of them |
| `variable db has a value and also db.host` | `db` is a value somewhere (a group, `defaults`, inline) and a map in the file | rename one of them |
| `can't evaluate field como in type interface {}` (from `plan`, in a template) | the path goes through a value: `hola` is text, not a map | check the levels in the file, or the path in the template |
| `merge keys (<<) are not supported` | the file uses YAML anchors to copy a map | write the variables out |
| `map has no entry for key "api_tag"` (from `plan`, in the state) | that host has no such variable anywhere | add it to the host's vars_file, a group or `defaults.vars` |

- An empty vars_file is fine: it adds nothing.
- Details: [keeping host vars in their own file](inventory.md#keeping-host-vars-in-their-own-file),
  [variables and precedence](inventory.md#variables-and-precedence).

---

## 17. Long deploys that finish on their own, with notifications

A deploy pulls a new release, rebuilds the stack and migrates the database: ten minutes or more per host.
Over home Wi-Fi or a VPN, a dropped connection in the middle leaves a host half-updated. With
`apply --detach` each host runs its own apply as a **job**, which finishes whatever happens to your
connection or your PC, and **hooks** tell you how it ended: Slack and your phone on a failure, the system
log on a success.

```
service-mode/
├── inventory.yaml          # hosts, groups and which hooks each one gets
├── notifiers.yaml          # named destinations: Slack, ntfy, a command
├── secrets.example.yaml    # the URLs with tokens (and the app's secrets)
├── state.yaml              # Linux hosts with root: repo, stack, migration
├── rootless.state.yaml     # build1: a user without sudo
└── windows.state.yaml      # win1: winget packages
```

The complete project is in [`examples/service-mode/`](../examples/service-mode/). How jobs work, and what
they never change on a host: [service mode](service-mode.md).

### Case 1: launch and walk away

```sh
nxgans apply --detach -i inventory.yaml -s state.yaml --secrets secrets.yaml.age --group prod
```

It does the same checks as `apply` (loads, renders, connects, checks sudo), starts one job per host and
exits:

```
web1: job 20261201T144148Z-8fec41 launched; follow it with: nxgans jobs status -i inventory.yaml --host web1 20261201T144148Z-8fec41
web2: job 20261201T144150Z-235204 launched; follow it with: nxgans jobs status -i inventory.yaml --host web2 20261201T144150Z-235204
```

- You can close the laptop now. Each job keeps running on its host.
- `--ask-become-pass` works as with `apply`: the sudo password is used once, at launch, and never written on
  the host.
- Each job has a time limit, `2h` by default. A deploy that may take longer: `--timeout 3h`.
- `--parallel 5` launches up to 5 hosts at once (launching is quick; the jobs themselves always run in
  parallel, each on its host).
- Exit code: `0` every host launched, `1` a host could not be launched (the others still are), `2` a usage or
  file error.

### Case 2: follow it, now or tomorrow

```sh
nxgans jobs list   -i inventory.yaml --host web1   # the host's jobs, newest first (it keeps 20)
nxgans jobs wait   -i inventory.yaml --group prod  # until each host's latest job ends
nxgans jobs logs   -i inventory.yaml --host web1   # what apply printed there
nxgans jobs status -i inventory.yaml --host web1 20261201T144148Z-8fec41
```

```
== web1 (10.0.1.10)
web1: waiting for job 20261201T144148Z-8fec41
web1: list jobs: run command: connection lost: the host did not answer for 45s; retrying in 2s
web1: connection failed: ...; retrying in 4s
  job 20261201T144148Z-8fec41: succeeded
  started 2026-12-01 09:41:51 -0500, finished 2026-12-01 09:44:21 -0500
  1 changed, 0 unchanged, 0 failed
```

That is a real `jobs wait` across a network cut of about a minute: it noticed, retried, and ended when the
job did. Without a job ID, `jobs` uses the host's latest job. Exit codes match `apply`: `0` succeeded, `1`
failed, `timeout` or `interrupted`, so a script can chain it:

```sh
nxgans jobs wait -i inventory.yaml --host web1 && curl -fsS https://shop.example.com/health
```

### Case 3: get a message when it ends

Destinations live in one file, each with a name; hooks in the inventory pick them by name:

```yaml
# notifiers.yaml
ops-slack:
  slack: '{{ secret "notify.slack_ops" }}'
oncall-phone:
  ntfy: '{{ secret "notify.ntfy_oncall" }}'
deploy-log:
  command: [logger, -t, nxgans-deploy]
```

```yaml
# inventory.yaml
notifiers: notifiers.yaml

hooks:                      # every host without a more specific list
  - on: [failure]
    notify: [ops-slack]

groups:
  prod:
    hooks:                  # replaces the top-level list for prod hosts
      - on: [failure]
        notify: [ops-slack, oncall-phone]
      - on: [success]
        notify: [deploy-log]
  staging:
    hooks: []               # no notifications at all
```

| Host | On failure | On success |
|------|------------|------------|
| web1, web2 (`prod`) | Slack and the phone | a line in the system log |
| staging1 (`staging`) | nothing | nothing |
| build1 (no group) | Slack | nothing |
| win1 (its own `hooks`) | its webhook | its webhook |

- The tokens are in `secrets.yaml.age`, never in the inventory: pass it with `--secrets`. URLs are never
  printed: a failed delivery reads `warning: web1: hook not delivered: oncall-phone (ntfy): HTTP 500`.
- With `--detach` the **host** sends them when its job ends, so they arrive while your PC is off; it needs
  outbound HTTPS. The `deploy-log` command runs on the host. A plain `apply` sends the same hooks from your
  PC when the run ends.
- `failure` covers a failed resource, a `timeout` and a cancelled job.
- A hook that cannot be delivered (3 attempts) never changes the job's result; `nxgans jobs status` lists it.

A webhook gets this JSON (a `command` gets it on stdin, with `NXGANS_HOOK_EVENT`, `NXGANS_HOST`,
`NXGANS_JOB_ID` and `NXGANS_JOB_STATE` in its environment):

```json
{"event":"failure","job_id":"20261201T140155Z-9712aa","host":"web1","state":"failed","reason":"cancelled",
 "started":"2026-12-01T14:01:58Z","finished":"2026-12-01T14:02:12Z","changed":0,"unchanged":0,"failed":1}
```

A failed resource adds `"failures":[{"resource":"command[migrate]","error":"..."}]`. Secrets and file
contents never appear.

### Case 4: a host without sudo (rootless)

`build1` logs in as `ci`, with no sudo: its jobs run as a systemd **user** unit, which survives the logout
only with **linger**. Without it nxgans refuses before writing anything:

```
build1: not launched: service mode needs linger for ci on build1: ask an administrator to run "loginctl enable-linger ci"
```

An administrator runs that once on `build1`; nxgans never does. Then:

```sh
nxgans apply --detach -i inventory.yaml -s rootless.state.yaml --host build1
```

A rootless job can only change what `ci` can, so its state stays in `ci`'s home: packages, `repos` or
`compose` need root and fail inside the job exactly as they would with `apply`.

### Case 5: a Windows host

```sh
nxgans apply --detach -i inventory.yaml -s windows.state.yaml --host win1
```

The job is a one-shot Scheduled Task that runs as SYSTEM and deletes itself at the end, so the login must be
an elevated administrator. `nxgans jobs` works the same. Details: [Windows: service mode](windows.md#service-mode-apply---detach).

### Case 6: stop a job, or let the time limit do it

```sh
nxgans jobs cancel -i inventory.yaml --host web1
```

```
== web1 (10.0.1.10)
  job 20261201T140155Z-9712aa: failed (cancelled)
  started 2026-12-01 09:01:58 -0500, finished 2026-12-01 09:02:12 -0500
  0 changed, 0 unchanged, 1 failed
```

The job cleans up and fires its `failure` hooks. A job that runs past `--timeout` ends the same way with
state `timeout` (`the time limit of 1m0s ran out`). A job whose host rebooted or lost power is
`interrupted`: it cannot fire hooks, and `nxgans jobs` shows it the next time you look. In every case,
launch again: `apply` only does what is still missing.

### Case 7: one job per host at a time

While a host's job runs, anything else that would change that host is refused, so two runs never overlap:

```
$ nxgans apply --detach -i inventory.yaml -s state.yaml --host web1
web1: not launched: job 20261201T144148Z-8fec41 is running (nxgans jobs status)
$ nxgans apply -i inventory.yaml -s state.yaml --host web1
== web1 (10.0.1.10)
  ! web1: job 20261201T144148Z-8fec41 is running (nxgans jobs status)
```

`plan` and `nxgans jobs` still work. When the job ends, the host is free again.

### Case 8: from CI, without keeping the pipeline open

A pipeline job that runs `apply` holds a runner for the whole deploy, and a runner that is cut off leaves
the hosts half-done. Launch and let the hooks report:

```sh
# .github/workflows/deploy.yml, the deploy step (connection setup as in example 5)
nxgans apply --detach -i inventory.yaml -s state.yaml --secrets secrets.yaml.age --group prod --timeout 1h
```

The step ends in seconds with exit `0` when every host launched. To make the pipeline fail when a deploy
fails, add a second step that waits instead:

```sh
nxgans jobs wait -i inventory.yaml --group prod
```

### Case 9: a host of another platform, or no internet

The host runs the same nxgans version as your PC, uploaded over SSH and reused while its SHA-256 matches;
the host never downloads anything. Your own binary works for a host of the same platform; for another one,
nxgans fetches the binary of your version from the installer site. When neither works (a dev build, an
offline PC), build one and pass it:

```sh
GOOS=linux GOARCH=arm64 go build -o nxgans-linux-arm64 ./cmd/nxgans
nxgans apply --detach -i inventory.yaml -s state.yaml --host pi1 --runner-binary nxgans-linux-arm64
```

Without it the host is refused before anything is written:
`pi1: not launched: no nxgans v1.5.0 binary for linux/arm64: pass --runner-binary`.

### When something fails

| Message | Fix |
|---------|-----|
| `service mode needs linger for ci on build1: ...` | an administrator runs `loginctl enable-linger ci` (case 4) |
| `service mode is not supported on web1: no systemd` | use plain `apply` on that host |
| `service mode on win1 needs an administrator: ...` | log in as an elevated administrator (case 5) |
| `web1: job <id> is running (nxgans jobs status)` | wait for it or cancel it (cases 2, 6) |
| `warning: web1: hook not delivered: ...` | check the URL in the secrets file and the host's outbound HTTPS |
| `run command: connection lost: the host did not answer for 45s` | your network dropped; the job keeps running, `jobs wait` reconnects |

More messages: [Troubleshooting: service mode](troubleshooting.md#service-mode-apply---detach).
