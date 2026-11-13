# Try nxgans on your own server

A step-by-step guide to run the demo in [`examples/demo-server/`](../examples/demo-server/) against a real
server (written for `sshhouse`: CachyOS, fish login shell, sudo with password, SSH behind a Cloudflare tunnel).

`sshhouse` is the SSH alias of the server in `~/.ssh/config`. If your alias has another name
(for example `nexuragrid`), use it in every `ssh` and `ssh-copy-id` command below.

The demo only creates things named `nxgans-demo*`: a group, two files under `/srv/nxgans-demo/` and one
container serving a page on `127.0.0.1:8099`. It never touches your other containers or users.

> Rule of thumb: always run `plan` first and read it. `apply` only does what `plan` shows.

## 0. What you need on your machine

```sh
cd ~/proyects/nxg/nxgans
git pull
go build -o nxgans ./cmd/nxgans
./nxgans          # prints the usage
```

## 1. One-time setup

### 1.1 Let nxgans log in with your SSH key

nxgans logs in with a key, not with a password. Copy your public key to the server once
(this asks for your server password one time):

```sh
ssh-copy-id -i ~/.ssh/id_ed25519.pub sshhouse
ssh -o PasswordAuthentication=no sshhouse true && echo "key login works"
```

### 1.2 Open a local tunnel to the server

nxgans connects over plain TCP and does not run `ProxyCommand` yet (it is in the ROADMAP).
Your server is reached through Cloudflare, so open a local tunnel in **another terminal** and leave it running:

```sh
cloudflared access tcp --hostname sshhouse.nexuragrid.com --url 127.0.0.1:2222
```

### 1.3 Trust the server's host key

nxgans always verifies the server identity against `~/.ssh/known_hosts`:

```sh
ssh-keyscan -p 2222 127.0.0.1 >> ~/.ssh/known_hosts
```

### 1.4 Create the demo directory (once)

nxgans does not create directories yet (ROADMAP), so create the parent once. It must be owned by root
(nxgans refuses to write under directories other users can modify):

```sh
ssh -t sshhouse sudo mkdir -p /srv/nxgans-demo/www
```

## 2. Secrets: keep them encrypted in the repo

```sh
cd examples/demo-server
../../nxgans secrets keygen > .age-recipients        # your key: ~/.config/nxgans/age.key
cp secrets.example.yaml demo.secrets.yaml && chmod 600 demo.secrets.yaml
# edit demo.secrets.yaml and put a real value
../../nxgans secrets encrypt -R .age-recipients -o demo.secrets.yaml.age demo.secrets.yaml
rm demo.secrets.yaml                                 # only the .age file stays
../../nxgans secrets edit demo.secrets.yaml.age      # to change it later
```

- `demo.secrets.yaml.age` is safe to commit; `*.secrets.yaml` and `age.key` are ignored by git.
- Back up `~/.config/nxgans/age.key`: without it nobody can decrypt the file.

## 3. Run the demo

Run these from `examples/demo-server/`, with the tunnel open:

```sh
../../nxgans plan  -i inventory.yaml -s state.yaml --secrets demo.secrets.yaml.age --ask-become-pass -v  # read it: group, 2 templates, 1 container
../../nxgans apply -i inventory.yaml -s state.yaml --secrets demo.secrets.yaml.age --ask-become-pass     # asks for your sudo password once
../../nxgans plan  -i inventory.yaml -s state.yaml --secrets demo.secrets.yaml.age --ask-become-pass     # must print: sshhouse: no changes
```

The arguments are written out in full on purpose: a variable like `$ARGS` is not split into words by zsh
or fish, so nxgans would receive all of them as a single argument.

Check the result on the server:

```sh
ssh sshhouse curl -s http://127.0.0.1:8099/
ssh -t sshhouse sudo ls -l /srv/nxgans-demo /srv/nxgans-demo/www
```

### About the sudo password

- `--ask-become-pass` asks once and is checked **once per host** before anything runs. A wrong password
  stops that host immediately: CachyOS locks the account after a few failed sudo attempts (`pam_faillock`),
  so do not retry blindly; if you get locked, wait (usually 10 minutes) or run `faillock --reset` as root.
- The password never appears on a command line and is never written to the server.
- For scripts you can set `NXGANS_BECOME_PASS` instead of the prompt (keep it out of shell history).

## 4. Change things and see nxgans react

| Try this | Expected `plan` |
|---|---|
| Change `title` in `state.yaml` | update content of `index.html` |
| Change `owner_name` in `inventory.yaml` (host var) | update content of `index.html` |
| Change `location` in the `home` group | update content of `index.html` |
| `nxgans secrets edit demo.secrets.yaml.age` and change the token | update content of `app.env` |
| `ssh -t sshhouse sudo chmod 666 /srv/nxgans-demo/app.env` | `mode 666 -> 0640` only |
| `ssh sshhouse docker stop nxgans-demo-web` | start container |
| Change the image to `busybox:1.37` | recreate container |

Use `--group home` to run on every host of a group, or `--host sshhouse` for one host.

## 5. Clean up

Set `state: absent` on the container and the group in `state.yaml`, run `apply`, then remove the files:

```sh
ssh -t sshhouse sudo rm -r /srv/nxgans-demo
```

## 6. How to configure your own things next

- **Inventory** (`inventory.yaml`): hosts, `defaults`, `groups` and `vars`. Precedence: defaults < groups < host.
- **State** (`state.yaml`): `packages`, `groups`, `users`, `files`, `templates`, `sudoers`, `containers`, `compose`.
  See the main [README](../README.md) for every field.
- **Templates**: Go templates with `{{ .Vars.x }}`, `{{ .Host.Vars.x }}`, `{{ .Host.Groups }}`, `{{ has ... }}`
  and `{{ secret "key" }}`.
- **Secrets**: plain local files (mode 0600) and/or age-encrypted files, layered with repeated `--secrets`.

## Known limits on this server

| Limit | Workaround |
|---|---|
| No `ProxyCommand` support | local `cloudflared access tcp` tunnel (step 1.2) |
| No pacman support in `packages` | install packages by hand for now |
| No directory creation | `sudo mkdir -p` once (step 1.4) |
| Login with SSH key only | `ssh-copy-id` (step 1.1) |
| `ssh-copy-id` or `sudo` cannot ask for a password from an agent or a non-interactive shell | run them in a normal terminal |
