# Troubleshooting

Find the message you see. Each area links to the page that explains it in depth. Real problems from a first
setup, with the full story, are in the [setup guide](setup-guide.md#real-problems-from-a-first-setup).

First, two quick facts:

- If the output has `== <host> (<address>)`, **the connection works** (proxy, key, host key, sudo). The
  problem is in a resource.
- `plan` changes nothing: run it as often as you want while fixing things.

## Start here: `validate` and `doctor`

`nxgans validate -i inventory.yaml -s state.yaml` finds mistakes in the files without connecting.
`nxgans doctor -i inventory.yaml` tries every host and prints a fix for what fails ([quickstart](quickstart.md)).

## Command line

| You see | Cause | Fix |
|---------|-------|-----|
| `flag provided but not defined: -i inventory.yaml ...` | arguments passed as one word (`$ARGS` in zsh/fish) | write them out in full |
| `host "x" not found in inventory` | typo in `--host` | use a `name` from the inventory |
| `no host in group "x"` | no inventory host lists that group | check `groups:` of the hosts |
| `--host and --group cannot be combined` | both flags given | keep one |
| the usage is printed, exit `2` | missing `-i` or `-s` | fix the arguments |
| `unexpected argument "web1"` | `validate` and `doctor` take hosts with a flag | `--host web1` |

## SSH connection (all cases)

| You see | Cause | Fix |
|---------|-------|-----|
| `ssh` works but nxgans does not connect | nxgans does not read `~/.ssh/config` | copy `User`, `Port`, `ProxyCommand`/`ProxyJump` into the inventory ([connection](connection/README.md)) |
| `Permission denied (publickey,password)` / `unable to authenticate` | the key is not on the server | `ssh-copy-id`, or `--ask-ssh-pass` for now |
| `ssh_askpass: exec(...): No such file or directory` | a command needed a password but had no terminal | run it yourself in a normal terminal |
| `parse ssh key ...: passphrase protected` | the key has a passphrase and no ssh-agent holds it | `ssh-add` the key (with `SSH_AUTH_SOCK` set), or use a key without passphrase |
| `warning: ssh key <file> cannot be used (...)` | the key is unusable; the password is used | fix the key file |
| `the SSH password was rejected (...)` | wrong `--ask-ssh-pass` password | check it; it was tried once |
| `load known_hosts ...` | the file is missing or unreadable | create it / fix `known_hosts` in the inventory |
| `knownhosts: key is unknown` / key mismatch | no entry for `address`/`port`, or the server key changed | save the key under the inventory `address`; on a mismatch, stop and find out why |
| `dial ...: i/o timeout` / `connection refused` | network, firewall, port, or a proxy is needed | check `~/.ssh/config` and the port |
| `ssh handshake ...: timed out after 10s` | the port answers but SSH does not complete | check `sshd`; behind Cloudflare see below |
| `run command: connection lost: the host did not answer for 45s` | the network (or the proxy) died during the run: nxgans sends a keepalive every 15 s and gives up after 3 without an answer | run it again once the host is reachable; a [detached job](cli.md#apply---detach) keeps running on the host |
| `fish: Missing end to balance this for loop` | bash syntax sent to a fish login shell by **your** `ssh` command | one command per line, or `ssh host sh -s <<'EOF'`; nxgans itself is not affected |

## Cloudflare Access (`proxy_command: cloudflared ...`)

Full page: [connection/cloudflared.md](connection/cloudflared.md#errors).

| You see | Cause | Fix |
|---------|-------|-----|
| `... via proxy_command: timed out after 10s (proxy_command said: ...)` | no valid Access token; cloudflared waits for a browser login you cannot see | `cloudflared access login https://<address>` or `ssh myserver true`, then retry |
| `(proxy_command said: sh: 1: cloudflared: not found)` | not installed or not in `PATH` | install it, or use the absolute path |
| `ssh-keyscan` hangs or fails | it cannot go through Cloudflare | save the host key with a first `ssh myserver true` |
| works on your laptop, fails in CI | no browser in CI | service token via `TUNNEL_SERVICE_TOKEN_ID` / `TUNNEL_SERVICE_TOKEN_SECRET` |
| `refusing to expand %h to "...": unsafe characters` | shell characters in `address` | use a plain hostname |
| `proxy_command: unknown token %x` | only `%h`, `%p`, `%r`, `%%` exist | fix the command |

## Bastion (`jump`)

Full page: [connection/bastion.md](connection/bastion.md#errors).

| You see | Fix |
|---------|-----|
| `invalid jump "..." (want [user@]host[:port])` | fix the format |
| `dial jump host ...` | the bastion is unreachable |
| `ssh handshake with jump host ...` | the bastion's host key or your key on the bastion |
| `dial <addr> through jump host ...` | the bastion cannot reach the server, or `AllowTcpForwarding no` |
| `ssh handshake <addr> through jump host ...` | the server's host key (under `address`) or your key on it |

## sudo

Full page: [connection/sudo.md](connection/sudo.md).

| You see | Fix |
|---------|-----|
| `sudo needs a password on this host (run with --ask-become-pass)` | add `--ask-become-pass` |
| `the sudo password was rejected` | stop and check it: 3 failures can lock the account (`faillock --reset`) |
| `the password cannot contain a line break` | a password with a newline cannot be passed |
| `become is not supported on windows hosts` | `become: false`, connect as an administrator |

## Inventory and state files

| You see | Fix |
|---------|-----|
| `field x not found in type ...` | unknown field (typo): check the [inventory](inventory.md) / [state](state/README.md) reference |
| `group "x" is not defined (add it under groups:)` | define the inventory group |
| `container_runtime must be docker, podman or nerdctl` | containerd → `nerdctl` |
| duplicate entry errors | one entry per package, user, group, path, rule, container, stack |
| `x is not supported on windows hosts yet` | separate state file for Windows hosts |

## Templates, per-host values and secrets

| You see | Fix |
|---------|-----|
| `map has no entry for key "x"` | variable missing in `vars` or the inventory (the error names the host) |
| `secret not found: "a.b"` | the dotted key is not in any `--secrets` file |
| `template uses secrets but no secrets file was given (use --secrets)` | add `--secrets` |
| `secrets are only allowed in env values` | move `{{ secret }}` to `env` or to a template |
| a `{{` meant literally is rendered | write `{{"{{"}}` |
| `cannot decrypt with the given age key` | you are not a recipient: ask for a `rekey` |
| `... is age-encrypted but no age key was given` | `--age-key`, `NXGANS_AGE_KEY_FILE` or `~/.config/nxgans/age.key` |
| `secrets file ... is accessible by other users` | `chmod 600`, or encrypt it |

## Resources

| You see | Area | Fix |
|---------|------|-----|
| `no supported package manager found on host (...)` | [packages](state/packages.md) | leave `packages` out for that host |
| `not found in the apt package lists` (or dnf, pacman...) | packages | fix the name |
| `no winget source has this package ID` | [Windows](windows.md#packages-winget) | `winget search` for the right ID |
| `flatpak remote "x" is not configured on the host` | packages | add the remote, or use flathub |
| `refusing: parent directory ... is writable by ...` | [files](state/files.md#safety-rules) | `chown root:root` + `chmod 755` the directory (for repos: root or the repo owner) |
| directory missing for a template | [templates](state/templates.md) | `files` entry with `state: directory` |
| `modified on the host: <files>` | [repos](state/repos.md) | commit, stash or discard the edits on the server |
| git `Permission denied (publickey)` | repos | deploy key not added, or `https` url for a private repo |
| `set exactly one of user or group` | [sudoers](state/sudoers.md) | one of them |
| `command "x" must be an absolute path on a single line` | sudoers | absolute path |
| `docker: not found` (or podman, nerdctl) | [containers](state/containers.md) | install the runtime or fix `container_runtime` |
| `failed to connect to the docker API at unix:///run/podman/podman.sock` | containers | `systemctl enable --now podman.socket` |
| `compose provider docker-compose not found on the host` (or `podman-compose`) | [compose provider](state/containers.md#compose-provider-podman) | install it, or change `compose_provider` in the inventory |
| `docker-compose cannot reach the Podman API` | compose provider | `systemctl enable --now podman.socket` |
| `docker-compose cannot reach the Podman API of ana` | [rootless Podman](state/containers.md#rootless-podman) | `systemctl --user -M ana@ enable --now podman.socket` |
| `rootless Podman of ana needs /run/user/1000, which exists only while ana is logged in` | rootless Podman | `loginctl enable-linger ana` (or log in as ana) |
| `podman_user ana does not exist on the host` | rootless Podman | create the user (the `users` section) or fix `podman_user` |
| `podman compose found no compose provider` | compose provider | install `docker-compose` or `podman-compose` |
| `compose_provider only applies to container_runtime: podman` | [inventory](inventory.md) | remove it from that host, or set `container_runtime: podman` |
| `mkdir: cannot create directory '/opt/nxgans': Permission denied` (or `/etc/nxgans`), `runuser: may not be used by non-root users` | containers, repos | nxgans needs root, also with `podman_user`: connect as `root` or set `become: true` |
| `compose up failed; its output is hidden because nerdctl prints env values` | containers | run `nerdctl compose ... up -d` on the host |
| a container is "started" on every plan | containers | it is crash-looping: check its logs |

## Service mode (`apply --detach`)

How jobs work: [service mode](service-mode.md).

| Message | Cause | Fix |
|---------|-------|-----|
| `service mode needs linger for deploy on web1: ask an administrator to run "loginctl enable-linger deploy"` | a rootless job would die about 10 s after your last session | run that command as an administrator, or use `become: true` |
| `service mode is not supported on web1: no systemd` | Alpine/OpenRC, BusyBox, a container | use plain `apply` on that host |
| `service mode is not supported on web1: no flock (util-linux)` | the job lock needs `flock` | install util-linux |
| `service mode is not supported on web1: /run/... is not in RAM (tmpfs), where the job key must be` | the key would be written to disk | mount `/run` (or `/run/user/<uid>`) as tmpfs, as systemd does by default |
| `service mode on win1 needs an administrator: <user> is not one (or its session is not elevated)` | Windows jobs run as SYSTEM | log in as an administrator ([Windows](windows.md#service-mode-apply---detach)) |
| `C:\ProgramData\nxgans is not safe for jobs that run as SYSTEM: ...` | another owner or wider permissions on the folder | an administrator checks it and deletes it; the next launch creates it again |
| `web1: not launched: no nxgans <version> binary for linux/arm64: pass --runner-binary` | no binary of your version for that platform | build one (`GOOS=linux GOARCH=arm64 go build ./cmd/nxgans`) and pass it with `--runner-binary` |
| `web1: job <id> is running (nxgans jobs status)` | one job per host | wait for it (`nxgans jobs wait`) or stop it (`nxgans jobs cancel`). A lock whose job is gone is taken over by itself |
| a job is `interrupted` | the host rebooted or lost power, or the runner was killed | launch again: `apply` is idempotent. An interrupted job fires no hooks |
| `warning: web1: hook not delivered: phone (ntfy): HTTP 500` | the sink failed 3 times | check the URL and the host's outbound HTTPS; the job's result does not change, and `nxgans jobs status` lists it |
| `the job did not stop within 60 seconds and was stopped by force: it could not clean up` | a Windows job did not end within 60 s of `jobs cancel` | it was stopped by force and reads as `interrupted`; the next launch deletes its task |
| `run command: connection lost: the host did not answer for 45s` | your network dropped while nxgans was connected | run it again; a launched job keeps running on the host, and `jobs wait` reconnects by itself |
| `nxgans jobs wait` stops with `the sudo password was rejected` | a wrong `--ask-become-pass` password | check it before trying again: three failures can lock the account (`pam_faillock`) |

## Still stuck

1. Run `plan -v` and read the exact commands of the failing change.
2. Run that command yourself on the server (`ssh myserver`), with `sudo` if `become` is on.
3. For connection problems, compare with `ssh -o BatchMode=yes -v myserver true`, which behaves like nxgans.
