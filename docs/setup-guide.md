# Set up nxgans for a new server

A step-by-step guide to connect nxgans to any server and describe what you want on it.
Follow it top to bottom the first time; later, jump to the section you need.

> Golden rule: always run `plan` first and read it. `apply` only does what `plan` shows.

## Quick path

| Step | What you do | Done when |
|------|-------------|-----------|
| 1 | [Build nxgans](#1-build-nxgans) | `./nxgans` prints the usage |
| 2 | [Connect with an SSH key](#2-connect-with-an-ssh-key) | `ssh -o BatchMode=yes <alias> true` works |
| 3 | [Trust the server](#3-trust-the-server) | the host is in `~/.ssh/known_hosts` |
| 4 | [Decide how sudo works](#4-decide-how-sudo-works) | you know if you need `--ask-become-pass` |
| 5 | [Create your project folder](#5-create-your-project-folder) | `inventory.yaml`, `state.yaml`, `templates/` |
| 6 | [Write the inventory](#6-write-the-inventory) | your hosts and variables are listed |
| 7 | [Write the desired state](#7-write-the-desired-state) | what the server must have |
| 8 | [Add secrets](#8-add-secrets) | passwords live in an encrypted file |
| 9 | [Run it](#9-run-it) | the second `plan` prints `no changes` |

A complete working example lives in [`examples/demo-server/`](../examples/demo-server/), and
[`try-on-your-server.md`](try-on-your-server.md) walks through it on a real server.

---

## 1. Build nxgans

You need [Go](https://go.dev/dl/) on your machine. Nothing is installed on the server.

```sh
git clone <repo-url> nxgans && cd nxgans
go build -o nxgans ./cmd/nxgans
./nxgans          # prints the usage
```

Rebuild after every `git pull`.

## 2. Connect with an SSH key

nxgans logs in with an **SSH key without a passphrase**. It never uses the server password.

**2.1 Do you already have a key?**

```sh
ls ~/.ssh/id_ed25519.pub
```

If the file does not exist, create one (press Enter to leave the passphrase empty):

```sh
ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519
```

**2.2 Give your SSH alias a name.** In `~/.ssh/config`, so you do not type the address every time:

```
Host myserver
    HostName server.example.com
    User admin
```

**2.3 Copy your key to the server, once.** Run it in a **normal terminal**: it asks for the server
password, and tools without a terminal (scripts, AI agents) cannot ask for it.

```sh
ssh-copy-id -i ~/.ssh/id_ed25519.pub myserver
```

**2.4 Check it.** This must print `ok` without asking for anything:

```sh
ssh -o BatchMode=yes myserver echo ok
```

### Server behind a proxy or Cloudflare?

nxgans connects over plain TCP and does not run `ProxyCommand` yet. Open a local tunnel in
**another terminal** and leave it running while you use nxgans:

```sh
cloudflared access tcp --hostname server.example.com --url 127.0.0.1:2222
```

Then the inventory uses `address: 127.0.0.1` and `port: 2222` (see step 6).

## 3. Trust the server

nxgans always checks the server identity against `~/.ssh/known_hosts` and refuses unknown servers.
Add it once, using the **same address and port the inventory will use**:

```sh
ssh-keyscan -p 22 server.example.com >> ~/.ssh/known_hosts     # direct connection
ssh-keyscan -p 2222 127.0.0.1 >> ~/.ssh/known_hosts            # through a tunnel
```

Check that the fingerprints are really your server's before trusting them:

```sh
ssh-keygen -lf ~/.ssh/known_hosts | grep -E '2222|server.example.com'
```

## 4. Decide how sudo works

Most changes need root. Set `become: true` in the inventory, then pick one:

| Your server | What to do |
|-------------|------------|
| sudo asks for a password (most servers) | add `--ask-become-pass` to every command; it asks once |
| sudo has `NOPASSWD` for your user | nothing extra |
| scripts or CI | set `NXGANS_BECOME_PASS` (keep it out of shell history) |

The password is checked **once per host** before anything runs, never appears on a command line and is
never written to the server.

> ⚠️ Many distributions lock the account after 3 wrong sudo passwords (`pam_faillock`).
> If a run says `the sudo password was rejected`, do not retry blindly. If you get locked,
> wait about 10 minutes or run `faillock --reset` as root.

## 5. Create your project folder

Keep one folder per environment or project. Paths in the state file are relative to it.

```
my-infra/
├── inventory.yaml          # WHERE: hosts, how to connect, variables
├── state.yaml              # WHAT: packages, users, files, containers...
├── templates/              # files rendered with variables and secrets
│   └── app.env.tmpl
├── .age-recipients         # public keys allowed to read secrets (commit it)
└── prod.secrets.yaml.age   # encrypted secrets (commit it)
```

Never commit plain `*.secrets.yaml` files or `age.key` (the repo `.gitignore` already ignores them).

## 6. Write the inventory

The inventory says **where** to connect and **which variables** each host gets.

```yaml
defaults:                     # applies to every host unless the host overrides it
  user: admin                 # SSH user (default: root)
  key: ~/.ssh/id_ed25519      # private key without passphrase
  known_hosts: ~/.ssh/known_hosts
  become: true                # run commands with sudo (step 4)
  vars: {env: prod}           # variables for every host

groups:                       # optional; a host can only use groups defined here
  web:
    vars: {force_https: "true"}

hosts:
  - name: web1                # any name; used by --host and in templates
    address: 10.0.0.5         # IP or DNS name (127.0.0.1 with a tunnel)
    port: 22                  # 2222 with the tunnel from step 2
    groups: [web]
    vars: {server_name: web1.example.com}
```

**Which variable wins?** Later wins:

```
defaults.vars  →  each group's vars (in the order the host lists them)  →  host vars
```

So with the example above, `web1` sees `env=prod`, `force_https=true`, `server_name=web1.example.com`.

## 7. Write the desired state

The state says **what** must exist. nxgans compares it with the server and changes only what differs.
Unknown fields are rejected, so typos fail loudly.

```yaml
packages:
  - name: curl

groups:
  - name: app

users:
  - name: deploy
    shell: /bin/bash
    groups: [app]

templates:
  - path: /srv/app/app.env          # where it goes on the server
    src: templates/app.env.tmpl     # relative to state.yaml
    owner: root
    group: app
    mode: "0640"

containers:
  - name: web
    image: nginx:1.27               # always pin a version
    restart: unless-stopped
    ports: ["127.0.0.1:8080:80"]
```

| Section | Use it for |
|---------|------------|
| `packages` | install or remove packages (apt, dnf, yum) |
| `groups`, `users` | OS groups, users and memberships |
| `files` | owner and permissions of existing files |
| `templates` | files built from a template with variables and secrets |
| `sudoers` | sudo rules |
| `containers`, `compose` | Docker containers and Compose stacks |

Every field is described in the [README](../README.md#desired-state).

> nxgans does not create directories yet. Create the parent once, owned by root:
> `ssh -t myserver sudo mkdir -p /srv/app`

### Templates

Templates use Go template syntax:

| You write | You get |
|-----------|---------|
| `{{ .Vars.title }}` | a `vars` value of that `templates` entry in `state.yaml` |
| `{{ .Host.Vars.env }}` | an inventory variable (defaults, groups and host merged) |
| `{{ .Host.Name }}`, `{{ .Host.Address }}` | the host name and address |
| `{{ if has .Host.Groups "web" }}...{{ end }}` | content only for hosts in a group |
| `{{ secret "db.password" }}` | a value from the secrets file (step 8) |

```
APP_ENV={{ .Host.Vars.env }}
DB_PASSWORD={{ secret "db.password" }}
```

A missing variable or secret stops the run **before touching any host**.

## 8. Add secrets

Passwords and tokens go in a secrets file, never in `state.yaml` or the inventory.

**8.1 Create your personal key, once per machine:**

```sh
./nxgans secrets keygen > .age-recipients
```

This writes your private key to `~/.config/nxgans/age.key` and prints your public key (`age1...`).
**Back up `age.key`**: without it, nobody can decrypt the file.

**8.2 Write the secrets, encrypt them, delete the plain copy:**

```sh
cat > prod.secrets.yaml <<'EOF'
db:
  password: "change-me"
EOF
chmod 600 prod.secrets.yaml
./nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml
rm prod.secrets.yaml
```

Nested keys are joined with dots: the example above is `{{ secret "db.password" }}`.

**8.3 Change a secret later:**

```sh
./nxgans secrets edit prod.secrets.yaml.age     # opens $EDITOR, re-encrypts on save
```

### A teammate needs access

| Who | Does |
|-----|------|
| Teammate | runs `nxgans secrets keygen` and sends you the `age1...` public key |
| You | add that line to `.age-recipients`, run `nxgans secrets rekey prod.secrets.yaml.age`, commit both files |
| Teammate | pulls; now `plan` and `apply` work for them |

Public keys are safe to share. Never send `age.key` or a password through chat.

## 9. Run it

Write every argument out in full. A variable like `$ARGS` is not split into words by zsh or fish,
so nxgans would receive them as a single argument.

```sh
./nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass -v   # 1. read the changes
./nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass      # 2. apply them
./nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass      # 3. must print: no changes
```

| Flag | Meaning |
|------|---------|
| `-i` / `-s` | inventory and state files (required) |
| `--secrets <file>` | secrets file; repeat it to layer files, later ones win |
| `--ask-become-pass` | ask once for the sudo password |
| `--host <name>` / `--group <name>` | run only on one host or one group |
| `-v` | show the shell commands of each change |

Exit codes: `0` success, `1` a host or resource failed, `2` usage or file error.

## Troubleshooting

| You see | Cause | Fix |
|---------|-------|-----|
| `Permission denied (publickey,password)` | your key is not on the server | step 2.3 |
| `ssh_askpass: exec(...): No such file or directory` | the command needed a password but had no terminal | run it in a normal terminal |
| `parse ssh key ...: passphrase protected` | the key has a passphrase | use a key without one (step 2.1) |
| `load known_hosts ...` or host key error | server not trusted, or wrong address/port | step 3 with the inventory address and port |
| `connection refused` on `127.0.0.1:2222` | the tunnel is closed | open it again (step 2) |
| `sudo needs a password on this host` | sudo asks for a password | add `--ask-become-pass` |
| `the sudo password was rejected` | wrong password | stop and check it (see the faillock warning in step 4) |
| `flag provided but not defined: -i inventory.yaml ...` | arguments passed as one word | write them out in full (step 9) |
| `refusing: parent directory ... is writable by ...` | the folder is not owned by root | `sudo chown root:root` and `sudo chmod 755` that folder |
| `map has no entry for key` | a template variable is missing | check the names in the inventory and `vars` |
| `secret not found` | the key is not in the secrets file | check the dotted name, for example `db.password` |
| `template uses secrets but no secrets file was given` | forgot `--secrets` | add `--secrets <file>.age` |
| `cannot decrypt with the given age key` | your public key is not in `.age-recipients` | ask a teammate to add it and `rekey` (step 8) |
| `secrets file ... is accessible by other users` | plain secrets file not private | `chmod 600` it, or encrypt it |
| `host "x" not found in inventory` | typo in `--host` | use a `name` from the inventory |

## Checklist for a new server

- [ ] `ssh -o BatchMode=yes <alias> echo ok` prints `ok`
- [ ] The inventory address and port are in `~/.ssh/known_hosts`
- [ ] The tunnel is open, if the server needs one
- [ ] You know whether to use `--ask-become-pass`
- [ ] The parent directories of managed files exist and are owned by root
- [ ] Secrets are only in `*.secrets.yaml.age`; no plain copy remains
- [ ] `plan` reads as expected, `apply` succeeds, the second `plan` prints `no changes`
