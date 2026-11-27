# Containers and compose

`containers` is a declarative `docker run`; `compose` manages compose stacks. Both run with the host's
`container_runtime` from the inventory (`docker` by default, `podman` or `nerdctl`). The state is the same
for all three runtimes.

## `containers`

```yaml
containers:
  - name: web
    image: nginx:1.27                       # always pin a version
    restart: unless-stopped
    ports: ["127.0.0.1:8080:80"]            # [ip:]host:container[/proto]
    volumes:
      - /srv/web:/usr/share/nginx/html:ro   # bind mount
      - web-cache:/var/cache/nginx          # named volume
    env:
      APP_ENV: prod
      DB_PASSWORD: '{{ secret "web.db_password" }}'
    command: [nginx, -g, "daemon off;"]
  - name: old-worker
    state: absent
```

| Field | Meaning |
|-------|---------|
| `name` | container name |
| `state` | `present` (default, running), `stopped` (exists, does not run) or `absent` |
| `image` | image reference; pin a tag or digest |
| `restart` | `no`, `always`, `unless-stopped`, `on-failure` or `on-failure:N` |
| `ports` | `-p` values |
| `volumes` | `-v` values |
| `env` | environment variables; the only place besides `compose.env` where `{{ secret }}` is allowed |
| `command` | arguments after the image |

The resulting command (with `-v`):

```
$ docker run -d --name 'web' --label 'nxgans.spec=…' --restart 'unless-stopped' -p '127.0.0.1:8080:80' \
    -v '/srv/web:/usr/share/nginx/html:ro' --env-file '/etc/nxgans/containers/web.env' -- 'nginx:1.27' ...
```

### How changes are detected

| On the host | `plan` shows |
|-------------|--------------|
| missing | `create container <image>` |
| any field differs from the state | `recreate container (spec changed) <image>` |
| same spec, stopped or exited | `start container (was exited)` |
| same spec, paused | `unpause container` |
| same spec, running | nothing |
| `state: absent` and it exists | `remove container` |
| `state: stopped`, missing | `create container <image>, stopped` (`docker create`, never started) |
| `state: stopped`, running or restarting | `stop container (was running)` |
| `state: stopped`, paused | `stop container (was paused)` (unpause, then stop) |
| `state: stopped`, exited or created | nothing |

- Switching between `present` and `stopped` starts or stops the same container; it is never recreated.
- `state: stopped` refuses `restart: always`: docker and Podman start those containers again when the runtime
  restarts. Use `unless-stopped`, `on-failure` or no `restart`.
- The spec (image, restart, ports, volumes, command, env) is hashed into the label `nxgans.spec`, so
  nxgans never has to read secrets back from the server.
- Edits made by hand with `docker` are **not** detected unless the container is recreated or stopped.
- A moved tag (`nginx:latest` updated upstream) is **not** pulled automatically. Pin versions.
- A container in a crash loop gets a "start" change on every plan.

### Env values are never on a command line

They are sent over stdin into `/etc/nxgans/containers/<name>.env` (mode `0600`) and passed with
`--env-file`, so no user can read them with `ps`.

## `compose`

```yaml
compose:
  - name: shop
    file: stacks/shop/compose.yaml          # relative to state.yaml
    env:                                     # becomes the stack's .env (${VAR} interpolation)
      DB_HOST: db.internal
      DB_PASSWORD: '{{ secret "shop.db_password" }}'
  - name: old-stack
    state: absent
```

```yaml
# stacks/shop/compose.yaml
services:
  web:
    image: nginx:1.27
    ports: ["127.0.0.1:8081:80"]
  db:
    image: postgres:16
    environment:
      POSTGRES_PASSWORD: ${DB_PASSWORD}
```

