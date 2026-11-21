# Cloudflare Access (cloudflared)

Your case when the server's SSH port is not exposed to the internet and is published through a
**Cloudflare Tunnel** protected by **Cloudflare Access**. With plain `ssh` you have this in `~/.ssh/config`:

```
Host myserver
    HostName ssh.example.com
    User admin
    ProxyCommand cloudflared access ssh --hostname %h
```

nxgans does not read `~/.ssh/config`, but it supports the same `ProxyCommand`: you copy the line into the
inventory as `proxy_command`, and nxgans runs `cloudflared` itself for each connection. No manual tunnel,
no port to keep open.

## How it works

```mermaid
flowchart LR
  N[nxgans] -- stdin/stdout --> C[cloudflared access ssh<br/>on your machine]
  C -- HTTPS + Access token --> E[Cloudflare edge]
  E -- Tunnel --> T[cloudflared on the server]
  T --> S[sshd :22]
```

1. nxgans starts `sh -c 'cloudflared access ssh --hostname ssh.example.com'` **on your machine**.
2. `cloudflared` authenticates to Cloudflare Access with your stored token (or a service token) and opens a
   stream to the server through the tunnel.
3. nxgans speaks SSH over that stream: key login, host key check and sudo work exactly as on a direct
   connection.
4. When the connection ends, nxgans stops `cloudflared` and all its children.

## What you need

| Where | What |
|-------|------|
| Server | A Cloudflare Tunnel with an SSH route (for example ingress `hostname: ssh.example.com`, `service: ssh://localhost:22`) and an Access application for that hostname. This is set up once in Cloudflare; see the [Cloudflare docs](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/use-cases/ssh/). |
| Your machine | `cloudflared` installed and in your `PATH` (or use its absolute path in `proxy_command`). |
| Your machine | A valid Cloudflare Access login (browser) **or** a service token (automation). |
| Your machine | Your SSH key installed on the server, and the server's host key in `known_hosts`. |

Check that plain `ssh` already works through Cloudflare before involving nxgans:

```sh
cloudflared --version
ssh -o BatchMode=yes myserver echo ok      # must print: ok
```

## 1. Log in to Cloudflare Access first

`cloudflared` needs an Access token. The first time, it opens a browser (or prints a URL) so you log in
with your identity provider, and it stores the token under `~/.cloudflared/` for the session duration set by
your Access administrator.

**Do this before running nxgans**, with either command:

```sh
cloudflared access login https://ssh.example.com
# or simply
ssh myserver true
```

> ⚠️ Why first: nxgans captures what `cloudflared` prints instead of showing it, and gives the SSH handshake
> 10 seconds. If the token is missing or expired, `cloudflared` waits for a browser login that you never see,
> and nxgans fails with `ssh handshake ssh.example.com:22 via proxy_command: timed out after 10s (proxy_command said: ...)`.
> The text in brackets is `cloudflared`'s own message (usually the login URL). Log in, then run nxgans again.

When the token expires (session duration), the same error comes back: log in again.

## 2. Install your SSH key

```sh
ssh-copy-id -i ~/.ssh/id_ed25519.pub myserver    # uses the ProxyCommand from ~/.ssh/config
ssh -o BatchMode=yes myserver echo ok
```

## 3. Trust the host key (this differs from a direct server)

`ssh-keyscan` connects straight to the address and cannot go through `cloudflared`, so it fails or times
out. Use a first plain `ssh` instead, which goes through the `ProxyCommand`:

1. Get the real fingerprint **through another channel** (the server's console, or another computer that
   already connects and that you trust):

   ```sh
   # on the server
   ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
   ```

2. Connect once with plain `ssh`. It shows the fingerprint and asks before saving it:

   ```sh
   ssh myserver true
   ```

   ```
   ED25519 key fingerprint is SHA256:12fs...WCik.
   Are you sure you want to continue connecting (yes/no/[fingerprint])?
   ```

   Answer `yes` **only if** it matches step 1.

3. Check the entry nxgans will use. `ssh` saves it under the `HostName` (`ssh.example.com`), which is the
   inventory `address`:

   ```sh
   ssh-keygen -lF ssh.example.com
   ```

## 4. Inventory

```yaml
defaults:
  user: admin
  key: ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
  become: true

hosts:
  - name: myserver
    address: ssh.example.com        # the Cloudflare hostname = HostName in ~/.ssh/config
    port: 22                        # the port of the known_hosts entry (22 unless you changed it)
    proxy_command: cloudflared access ssh --hostname %h
```

- `%h` becomes `address`, `%p` the `port`, `%r` the `user`, `%%` a literal `%`.
- `address` is **not** a tunnel endpoint like `127.0.0.1`: it is the Cloudflare hostname, used both by
  `cloudflared` (`%h`) and for the `known_hosts` lookup.
- `cloudflared` not in the `PATH` nxgans sees? Use its absolute path:
  `proxy_command: /usr/local/bin/cloudflared access ssh --hostname %h`.

