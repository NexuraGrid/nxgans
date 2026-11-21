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
| `state` | `present` (default) or `absent` |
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
| `state` | `present` (default) or `absent` |
| `file` | compose file, relative to the state file |
| `env` | values written to the stack's `.env` (mode `0600`) |

| On the host | `plan` shows |
|-------------|--------------|
| missing | `create stack` |
| compose file or env changed | `update stack (compose file or env changed)` (runs `up -d`) |
| some services stopped | `start stopped services <names>` |
| `state: absent` | `bring down and remove stack` (`down --remove-orphans`, then deletes the directory) |

Rules and limits:

- `.env` values are written single-quoted, so `$`, ` #`, quotes and spaces reach compose unchanged. Values
  ending with `\` or containing `\'` cannot be represented and are rejected.
- Changes are detected through a `.nxgans-spec` file in the stack directory.
- **Only `compose.yaml` is uploaded**: files it references with relative paths (configs, build contexts) are
  not copied yet.
- `state: absent` deletes `/opt/nxgans/compose/<name>/`, **including data in relative bind mounts**
  (`./data:/var/lib/postgresql/data`). Use named volumes or absolute paths for data you want to keep.
- One-shot services (migrations, init jobs) are reported as stopped on every plan.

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
| `podman` | `podman run` | `podman compose` | podman + a provider: the docker-compose plugin (with `systemctl enable --now podman.socket`) or `podman-compose` | with `podman-compose`, `up --remove-orphans` does not remove services deleted from the file |
| `nerdctl` | `nerdctl run` | `nerdctl compose` | nerdctl (`ctr` is not supported) | env values ending with whitespace are rejected (`--env-file` trims them); `compose up` output is hidden because nerdctl prints env values |

- The runtime must already be installed (the `packages` section can do it: `docker.io`, `podman`...).
- Changing a host's runtime does not move its containers: the new runtime creates them again, and the old
  runtime's containers keep running until you remove them.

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
