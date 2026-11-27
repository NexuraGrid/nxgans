# Connecting to your servers

nxgans connects with its own SSH client. It does **not** read `~/.ssh/config`: everything it needs (user,
key, port, proxy, bastion) must be in the [inventory](../inventory.md). This is the most common reason why
`ssh myserver` works while nxgans cannot connect.

## Which case is yours?

Look at your server's entry in `~/.ssh/config`:

```sh
rg -A6 '^Host myserver' ~/.ssh/config     # or: grep -A6 '^Host myserver' ~/.ssh/config
```

| You see | Your case | Inventory | Page |
|---------|-----------|-----------|------|
| no `ProxyCommand` / `ProxyJump` | direct SSH | `address`, `port` | [direct.md](direct.md) |
| `ProxyCommand cloudflared access ssh --hostname %h` | Cloudflare Access | `proxy_command: cloudflared access ssh --hostname %h` | [cloudflared.md](cloudflared.md) |
| `ProxyJump ops@bastion.example.com` | bastion / jump host | `jump: ops@bastion.example.com` | [bastion.md](bastion.md) |
| any other `ProxyCommand` (`nc`, `socat`, a VPN helper...) | custom proxy | `proxy_command: <the same command>` | [cloudflared.md, "Other proxy commands"](cloudflared.md#other-proxy-commands) |

Whatever your case, two more questions:

| Question | If yes | Page |
|----------|--------|------|
| Is your SSH key **not** installed on the server yet? | use `--ask-ssh-pass` until it is | [password-login.md](password-login.md) |
| Does your key have a **passphrase**? | unlock it with `ssh-add`; nxgans uses the agent | [ssh-agent.md](ssh-agent.md) |
| Does `sudo` ask for a password? (`ssh myserver 'sudo -n true'` prints `a password is required`) | use `become: true` + `--ask-become-pass` | [sudo.md](sudo.md) |

## The four checks every connection needs

| # | Check | Command | Expected |
|---|-------|---------|----------|
| 1 | The key logs in without asking | `ssh -o BatchMode=yes myserver echo ok` | `ok` |
| 2 | The host key is in `known_hosts` under the inventory `address` | `ssh-keygen -lF <address>` (or `-lF '[<address>]:<port>'`) | a line with `SHA256:...` that matches the real server |
| 3 | sudo works the way the inventory says | `ssh myserver 'sudo -n true'` | nothing (no password) or `a password is required` |
| 4 | nxgans reaches the host | `nxgans plan -i inventory.yaml -s state.yaml` | `== myserver (<address>)` |

`BatchMode=yes` makes plain `ssh` fail instead of prompting, which is how nxgans behaves, so check 1
simulates nxgans.

## Authentication rules (all cases)

- **Keys only by default.** nxgans uses the inventory `key` (default `~/.ssh/id_ed25519`), then, when
  `SSH_AUTH_SOCK` is set, the keys of your ssh-agent, also for a `jump` host. A key with a passphrase works
  once it is loaded in the agent (`ssh-add ~/.ssh/id_ed25519`); read from the file alone it cannot be used
  ([ssh-agent.md](ssh-agent.md)).
- **Password as a bootstrap.** `--ask-ssh-pass` adds a password after the key ([password-login.md](password-login.md)).
- **Host keys are always verified** against `known_hosts`, looked up with the inventory `address` and `port`.
  There is no "accept new key" mode. nxgans asks the server for a key type found in `known_hosts`, so one key
  type per host is enough; `@cert-authority` lines keep the default list, so host certificates work.
- **Timeout:** each connection and SSH handshake has 10 seconds.

## Side by side

```yaml
hosts:
  # direct
  - name: vps1
    address: vps1.example.com

  # Cloudflare Access
  - name: home
    address: ssh.example.com
    proxy_command: cloudflared access ssh --hostname %h

  # bastion
  - name: db1
    address: 10.0.1.7
    jump: ops@bastion.example.com:22
```

| | Direct | Cloudflare Access | Bastion |
|---|---|---|---|
| What connects | nxgans → server | nxgans → local `cloudflared` → Cloudflare → server | nxgans → bastion → server |
| `address` | server name/IP | the Cloudflare hostname (`ssh.example.com`) | the server's name/IP **as seen from the bastion** |
| Save the host key with | `ssh-keyscan` | a first `ssh myserver true` | a first `ssh myserver true` |
| Extra local software | none | `cloudflared`, logged in | none |
| Extra credentials | none | a Cloudflare Access login (browser) or a service token | the bastion must accept your key |
