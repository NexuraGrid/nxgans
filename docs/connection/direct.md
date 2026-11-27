# Direct SSH (no proxy)

Your case when `ssh user@server` reaches the server with no `ProxyCommand` or `ProxyJump`: a VPS with a
public IP, a machine on your LAN, a VPN where the server address is routable.

## 1. Key login

```sh
ls ~/.ssh/id_ed25519.pub || ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519   # with a passphrase: ssh-add it
ssh-copy-id -i ~/.ssh/id_ed25519.pub admin@server.example.com           # asks the server password once
ssh -o BatchMode=yes admin@server.example.com echo ok                     # must print: ok
```

Run `ssh-copy-id` yourself in a normal terminal: a script or AI agent has nobody to type the password
(`ssh_askpass: exec(...): No such file or directory`). Cannot run it at all? Use
[password login](password-login.md) once to install the key with nxgans itself.

## 2. Trust the host key

Get the real fingerprints **through another channel** (the server console, the provider's web console, or
another machine you already trust):

```sh
# on the server
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
```

Then save the key with the **same address and port the inventory will use**, and compare:

```sh
ssh-keyscan -p 22 server.example.com >> ~/.ssh/known_hosts
ssh-keygen -lF server.example.com      # must match the fingerprint from the console
```

Port other than 22: `known_hosts` stores `[server.example.com]:2222`, so check with
`ssh-keygen -lF '[server.example.com]:2222'`.

| Result | Means |
|--------|-------|
| fingerprints match | ✅ go on |
| they differ | ⛔ stop: `ssh-keygen -R server.example.com` and find out why |
| `-lF` prints nothing | you saved another name (an alias or the IP); use the inventory `address` |

## 3. Inventory

```yaml
defaults:
  user: admin
  key: ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
  become: true            # see sudo.md

hosts:
  - name: vps1
    address: server.example.com   # exactly the name saved in known_hosts
    port: 22
```

Using an IP and a name for the same server? Pick one and use it everywhere: `known_hosts` entries are per
name.

## 4. Test

```sh
nxgans plan -i inventory.yaml -s state.yaml -v      # add --ask-become-pass if sudo asks for a password
```

The first line must be `== vps1 (server.example.com)`.

## Errors

| You see | Fix |
|---------|-----|
| `Permission denied (publickey,password)` / `unable to authenticate` | the key is not installed: step 1, or `--ask-ssh-pass` |
| `parse ssh key ...: passphrase protected` | `ssh-add` the key (nxgans uses the agent when `SSH_AUTH_SOCK` is set), or use a key without passphrase |
| `load known_hosts ...` or a host key mismatch | step 2 with the inventory `address` and `port` |
| `dial tcp ...: i/o timeout` / `connection refused` | firewall, wrong port, or the server needs a proxy (check `~/.ssh/config`) |
| `ssh handshake ...: timed out after 10s` | the port answers but SSH does not complete; check `sshd` and the network |

Next: [sudo and privileges](sudo.md).