## 5. Test

```sh
nxgans plan -i inventory.yaml -s state.yaml --ask-become-pass -v
```

The first line must be `== myserver (ssh.example.com)`: proxy, Access token, key, host key and sudo all
work.

The complete, real example of this case is [`examples/demo-server/`](../../examples/demo-server/), walked
through in [Try it on your server](../try-on-your-server.md).

## Several servers behind Cloudflare

Put the route in `defaults` once:

```yaml
defaults:
  user: admin
  become: true
  proxy_command: cloudflared access ssh --hostname %h

hosts:
  - {name: home1, address: home1.example.com}
  - {name: home2, address: home2.example.com}
  - {name: vps1,  address: 203.0.113.10, proxy_command: none}   # this one is direct
  - {name: db1,   address: 10.0.1.7, jump: ops@bastion.example.com}  # its own route replaces the default
```

Each host needs its own `known_hosts` entry under its own `address` (step 3 for each).

## Automation and CI: service tokens

A browser login is impossible in CI. Cloudflare Access **service tokens** authenticate without a browser:

1. In Cloudflare Zero Trust, create a service token (Client ID + Client Secret) and add a **Service Auth**
   policy with that token to the SSH application.
2. Give the token to `cloudflared` through its environment variables. nxgans passes its environment to the
   `proxy_command` (except `NXGANS_SSH_PASS` and `NXGANS_BECOME_PASS`), so:

   ```sh
   export TUNNEL_SERVICE_TOKEN_ID=xxxxxxxx.access
   export TUNNEL_SERVICE_TOKEN_SECRET=yyyyyyyy     # from your CI secret store
   nxgans apply -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age
   ```

   The inventory keeps the same `proxy_command: cloudflared access ssh --hostname %h`.

> Do not write `--service-token-secret <secret>` into `proxy_command`: the inventory is committed to git,
> and a command-line argument is visible to every local user through `ps`. Use the environment variables.

The SSH key, `known_hosts` and sudo password still have to be available in CI (for example the key from a
CI secret written to a `0600` file, and `NXGANS_BECOME_PASS`).

## Alternative: a manual tunnel

Before `proxy_command` existed, the workaround was a local TCP tunnel. It still works but is more fragile
(the tunnel must stay open, and the host key is stored under `127.0.0.1`):

```sh
cloudflared access tcp --hostname ssh.example.com --url 127.0.0.1:2222   # keep it running
ssh-keyscan -p 2222 127.0.0.1 >> ~/.ssh/known_hosts                      # check the fingerprint!
```

```yaml
hosts:
  - {name: myserver, address: 127.0.0.1, port: 2222}
```

Prefer `proxy_command`.

## Other proxy commands

`proxy_command` is not specific to Cloudflare: any command that connects its stdin/stdout to the server's
SSH port works, exactly like OpenSSH's `ProxyCommand`.

```yaml
proxy_command: nc -X 5 -x socks.example.com:1080 %h %p    # through a SOCKS proxy
proxy_command: socat - TCP:%h:%p                          # plain relay
```

Rules:

- It runs **on your machine** with `/bin/sh -c`, with your environment minus the nxgans passwords.
- Tokens: `%h` (address), `%p` (port), `%r` (user), `%%` (`%`). Any other `%x` is an error
  (`unknown token`), and so is a trailing `%`.
- Like OpenSSH (CVE-2023-51385), an `address` or `user` containing shell characters is refused when `%h` or
  `%r` would put it in the command (`refusing to expand %h ...: unsafe characters`).
- The whole command, children included, is stopped when the connection ends.
- The first 4 KB it prints on stderr are added to connection errors as `(proxy_command said: ...)`.

## Errors

| You see | Cause | Fix |
|---------|-------|-----|
| `... via proxy_command: timed out after 10s (proxy_command said: ...)`, often with a login URL in the brackets | no valid Access token; `cloudflared` is waiting for a browser login | `cloudflared access login https://<address>` or `ssh myserver true`, then retry |
| `... (proxy_command said: sh: 1: cloudflared: not found)` | `cloudflared` is not in the `PATH` | install it or use its absolute path |
| `... (proxy_command said: ...)` with an Access or websocket error | the hostname has no SSH route, or your Access policy denies you | check the hostname and your Access policy |
| `ssh handshake ...: knownhosts: key is unknown` (or a key mismatch) / `load known_hosts ...` | the host key is not saved under `address` | step 3 |
| `ssh-keyscan` times out | expected behind Cloudflare | step 3 (first `ssh`) |
| `ssh myserver` works, nxgans does not connect | the inventory has no `proxy_command` | step 4 |
| `refusing to expand %h to "...": unsafe characters` | the `address` has shell characters | use a plain hostname |
| works locally, fails in CI | no browser login in CI | [service tokens](#automation-and-ci-service-tokens) |

Next: [sudo and privileges](sudo.md).
