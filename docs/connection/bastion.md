# Bastion (jump host)

Your case when the server is only reachable from another server (a bastion, jump host or gateway). With
plain `ssh` you use `ssh -J ops@bastion.example.com admin@10.0.1.7`, or in `~/.ssh/config`:

```
Host db1
    HostName 10.0.1.7
    User admin
    ProxyJump ops@bastion.example.com
```

In the inventory this becomes `jump`.

## How it works

```mermaid
flowchart LR
  N[nxgans] -- SSH --> B[bastion.example.com:22]
  B -- TCP forward --> S[10.0.1.7:22]
  N -. SSH inside the tunnel .-> S
```

nxgans opens an SSH connection to the bastion, asks it to forward a TCP stream to `address:port`, and runs
a second SSH session through that stream. The bastion never sees your commands or files, only encrypted
traffic, and nothing runs on it.

## Inventory

```yaml
defaults:
  user: admin
  key: ~/.ssh/id_ed25519
  known_hosts: ~/.ssh/known_hosts
  become: true

hosts:
  - name: db1
    address: 10.0.1.7               # as the bastion reaches it (private IP or internal DNS)
    port: 22
    jump: ops@bastion.example.com:22
```

`jump` format: `[user@]host[:port]`.

| Part | Default | Notes |
|------|---------|-------|
| `user@` | the host's `user` | letters, digits, `.`, `_`, `-` |
| `host` | | DNS name or IP; IPv6 in brackets: `[2001:db8::1]` |
| `:port` | `22` | 1-65535 |

For every host behind the same bastion, put it in `defaults`:

```yaml
defaults:
  jump: ops@bastion.example.com
hosts:
  - {name: db1, address: 10.0.1.7}
  - {name: db2, address: 10.0.1.8}
  - {name: bastion, address: bastion.example.com, user: ops, jump: none}   # the bastion itself, direct
```

## Requirements

| What | Why |
|------|-----|
| Your key is accepted **by the bastion and by the server** | the same inventory `key` is used for both |
| The bastion's host key is in `known_hosts` under its name (`bastion.example.com`, or `[bastion.example.com]:2222`) | it is verified like any server |
| The server's host key is in `known_hosts` under `address` (`10.0.1.7`) | verified through the tunnel |
| The bastion allows TCP forwarding (`AllowTcpForwarding yes`, the default) | the stream to the server is a forward |

With `--ask-ssh-pass`, the same password is offered to the bastion and to the server (a separate bastion
password is on the roadmap).

## Saving the host keys

```sh
ssh-keyscan bastion.example.com >> ~/.ssh/known_hosts   # the bastion is reachable directly
ssh db1 true                                            # the server: a first ssh through ProxyJump
ssh-keygen -lF bastion.example.com
ssh-keygen -lF 10.0.1.7
```

As always, compare each fingerprint with one obtained through another channel before answering `yes`.

## Test

```sh
nxgans plan -i inventory.yaml -s state.yaml --host db1 -v
```

## Errors

| You see | Cause | Fix |
|---------|-------|-----|
| `invalid jump "..." (want [user@]host[:port])` | wrong format | `ops@bastion.example.com:22` |
| `dial jump host ...` | the bastion is not reachable | check DNS, port and firewall to the bastion |
| `ssh handshake with jump host ...` | the bastion is not in `known_hosts`, or does not accept your key | save its host key; install your key on it |
| `dial 10.0.1.7:22 through jump host ...` | the bastion cannot reach the server, or forwarding is disabled | check from the bastion (`nc -vz 10.0.1.7 22`) and `AllowTcpForwarding` |
| `ssh handshake 10.0.1.7:22 through jump host ...` | the server's host key or your key on the server | save the server's host key under `address`; install your key |
| `set either proxy_command or jump, not both` | both set on one host | keep one |

Next: [sudo and privileges](sudo.md).
