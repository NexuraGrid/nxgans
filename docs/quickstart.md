# Start a project: `init`, `validate`, `doctor`

Go from nothing to a first `plan` without writing YAML from a blank page. These commands need nxgans v1.8.0 or
later (`nxgans -V`); [install or update](install.md) first.

| Step | Command | Touches the server |
|------|---------|--------------------|
| 1 | [`nxgans init`](#1-create-the-project) | no |
| 2 | edit `inventory.yaml` and `secrets.yaml` | no |
| 3 | [`nxgans validate`](#3-check-the-files) | no |
| 4 | [`nxgans doctor`](#4-check-the-connection) | logs in, changes nothing |
| 5 | `nxgans plan`, then `apply` | `plan` only reads |

## 1. Create the project

```sh
nxgans init my-infra      # or, inside a folder: nxgans init
cd my-infra
```

```
created my-infra/inventory.yaml
created my-infra/state.yaml
created my-infra/templates/app.env.tmpl
created my-infra/secrets.yaml
```

| File | What it is |
|------|------------|
| `inventory.yaml` | your servers and how to log in ([reference](inventory.md)) |
| `state.yaml` | what every server should have ([reference](state/README.md)) |
| `templates/app.env.tmpl` | an example file rendered with variables and secrets ([templating](templating.md)) |
| `secrets.yaml` | example values, mode `0600`, added to `.gitignore` ([secrets](secrets.md)) |

`init` never overwrites: a file that already exists is reported as `kept`. It refuses a `.gitignore` that is
a link, because git does not follow it and the secrets would not be ignored.

The example state installs `curl`, creates `/opt/myapp` and writes `/opt/myapp/.env`. Read it and change it
before you apply it.

## 2. Point it at your server

In `inventory.yaml`, replace `address: 192.0.2.10` and set `user`. When the user is not `root`, set
`become: true`. In `secrets.yaml`, replace `change-me`.

## 3. Check the files

```sh
nxgans validate -i inventory.yaml -s state.yaml --secrets secrets.yaml
```

```
web1: 3 resource(s)
ok: 1 host(s), nothing was contacted
```

It reads and renders the files for every host and checks each entry: unknown fields, invalid names and states,
relative paths, missing templates, variables and secrets. What can only be known on the server (does the
package exist?) is left to `plan`. Exit code `0` valid, `1` invalid files, `2` wrong usage. It suits CI.

## 4. Check the connection

```sh
nxgans doctor -i inventory.yaml                        # add --ask-become-pass if sudo asks for a password
```

For each host it opens the SSH connection, verifies the host key, logs in and, with `become: true`, checks
sudo. A failure comes with a fix:

```
== web1 (127.0.0.1)
  ! dial 127.0.0.1:2299: dial tcp 127.0.0.1:2299: connect: connection refused
  fix: check address and port in the inventory, that the server is up and that a firewall allows SSH
```

| Problem | `doctor` suggests |
|---------|-------------------|
| unknown host key | read it with `ssh-keyscan`, **compare the fingerprint**, then add it to `known_hosts` |
| changed host key | `ssh-keygen -R`, only if you expected the change |
| key not accepted | `ssh-copy-id`, or `--ask-ssh-pass` |
| sudo refused | `--ask-become-pass`, or a sudo rule without password |
| host not reachable | check address, port and firewall |

`--host` and `--group` pick hosts. Exit code `0` every host works, `1` a host failed, `2` wrong usage or
inventory. More cases: [troubleshooting](troubleshooting.md).

## 5. Plan and apply

```sh
nxgans plan  -i inventory.yaml -s state.yaml --secrets secrets.yaml   # read it
nxgans apply -i inventory.yaml -s state.yaml --secrets secrets.yaml
nxgans plan  -i inventory.yaml -s state.yaml --secrets secrets.yaml   # must print: no changes
```

## Editor autocomplete

The files `init` writes start with a line that points the editor to their JSON Schema, so it completes fields
and marks mistakes while you type. It needs the YAML language server: the "YAML" extension in VS Code, or
`yaml-language-server` in Neovim. For files you already have, add the line yourself:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/NexuraGrid/nxgans/main/schema/inventory.schema.json
```

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/NexuraGrid/nxgans/main/schema/state.schema.json
```

The editor checks the shape of the file; `nxgans validate` checks the rest.

## Next

A step-by-step walk through keys, host keys and sudo is in the [setup guide](setup-guide.md).
