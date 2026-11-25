# Git repositories (`repos`)

`repos` clones a project from git onto the server and keeps it checked out (detached) at a tag, branch or
commit. Combined with [templates](templates.md) or [edits](edits.md) inside the repo, one `apply` deploys the
code and its configuration (`.env`, `.htaccess`...). A compose stack can also be
[built from the repo](containers.md#stacks-built-from-a-repo). Step by step with checks:
[setup guide, step 10](../setup-guide.md#10-clone-a-project-from-git).

```yaml
repos:
  - path: /srv/shop                              # under root-owned folders...
    url: https://github.com/acme/shop.git        # public: https
    ref: v1.2.0                                  # tag, branch or full commit hash
    owner: deploy
  - path: /home/<user>/Documentos/Containers/Proyects/admin   # ...or under the owner's folders
    url: git@github.com:acme/admin.git           # private: ssh + read-only deploy key
    ref: main
    owner: <user>
    deploy_key: admin.deploy_key                 # secret key holding the private key
```

| Field | Required | Meaning |
|-------|----------|---------|
| `path` | yes | absolute path of the working tree |
| `url` | yes (unless `absent`) | `https://...` for public repos; `git@host:org/app.git` or `ssh://git@host:port/org/app.git` for private ones |
| `ref` | yes (unless `absent`) | a tag, a branch or a full commit hash |
| `owner` | yes | user git runs as; it must exist (create it in `users`) |
| `deploy_key` | | secret key (from `--secrets`) holding an OpenSSH private key without passphrase |
| `known_hosts` | | file (relative to the state file) with the git server's host keys; github.com's are built in |
| `state` | | `present` (default) or `absent` |

## Refs

| `ref` | Behaviour |
|-------|-----------|
| tag (`v1.2.0`) | pins the code; the tag itself is also created in the clone, so `git describe` and build tools that read tags (such as Go's version stamping) see the release. A clone at the right commit but without the tag (made by hand, or by an older nxgans) shows `fetch tag v1.2.0 (missing in the clone)` once |
| full commit hash | pins the code |
| branch (`main`) | resolved with `git ls-remote` on every `plan`; shows `update <old> -> <new>` when it moved |

## Where the project can live

| How the server is used | Example `path` | Folders above it owned by |
|---|---|---|
| Managed from root | `/srv/my-app` | root |
| Used like a normal PC | `/home/<user>/Documentos/Containers/Proyects/my-app` | the repo `owner` |

- Each existing parent directory must be owned by root or by `owner`, and not writable by another group or
  by everyone. A parent owned by any other user is refused.
- Under a directory owned by `owner`, **every command for the repo runs as `owner`** (inspection, `mkdir` of
  the clone, git, templates, the delete of `state: absent`), never as root.
- git always runs as `owner` with `runuser`, so connect as root or use `become`.
- An existing `path` owned by another user, or that is not a git repository, is an error.

Check the parents:

```sh
ssh myserver stat -c '%U:%G %a %n' /home/<user> /home/<user>/Documentos   # no 'w' for group/others
```

## Private repositories: deploy keys

1. Create a key pair without passphrase:

   ```sh
   ssh-keygen -t ed25519 -N '' -C 'nxgans myserver my-app (read-only)' -f deploy_key
   ```

2. Add the **public** key to the repository as a **read-only** deploy key:

   ```sh
   gh repo deploy-key add deploy_key.pub -R acme/my-app -t "nxgans myserver"
   gh repo deploy-key list -R acme/my-app      # must say read-only
   ```

3. Put the **private** key in your encrypted secrets and delete the plain copies:

   ```sh
   { echo "my_app:"; echo "  deploy_key: |"; sed 's/^/    /' deploy_key; } > prod.secrets.yaml
   chmod 600 prod.secrets.yaml
   nxgans secrets encrypt -R .age-recipients -o prod.secrets.yaml.age prod.secrets.yaml
   rm prod.secrets.yaml deploy_key
   ```

4. Reference it: `deploy_key: my_app.deploy_key`, with an ssh `url`.

How nxgans handles the key:

- Stored at `/etc/nxgans/repos/<id>/deploy_key`, owned by `owner`, mode `0600`. It travels over stdin and
  never appears in commands or in `plan`.
- git uses **only** that key, with no ssh config or agent, and strict host key checking.
- The first `plan` shows `install deploy key for <owner>`, then `clone ... (deploy key is installed first)`.
- Removing `deploy_key` from the entry removes the key from the host.
- A state only touches the keys of the repos it lists, so several states (one per project) can deploy to the
  same host without removing each other's keys. Deleting an entry from the state leaves its key on the host:
  to remove a repo and its key, set `state: absent` first (this also deletes the working tree), apply, then
  delete the entry. To keep the tree and drop only the key, remove `deploy_key` first instead.
- Anyone who can run code as `owner` can read the key: give it read access to that one repository only.

Another git server than github.com:

```yaml
repos:
  - path: /srv/app
    url: ssh://git@git.example.com:2222/team/app.git
    ref: v3.0.0
    owner: deploy
    deploy_key: app.deploy_key
    known_hosts: git.known_hosts        # ssh-keyscan -p 2222 git.example.com > git.known_hosts (check it!)
```

## Edits on the host are never discarded

- While a tracked file has local edits, an update fails with `modified on the host: <files>` until you
  commit, stash or discard them by hand.
- Untracked files are left to git, which refuses a checkout that would overwrite them.

## Removing a repo (`state: absent`)

```yaml
repos:
  - path: /srv/old-app
    owner: deploy
    state: absent
```

Deletes the working tree and its deploy key, **only when nothing would be lost**. It fails with the list of
files to move away when there is a tracked file edited on the host, any file outside git except the ones
nxgans templates wrote (uploads, `storage/`, logs and other ignored files count), local commits or stashes.

- Needs `path` and `owner`.
- A template inside an absent repo is an error.
- Stop the app that writes into the tree first: the checks run right before the delete, and a file written
  in between is deleted too.
- Also delete the deploy key on GitHub when the server no longer needs it.

## Order

Deploy keys, then repos, run after `users` and before `files`, `templates`, `env_files` and `blocks`, so those
can write into the working tree, and before `compose`, so a stack built from the repo uses the new commit.

## Errors

| You see | Fix |
|---------|-----|
| `modified on the host: <files>` | commit, stash or discard those edits on the server |
| `refusing: parent directory ...` | owners/modes of the parents (root or `owner`, no group/other write) |
| a template path is tracked by the repo | remove the file from git, or write the config elsewhere |
| `Host key verification failed` from git | add `known_hosts` for a non-GitHub server |
| `Permission denied (publickey)` from git | the deploy key is not added to the repo, or the url is https |