| Field | Meaning |
|-------|---------|
| `name` | project name; files live in `/opt/nxgans/compose/<name>/` |
| `state` | `present` (default, running), `stopped` (containers created, not running) or `absent` |
| `file` | compose file, relative to the state file (or to the repo, with `repo`) |
| `repo` | path of a `repos` entry the stack runs from; see [stacks built from a repo](#stacks-built-from-a-repo) |
| `env` | values written to the stack's `.env` (mode `0600`) |
| `timeout` | how long `compose up` may run, as a duration (`45m`, `1h30m`, `90s`); default `10m`. See [time limit](#time-limit-for-compose-up) |

| On the host | `plan` shows |
|-------------|--------------|
| missing | `create stack` |
| compose file or env changed | `update stack (compose file or env changed)` (runs `up -d`) |
| some services stopped | `start stopped services <names>` |
| `state: absent` | `bring down and remove stack` (`down --remove-orphans`, then deletes the directory) |
| `state: stopped`, missing or changed | `create stack, stopped` / `update stack (...), stopped` (`up --no-start --remove-orphans`, then `stop`) |
| `state: stopped`, some services running | `stop running services <names>` (`stop`) |

- `state: stopped` keeps the stack directory, containers, networks and volumes (unlike `absent`); switching back
  to `present` starts the same containers. nerdctl uses `compose create` (it has no `up --no-start`), which does
  not remove services deleted from the file.

Rules and limits:

- `.env` values are written single-quoted, so `$`, ` #`, quotes and spaces reach compose unchanged. Values
  ending with `\` or containing `\'` cannot be represented and are rejected.
- Changes are detected through a `.nxgans-spec` file in the stack directory.
- **Only `compose.yaml` is uploaded**: files it references with relative paths (configs, build contexts) are
  not copied. For those, run the stack [from a repo](#stacks-built-from-a-repo).
- `state: absent` deletes `/opt/nxgans/compose/<name>/`, **including data in relative bind mounts**
  (`./data:/var/lib/postgresql/data`). Use named volumes or absolute paths for data you want to keep.
- One-shot services (migrations, init jobs) are reported as stopped on every plan.

### Time limit for `compose up`

`compose up` waits for `depends_on: condition: service_healthy`, so a healthcheck that never passes would leave
`apply` waiting forever. nxgans runs every `up` of a stack with the host's `timeout` command: after the limit
(10 minutes unless the stack sets `timeout`), `up` gets SIGTERM, the stack is reported as failed and the run goes
on with the other resources and hosts (the exit code is 124, 143 or 130, depending on the host's `timeout` and on
compose):

```
  ! compose[shop]: create stack: command exited 124: ...
compose up did not finish within 10m and was stopped (set timeout: on this compose entry to wait longer)
```

A stack that legitimately takes longer (large image builds, a database that loads a lot of data) sets its own:

```yaml
compose:
  - name: shop
    file: compose.yaml
    timeout: 45m
```

Changing `timeout` does not re-apply the stack. Containers that `up` had already started when it was stopped are
left as they are; the next `plan` shows what is still missing. The host needs `timeout` and `date` (coreutils, or
BusyBox, as on Alpine). A process that ignores SIGTERM keeps running; Docker Compose and Podman stop on it.

### Stacks built from a repo

A stack can run from the compose file of a [`repos`](repos.md) working tree, so `build: context: .` and other
relative paths resolve in the tree. Each `apply` then keeps the code and the containers in step: `repos` moves
the tree to the newest commit of `ref`, and the stack is rebuilt from it.

```yaml
repos:
  - path: /srv/notes
    url: git@github.com:acme/notes.git
    ref: main
    owner: deploy
    deploy_key: notes_deploy_key
compose:
  - name: notes
    repo: /srv/notes                # the path of a repos entry
    file: docker-compose.yml        # relative to the repo
    env:
      POSTGRES_PASSWORD: '{{ secret "notes_postgres_password" }}'
```

```
  ~ compose[notes]: create stack from repo /srv/notes at <commit>
  ~ compose[notes]: rebuild stack: repo /srv/notes <old> -> <new>
```

The command it runs:

```
$ docker compose -p notes -f /srv/notes/docker-compose.yml --env-file /opt/nxgans/compose/notes/.env up -d --build --remove-orphans
```

- Only the services whose image or config changed are recreated. There is no `down` first, so the app is only
  replaced once the new image is built. Starting a stopped service does not rebuild.
- **With `env`**, the values go to `/opt/nxgans/compose/<name>/.env` (outside the tree, mode `0600`) and are
  passed with `--env-file`, so a `.env` in the repo is not read.
- **Without `env`** (or with `env: {}`), nxgans never writes an env file: compose reads the `.env` already on
  the host, next to the compose file (`<repo>/<dir of file>/.env`), as it does when run by hand. Use it for
  servers whose `.env` is already configured. nxgans records a hash of that file (never its values), so editing
  it on the host shows `update stack (<path>/.env changed on the host)` on the next `plan`. Keep that `.env`
  out of git (`.gitignore`): a tracked file edited on the host blocks the repo update. To change single
  variables in it, use [`env_files`](edits.md#env_files).
- The commit is resolved like `repos` resolves it. When it cannot be known yet (git or the deploy key is
  installed later in the same run), `plan` shows `rebuild stack (after the repo <path> is updated)`.
- `state: absent` runs `down` with the repo's file, so the repo must still be there: remove the stack in one
  `apply`, then the repo.
- The compose file runs with the runtime's privileges (root for docker): whoever can push to `ref` controls the
  host. Protect that branch, or pin a tag or a commit.
- To run a migration after a rebuild, add a [command](commands.md) with `on_change: ["compose[notes]"]`.

## Container runtimes

Set per host in the inventory (`container_runtime`), see the
[setup guide, step 6.3](../setup-guide.md#63-choose-the-container-runtime-docker-podman-or-containerd).

```yaml
defaults:
  container_runtime: docker
hosts:
  - {name: web1, address: 10.0.0.5}                              # docker
  - {name: web2, address: 10.0.0.6, container_runtime: podman}
  - {name: web3, address: 10.0.0.7, container_runtime: nerdctl}  # containerd
```

| Runtime | Containers | Compose stacks | Needs on the host | Limits |
|---------|------------|----------------|-------------------|--------|
| `docker` | `docker run` | `docker compose` | docker + compose plugin | none |
| `podman` | `podman run` | `podman compose` | podman + a provider: the docker-compose plugin (with `systemctl enable --now podman.socket`) or `podman-compose`, chosen with [`compose_provider`](#compose-provider-podman) | rootful by default, rootless with [`podman_user`](#rootless-podman); with `podman-compose`, `up --remove-orphans` does not remove services deleted from the file |
| `nerdctl` | `nerdctl run` | `nerdctl compose` | nerdctl (`ctr` is not supported) | env values ending with whitespace are rejected (`--env-file` trims them); `compose up` output is hidden because nerdctl prints env values |

- The runtime must already be installed (the `packages` section can do it: `docker.io`, `podman`...).
- **Podman is rootful by default.** nxgans writes its files under `/etc/nxgans` and `/opt/nxgans` and runs git with
  `runuser`, so it needs root: connect as `root` or set `become: true`. The containers then run under root's
  Podman (`sudo podman ps`), not under the SSH user's rootless Podman (`podman ps` as that user shows nothing).
  To run them under a user's Podman instead, set [`podman_user`](#rootless-podman).
- Changing a host's runtime does not move its containers: the new runtime creates them again, and the old
  runtime's containers keep running until you remove them.

### Rootless Podman

With `podman_user`, a Podman host runs its containers and compose stacks under that user's rootless Podman: the
same one `podman ps` as that user and Podman Desktop show. Only the podman commands change; nxgans itself still
runs as root (files, packages, services, repos):

```yaml
hosts:
  - name: desk
    address: 10.0.1.8
    user: ana
    become: true                # runuser, which switches to ana, needs root
    container_runtime: podman
    compose_provider: docker-compose
    podman_user: ana
```

- The podman commands run with `runuser -u ana`, with ana's `HOME` (where its images and containers live), its
  runtime directory `/run/user/<uid>` (its Podman socket) and its session bus.
- The paths stay the same. The directories stay root's: `/etc/nxgans`, `/etc/nxgans/containers`, `/opt/nxgans`
  and `/opt/nxgans/compose` become traversable (`0711`) and the stack directory readable (`0755`); only the files
  podman reads (`compose.yaml`, `.env`, `<container>.env`) belong to ana, still with mode `0600`. Ana can never
  redirect a later write of nxgans to another file.
- **ana must be logged in**, or have lingering on: rootless Podman needs `/run/user/<uid>`, which exists only
  during a session. For a server, run `loginctl enable-linger ana` once; `plan` fails with
  `rootless Podman of ana needs /run/user/1000, which exists only while ana is logged in` otherwise.
- **docker-compose** needs ana's Podman socket, not root's: `systemctl --user -M ana@ enable --now podman.socket`
  (Podman Desktop usually has it on). `podman-compose` needs no socket.
- **Repo stacks**: ana must be able to read the repo's working tree (build contexts, configs), and the `.env`
  next to its compose file when the stack has no `env`. Give the repo `owner: ana`, or keep them readable.
- **Volumes**: host paths are mounted with ana's permissions; ana must be able to read (and write) them.
- **Limits of rootless Podman** (not of nxgans): ports below 1024 need
  `sysctl net.ipv4.ip_unprivileged_port_start=80` (or similar); without lingering the containers stop when ana
  logs out; `restart: always` after a reboot needs ana's `systemctl --user enable podman-restart.service`.
- Switching a host between rootful and rootless does not move its containers: stacks are re-applied (their
  spec includes the user) and containers are created again under the new Podman, while the old ones keep running
  in root's Podman until you remove them there: `sudo podman rm -f <container>`, and for a stack
  `sudo podman compose -p <stack> -f /opt/nxgans/compose/<stack>/compose.yaml down`. Both Podmans use the same
  stack directory, so do not delete it.
- `podman_user: root` is refused: root's Podman is the default.

### Compose provider (Podman)

`podman compose` runs another tool, the compose provider: `docker-compose` or `podman-compose`. Many Podman hosts
use `docker-compose`. Choose it per host in the inventory with `compose_provider`:

```yaml
hosts:
  - name: web2
    address: 10.0.0.6
    container_runtime: podman
    compose_provider: docker-compose   # auto (default), docker-compose or podman-compose
```

| Value | Runs | Needs on the host |
|-------|------|-------------------|
| `auto` (default) | what podman picks: `docker-compose` if it finds it, else `podman-compose` | one of them |
| `docker-compose` | `docker-compose`, from `PATH` or the docker `cli-plugins` directories (`/usr/libexec/docker/cli-plugins`...) | docker-compose and the Podman API socket (`systemctl enable --now podman.socket`) |
| `podman-compose` | `podman-compose` from `PATH` | podman-compose |

`plan` checks the provider on every Podman host before planning a stack, so a missing provider or socket fails
in `plan`, not halfway through `apply`:

```text
  ! compose[shop]: compose provider docker-compose not found on the host (install it, or change compose_provider in the inventory)
  ! compose[shop]: docker-compose cannot reach the Podman API (systemctl enable --now podman.socket): failed to connect to the docker API at unix:///run/podman/podman.sock; ...
  ! compose[shop]: podman compose found no compose provider (install docker-compose or podman-compose): ...
```

- While `podman` itself is not installed the check is skipped: `packages` can install podman and the provider in
  the same `apply`. If podman is already there and only the provider is installed by that `apply`, install the
  provider first (one `apply` with `packages`, then the stacks), or `plan` reports it as missing.
- Changing `compose_provider` does not recreate running stacks: the new provider is used the next time a stack
  changes. The two providers name containers differently (`shop-web-1` and `shop_web_1`).

## Security

- Mounting `/var/run/docker.sock` or `/` into a container gives it root on the host.
- Membership in the `docker` group is equivalent to root.
- The `nxgans.spec` label hashes env values; anyone who can run `docker inspect` could try to brute-force a
  weak secret from it (an HMAC is on the roadmap). Use strong secrets.

## Errors

| You see | Fix |
|---------|-----|
| `docker: not found` (or `podman`, `nerdctl`) | install the runtime or fix `container_runtime` |
| `invalid restart policy "x"` | `no`, `always`, `unless-stopped`, `on-failure[:N]` |
| `failed to connect to the docker API at unix:///run/podman/podman.sock` | `systemctl enable --now podman.socket` |
| `env variable X ends with whitespace, which nerdctl's --env-file trims` | remove the trailing space |
| `compose up failed; its output is hidden because nerdctl prints env values (run it on the host to see why)` | run `nerdctl compose -p <name> -f /opt/nxgans/compose/<name>/compose.yaml up -d` on the host |
| `secrets are only allowed in env values` | move `{{ secret }}` into `env` |
| `compose stack "x": repo <path> is not in repos` | add the repo to `repos`, or fix `repo` to its exact `path` |
| `compose stack "x": repo <path> has state: absent (remove the stack first, then the repo)` | remove the stack in one `apply`, then the repo |
| `compose stack "x" needs file (relative to the repo)` | add `file` |
| `compose up did not finish within 10m and was stopped (set timeout: on this compose entry to wait longer)` | find why it waits (`docker compose -p <name> ps`, a healthcheck that never passes), or raise `timeout` on the stack |
| `compose stack "x": timeout "45" is not a duration (like 45m or 1h)` | write a unit: `45m`, `1h`, `90s` |
| `compose stack "x": timeout must be more than 0` | remove `timeout` for the default, or set a positive duration |
