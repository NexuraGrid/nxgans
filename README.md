# nxgans

Declarative configuration management for servers, inspired by Ansible and written in Go.
You describe the desired state in YAML; nxgans connects over SSH, shows what differs, and fixes only that.

Current scope: system packages (apt, dnf, yum), OS users, groups, file ownership/permissions, sudo rules, files rendered from templates with secrets, Docker containers and Docker Compose stacks.

## Documentation

The complete documentation lives in [`docs/`](docs/README.md): how it works, a step-by-step setup guide,
one page per connection case ([direct](docs/connection/direct.md),
[Cloudflare Access / cloudflared](docs/connection/cloudflared.md), [bastion](docs/connection/bastion.md),
[password bootstrap](docs/connection/password-login.md), [keys with a passphrase](docs/connection/ssh-agent.md), [sudo](docs/connection/sudo.md)), the CLI,
inventory and state references, templating, secrets, Windows, the terminal UI, security, architecture,
troubleshooting and a [cookbook of complete examples](docs/examples.md).

## Install

No checkout needed:

```sh
# Linux and macOS: installs to /usr/local/bin as root, ~/.local/bin otherwise
curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh

# any platform with Node.js 18+, Windows included
npm i -g https://nxgans.nexuragrid.com/download
```

Run either again to update. `NXGANS_INSTALL_DIR` changes where `install.sh` puts the binary. The site is
built from this repo; see [`deploy/installer/`](deploy/installer/README.md). From a checkout,
`go build -o nxgans ./cmd/nxgans` works too.

## Quick start

```sh
go build -o nxgans ./cmd/nxgans

./nxgans plan  -i examples/inventory.yaml -s examples/state.yaml   # show changes, touch nothing
./nxgans apply -i examples/inventory.yaml -s examples/state.yaml   # apply them

# with secrets (see "Secrets and templates")
./nxgans apply -i examples/inventory.yaml -s examples/state.yaml --secrets prod.secrets.yaml
```

