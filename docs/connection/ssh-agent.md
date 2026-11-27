# Keys with a passphrase: ssh-agent

Protect your SSH key with a passphrase, unlock it once per session with `ssh-agent`, and nxgans uses it from
there. A stolen laptop or a copied `~/.ssh` folder then gives nobody access to your servers. Works direct,
through [Cloudflare](cloudflared.md) and through a [bastion](bastion.md). Needs nxgans v1.5.0 or later
(`nxgans -V`).

## Quick path

```sh
# 1. Unlock your key in an agent (once per terminal session)
eval "$(ssh-agent -s)"           # bash / zsh      (fish: eval (ssh-agent -c))
ssh-add ~/.ssh/id_ed25519        # asks for the passphrase once

# 2. Check that the agent holds it
ssh-add -l                       # 256 SHA256:... you@laptop (ED25519)

# 3. Run nxgans as usual: nothing to add to the inventory
nxgans plan -i inventory.yaml -s state.yaml
```

That is all. When the `SSH_AUTH_SOCK` variable is set (step 1 sets it), nxgans asks the agent to sign the
login; the key itself never leaves the agent and is never read from disk.

## Do I need it?

| Your situation | Use the agent? |
|----------------|----------------|
| Your key has **no** passphrase and lives at the inventory `key` (default `~/.ssh/id_ed25519`) | Not needed: it works as it always did |
| Your key **has** a passphrase | **Yes**: nxgans cannot read it from the file, only through the agent |
| You use several keys (one per client, per project...) | Yes: load them all, no `key:` per host needed |
| Your key lives in a password manager that offers an SSH agent | Yes, see [password managers](#keys-in-a-password-manager) |
| `plan` runs in CI or a scheduled job | Yes: load the key from a secret, never write it to a file. See [CI](#in-ci-github-actions) |

## Step by step: from a key without passphrase to a protected one

### 1. Give your key a passphrase

If you already have a key, add a passphrase to it (the key stays the same, the server needs no change):

```sh
ssh-keygen -p -f ~/.ssh/id_ed25519
# Enter old passphrase:      (Enter if it had none)
# Enter new passphrase:      ********
# Enter same passphrase:     ********
```

No key yet? Create one with a passphrase and install it on the server:

```sh
ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519      # type a passphrase when asked
ssh-copy-id -i ~/.ssh/id_ed25519.pub admin@server.example.com
```

From now on, without an agent, nxgans stops with:

```
  ! connection failed: parse ssh key /home/you/.ssh/id_ed25519: ssh: this private key is passphrase protected
```

### 2. Start an agent (or use the one you already have)

Many desktops already run one for you. Check first:

```sh
echo $SSH_AUTH_SOCK
```

| You see | Meaning | Do |
|---------|---------|----|
| a path, like `/run/user/1000/keyring/ssh` or `/tmp/ssh-XXXX/agent.123` | an agent is running | go to step 3 |
| nothing | no agent in this terminal | start one (below) |

```sh
eval "$(ssh-agent -s)"     # bash, zsh, sh
eval (ssh-agent -c)        # fish
```

An agent started this way lives as long as that terminal session. Open a new terminal, start a new one (or
let your desktop's agent do it).

### 3. Load the key

```sh
ssh-add ~/.ssh/id_ed25519          # asks for the passphrase
ssh-add -t 8h ~/.ssh/id_ed25519    # or: forget it after 8 hours
```

On macOS, `ssh-add --apple-use-keychain ~/.ssh/id_ed25519` keeps the passphrase in the Keychain so you are
not asked again after a reboot.

### 4. Check, then run nxgans

```sh
ssh-add -l                                             # lists the key
ssh -o BatchMode=yes admin@server.example.com echo ok   # ok: the agent works for plain ssh
nxgans plan -i inventory.yaml -s state.yaml            # same login, through nxgans
```

`BatchMode=yes` makes `ssh` fail instead of asking for anything, the way nxgans behaves: if it prints `ok`,
nxgans logs in too.

## Which key is tried, in which order

For every host (and its `jump` host), nxgans offers:

1. the inventory `key` file, when it can be read without a passphrase;
2. then every key of the agent (the copy of the `key` file in the agent is skipped: it was already offered);
3. then the SSH password, only with `--ask-ssh-pass` or `NXGANS_SSH_PASS` ([password login](password-login.md)).

The first one the server accepts wins. Your agent is **never forwarded** to the server: nothing on the server
can use your keys to reach other machines.

## Examples

### One key per client

```sh
ssh-add ~/.ssh/client_acme
ssh-add ~/.ssh/client_globex
nxgans apply -i acme/inventory.yaml   -s acme/state.yaml
nxgans apply -i globex/inventory.yaml -s globex/state.yaml
```

No `key:` is needed in either inventory: each server accepts its own key from the agent.

### Many keys in the agent

Servers count every rejected key. OpenSSH's default (`MaxAuthTries 6`) closes the connection after six, and
fail2ban may ban you. The agent offers its keys in the order they were added, so with many keys loaded:

| The right key... | Do |
|------------------|----|
| has no passphrase | set it as `key:` on the host: the file is offered before the agent |
| has a passphrase | load only the keys this run needs: `ssh-add -D` (forget all), then `ssh-add` that key |

```yaml
# inventory.yaml: a key without passphrase, offered first
hosts:
  - name: web1
    address: web1.example.com
    key: ~/.ssh/client_acme
```

```sh
# keys with a passphrase: keep only the one this run needs
ssh-add -D
ssh-add ~/.ssh/client_acme
nxgans apply -i acme/inventory.yaml -s acme/state.yaml
```

### Many hosts at once

The agent works with [`--parallel`](../cli.md): each host opens its own connection to it.

```sh
nxgans apply -i inventory.yaml -s state.yaml --parallel 10
```

### Through a bastion

Nothing changes: the agent's keys log in to the `jump` host and to the target behind it.

```yaml
hosts:
  - name: db1
    address: 10.0.5.20
    jump: ops@bastion.example.com
```

### Keys in a password manager

Password managers such as 1Password or Bitwarden can act as the SSH agent: the key stays in the vault and
each use is approved there. Turn on their SSH agent, then point `SSH_AUTH_SOCK` at the socket they document,
for example:

```sh
export SSH_AUTH_SOCK=~/.1password/agent.sock
ssh-add -l           # lists the keys of the vault
nxgans plan -i inventory.yaml -s state.yaml
```

nxgans speaks the standard agent protocol; only OpenSSH's `ssh-agent` is tested.

### In CI (GitHub Actions)

A nightly job that warns when a server drifted from the state. The private key lives in a repository secret
(`NXGANS_SSH_KEY`) and goes straight into the agent; it is never written to a file.

```yaml
# .github/workflows/drift.yml
name: drift
on:
  schedule:
    - cron: "0 6 * * *"
  workflow_dispatch:

jobs:
  plan:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7

      - name: Install nxgans
        run: |
          curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh
          echo "$HOME/.local/bin" >> "$GITHUB_PATH"

      - name: Load the key into an agent
        env:
          SSH_KEY: ${{ secrets.NXGANS_SSH_KEY }}
        run: |
          eval "$(ssh-agent -s)"
          printf '%s\n' "$SSH_KEY" | ssh-add -
          echo "SSH_AUTH_SOCK=$SSH_AUTH_SOCK" >> "$GITHUB_ENV"

      - name: Plan
        run: nxgans plan -i deploy/inventory.yaml -s deploy/state.yaml --detailed-exitcode
```

- `--detailed-exitcode` exits `0` when every server matches the state, `2` when something drifted (the job
  fails, so GitHub notifies you) and `1` on any error ([exit codes](../cli.md#plan---detailed-exitcode)).
- The `known_hosts` file of the inventory must be in the repository: host keys are always verified.
- Use a key made for CI, installed only on the servers it must reach.

## Troubleshooting

| You see | Why | Fix |
|---------|-----|-----|
| `parse ssh key ...: passphrase protected` | the key has a passphrase and no agent holds it | `ssh-add` the key; check `echo $SSH_AUTH_SOCK` is set in **this** terminal |
| `unable to authenticate ...; parse ssh key ...: passphrase protected (no key of ssh-agent was accepted)` | the agent holds keys, but not one this server accepts | `ssh-add` the right key; `ssh-add -l` lists what is loaded |
| `unable to authenticate ...; read ssh key: open ...: no such file or directory (no key of ssh-agent was accepted)` | no key file, and no agent key is accepted | `ssh-add` the right key, or fix `key` in the inventory |
| `Too many authentication failures` | the agent offered too many keys | load fewer keys (`ssh-add -D`, then the one you need), or set a key without passphrase as `key:` ([many keys](#many-keys-in-the-agent)) |
| `ssh-add -l` says `Could not open a connection to your authentication agent` | no agent in this terminal | `eval "$(ssh-agent -s)"` (fish: `eval (ssh-agent -c)`) |
| works in your terminal, not with `sudo nxgans ...` | `sudo` drops `SSH_AUTH_SOCK` | run nxgans without `sudo` (it never needs it locally; `become` handles sudo on the server) |
| `warning: ssh key ... cannot be used (...); hosts using it log in with the keys of ssh-agent (SSH_AUTH_SOCK), then the SSH password` | with `--ask-ssh-pass`, the `key` file has a passphrase | expected: the agent and then the password are used |

An agent that cannot be reached, or that holds no keys, is ignored: nxgans then behaves as without one.

## Checklist

- [ ] `ssh-add -l` lists your key in the terminal where you run nxgans
- [ ] `ssh -o BatchMode=yes <user>@<server> echo ok` prints `ok`
- [ ] with many keys loaded, only the needed ones are in the agent (or the right one, without passphrase, is `key:`)
- [ ] in CI, the key comes from a secret into `ssh-add -`, never into a file
