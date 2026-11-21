# Password login (bootstrap)

Keys are the normal way nxgans logs in. A password is a **bootstrap**: for a brand-new server where your key
is not installed yet, or when you cannot run `ssh-copy-id`. Works the same direct, through
[Cloudflare](cloudflared.md) or through a [bastion](bastion.md).

## Use it

```sh
nxgans plan -i inventory.yaml -s state.yaml --ask-ssh-pass          # asks once: SSH password
NXGANS_SSH_PASS='...' nxgans plan -i inventory.yaml -s state.yaml   # scripts (keep it out of history)
```

- It is asked **once** and used for every selected host (and for a `jump` host).
- The key is still **tried first**; the password is offered after it, through `password` and
  `keyboard-interactive` authentication. So the flag keeps working after the key is installed.
- When the key file is missing, only the password is used. When it exists but cannot be used (unreadable,
  passphrase-protected or not a private key) you see
  `warning: ssh key <file> cannot be used (<reason>); hosts using it log in with the SSH password`.

## Sent once per host

If the server rejects the password, nxgans stops for that host instead of retrying it through the other
method: `the SSH password was rejected (it is sent only once per host, so a wrong one counts as a single failure)`.
A typo costs one attempt against `MaxAuthTries` and fail2ban, not two.

## Safety

- The password never appears on a command line, in the output or in files.
- Host keys are still verified: the password is never sent to an unknown server.
- `NXGANS_SSH_PASS` is not passed to a `proxy_command`.

## Recommended: install your key with nxgans, then drop the password

A tiny state for the first run. Assume the server user is `admin` and its home `/home/admin`:

```yaml
# bootstrap.state.yaml
files:
  - path: /home/admin/.ssh
    state: directory
    mode: "0700"
templates:
  - path: /home/admin/.ssh/authorized_keys
    src: templates/authorized_keys.tmpl
    mode: "0600"
```

```
# templates/authorized_keys.tmpl  (paste your ~/.ssh/id_ed25519.pub)
ssh-ed25519 AAAA... you@laptop
```

```sh
nxgans apply -i inventory.yaml -s bootstrap.state.yaml --host new1 --ask-ssh-pass --ask-become-pass
ssh -o BatchMode=yes new1 echo ok      # the key works now
```

Below a user's own folder (`/home/admin`) nxgans writes as that user, so the files belong to `admin`
([files](../state/files.md#paths-below-a-users-folder)). The template replaces the whole file: list every
key that must keep access.

Then remove `--ask-ssh-pass` from your commands.