| Flag | Meaning |
|------|---------|
| `-i` | Inventory file (required) |
| `-s` | Desired state file (required) |
| `--secrets <file>` | Secrets file: plain YAML (mode `0600`) or age-encrypted. Repeatable; later files override earlier ones |
| `--age-key <file>` | age private key for encrypted secrets (default: `$NXGANS_AGE_KEY_FILE`, then `~/.config/nxgans/age.key`) |
| `--host <name>` | Run only against one inventory host |
| `--ask-ssh-pass` | Prompt once for an SSH login password used for every selected host (or set `NXGANS_SSH_PASS`). A fallback for servers without your key yet; the key is still tried first |
| `--ask-become-pass` | Prompt once for the sudo password of hosts with `become: true` (or set `NXGANS_BECOME_PASS`). Checked once per host before anything runs |
| `--group <name>` | Run only against the hosts of an inventory group (cannot be combined with `--host`) |
| `--detailed-exitcode` | `plan` only, for pipelines: exit `0` no changes, `2` changes pending, `1` any error |
| `--parallel <n>` | Run up to `n` hosts at once (default `1`). Each host is printed whole when it finishes, then a summary in inventory order |
| `-v` | Print the shell commands of each change |
| `--detach` | `apply` only: each host runs its apply as a job that finishes even if the connection or this PC goes away; see [docs/cli.md](docs/cli.md#apply---detach) |
| `--timeout <duration>` | With `--detach`: each job's time limit (default `2h`) |
| `--runner-binary <file>` | With `--detach`: the nxgans binary the hosts run their job with |

Follow the detached jobs with `nxgans jobs list|status|wait|logs|cancel -i inventory.yaml [--host <name>] [<job-id>]`; see [docs/cli.md](docs/cli.md#jobs). How jobs run, where they can run and how secrets are kept: [docs/service-mode.md](docs/service-mode.md).

Exit codes: `0` success, `1` a host or resource failed, `2` usage or file error. With `plan --detailed-exitcode`:
`0` no changes, `2` changes pending, `1` any error (see [docs/cli.md](docs/cli.md#plan---detailed-exitcode)).

When `plan` reports variables or lines added on a server by hand (`? ... not managed (run nxgans adopt)`),
`nxgans adopt -i <inventory> -s <state>` asks, item by item, which ones the state manages: names go to the
state, values to a secrets file. See [docs/adopt.md](docs/adopt.md).

Running `apply` twice is safe: the second run reports `no changes`.

## Terminal UI (optional)

`plan` and `apply` work as always; the terminal UI is an extra way to run them interactively.

```sh
./nxgans tui -i examples/inventory.yaml -s examples/state.yaml [--secrets <file>]... [--age-key <file>] [--ask-ssh-pass] [--ask-become-pass]
```

- Pick all hosts, a group or one host, and press `enter` to run a plan. Nothing is changed yet.
- Review each host's changes and errors (`↑`/`↓` to scroll), press `a` and confirm with `y` to apply. Progress is
  shown per resource while it runs.
- Press `e` to edit the inventory in `$VISUAL`, then `$EDITOR`, then `vi`. You edit a copy next to the file: when you
  close the editor it is loaded the same way the session is (inventory, state and secrets), and only a copy that
  loads and changed replaces the file (keeping its mode). If it does not load, the error is shown and the file
  stays untouched; press `e` to fix it or `esc` to discard your changes. If the editor fails while you fix it, your
  changes are kept.
- Saving writes the new content next to the file and renames it over it, so the file is never left half-written.
  It keeps the file's mode, owner and group. If the inventory is a symlink, its target is updated and the link
  stays. Before the editor opens, `e` is refused when the owner could not be kept (for example a file owned by
  another user while you are not root: `cannot keep the owner (uid …, gid …) of <file>`) or when the file has hard
  links, because the other names would keep the old content.
- Passwords are asked once, before the interface starts, and reused after an inventory edit. With
  `--ask-become-pass` the sudo password is asked even if no host uses `become` yet, so hosts added by an edit get it.
- `q` quits. During an apply, `ctrl+c` first warns and a second `ctrl+c` stops it (changes in progress may be left
  half-done). `nxgans tui` exits `1` if an apply failed or was interrupted, `0` otherwise.
- `tui` needs an interactive terminal; scripts and CI keep using `plan`/`apply`.

## Inventory

```yaml
defaults:                 # applied to every host unless overridden
  user: admin             # SSH user (default: root)
  key: ~/.ssh/id_ed25519  # private key (default shown); with a passphrase, ssh-add it
  known_hosts: ~/.ssh/known_hosts
  become: true            # run commands with "sudo -n" (needs NOPASSWD for the SSH user)
  vars: {env: prod}       # template variables for every host
groups:                   # optional; hosts can only use groups defined here
  web:
    vars: {force_https: "true"}
hosts:
  - name: web1
    address: 10.0.0.5
    port: 22
    groups: [web]
    vars: {server_name: web1.example.com}   # overrides group and default vars
  - name: home
    address: ssh.example.com
    proxy_command: cloudflared access ssh --hostname %h   # like ProxyCommand in ~/.ssh/config
  - name: db1
    address: 10.0.1.7
    jump: ops@bastion.example.com:22                      # like ssh -J / ProxyJump
    container_runtime: podman   # docker (default), podman or nerdctl; see "Docker"
  - name: win1
    address: 10.0.2.9
    os: windows           # linux (default) or windows; see "Windows hosts"
```

Variable precedence (later wins): `defaults.vars`, the vars of each group in the order the host lists them,
the host's own `vars`.

Commands are sent to the host as a base64 payload run by POSIX `sh`, so any login shell works (bash, zsh, fish).
With `become: true`, nxgans uses `sudo -n`; when sudo asks for a password, run with `--ask-become-pass`.
The password is read by the remote shell from stdin and never appears on a command line or in uploaded files.

### Windows hosts

A host with `os: windows` is managed over SSH (the Windows OpenSSH server) with PowerShell. Every command is sent
as `powershell -NoProfile -NonInteractive -EncodedCommand <base64>`, so it works whether OpenSSH's default shell is
cmd (the Windows default) or PowerShell, and neither shell interprets anything in it. Windows PowerShell 5.1 ships
with every supported Windows (10, 11, Server 2016 and later). Commands longer than cmd's 8191-character limit are
refused with an error.

- The user defaults to `Administrator`. `become` is not supported: connect as a user in the Administrators group.
- `packages` go through [winget](https://learn.microsoft.com/windows/package-manager/winget/):
  `name` is the winget package ID (`Git.Git`, `Microsoft.PowerShell`), `version` pins an exact version (a
  different installed version is reinstalled with `--force`), and `absent` uninstalls. Everything runs with
  `--silent --accept-package-agreements --accept-source-agreements --disable-interactivity`. Before an install,
  `plan` fails when winget reports that no source has the ID (`no winget source has this package ID`); any other
  lookup error lets the install go ahead. winget itself must be installed on the host (App Installer).
- `files` takes `path`, `owner` and `state`. `path` is an absolute Windows path with a drive letter
  (`C:\app\config.ini`; `/` is read as `\`); relative and UNC paths, `..` and a bare drive root are refused, and
  two entries that differ only in letter case are duplicates. `owner` is an account (`Usuario`,
  `DESKTOP\Usuario`, `Administradores`, `BUILTIN\Administrators`), compared by SID so any spelling of the same
  account matches, and set with `icacls /setowner`. `state: directory` creates a missing folder (and its missing
  parents); without it the path must exist. Permissions are inherited from the parent folder: `mode` and `group`
  are refused. A path that is, or is below, a symbolic link or junction is refused, and so is a name that ends
  with a dot or a space (Windows drops them). Paths and account names reach PowerShell base64-encoded, so any
  character in them (quotes included) is taken literally. Unlike on Linux, parent
  folders are not checked for write access by other users yet.
- `templates` takes `path`, `src`, `vars` and `owner`, with the same path, owner and link rules as `files`. The
  rendered bytes are written as they are (no BOM or line-ending change, so put `\r\n` in the template if the
  program wants it), sent over stdin to a temporary file next to the target that then replaces it; an existing
  file keeps its permissions and gets `owner` again. The folder must exist, or be created by a `files` entry with
  `state: directory` in the same state (`plan` then shows "(after its directory is created)"). `mode` and `group`
  are refused.
- `env_files` and `blocks` edit existing files as on Linux, with Windows paths (same rules as `files`). UTF-8
  files are edited with or without a BOM (kept); UTF-16 files are refused, lines appended as UTF-16 are repaired; a
  CRLF file keeps CRLF, and mixed line endings are made the same as most lines. The write replaces the file through a temporary file next to it (permissions kept, the
  owner set back) and fails when the file changed after `plan` read it. See
  [docs/windows.md](docs/windows.md#editing-existing-files-env_files-blocks).
- Any other section of the state (`users`, `groups`, ...) is refused on a Windows host
  (`users is not supported on windows hosts yet`), so use a separate state file for Windows hosts, for example
  with `--group`. `manager: flatpak` is refused too.

```yaml
# windows.state.yaml
packages:
  - name: Git.Git
  - name: Microsoft.PowerShell
    version: 7.4.6.0
  - name: Mozilla.Firefox
    state: absent
files:
  - path: C:\app\data
    state: directory
    owner: BUILTIN\Administrators
templates:
  - path: C:\app\data\app.ini
    src: app.ini.tmpl
    vars: {port: "8080"}
```

To set up nxgans for a new server step by step, see [`docs/setup-guide.md`](docs/setup-guide.md);
to try the demo on a real server, see [`docs/try-on-your-server.md`](docs/try-on-your-server.md).

SSH login uses the inventory `key`. For a new server where the key is not installed yet, `--ask-ssh-pass` (or
`NXGANS_SSH_PASS`) adds a password, offered after the key through `password` and `keyboard-interactive` auth, also
to a `jump` host. The password is sent once per host: if the server rejects it, nxgans stops instead of trying it
again through the other method, so a wrong password counts as a single failure for `MaxAuthTries` and fail2ban
(`the SSH password was rejected`). When the key file is missing or unusable, only the password is used; an unusable
one (unreadable, passphrase-protected or not a private key) prints
`warning: ssh key <file> cannot be used (<reason>); hosts using it log in with the SSH password`. Keys remain the preferred
method: use the password to bootstrap (for example a state that installs your key), then drop it. The password
never appears on a command line, in output or in files, and host keys are still verified.

When `SSH_AUTH_SOCK` is set, the keys of your ssh-agent are offered after the `key` file and before the password,
also to a `jump` host, like `ssh` does. That is how a key with a passphrase is used: `ssh-add ~/.ssh/id_ed25519`
once, then run nxgans. With an agent, the warning above ends with `log in with the keys of ssh-agent (SSH_AUTH_SOCK),
then the SSH password`.

Host keys are always verified against `known_hosts`. Add a new server first with
`ssh-keyscan <host> >> ~/.ssh/known_hosts` (and check the fingerprint). nxgans asks the server for a key type
listed there, so one key type per host is enough (files with `@cert-authority` lines keep the default list, so
host certificates keep working).

`proxy_command` (in `defaults` or per host) runs locally with `sh`, like OpenSSH's `ProxyCommand`: `%h`, `%p`
and `%r` become the address, port and user, `%%` is a `%`. `jump: [user@]host[:port]` goes through a bastion
like `ssh -J`, with the same key and `known_hosts` (the bastion's key must be there too). Like OpenSSH, an address or
user with shell characters is refused when `%h` or `%r` would put it in the command, and the whole command
(children included) is stopped when the connection ends. A host's own
`proxy_command` or `jump` replaces the default one, and `none` turns the default off. Host keys are verified
the same way through both, against `address`; behind a proxy, add the entry with a first `ssh <alias>`, since
`ssh-keyscan` cannot reach it.

## Desired state

See [`examples/state.yaml`](examples/state.yaml). Unknown fields are rejected, so typos fail loudly.

| Section | Fields | Notes |
|---------|--------|-------|
| `include` | list of files | Other state files read as part of this one (relative to the file that lists them), so a big project can keep one file per module. Their relative `src`, `file` and `known_hosts` are relative to the included file. Works for Linux and Windows hosts. See [splitting the state](docs/state/README.md#splitting-the-state-include). |
| `packages` | `name`, `state`, `version`, `manager`, `remote` | With `manager: flatpak` the entry is a system-wide Flatpak app (`name` is its ID, e.g. `org.mozilla.firefox`) installed from `remote` (default `flathub`, added when missing; other remotes must already exist); an error from `flatpak info` other than "not installed" fails the entry instead of planning an install; `version` is refused, and Flatpak apps run right after system packages, so list `flatpak` itself there. Otherwise (`manager` omitted or `system`) the package manager is detected per host: apt-get (Debian/Ubuntu), dnf or yum (RHEL family), zypper (openSUSE), pacman (Arch, CachyOS) or apk (Alpine). `version` pins an exact version (`1.22.1-9` for apt; `1.20.1` or `1.20.1-14.el9` for dnf, yum and zypper); pacman and apk only install the repository version, so `version` is refused there. apt lists are refreshed only when an install fails; pacman never refreshes alone (that would be a partial upgrade), so keep the host up to date with `pacman -Syu`. Before an install, `plan` checks that a repository has the package, also as a name other packages provide (`vim` on dnf, `sh` or a group such as `xorg` on pacman), so a wrong name fails in `plan` (for example `not found in the apt package lists`). It only fails when the host's package lists are there and do not have it; with no lists yet (apt never updated, no pacman sync database, no apk index), on yum, or when the check itself errors, the install goes ahead as before. Version pins are not checked. `absent` removes the package (config files are kept with apt). |
| `appimages` | `name`, `state`, `url`, `sha256` | Downloads a single-file app to `/opt/appimages/<name>.AppImage` (mode 0755) with curl or wget. `url` must be `https://` and `sha256` is required: the file goes to a temporary file, is checked, and only then replaces the installed one, so a wrong hash changes nothing. A stalled download fails instead of hanging the apply (curl: 30 s to connect, or under 1 KB/s for 60 s; wget: 60 s without data), and the temporary file is removed on any failure, also when the session is cut. `/opt/appimages` must be owned by root and not writable by others, and an installed file owned by another user is given back to root (`chown 0:0`). A different hash on the host means the file is replaced; `absent` deletes it. Runs after `packages`, so curl can be installed in the same apply. |
| `groups` | `name`, `state`, `members`, `not_members` | Users listed in neither set are left untouched. |
| `users` | `name`, `state`, `shell`, `groups` | `groups` are added, never removed; use `not_members` on the group to remove. `absent` runs `userdel` and keeps the home directory. |
| `repos` | `path`, `url`, `ref`, `owner`, `deploy_key`, `known_hosts` | Clones `url` (`https://` for public repos) into `path` and keeps it checked out (detached) at `ref`: a tag, a branch or a full commit hash. A tag or commit pins the code; a branch is resolved with `git ls-remote` on every `plan`, which shows `update <old> -> <new>` when it moved. git runs as `owner` (with `runuser`, so connect as root or use `become`), so the files belong to the app user; an existing `path` owned by another user, or that is not a git repository, is an error. Each existing parent directory must be owned by root or by `owner`, and not writable by another group or by everyone; a parent owned by any other user is refused. So `path` can be under a root-owned directory such as `/srv/<app>`, or under the owner's home (`/home/<owner>/projects/<app>`). Under a directory owned by `owner`, that user could swap anything below it, so nxgans runs every command for the repo as `owner` there, including the `mkdir` of the clone and the delete of `state: absent`. Edits made on the host to tracked files are never discarded: while one exists, an update fails with `modified on the host: <files>` until you commit, stash or discard it by hand (untracked files are left to git, which refuses a checkout that would overwrite them). Runs after `users` and before `files` and `templates`, so those can write into the working tree. A private repo sets `deploy_key` to a secret key (from `--secrets`) holding a read-only deploy key (OpenSSH private key, no passphrase) and uses an ssh `url` (`git@github.com:org/app.git` or `ssh://git@host:port/org/app.git`). nxgans keeps it in `/etc/nxgans/repos/<id>/deploy_key` (owned by `owner`, 0600; the key travels over stdin and never appears in commands or `plan`), and git uses only that key, with no ssh config or agent and strict host key checking. github.com's published host keys are built in; any other host needs `known_hosts`, a file (relative to the state file) with its host keys. On the first `apply` `plan` shows the clone "(deploy key is installed first)". Removing `deploy_key` removes the key from the host. Anyone who can run code as `owner` can read the key, so give it read access to that one repo only. `state: absent` (needs `path` and `owner`) deletes the working tree and its deploy key, only when nothing would be lost: a tracked file edited on the host, or any file outside git except the ones nxgans `templates` wrote, makes it fail with the list of files to move away first (uploads, `storage/`, logs and other ignored files count). A template inside an absent repo is an error. Stop the app that writes into the tree before setting `absent`: the checks run when the change is planned, right before the delete, and a file written in between is deleted too. A state only touches the keys of the repos it lists, so several states (one per project) can deploy to the same host; deleting an entry leaves its key on the host, so remove a repo with `state: absent` (apply, then delete the entry). |
| `files` | `path`, `owner`, `group`, `mode`, `state` | Manages existing files and directories. With `state: directory` the directory is created when missing (missing parents too, like `mkdir -p`; with `become` they belong to root, mode 0755, or to the folder's user below a user's folder) and a path that exists but is not a directory is an error. Empty fields are left as is. Refuses symlinks, and refuses any path whose parent directories are writable by a group other than root or by everyone (otherwise someone could swap the file for a symlink). Below a folder owned by a regular user (a home such as `/home/<user>`, or `/srv/app` owned by `deploy`), every command runs as that user (`runuser`), because that user could swap anything there: `owner` must then be empty or that user, `group` one of its groups, and the path must belong to it. A folder of that user that only its own private group can also write (775 from Ubuntu's SSH umask 0002) is accepted when that group has no other members. Parents owned by two different regular users are refused. `runuser` needs root: connect as root or use `become`. |
| `sudoers` | `name`, `state`, `user` or `group`, `commands`, `nopasswd` | Writes `/etc/sudoers.d/nxgans-<name>`, validated with `visudo` before install. Commands must be absolute paths; `,` `:` `=` `\` `#` are escaped. |

| `templates` | `path`, `src`, `owner`, `group`, `mode`, `vars` | Renders `src` (relative to the state file) and writes it to `path`. `mode` defaults to `0600`. Same symlink and parent-directory rules as `files`: below a folder owned by a regular user (for example `/home/<user>/Documentos/.env`) the file is inspected and written as that user, owned by it, with the same `owner`/`group` limits. A path can be managed by `files` or `templates`, not both. When its directory is missing but a `files` entry with `state: directory` creates exactly that directory, `plan` shows the template as "(after its directory is created)" instead of failing; `apply` creates the directory first. A `path` inside a `repos` working tree (the deepest one) is written as that repo's `owner` instead (with `runuser`): `owner` must be empty or that user, `group` a group it belongs to, only the directories above the repo are checked, with the `repos` rule (owned by root or by the repo `owner`), and a path inside `.git` is an error. The repo lists these files in `.git/info/exclude` (a `# BEGIN nxgans templates` block, other lines are kept), so git ignores them; a file the repo tracks is an error in `plan`, and `apply` refuses to check out a `ref` that tracks one. `files` inside a repo are still refused. |
| `commands` | `name`, `run`, `dir`, `user`, `unless`, `on_change`, `always` | Runs a shell command only when needed: after a resource of the same run changed (`on_change`), when a check fails (`unless`), or on every apply (`always: true`). See [Commands](#commands). |
| `env_files` | `path`, `set` | Sets only the listed variables of a dotenv file that already exists (an app's `.env`); every other line is kept. See [Editing existing files](#editing-existing-files). |
| `blocks` | `path`, `name`, `content`, `comment`, `position` | Keeps `content` between `# BEGIN nxgans <name>` and `# END nxgans <name>` in a file that already exists (an `.htaccess`); the rest of the file is kept. See [Editing existing files](#editing-existing-files). |
| `containers` | `name`, `state`, `image`, `restart`, `ports`, `volumes`, `env`, `command` | Like a declarative `docker run`. Recreated when any field changes, started when stopped. |
| `compose` | `name`, `state`, `file`, `env`, `repo`, `timeout` | Uploads `file` (relative to the state file) to `/opt/nxgans/compose/<name>/compose.yaml` and runs `docker compose up -d`. `env` becomes the `.env` used for `${VAR}` interpolation. Re-applied when the file or env changes; stopped services are started. `absent` runs `down` and removes the directory. With `repo` (the `path` of a `repos` entry) the stack runs from `file` inside that working tree instead, so build contexts work, and it is rebuilt (`up -d --build`) whenever the repo moves to another commit; see [Stacks built from a repo](#stacks-built-from-a-repo). `up` is stopped after `timeout` (default `10m`, for example `timeout: 45m`) so a healthcheck that never passes cannot hang `apply`. |

`state` is `present` (default) or `absent`. Two entries for the same package, user, group, file path or sudo rule are rejected.

Sudo command arguments follow sudoers rules: a bare path (`/usr/bin/systemctl`) allows **any** arguments,
and `*`, `?`, `[...]` are wildcards. Always list the exact arguments you want to allow.

### Secrets and templates

Secrets live in local YAML files that never go to git (`*.secrets.yaml` is ignored):

```yaml
# prod.secrets.yaml  (chmod 600)
db:
  host: db.internal
  password: "pa$word #1"
```

Nested keys are joined with dots (`db.password`). Values are kept exactly as written (`0123` stays `0123`,
not `83`); keys must be strings, and the same key defined twice in one file is rejected. Pass several files to layer them
(`--secrets base.secrets.yaml --secrets prod.secrets.yaml`): later files win. A secrets file readable by other
users is refused. Secrets are read through a port (`ports.Secrets`), so other backends (Vault, encrypted files)
can be added later without changing templates.

#### Encrypted secrets (age)

Encrypted files can be committed to git and are decrypted in memory only. They layer with plain files:

```sh
nxgans secrets keygen                      # creates ~/.config/nxgans/age.key (0600), prints your public key
nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml
nxgans secrets decrypt prod.secrets.yaml.age   # print it, e.g. to check a value
nxgans secrets edit prod.secrets.yaml.age      # edit in $EDITOR, re-encrypted on save
nxgans secrets rekey *.age                     # after changing .age-recipients

nxgans apply ... --secrets local.secrets.yaml --secrets prod.secrets.yaml.age
```

- `.age-recipients` holds one public key (`age1...`) per line for everyone (and every CI) allowed to decrypt;
  commit it. Private keys never go to git (`age.key` is ignored).
- `encrypt` validates the file first, so a broken secrets file is never committed encrypted.
- Files are compatible with the standard [`age`](https://age-encryption.org) CLI.
- `edit` decrypts into a private temporary file (0600 in a 0700 directory) that is deleted when you close the
  editor, on Ctrl-C, and when the session dies (SIGHUP/SIGTERM); only `kill -9` cannot be handled. It validates
  the result and only rewrites the file when it changed; invalid or emptied content leaves the encrypted file
  untouched. `$EDITOR` runs through `sh`, like git (`EDITOR="code --wait"` works).
- `edit` and `rekey` warn when your own key is not among the recipients (you would lose access).
- After adding or removing a person in `.age-recipients`, run `rekey`. `edit` and `rekey` use the
  `.age-recipients` file next to each encrypted file unless `-r`/`-R` is given.

Templates use Go [text/template](https://pkg.go.dev/text/template) syntax. They see the entry's own `vars`
as `.Vars`, and the inventory host as `.Host.Name`, `.Host.Address`, `.Host.Groups`, `.Host.OS` (`linux` or `windows`), `.Host.ContainerRuntime` (`docker`, `podman` or `nerdctl`) and `.Host.Vars`
(defaults, group vars, the host's `vars_file` and its own vars merged). `{{ if has .Host.Groups "web" }}...{{ end }}` tests group membership. Templates are rendered for every selected host before connecting to any of them,
so a variable missing on one host leaves all hosts untouched.

```
ServerName {{ .Host.Vars.server_name }}
APP_ENV={{ .Vars.env }}
DB_PASSWORD={{ secret "db.password" }}
{{- if eq .Vars.force_https "true" }}
RewriteRule ^ https://%{HTTP_HOST}%{REQUEST_URI} [L,R=301]
{{- end }}
```

A missing variable or secret fails the run. Rendered content is compared by SHA-256 and never printed.
See [`examples/templates/`](examples/templates/).

#### Per-host values in the state

One state can serve hosts that run the same service with different values. Any string value in the state
that contains `{{` is rendered per host with the same syntax as templates (`.Host.Name`, `.Host.Address`,
`.Host.Groups`, `.Host.OS`, `.Host.Vars`), and every host gets its own resources in the same run:

```yaml
# state.yaml: defined once
containers:
  - name: api
    image: "ghcr.io/org/api:{{ .Host.Vars.api_tag }}"
    ports: ["{{ .Host.Vars.port }}:8080"]
    env:
      DB_PASSWORD: '{{ hostSecret "db.password" }}'
```

```yaml
# inventory.yaml: plain values, next to each host
hosts:
  - {name: web1, address: 10.0.0.5, vars: {api_tag: "1.4.0", port: "8080"}}
  - {name: web2, address: 10.0.0.6, vars: {api_tag: "1.4.0", port: "9090"}}
  - {name: web3, address: 10.0.0.7, vars: {api_tag: "1.5.0", port: "8080"}}
```

```yaml
# prod.secrets.yaml: secrets, one key per host
web1: {db: {password: "aaa"}}
web2: {db: {password: "bbb"}}
web3: {db: {password: "ccc"}}
```

- `{{ secret }}` is only allowed in `env` values (of `containers` and `compose`), which reach the host as a
  `0600` file, and in `env_files` `set` values (never shown; written into the existing file). Anywhere else it fails with `secrets are only allowed in env values`, because other values can
  show up in commands, `plan -v` output or resource IDs.
- A missing variable or secret fails before any host is contacted, and the error names the host and the field
  (for example `host web1: state.yaml: template containers[0].image: ... "api_tag"`).
- Map keys (such as `env` names) are not rendered. Duplicates are checked after rendering, so two entries that
  render to the same name on one host are rejected.
- A value that needs literal braces escapes them: `'{{"{{"}}.Name}}'` becomes `{{.Name}}`.
- Values shared by all hosts belong in `defaults.vars` or a group's `vars`; a host overrides only what differs.
- Whoever runs `apply` needs every secret of the selected hosts. To keep people away from the secrets of hosts
  they don't manage, split them into age files with different recipients and pass only the ones they need.

### Git repositories

```yaml
repos:
  - path: /srv/shop                          # under root-owned folders...
    url: https://github.com/acme/shop.git    # public: https
    ref: v1.2.0                              # tag, branch or full commit hash
    owner: deploy
  - path: /home/<user>/Documentos/Containers/Proyects/admin   # ...or under the owner's own folders
    url: git@github.com:acme/admin.git       # private: ssh + a read-only deploy key
    ref: main
    owner: <user>
    deploy_key: admin.deploy_key             # secret holding the OpenSSH private key
templates:
  - path: /home/<user>/Documentos/Containers/Proyects/admin/.env   # inside the repo: written as <user>
    src: templates/admin.env.tmpl
    mode: "0640"
```

- The project can live wherever the client keeps things: under root-owned folders (`/srv/...`) or under
  folders owned by the repo `owner` (a home directory). In the second case every command for that repo
  (inspection, `mkdir`, git, templates, the delete of `state: absent`) runs as `owner`, never as root, so
  the user cannot redirect root to other files through a symlink. A folder owned by any other user, or
  writable by another group or by everyone, is refused.
- Private repos: create a key pair, add the public key to the repository as a **read-only** deploy key
  (`gh repo deploy-key add deploy_key.pub -R acme/admin`), put the private key in the encrypted secrets and
  delete the plain copy. The first `plan` shows `clone ... (deploy key is installed first)`.
- Templates inside a repo are added to its `.git/info/exclude`, so git ignores them; a file the repo tracks
  cannot be a template.
- The full step-by-step guide, with checks, is in [docs/setup-guide.md, step 10](docs/setup-guide.md#10-clone-a-project-from-git).
  Verified end to end on a real server (a private GitHub repo cloned under `/home/<user>/Documentos/...`).

### Editing existing files

Servers already in production often have a configured `.env` or `.htaccess`. `env_files` and `blocks` change only
the part you declare and leave the rest of the file as it is, so nxgans can manage a new variable or a block of
rules without owning the whole file (use `templates` for that).

```yaml
env_files:
  - path: /home/<user>/Documentos/Containers/Proyects/shop/.env
    set:
      MAIL_HOST: smtp.example.com
      MAIL_PASSWORD: '{{ secret "shop.mail_password" }}'
blocks:
  - path: /var/www/site/.htaccess
    name: cache                # markers: # BEGIN nxgans cache / # END nxgans cache
    position: top              # where a new block goes: top or bottom (default)
    content: |
      <IfModule mod_expires.c>
        ExpiresActive On
      </IfModule>
```

- `env_files`: a missing variable is appended (`add MAIL_HOST`), a different value is replaced in place, keeping
  `export ` and indentation (`update MAIL_HOST`). A value already equal, however it is quoted (`'x'`, `"x"`, `x`),
  is left as written. Comment lines, blank lines, order and other variables are never touched; an inline comment
  at the end of an updated line (`A=old # note`) is dropped with the old value. `plan` never shows values.
  New values are written as is when they only use `A-Z a-z 0-9 _ . / : @ % + , = -`, otherwise single-quoted;
  values with `'` or a line break are refused. A variable that appears twice is an error: fix it by hand first.
- `blocks`: `comment` is the marker prefix (default `#`; `;` for ini files, `//` for others). Only the lines between
  the markers are replaced. Broken markers (a `BEGIN` without `END`, repeated, out of order) are an error, never
  guessed. `content` cannot use `{{ secret }}`.
- The file must exist (`does not exist (env_files only edits an existing file; create it with templates)`), be a
  regular file, not a symlink. The write keeps its owner, group and mode, is atomic (a copy next to it, then `mv`),
  and fails with `<path> changed after plan read it; run apply again` when someone changed the file in between.
- In a folder owned by a user (`/home/<user>/...`) or inside a `repos` working tree, the file is read and written as
  that user, and must belong to it. Its group must be one of that user's groups (else `has group <g>, and <user> is
  not in it`), because the copy would lose it. Parents follow the same rules as `files` and `templates`.
- Inside a `repos` working tree, a file git tracks is refused (`<file> is tracked by repo <path>; change it in the
  repo instead`): editing it would block the repo update.
- A path can be in `env_files` or `blocks`, not in `files` or `templates` too; one file may have several blocks.
- Secrets in `set` end up in the file with the mode it already has: check that a `.env` is not world-readable.
- A compose stack that reads the host `.env` (repo stack without `env`) notices the edit and is applied again in
  the same run.
- A project with several `.env` and `.htaccess` files gets one entry per file, each with its own values: see
  [several files in one project](docs/state/edits.md#several-files-in-one-project).

### Commands

For what no section covers (migrations, cache clears, a project's own script). Each command must say **when**
it runs, so `plan` keeps showing only what will really happen:

```yaml
commands:
  - name: migrate
    run: docker compose -p nxgnotes exec -T app node dist-server/migrate.js
    dir: /home/<user>/Documentos/Containers/Proyects/nxgnotes
    on_change:                       # IDs exactly as plan prints them
      - compose[nxgnotes]
  - name: seed
    run: ./scripts/seed.sh && touch .seeded
    dir: /srv/shop
    user: deploy                     # runuser; needs become
    unless: test -f .seeded          # skipped while this succeeds
  - name: warm-cache
    run: curl -fsS http://127.0.0.1:3000/ >/dev/null
    always: true                     # every apply, shown as "run (always)"
```

| Field | Runs when | `plan` shows |
|---|---|---|
| `on_change` | one of these resources changed earlier in the same run (in `plan`: has pending changes; in `apply`: was applied) | `run (compose[nxgnotes] changed)` |
| `unless` | the check exits non-zero | `run (unless check failed)` |
| both | a resource changed **and** the check fails | `run (<id> changed)` |
| `always: true` | every apply | `run (always)` |
| `manual: true` | only with `nxgans run <name>`, never in `plan` or `apply` | `run (manual)` (in `nxgans run`) |

- A command with none of them is an error (`needs unless, on_change, always: true or manual: true`); `always`
  and `manual` cannot be mixed with the others.
- `on_change` takes resource IDs as `plan` prints them (`repo[/srv/app]`, `compose[shop]`, `env-file[/srv/app/.env]`,
  `template[/etc/app.conf]`, `command[other]`). An unknown ID, or one that runs later, is an error. In YAML write it
  as a block list or quoted (`["compose[shop]"]`): `[compose[shop]]` is not valid YAML.
- `run` and `unless` go through `sh` (not the login shell), in `dir`, as `user` when set. `unless` also runs during
  `plan`, so it must only read.
- A failing command is reported like any failed resource; the next resources still run. A command whose
  `on_change` resource failed does not run.
- `run` and `unless` appear in commands and `plan -v`: `{{ secret }}` is refused there. Read secrets from a file
  the state manages (`templates`, `env_files`) instead.
- Commands run after everything else (before groups are removed), in file order; one may react to an earlier one.

### Docker

`containers` and `compose` run with the host's `container_runtime` (in `defaults` or per host): `docker`
(the default), `podman` or `nerdctl` (containerd). The state is the same for all three.

```yaml
containers:
  - name: web
    image: nginx:1.27
    restart: unless-stopped
    ports: ["127.0.0.1:8080:80"]          # [ip:]host:container[/proto]
    volumes: ["/srv/web:/usr/share/nginx/html:ro", "web-cache:/var/cache/nginx"]
    env: {APP_ENV: prod, DB_PASSWORD: change-me}
compose:
  - name: shop
    file: stacks/shop/compose.yaml
    env: {DB_HOST: db.internal}
```

- Env values never appear on a command line (where any user could read them with `ps`):
  they are sent over stdin into `/etc/nxgans/containers/<name>.env` or the stack's `.env`, both mode `0600`.
- Changes are detected with a hash of the desired spec (label `nxgans.spec` on containers, `.nxgans-spec` file for stacks),
  so nxgans never reads secrets back from the server. Edits made by hand with `docker` are not detected unless the container is
  recreated or stopped.
- A moved image tag (`nginx:latest` updated upstream) is not pulled automatically. Pin versions.
- Stack `.env` values are written single-quoted, so `$`, ` #`, quotes and spaces reach compose unchanged.
  Values ending with `\` or containing `\'` cannot be represented and are rejected.
- `compose` with `state: absent` deletes `/opt/nxgans/compose/<name>/`, **including data in relative bind mounts**
  (`./data:/var/lib/postgresql/data`). Use named volumes or absolute paths for data you want to keep.
- Only `compose.yaml` is uploaded: files it references with relative paths (configs, build contexts) are not copied.
  For those, run the stack from a repo (below).
- Mounting `/var/run/docker.sock` or `/` into a container gives it root on the host.
- The runtime must already be installed (the `packages` section can do it, e.g. `docker.io` or `podman`).

#### Stacks built from a repo

A stack can run from the compose file of a `repos` working tree, so `build: context: .` and other relative paths
resolve in the tree. Each `apply` then keeps the code and the containers in step: `repos` moves the tree to the
newest commit of `ref`, and the stack is rebuilt from it.

```yaml
repos:
  - path: /srv/notes
    url: git@github.com:acme/notes.git
    ref: main
    owner: <user>
    deploy_key: notes_deploy_key
compose:
  - name: notes
    repo: /srv/notes                # the path of a repos entry
    file: docker-compose.yml        # relative to the repo
    env:
      POSTGRES_PASSWORD: '{{ secret "notes_postgres_password" }}'
```

- `plan` shows `create stack from repo /srv/notes at <commit>`, then `rebuild stack: repo /srv/notes <old> -> <new>`
  when `ref` moved. Commands: `docker compose -p notes -f /srv/notes/docker-compose.yml --env-file /opt/nxgans/compose/notes/.env up -d --build --remove-orphans`.
- Only the services whose image or config changed are recreated: there is no `down` first, so the app is only
  replaced once the new image is built. Starting a stopped service does not rebuild.
- With `env`, the values go to `/opt/nxgans/compose/<name>/.env` (outside the tree, mode `0600`) and are passed
  with `--env-file`, so a `.env` in the repo is not read.
- Without `env` (or with `env: {}`), nxgans never writes an env file: compose reads the `.env` already on the host,
  next to the compose file (`<repo>/<dir of file>/.env`), as it does when run by hand. Use it for servers whose
  `.env` is already configured. nxgans records a hash of that file (never its values), so editing it on the host
  shows `update stack (<path>/.env changed on the host)` on the next `plan`. Keep that `.env` out of git
  (`.gitignore`): a tracked file edited on the host blocks the repo update.
- The commit is resolved like `repos` resolves it. When it cannot be known yet (git or the deploy key is installed
  later in the same run), `plan` shows `rebuild stack (after the repo <path> is updated)`.
- `state: absent` runs `down` with the repo's file, so the repo must still be there: remove the stack in one `apply`,
  then the repo. A stack whose repo has `state: absent` is an error.
- The compose file runs with the runtime's privileges (root for docker): whoever can push to `ref` controls the host.
  Protect that branch, or pin a tag or a commit.

| Runtime | Containers | Compose stacks | Limits |
|---------|------------|----------------|--------|
| `docker` | `docker run` | `docker compose` | none |
| `podman` | `podman run` | `podman compose`, which needs a provider: the docker-compose plugin (with the podman API socket running, `systemctl enable --now podman.socket`) or `podman-compose` | with `podman-compose`, `up --remove-orphans` does not remove services deleted from the file; remove them by hand |
| `nerdctl` | `nerdctl run` | `nerdctl compose` | containerd has no docker-style CLI of its own, so nerdctl is required (`ctr` is not supported). Container env values that end with whitespace are rejected (nerdctl's `--env-file` trims them). `nerdctl compose up` prints env values on stderr, so its output is dropped and a failure says `compose up failed; its output is hidden because nerdctl prints env values (run it on the host to see why)` |

Changing a host's runtime does not move its containers: the new runtime creates them again, and the old
runtime's containers keep running until you remove them.

Resources run in this order: packages, groups to create, users, group memberships, repo deploy keys, repos, files, templates, env files and blocks, sudo rules, containers, compose stacks, commands, groups to remove.
`apply` plans each resource right before applying it, so it sees earlier changes; `plan` cannot, so it may list
a change that `apply` will find already done (for example a membership added by `useradd -G`).

### Security notes

- Membership in the `docker` group is equivalent to root (`docker run -v /:/host ...`). Keep normal users out of it.
- Granting `sudo` on package managers (`apt`, `dnf`) or editors is also equivalent to root.
- A user who owns a directory can delete or rename files inside it even when they cannot write them.
  Make application directories owned by root; nxgans refuses to manage files under directories other users can write.
  The exception is `repos` (and templates inside them) under folders owned by the repo `owner`: there nxgans acts as that user, not as root.
- `not_members` only sees supplementary members: a user whose *primary* group is `docker` still has access.

## Architecture

Hexagonal layout: the core never knows how a host is reached.

```
cmd/nxgans/             entry point, wires the SSH adapter
internal/domain/        changes and reports
internal/ports/         Transport and Resource interfaces
internal/engine/        plan / apply over a list of resources
internal/modules/       user, group, file, sudoers
internal/adapters/ssh/  Transport over SSH
internal/adapters/become/  runs commands through sudo
internal/adapters/local/   Transport on the machine itself (detached jobs)
internal/adapters/bundle/  the job bundle of a detached job (sealed with age)
internal/adapters/jobkey/  the job key, kept in RAM and used once
internal/adapters/jobdir/  job status, log, report, lock and retention on the target
internal/adapters/launcher/ starts a detached job as a transient systemd unit, or a Scheduled Task on Windows
internal/adapters/runnerbin/ puts the runner binary on the target, checked by SHA-256
internal/adapters/yaml/ inventory and state loading
internal/adapters/secretsfile/ Secrets from local YAML files (plain or age-encrypted)
internal/adapters/agecrypt/    age encryption
internal/templating/    template rendering (vars + secrets)
internal/app/           plan / apply orchestration shared by the CLI and the TUI
internal/cli/           argument parsing and output
internal/tui/           optional terminal UI (Bubble Tea)
```

A module implements `ports.Resource`: `Plan` inspects the host and returns the changes (with their commands);
the engine runs them. Adding a capability means adding a module. Adding an agent means adding a `Transport` adapter.

## Development

```sh
go test ./...
```

Planned work lives in [`ROADMAP.md`](ROADMAP.md).

## License

Copyright 2026 NexuraGrid. Licensed under the [Apache License, Version 2.0](LICENSE): you may use, modify
and distribute nxgans, also commercially, under its terms. The license does not grant the use of the
NexuraGrid or nxgans names and marks. See also [`NOTICE`](NOTICE).
