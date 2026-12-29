# Set up nxgans for a new server

A step-by-step guide for people who have never done this before. Every step tells you:

- **Why** — what problem the step solves, in plain words.
- **Do it** — the exact commands.
- **Check it** — a command that proves the step worked before you move on.
- **If it fails** — what you will probably see and how to fix it.

> Already comfortable with SSH and sudo? [`init`, `validate` and `doctor`](quickstart.md) are the short path.

Follow it top to bottom the first time. Do not skip the **Check it** parts: if a step is broken,
it is much easier to find the problem there than three steps later.

> Golden rule: always run `plan` first and read it. `plan` changes nothing. `apply` only does what `plan` shows.

## Quick path

| Step | What you do | Done when |
|------|-------------|-----------|
| 0 | [Understand the big picture](#0-the-big-picture) | you know what the inventory and the state are |
| 1 | [Install nxgans](#1-install-nxgans) | `nxgans` prints the usage |
| 2 | [Connect with an SSH key](#2-connect-with-an-ssh-key) | `ssh -o BatchMode=yes <alias> echo ok` prints `ok` |
| 3 | [Trust the server](#3-trust-the-server) | the fingerprints match the server's |
| 4 | [Find out how sudo works](#4-find-out-how-sudo-works) | you know if you need `--ask-become-pass` |
| 5 | [Create your project folder](#5-create-your-project-folder) | `inventory.yaml`, `state.yaml`, `templates/` exist |
| 6 | [Write the inventory](#6-write-the-inventory) | your host is listed |
| 7 | [Write the state and test the connection](#7-write-the-desired-state) | the first `plan` reaches the server |
| 8 | [Add secrets](#8-add-secrets) | passwords live in an encrypted file |
| 9 | [Run it](#9-run-it) | the second `plan` prints `no changes` |

At the end you will find [real problems from a first setup](#real-problems-from-a-first-setup),
a [troubleshooting table](#troubleshooting) and a [checklist](#checklist-for-a-new-server).

A complete working example lives in [`examples/demo-server/`](../examples/demo-server/), and
[`try-on-your-server.md`](try-on-your-server.md) walks through it on a real server.

The full documentation index is [docs/README.md](README.md); each connection case (direct,
[Cloudflare Access](connection/cloudflared.md), [bastion](connection/bastion.md)) has its own page.

---

## 0. The big picture

Think of setting up a server like a construction site:

| Construction | nxgans | File |
|--------------|--------|------|
| The address of the plot and the keys to the gate | **Inventory**: which servers, how to log in | `inventory.yaml` |
| The blueprints of what must be built | **State**: packages, users, files, containers | `state.yaml` |
| The inspector who compares blueprints with reality | `nxgans plan` | — |
| The builder who fixes what is missing | `nxgans apply` | — |

nxgans runs **on your machine**. It logs in to the server over SSH, looks at what is there, and changes
only what differs from the blueprints. Nothing is installed on the server.

Steps 2 to 4 are about **getting in** (keys, identity, permissions). Steps 5 to 9 are about **what to build**.

## 1. Install nxgans

**Why:** nxgans is a single program that runs on your machine and connects to the server.

**Do it.** One command, no repository needed:

```sh
curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh   # Linux, macOS
npm i -g https://nxgans.nexuragrid.com/download            # any platform with Node.js 18+
```

To build from source instead, see [Install nxgans](install.md).

**Check it:**

```sh
nxgans          # prints the usage
nxgans -V       # prints the version
```

If the shell says `command not found`, add the folder the installer printed (usually `~/.local/bin`) to
your `PATH`. Run the install command again to update.

## 2. Connect with an SSH key

**Why:** right now, when you run `ssh` to your server, it probably asks for a password. You can type it.
nxgans, scripts and AI agents **cannot**: they have no keyboard, so a password prompt leaves them stuck.
The fix is an **SSH key**, which works like a lock and its key:

| File | Is | Where it lives |
|------|----|----------------|
| `~/.ssh/id_ed25519` | the **private key** — your key | only on your machine; never share it |
| `~/.ssh/id_ed25519.pub` | the **public key** — the lock | installed on the server |

Once the server has your lock installed, it recognizes your key and lets you in without a password.

### 2.1 Do you already have a key?

```sh
ls ~/.ssh/id_ed25519.pub
```

If the file does not exist, create one. When it asks for a passphrase, either press **Enter** to leave it
empty, or set one and load the key in your ssh-agent before running nxgans (`ssh-add ~/.ssh/id_ed25519`;
nxgans uses the agent when `SSH_AUTH_SOCK` is set):

```sh
ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519
```

### 2.2 Give your server a short name (alias)

In `~/.ssh/config`, so you do not type the full address every time:

```
Host myserver
    HostName server.example.com
    User admin
```

From now on `ssh myserver` means "connect to `server.example.com` as `admin`".
**Use your real alias everywhere this guide says `myserver`.**

### 2.3 Copy your key to the server, once

```sh
ssh-copy-id -i ~/.ssh/id_ed25519.pub myserver
```

- `-i ~/.ssh/id_ed25519.pub` says which public key (lock) to copy.
- `myserver` is the alias from 2.2.

It connects to the server, asks for the server password **this one time**, and adds your public key to
`~/.ssh/authorized_keys` on the server.

> ⚠️ Run it **yourself in a normal terminal**. It needs you to type the password. If you ask a script or an
> AI agent to run it, it fails with `ssh_askpass: exec(...): No such file or directory`, because there is
> nobody to type the password.

> 💡 No way to run `ssh-copy-id`? nxgans can log in with the server password instead: add `--ask-ssh-pass`
> to every `plan` and `apply` (or set `NXGANS_SSH_PASS`). It asks **once** at the start. The key is still tried
> first, so this keeps working after you install it. Treat it as a bootstrap only: keys are safer, and with a
> key nothing has to type or store a password.

### 2.4 Check it

```sh
ssh -o BatchMode=yes myserver echo ok
```

`BatchMode=yes` tells `ssh` "never ask for anything; fail instead". That is exactly how nxgans connects, so
this command simulates nxgans.

| You see | Means |
|---------|-------|
| `ok` | ✅ the key works; go on |
| `Permission denied (publickey,password)` | the key is not on the server; repeat 2.3 (or use `--ask-ssh-pass` until it is) |

### 2.5 Does your server need a proxy? (Cloudflare or a bastion)

**Why:** some servers are not reachable directly; you reach them through Cloudflare or through another
server (a bastion or jump host). Plain `ssh` handles that with a `ProxyCommand` or `ProxyJump` line in
`~/.ssh/config`. nxgans does **not** read `~/.ssh/config`, so you copy that line into the inventory (step 6).

**Find out.** Look at your alias in `~/.ssh/config`:

```sh
grep -A5 '^Host myserver' ~/.ssh/config
```

| You see | In the inventory (step 6) |
|---------|---------------------------|
| no `ProxyCommand` or `ProxyJump` line | nothing; skip to step 3 |
| `ProxyCommand cloudflared access ssh --hostname %h` | `proxy_command: cloudflared access ssh --hostname %h` |
| `ProxyJump ops@bastion.example.com` | `jump: ops@bastion.example.com` |

> This is why `ssh myserver` can work while nxgans cannot connect: `ssh` uses the proxy from
> `~/.ssh/config`, nxgans only uses what the inventory says.

`proxy_command` runs on **your** machine with `sh`, exactly like OpenSSH: `%h` becomes the `address`, `%p`
the `port` and `%r` the `user`. `jump` connects to the bastion first with the same key and `known_hosts`.
In both cases `address` is the real server name (`server.example.com`) and `port` is `22`; no tunnel to
keep open.

## 3. Trust the server

**Why:** `~/.ssh/known_hosts` is an **address book of known servers**. For each server it stores a
fingerprint — its ID card. If someone pretends to be your server (a man-in-the-middle), the fingerprint does
not match and the connection is refused. nxgans is strict: **if the server is not in that book, it does not
even try to connect.**

The book stores the **real name** (`HostName`, e.g. `server.example.com`), not your alias, and nxgans looks
it up with the inventory `address` (step 6). Use the same name everywhere.

### 3.1 Get the real fingerprints through another channel

**Why another channel:** asking the server through the same connection you want to check proves nothing.
An impostor in the middle would answer with *its own* fingerprints and they would "match". It is like
checking an ID card by asking its holder whether it is real.

Use any channel that does not go through that connection:

| Channel | How |
|---------|-----|
| The server's own console (screen and keyboard, or the provider's web console) | run the commands below there |
| Another computer that already connects and that you trust | run them there through its `ssh`, or compare with `ssh-keygen -lF server.example.com` on that computer |
| The person or panel that installed the server | ask for the `SHA256:...` fingerprints |

On the server (one command per key type):

```sh
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
ssh-keygen -lf /etc/ssh/ssh_host_ecdsa_key.pub
ssh-keygen -lf /etc/ssh/ssh_host_rsa_key.pub
```

Example output:

```
256 SHA256:12fs...WCik root@server (ED25519)
```

Write down each `SHA256:...` value; you compare them in step 3.3.

> 💡 From another computer, send them as `ssh myserver 'ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub'`,
> one command per line. The text in quotes is run by **your login shell on the server**; if that is fish, a
> bash loop (`for ...; do ...; done`) fails with `fish: Missing end to balance this for loop`. (nxgans itself
> is not affected: it always runs its commands with `sh`.)

### 3.2 Save the fingerprint

Pick your case from step 2.5:

**A. Direct connection** (no `ProxyCommand` or `ProxyJump` in `~/.ssh/config`): ask the server for its
keys and save them, with the same address and port the inventory will use:

```sh
ssh-keyscan -p 22 server.example.com >> ~/.ssh/known_hosts
```

**B. Through Cloudflare or a bastion** (`ProxyCommand cloudflared ...` or `ProxyJump ...`): `ssh-keyscan`
connects straight to the address and cannot pass through the proxy, so it fails or times out. Connect once
with plain `ssh`, which uses the proxy from `~/.ssh/config`:

```sh
ssh myserver true
```

The first time, `ssh` shows the fingerprint and asks before saving it:

```
ED25519 key fingerprint is SHA256:12fs...WCik.
Are you sure you want to continue connecting (yes/no/[fingerprint])?
```

Answer `yes` **only if** that `SHA256:...` is one of the values from step 3.1; otherwise answer `no`. `ssh`
saves it under the `HostName` (`server.example.com`), the name nxgans uses. If it asks nothing, the server
was already in the book: check it in step 3.3 anyway. If it then asks for your password, the key from step 2
is not authorized yet; that is fine, the fingerprint is saved before the login.

One key type is enough: nxgans asks the server for a type it finds in `known_hosts`.

### 3.3 Compare

What your address book has now (the same command for A and B):

```sh
ssh-keygen -lF server.example.com
```

Example output (one line per saved key type):

```
# Host server.example.com found: line 4
server.example.com ED25519 SHA256:12fs...WCik
```

| Result | Means |
|--------|-------|
| every `SHA256:...` matches the value of its type from step 3.1 | ✅ it is your server; go on |
| any of them differs | ⛔ stop: `ssh-keygen -R server.example.com` removes the entries; find out why before trying again |
| `ssh-keygen -lF` prints nothing | the name is not in the book; check that you used the `HostName`, not the alias |

## 4. Find out how sudo works

**Why:** almost everything nxgans changes (install packages, create users, write files in `/etc`) needs
**root**. Your user gets root through `sudo`. You need to know whether your `sudo` **asks for a password**.

**Check it:**

```sh
ssh myserver 'sudo -n true'
```

`-n` means "do not ask anything". There are two outcomes:

| You see | Your server | What to do |
|---------|-------------|------------|
| nothing | sudo has `NOPASSWD` for your user | nothing extra |
| `sudo: a password is required` | sudo asks for a password (most servers) | add `--ask-become-pass` to every nxgans command; it asks **once** at the start |

In both cases you set `become: true` in the inventory (step 6). For scripts or CI, set the environment
variable `NXGANS_BECOME_PASS` instead (keep it out of your shell history).

The password is checked **once per host** before anything runs, never appears on a command line and is
never written to the server.

> ⚠️ Many distributions **lock the account after 3 wrong sudo passwords** (`pam_faillock`).
> If a run says `the sudo password was rejected`, do not retry blindly: check what you are typing.
> If you get locked, wait about 10 minutes or run `faillock --reset` as root.

## 5. Create your project folder

**Why:** this folder describes **your** servers. Keep it outside the nxgans repository: one thing is the
tool, the other is what you build with it. Use one folder per environment or project. Paths in the state
file are relative to it.

**Do it:**

```sh
nxgans init ~/my-infra   # commented examples; never overwrites
cd ~/my-infra
```

It writes `inventory.yaml`, `state.yaml`, `templates/app.env.tmpl` and `secrets.yaml`
([what each one is](quickstart.md#1-create-the-project)). Steps 6 to 8 explain what goes in them.

Over time it will look like this:

```
my-infra/
├── inventory.yaml          # WHERE: hosts, how to connect, variables
├── state.yaml              # WHAT: packages, users, files, containers...
├── templates/              # files rendered with variables and secrets
│   └── app.env.tmpl
├── .age-recipients         # public keys allowed to read secrets (commit it)
└── prod.secrets.yaml.age   # encrypted secrets (commit it)
```

You do not need the secrets files yet; they come in step 8. Never commit plain `*.secrets.yaml` files or
`age.key` (the repo `.gitignore` already ignores them).

## 6. Write the inventory

**Why:** the inventory says **where** to connect, **how** to log in, and **which variables** each host gets.
This is where everything from steps 2 to 4 comes together.

### 6.1 Start with the minimum

For one server, this is all you need in `inventory.yaml`:

```yaml
defaults:
  user: admin                       # the same "User" as in ~/.ssh/config (step 2.2)
  key: ~/.ssh/id_ed25519            # the private key from step 2
  known_hosts: ~/.ssh/known_hosts   # the address book from step 3
  become: true                      # use sudo (step 4)

hosts:
  - name: myserver                  # any name; used by --host and in templates
    address: server.example.com     # the real name, also with a proxy
    port: 22
    # proxy_command: cloudflared access ssh --hostname %h   # only if step 2.5 said so
    # jump: ops@bastion.example.com                         # or this one, never both
```

Where each line comes from:

| Line | Comes from |
|------|------------|
| `user`, `key` | step 2: which user and which key log in |
| `known_hosts` | step 3: the address book with the fingerprint |
| `become: true` | step 4: changes are made with sudo |
| `address`, `port` | the server name and SSH port, as in step 3 |
| `proxy_command` or `jump` | step 2.5, only when `~/.ssh/config` uses one |

> ⚠️ `address` and `port` **must match** the name and port saved in step 3 (`ssh-keygen -lF <address>`).
> If they do not, nxgans does not find the fingerprint and refuses the server.

### 6.2 Grow it: variables and groups

When you have several servers, or templates (step 7), add variables. `defaults` applies to every host,
`groups` to the hosts that join them, and each host can add its own:

```yaml
defaults:                     # applies to every host unless the host overrides it
  user: admin                 # SSH user (default: root)
  key: ~/.ssh/id_ed25519      # private key; with a passphrase, load it with ssh-add
  known_hosts: ~/.ssh/known_hosts
  become: true                # run commands with sudo (step 4)
  vars: {env: prod}           # variables for every host

groups:                       # optional; a host can only use groups defined here
  web:
    vars: {force_https: "true"}

hosts:
  - name: web1                # any name; used by --host and in templates
    address: 10.0.0.5         # IP or DNS name
    port: 22
    groups: [web]
    vars: {server_name: web1.example.com}
```

**Which variable wins?** Later wins:

```
defaults.vars  →  each group's vars (in the order the host lists them)  →  host vars
```

So with the example above, `web1` sees `env=prod`, `force_https=true`, `server_name=web1.example.com`.

### 6.3 Choose the container runtime (Docker, Podman or containerd)

**Why:** `containers` and `compose` use Docker unless the host says otherwise. A server that runs Podman or
containerd needs its own CLI, and the state should not change because of that. The runtime is a property of the
**server**, so it goes in the inventory, not in `state.yaml`.

| Value | Runtime | What the server needs |
|-------|---------|-----------------------|
| `docker` (default) | Docker | `docker` with the compose plugin (`docker compose`) |
| `podman` | Podman | `podman` and a compose provider: the `docker-compose` plugin (then also `systemctl enable --now podman.socket`) or `podman-compose` |
| `nerdctl` | containerd | `nerdctl` (containerd has no docker-style CLI of its own; `ctr` is not supported) |

Podman runs **rootful** by default: connect as `root` or set `become: true`, and the containers run under root's
Podman (`sudo podman ps`). To run them under a user's rootless Podman (the one Podman Desktop shows), add
`podman_user: <user>` to the host ([rootless Podman](state/containers.md#rootless-podman)).

On a Podman host, `compose_provider` picks the compose tool: `auto` (default), `docker-compose` or `podman-compose`
([compose provider](state/containers.md#compose-provider-podman)). `plan` checks that it works.

**Do it.** Set it in `defaults` for every host, and override it on the hosts that differ:

```yaml
defaults:
  container_runtime: docker          # optional: docker is already the default
hosts:
  - {name: web1, address: 10.0.0.5}                              # docker
  - {name: web2, address: 10.0.0.6, container_runtime: podman}
  - {name: web3, address: 10.0.0.7, container_runtime: nerdctl}  # containerd
```

The same `state.yaml` serves the three:

```yaml
containers:
  - name: api
    image: ghcr.io/org/api:1.4.0
    ports: ["127.0.0.1:8080:80"]
```

**Check it:**

```sh
nxgans plan -i inventory.yaml -s state.yaml
```

Each host plans its containers with its own CLI. Add `-v` to see the commands: `podman run ...` on `web2`,
`nerdctl run ...` on `web3`.

**If it fails:**

| You see | Meaning | Fix |
|---------|---------|-----|
| `host web3: container_runtime must be docker, podman or nerdctl, got "containerd"` | containerd is used through nerdctl | write `container_runtime: nerdctl` |
| `exited 127: ... podman: not found` or `podman: command not found` (or `nerdctl`, `docker`) | the CLI is not installed on that server | install it (the `packages` section can do it) or fix the host's `container_runtime` |
| `failed to connect to the docker API at unix:///run/podman/podman.sock` | Podman with the `docker-compose` provider, but the Podman socket is not running | `systemctl enable --now podman.socket` on the server |
| `env variable X ends with whitespace, which nerdctl's --env-file trims` | nerdctl would silently cut the end of that value | remove the trailing space from the value |
| `compose up failed; its output is hidden because nerdctl prints env values (run it on the host to see why)` | nerdctl prints env values (secrets) when it starts a stack, so nxgans hides its output | run `nerdctl compose -p <name> -f /opt/nxgans/compose/<name>/compose.yaml up -d` on the server to see the real error |

Good to know:

- Changing a host's runtime does not move its containers: the new runtime creates them again, and the old
  ones keep running until you remove them with the old CLI.
- With `podman-compose`, a service you delete from the compose file is not removed by `up`; remove it by hand.
- See "Docker" in the README for the full list of differences.

## 7. Write the desired state

**Why:** the state says **what** must exist on the server. nxgans compares it with the server and changes
only what differs. Unknown fields are rejected, so typos fail loudly.

### 7.1 Start small and test the connection

Do not write the whole state at once. Start with **one** resource: if something fails, you know exactly
where. Put this in `state.yaml`:

```yaml
packages:
  - name: curl
```

It means "`curl` must be installed". Now run a `plan`. It **changes nothing**; it only compares and shows
what it would do. From your project folder:

```sh
nxgans plan -i inventory.yaml -s state.yaml --ask-become-pass -v
```

(No `--secrets` yet: you have none. Drop `--ask-become-pass` if sudo does not ask for a password.)

**Read the first lines before anything else:**

```
BECOME password (sudo):
== myserver (127.0.0.1)
```

| You see | Means |
|---------|-------|
| `== myserver (...)` after the password | ✅ steps 2 to 6 work: proxy, key, fingerprint and sudo |
| `no changes` | ✅ `curl` was already installed |
| a line saying it will install `curl` | ✅ it works; `curl` is just missing |
| `no supported package manager found on host (need apt-get, dnf, yum, zypper, pacman or apk)` | the connection works; your distribution is not supported by `packages` (see [real problem 4](#4-the-first-plan-no-supported-package-manager)) |
| any other error | look it up in [troubleshooting](#troubleshooting) |

### 7.2 Describe the rest

Once the connection is proven, add what you need:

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
| `packages` | install or remove packages (apt, dnf, yum, zypper, pacman, apk; winget on Windows) |
| `groups`, `users` | OS groups, users and memberships |
| `files` | owner and permissions of existing files; with `state: directory`, creates the directory |
| `templates` | files built from a template with variables and secrets |
| `repos` | clone a project from git and keep it at a tag, branch or commit ([step 10](#10-clone-a-project-from-git)) |
| `sudoers` | sudo rules |
| `containers`, `compose` | Docker containers and Compose stacks; a stack can run from a `repos` checkout and rebuild on new commits ([step 11](#11-deploy-a-compose-project-and-keep-it-up-to-date)) |
| `env_files`, `blocks` | change only some variables of an existing `.env`, or one marked block of a file like `.htaccess` ([step 11.2](#112-keep-the-servers-env-change-only-what-you-need)) |
| `commands` | a shell command that runs on change, unless a check passes, or always ([step 11.3](#113-commands-for-what-no-section-covers)) |

Every field is described in the [state reference](state/README.md). Run `plan` after each addition.

> Need a directory first? Add it to `files` with `state: directory`, before the templates that write
> into it:
>
> ```yaml
> files:
>   - path: /srv/app
>     state: directory
>     owner: root
>     mode: "0755"
> ```

### Templates

**Why:** a template is a file with blanks that nxgans fills in per server — for example an `.env` file
whose values change between `prod` and `staging`. Templates use Go template syntax:

| You write | You get |
|-----------|---------|
| `{{ .Vars.title }}` | a `vars` value of that `templates` entry in `state.yaml` |
| `{{ .Host.Vars.env }}` | an inventory variable (defaults, groups and host merged, step 6.2) |
| `{{ .Host.Name }}`, `{{ .Host.Address }}` | the host name and address |
| `{{ if has .Host.Groups "web" }}...{{ end }}` | content only for hosts in a group |
| `{{ secret "db.password" }}` | a value from the secrets file (step 8) |

`templates/app.env.tmpl`:

```
APP_ENV={{ .Host.Vars.env }}
DB_PASSWORD={{ secret "db.password" }}
```

A missing variable or secret stops the run **before touching any host**.

## 8. Add secrets

**Why:** passwords and tokens must never be in `state.yaml` or the inventory, because those files go to
git. They go in a secrets file encrypted with [age](https://age-encryption.org): you commit the encrypted
file, and only people whose public key is listed can read it.

### 8.1 Create your personal key, once per machine

```sh
nxgans secrets keygen > .age-recipients
```

This writes your private key to `~/.config/nxgans/age.key` and prints your public key (`age1...`), which
goes into `.age-recipients`. **Back up `age.key`**: without it, nobody can decrypt the file.

**Check it:**

```sh
cat .age-recipients          # one line starting with age1
```

### 8.2 Write the secrets, encrypt them, delete the plain copy

```sh
cat > prod.secrets.yaml <<'EOF'
db:
  password: "change-me"
EOF
chmod 600 prod.secrets.yaml
nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml
rm prod.secrets.yaml
```

Nested keys are joined with dots: the example above is `{{ secret "db.password" }}`.

**Check it:**

```sh
ls prod.secrets.yaml*        # only prod.secrets.yaml.age must remain
```

### 8.3 Change a secret later

```sh
nxgans secrets edit prod.secrets.yaml.age     # opens $EDITOR, re-encrypts on save
```

### A teammate needs access

| Who | Does |
|-----|------|
| Teammate | runs `nxgans secrets keygen` and sends you the `age1...` public key |
| You | add that line to `.age-recipients`, run `nxgans secrets rekey prod.secrets.yaml.age`, commit both files |
| Teammate | pulls; now `plan` and `apply` work for them |

Public keys are safe to share. Never send `age.key` or a password through chat.

### 8.4 The same service on several servers, with different values

**Why:** three servers run the same service, but each needs its own image tag, port and database password.
Copying the state once per server means every shared change has to be made three times, and the copies
drift apart. Instead, write the service **once** and keep only the differences next to each host.

| What | Where it lives | Example |
|------|----------------|---------|
| The service itself | `state.yaml`, once | `image: "ghcr.io/org/api:{{ .Host.Vars.api_tag }}"` |
| Plain values that differ | `vars` of each host in `inventory.yaml` | `vars: {api_tag: "1.4.0", port: "9090"}` |
| Plain values shared by all | `defaults.vars` or a group's `vars` | `vars: {env: prod}` |
| Secrets that differ | the secrets file, one key per host name | `web2: {db: {password: "..."}}` |

**Do it.** `state.yaml`:

```yaml
containers:
  - name: api
    image: "ghcr.io/org/api:{{ .Host.Vars.api_tag }}"
    ports: ["{{ .Host.Vars.port }}:8080"]
    env:
      APP_ENV: "{{ .Host.Vars.env }}"
      DB_PASSWORD: '{{ hostSecret "db.password" }}'
```

`inventory.yaml`:

```yaml
defaults:
  vars: {env: prod}
hosts:
  - {name: web1, address: 10.0.0.5, vars: {api_tag: "1.4.0", port: "8080"}}
  - {name: web2, address: 10.0.0.6, vars: {api_tag: "1.4.0", port: "9090"}}
  - {name: web3, address: 10.0.0.7, vars: {api_tag: "1.5.0", port: "8080"}}
```

Secrets (`nxgans secrets edit prod.secrets.yaml.age`):

```yaml
web1: {db: {password: "aaa"}}
web2: {db: {password: "bbb"}}
web3: {db: {password: "ccc"}}
```

One `apply` updates the three servers, each with its own values. To answer "which value goes to which
server?", read that host's line in the inventory and its key in the secrets file. `plan` does not print
secrets on purpose.

**Check it:**

```sh
nxgans plan -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age
```

Every host must reach its plan. A host that is missing a value stops the run before any server is touched.

**If it fails:**

| You see | Meaning | Fix |
|---------|---------|-----|
| `host web2: ... template containers[0].image: ... map has no entry for key "api_tag"` | `web2` has no `api_tag` | add it to that host, or to `defaults.vars` if it is the same everywhere |
| `host web3: ... secret not found` | no `web3.db.password` in the secrets file | add the key with `nxgans secrets edit` |
| `secrets are only allowed in env values` | `{{ secret }}` used outside `env` | move the secret to `env` (it travels as a private file), or to a template |
| a value with `{{` that should stay literal is rendered | `{{` always starts a template in the state | write it as `'{{"{{"}}...'` |

## 9. Run it

**Why:** this is the cycle you will repeat every time you change something: look, apply, confirm.

Write every argument out in full. A variable like `$ARGS` is not split into words by zsh or fish,
so nxgans would receive them as a single argument.

```sh
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass -v   # 1. read the changes
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass      # 2. apply them
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass      # 3. must print: no changes
```

Step 3 is your proof: if the second `plan` says `no changes`, the server matches the blueprints.

| Flag | Meaning |
|------|---------|
| `-i` / `-s` | inventory and state files (required) |
| `--secrets <file>` | secrets file; repeat it to layer files, later ones win |
| `--ask-ssh-pass` | ask once for the SSH login password (only while the key is not installed) |
| `--ask-become-pass` | ask once for the sudo password |
| `--host <name>` / `--group <name>` | run only on one host or one group |
| `-v` | show the shell commands of each change |

Exit codes: `0` success, `1` a host or resource failed, `2` usage or file error.

## 10. Clone a project from git

**Why:** instead of copying your app by hand, nxgans clones it from git onto the server, keeps it at the
version you choose, and writes its configuration files (`.env`, `.htaccess`, ...) in the same `apply`.

### 10.1 Choose where the project lives

The project can go wherever the client organizes things:

| How the server is used | Example `path` | Who owns the folders |
|---|---|---|
| Managed from root | `/srv/my-app` | root |
| Used like a normal PC | `/home/<user>/Documentos/Containers/Proyects/my-app` | the repo `owner` (`<user>`) |

Every folder above `path` must be owned by root or by `owner`, and no other group or user may write to
it. Under the owner's own folders nxgans runs everything for that repo **as `owner`**, never as root, so
the user cannot trick root into touching other files.

**Check it:**

```sh
ssh myserver stat -c '%U:%G %a %n' /home/<user> /home/<user>/Documentos   # owner, and no 'w' for group/others (755, 750 or 700)
```

### 10.2 Public repository

```yaml
repos:
  - path: /srv/my-app
    url: https://github.com/acme/my-app.git   # public repos use https
    ref: v1.2.0                               # a tag, a branch (main) or a full commit hash
    owner: deploy                             # git runs as this user; it must exist
```

A tag or commit pins the code. A branch follows its latest commit: each `plan` shows
`update <old> -> <new>` when it moved.

### 10.3 Private repository: a read-only deploy key

**Why:** the server needs a key that can only **read** this one repository. If the server is ever
compromised, nothing else of yours is exposed.

1. Create the key pair (no passphrase) in a private folder:

   ```sh
   ssh-keygen -t ed25519 -N '' -C 'nxgans myserver my-app (read-only)' -f deploy_key
   ```

2. Add the **public** key to the repository as a read-only deploy key (GitHub: *Settings → Deploy keys*,
   leave *Allow write access* off), or with the GitHub CLI:

   ```sh
   gh repo deploy-key add deploy_key.pub -R acme/my-app -t "nxgans myserver"
   gh repo deploy-key list -R acme/my-app      # must say read-only
   ```

3. Put the **private** key in your secrets (step 8), encrypt them, and delete the plain copies:

   ```sh
   { echo "my_app:"; echo "  deploy_key: |"; sed 's/^/    /' deploy_key; } > prod.secrets.yaml
   chmod 600 prod.secrets.yaml
   nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml
   rm prod.secrets.yaml deploy_key
   ```

   (Already have an encrypted file? Use `nxgans secrets edit prod.secrets.yaml.age` and paste the key
   under a new entry.)

4. Describe the repo with its **ssh** url and the secret name:

   ```yaml
   repos:
     - path: /home/<user>/Documentos/Containers/Proyects/my-app
       url: git@github.com:acme/my-app.git
       ref: main
       owner: <user>
       deploy_key: my_app.deploy_key
   ```

   github.com's host keys are built in. For another git server, add `known_hosts: git.known_hosts`
   (a file next to `state.yaml` with that server's host keys).

### 10.4 Configuration files inside the project

A `templates` entry whose `path` is inside the repo is written as the repo `owner`, and git is told to
ignore it (in `.git/info/exclude`, the project itself is not changed):

```yaml
templates:
  - path: /home/<user>/Documentos/Containers/Proyects/my-app/.env
    src: templates/my-app.env.tmpl
    mode: "0640"
```

If the repository already tracks that file, `plan` stops with an error: remove it from git, or write the
configuration somewhere else.

### 10.5 Run it and check it

Same cycle as step 9:

```sh
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass -v
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass   # must print: no changes
```

The first `plan` of a private repo shows `install deploy key`, then
`clone ... (deploy key is installed first)` and, for templates, `(after the repo is cloned)`: the key
must be on the server before git can ask GitHub for the commit.

**Check it on the server:**

```sh
ssh myserver sh -s <<'EOF'
R=/home/<user>/Documentos/Containers/Proyects/my-app
stat -c '%U:%G %a %n' "$R" "$R/.env"     # owner's files; .env 640
git -C "$R" log --oneline -1             # the commit of your ref
git -C "$R" check-ignore -v .env         # ignored through .git/info/exclude
EOF
```

(`sh -s` runs the script with `sh` even when your login shell is fish.)

### 10.6 What nxgans protects, and how to stop

- Edits made by hand on the server to tracked files are **never discarded**: an update stops with
  `modified on the host: <files>` until you commit, stash or discard them yourself.
- `state: absent` deletes the project folder and its key, but only when nothing would be lost (no edits,
  no files outside git except the nxgans templates, no local commits or stashes). Stop the app first.
- Removing `deploy_key` removes the key from the server. When a server no longer needs the repo, also
  delete its deploy key on GitHub.

## 11. Deploy a compose project and keep it up to date

**Why:** with step 10 the code is on the server. This step builds and runs it with Docker (or Podman), so
every later deploy is `git push` plus `nxgans apply`: nxgans pulls the new commit, rebuilds the images and
brings the containers up, and does nothing when nothing changed.

### 11.1 Run the stack from the repo

Point a `compose` entry at the `repos` entry of step 10. `file` is relative to the repo:

```yaml
compose:
  - name: my-app                 # the compose project name
    repo: /home/<user>/Documentos/Containers/Proyects/my-app
    file: docker-compose.yml
```

> ⚠️ **Already running on the server?** Use the project name it runs with today (`docker compose ls`, column
> `NAME`). Volumes are named after it (`my-app_db_data`): with another name docker creates new, empty volumes
> and the app starts without its data (the old volumes are not deleted).

What `plan` shows, and what `apply` does:

| Situation | `plan` | `apply` runs |
|---|---|---|
| First time | `create stack from repo ... at <commit>` | `docker compose ... up -d --build` |
| New commit on `ref` | `rebuild stack: repo ... <old> -> <new>` | fetch, then `up -d --build` |
| The server's `.env` was edited | `update stack (<path>/.env changed on the host)` | `up -d --build` |
| A service stopped | `start stopped services <names>` | `up -d` (no rebuild) |
| Nothing changed | nothing | nothing |

There is no `down` first: only the services whose image or config changed are replaced, once the new image is
built.

### 11.2 Keep the server's `.env`, change only what you need

Two ways to give the stack its variables:

- **No `env:`** (as above): compose reads the `.env` that is already on the server, next to the compose file.
  Use it when the server is already configured. Keep that `.env` out of git (`.gitignore`).
- **`env:` with secrets** (step 8): nxgans writes the values to `/opt/nxgans/compose/<name>/.env` and the
  server's `.env` is not read.

To add or change one variable of the server's `.env` without touching the rest, use `env_files`:

```yaml
env_files:
  - path: /home/<user>/Documentos/Containers/Proyects/my-app/.env
    set:
      MAIL_HOST: smtp.example.com
      MAIL_PASSWORD: '{{ secret "my_app.mail_password" }}'
```

`plan` shows `add MAIL_HOST` or `update MAIL_PASSWORD`, never the values, and then the stack is brought up
again in the same run. Comments, order and the other variables stay as they are. For files that are not
`KEY=value` (an Apache `.htaccess`), `blocks` keeps a block between `# BEGIN nxgans <name>` and
`# END nxgans <name>` and leaves the rest. Both only edit files that already exist (README, "Editing existing
files"). With several `.env` or `.htaccess` files, give each one its own entry: see
[several files in one project](state/edits.md#several-files-in-one-project).

> 💡 Check the `.env` is not readable by everyone: `ssh myserver stat -c '%a' <path>` should print `600` or
> `640`. nxgans keeps whatever mode the file has.

### 11.3 Commands for what no section covers

A migration, a cache clear, a script of the project. Each command must say **when** it runs:

```yaml
commands:
  - name: clear-cache
    run: docker compose -p my-app exec -T app php artisan cache:clear
    dir: /home/<user>/Documentos/Containers/Proyects/my-app
    on_change:                     # only when the stack changed in this run
      - compose[my-app]
```

- `on_change`: the IDs exactly as `plan` prints them, written as a block list (`[compose[my-app]]` is not
  valid YAML).
- `unless: <check>`: runs only while the check fails; it also runs during `plan`, so it must only read.
- `always: true`: every apply, and `plan` says `run (always)`.

### 11.4 Every deploy

```sh
git push                                      # in the app's repo, to the ref the state follows
nxgans plan  -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass
nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age --ask-become-pass
```

**Check it on the server:**

```sh
ssh myserver sh -s <<'EOF'
docker compose ls                                     # the project is running
docker ps --filter label=com.docker.compose.project=my-app --format '{{.Names}} {{.Status}}'
EOF
```

> ⚠️ Do not `git pull` by hand on the server: nxgans checks the tree out at the commit of `ref`. Edits to
> tracked files make the next update stop with `modified on the host: <files>`.

Services that run once and exit (a `migrate` job) are reported as stopped on every `plan`; applying that only
runs `up -d`. This is a known limit.

---

## Real problems from a first setup

These happened while setting up a real server with this guide. Each one shows what was seen, why, and how
it was solved.

### 1. `ssh-copy-id` run by an AI agent

- **Seen:** `ssh_askpass: exec(...): No such file or directory`.
- **Why:** `ssh-copy-id` needs the server password, and the agent has no keyboard to type it.
- **Fix:** run it yourself in a normal terminal (step 2.3). After that, nobody needs the password again.

### 2. `ssh myserver` works, but nxgans cannot connect

- **Seen:** plain `ssh` connects fine; nxgans times out or gets `connection refused`.
- **Why:** `~/.ssh/config` had `ProxyCommand cloudflared access ssh --hostname %h`. `ssh` uses it,
  nxgans does not.
- **Fix at the time:** a manual `cloudflared access tcp` tunnel to `127.0.0.1:2222`.
- **Solved:** copy the line into the inventory as `proxy_command` (or `jump` for `ProxyJump`), step 2.5.

### 3. Checking fingerprints fails with a fish error

- **Seen:**

  ```
  fish: Missing end to balance this for loop
  for f in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf "$f"; done
  ```

- **Why:** the quoted command is run by the login shell **on the server**, which was fish. fish does not
  understand bash's `for ...; do ...; done`.
- **Fix:** one `ssh-keygen -lf` command per key type (step 3.1). This does not affect nxgans, which always
  runs its commands with `sh`.

### 4. The first `plan`: "no supported package manager"

- **Seen:**

  ```
  == myserver (127.0.0.1)
    ! package[curl]: no supported package manager found on host (need apt-get, dnf or yum)
  myserver: 0 change(s) pending, 1 resource(s) failed
  ```

- **Good news first:** the `== myserver` line proves the proxy, key, fingerprint and sudo all work.
  The error is about the server's distribution, not the connection.
- **Why:** at that time `packages` only knew `apt-get` (Debian, Ubuntu), `dnf` and `yum` (Fedora, RHEL,
  Rocky, Alma). The server was CachyOS, which uses `pacman`.
- **Solved:** `pacman`, `zypper` (openSUSE) and `apk` (Alpine) are now supported. The same error can
  still appear on a distribution with another package manager.
- **Find out your distribution:**

  ```sh
  ssh myserver 'cat /etc/os-release'
  ```

- **Fix:** remove the `packages` section from `state.yaml` and keep using the other sections (`users`,
  `groups`, `files`, `templates`, `sudoers`, `containers`), which do not depend on the package manager.
  Install packages by hand on that server until nxgans supports its package manager.

### 5. sudo asks for a password

- **Seen:** `ssh myserver 'sudo -n true'` printed `sudo: a password is required`.
- **Why:** normal on most servers; the user does not have `NOPASSWD`.
- **Fix:** add `--ask-become-pass` to every `plan` and `apply` (step 4). Type the password carefully:
  three mistakes can lock the account.

---

## Troubleshooting

| You see | Cause | Fix |
|---------|-------|-----|
| `Permission denied (publickey,password)` | your key is not on the server | step 2.3, or `--ask-ssh-pass` for now |
| `ssh_askpass: exec(...): No such file or directory` | the command needed a password but had no terminal | run it yourself in a normal terminal |
| `parse ssh key ...: passphrase protected` | the key has a passphrase and no ssh-agent holds it | `ssh-add` the key (with `SSH_AUTH_SOCK` set), or use a key without passphrase (step 2.1) |
| `load known_hosts ...` or host key error | server not trusted, or wrong address/port | step 3 with the inventory address and port |
| `ssh` works but nxgans does not connect | the alias uses `ProxyCommand` or `ProxyJump` | add `proxy_command` or `jump` (step 2.5) |
| `... via proxy_command: ... (proxy_command said: ...)` | the proxy command failed; its own message is in brackets | run that command yourself, e.g. log in to `cloudflared` |
| `ssh handshake with jump host ...` | the bastion is not in `known_hosts`, or the key is not accepted there | step 3 for the bastion: `ssh-keygen -lF <bastion>` |
| `fish: Missing end to balance this for loop` | bash syntax sent to a fish login shell | one command per line (step 3.1) |
| `sudo needs a password on this host` | sudo asks for a password | add `--ask-become-pass` |
| `the sudo password was rejected` | wrong password | stop and check it (see the faillock warning in step 4) |
| `no supported package manager found on host` | the distribution has no `apt-get`, `dnf`, `yum`, `zypper`, `pacman` or `apk` | [real problem 4](#4-the-first-plan-no-supported-package-manager) |
| `flag provided but not defined: -i inventory.yaml ...` | arguments passed as one word | write them out in full (step 9) |
| `refusing: parent directory ... is writable by ...` | the folder is not owned by root (for a `repos` path: not owned by root or by the repo `owner`), or another group or everyone can write it | `sudo chown root:root` and `sudo chmod 755` that folder (for a repo, owning it by the repo `owner` is fine too) |
| `map has no entry for key` | a template variable is missing | check the names in the inventory and `vars` |
| `secret not found` | the key is not in the secrets file | check the dotted name, for example `db.password` |
| `template uses secrets but no secrets file was given` | forgot `--secrets` | add `--secrets <file>.age` |
| `cannot decrypt with the given age key` | your public key is not in `.age-recipients` | ask a teammate to add it and `rekey` (step 8) |
| `secrets file ... is accessible by other users` | plain secrets file not private | `chmod 600` it, or encrypt it |
| `host "x" not found in inventory` | typo in `--host` | use a `name` from the inventory |

## Checklist for a new server

Each item has the command that proves it.

- [ ] Key works: `ssh -o BatchMode=yes myserver echo ok` prints `ok`
- [ ] Proxy copied, if the alias uses `ProxyCommand` or `ProxyJump`: `proxy_command` or `jump` in the inventory
- [ ] Server trusted: `ssh-keygen -lF <address>` matches the fingerprints you got through another channel (step 3.1)
- [ ] Sudo known: `ssh myserver 'sudo -n true'` tells you whether to use `--ask-become-pass`
- [ ] Connection proven: the first `plan` prints `== <host> (<address>)`
- [ ] Distribution supported for `packages` (`ssh myserver 'cat /etc/os-release'`), or `packages` left out
- [ ] Parent directories of managed files exist and are owned by root (for `repos`: owned by root or by the repo `owner`)
- [ ] Private repos: the deploy key is read-only on GitHub, its private key is only in the encrypted secrets, and a second `plan` prints `no changes`
- [ ] Secrets only in `*.secrets.yaml.age`; no plain copy remains
- [ ] `plan` reads as expected, `apply` succeeds, the second `plan` prints `no changes`
