# Secrets

Passwords, tokens and deploy keys never go in the inventory or the state (those files are committed). They
go in **secrets files**, passed with `--secrets`, and are used through `{{ secret "key" }}` in templates and
in `env` values.

## Two kinds of secrets files

| Kind | File | Commit it? | Use for |
|------|------|------------|---------|
| Plain YAML | `*.secrets.yaml`, mode `0600` | **no** (ignored by `.gitignore`) | local overrides, quick tests |
| age-encrypted | `*.secrets.yaml.age` | **yes** | the real secrets of a team or CI |

Both have the same content format and can be layered:

```sh
nxgans apply ... --secrets base.secrets.yaml.age --secrets prod.secrets.yaml.age --secrets local.secrets.yaml
```

Later files win, key by key.

## Format

```yaml
# prod.secrets.yaml
db:
  host: db.internal
  password: "pa$word #1"
shop:
  db_password: s3cr3t
my_app:
  deploy_key: |
    -----BEGIN OPENSSH PRIVATE KEY-----
    ...
    -----END OPENSSH PRIVATE KEY-----
web1: {db: {password: "aaa"}}     # per-host secrets
```

- Nested keys are joined with dots: `{{ secret "db.password" }}`, `deploy_key: my_app.deploy_key`.
- Per-host keys: `{{ hostSecret "db.password" }}` reads `web1.db.password` on web1, and
  `{{ projectSecret "db.password" }}` reads `web1.<project>.db.password`, the project being the name of the
  state file ([details](templating.md#one-secret-per-server-hostsecret-and-projectsecret)).
- Values are kept **exactly as written** (`0123` stays `0123`, not `83`).
- The top level must be a map. Keys must be strings; values are strings or nested maps (lists are
  refused: `only strings and nested keys are supported`). The same key twice in one file is rejected.
- A plain secrets file readable by other users is refused (`secrets file ... is accessible by other users`):
  `chmod 600` it.

## Encrypted secrets with age

Encrypted files are compatible with the standard [`age`](https://age-encryption.org) CLI and are decrypted
**in memory only**.

### First time

```sh
nxgans secrets keygen > .age-recipients     # private key: ~/.config/nxgans/age.key (0600); public key printed
cat > prod.secrets.yaml <<'EOF'
db:
  password: "change-me"
EOF
chmod 600 prod.secrets.yaml
nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml
rm prod.secrets.yaml                         # only the .age file stays
git add .age-recipients prod.secrets.yaml.age
```

**Back up `~/.config/nxgans/age.key`.** Without it, nobody can decrypt the file.

### Every day

```sh
nxgans secrets edit prod.secrets.yaml.age      # opens $VISUAL/$EDITOR, re-encrypts on save
nxgans secrets decrypt prod.secrets.yaml.age   # print it, e.g. to check a value
nxgans plan -i inventory.yaml -s state.yaml --secrets prod.secrets.yaml.age
```

`edit`:

- decrypts into a private temporary file (`0600` in a `0700` directory) that is deleted when you close the
  editor, on Ctrl-C, and when the session dies (SIGHUP/SIGTERM); only `kill -9` cannot be handled;
- validates the result and only rewrites the file when it changed; invalid or emptied content leaves the
  encrypted file untouched;
- runs `$EDITOR` through `sh`, like git (`EDITOR="code --wait"` works).

`encrypt` validates the plain file first, so a broken secrets file is never committed encrypted.

### Which key is used

1. `--age-key <file>`
2. `$NXGANS_AGE_KEY_FILE`
3. `~/.config/nxgans/age.key`, when it exists

### A teammate (or CI) needs access

| Who | Does |
|-----|------|
| Teammate | `nxgans secrets keygen` and sends you the `age1...` public key |
| You | add that line to `.age-recipients`, run `nxgans secrets rekey prod.secrets.yaml.age`, commit both files |
| Teammate | pulls; `plan` and `apply` now work for them |

Removing someone: delete their line, `rekey`, commit, **and rotate the secrets** (they may have a copy of
the old values).

- `.age-recipients` holds one public key per line; commit it. Public keys are safe to share.
- `edit` and `rekey` use the `.age-recipients` file next to each encrypted file unless `-r`/`-R` is given.
- `edit` and `rekey` warn when your own key is not among the recipients (you would lose access).
- `rekey` stops at the first file it cannot rekey; the files before it are already rekeyed.

### Separate access per environment

Different recipients per file let you give people only what they manage:

```
prod.secrets.yaml.age      # encrypted for .age-recipients (ops team + CI)
staging.secrets.yaml.age   # encrypted with -R staging.age-recipients (developers too)
```

```sh
nxgans secrets encrypt -R staging.age-recipients -o staging.secrets.yaml.age staging.secrets.yaml
nxgans secrets edit -R staging.age-recipients staging.secrets.yaml.age
```

## Where secrets can be used

| Place | Allowed | How it reaches the host |
|-------|---------|-------------------------|
| `templates` files | yes | uploaded over stdin, file mode of your choice (default `0600`) |
| `containers.env`, `compose.env` | yes | over stdin into `0600` env files |
| `repos.deploy_key` | yes (the key name) | over stdin into a `0600` key file |
| `env_files.set` | yes | over stdin into the existing file, which keeps its mode |
| `blocks.content` | only as the whole value of a `SetEnv` line ([how](state/edits.md#secrets-in-setenv-lines)) | over stdin into the existing file, which keeps its mode |
| any other state value | **no** (`secrets are only allowed in env values`) | |
| the inventory | no | |

Secrets are never printed by `plan` or `apply`, also with `-v`.

## Errors

| You see | Fix |
|---------|-----|
| `secret not found` | the dotted key is not in any `--secrets` file |
| `template uses secrets but no secrets file was given (use --secrets)` | add `--secrets` |
| `cannot decrypt with the given age key` | your public key is not a recipient: ask for a `rekey` |
| `... is age-encrypted but no age key was given` | create or point to your key: `--age-key`, `NXGANS_AGE_KEY_FILE` or `~/.config/nxgans/age.key` |
| `age key ... is accessible by other users` | `chmod 600` the key file |
| `key "x" (line N): only strings and nested keys are supported` | turn the list into a string or nested keys |
| `key "x" (line N) is defined twice` | remove the duplicate |
| `secrets file ... is accessible by other users` | `chmod 600` the plain file, or encrypt it |
| `secrets are only allowed in env values` | move the secret to `env` or to a template |
| `a secret can only be the whole value of a SetEnv line` | write it as `SetEnv NAME {{ secret "key" }}` in the block |

Other backends (SOPS, Vault, Bitwarden) can be added behind the `ports.Secrets` interface; see the
[roadmap](../ROADMAP.md).
