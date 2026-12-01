# Deploying the installer site with nxgans

`inventory.yaml` and `state.yaml` keep the [installer site](../installer/README.md) on a server at one
release: a clone of this repository (`/srv/nxgans` in the example) is checked out at the tag in `ref`, and
the `nxgans-installer` compose stack is built from it
(`docker compose -p nxgans-installer -f deploy/installer/compose.yml up -d --build`). The binaries it serves
then report exactly that tag in `nxgans -V`.

The repository holds only `inventory.example.yaml` and `state.example.yaml`. Your real `inventory.yaml` and
`state.yaml` (your server's address, user and paths) stay on your machine: git ignores them, like the
secrets.

Run every command from this folder.

## One-time setup

0. **Your inventory and state**:

   ```sh
   cp inventory.example.yaml inventory.yaml   # set address, user, and proxy_command or jump
   cp state.example.yaml state.yaml           # set path and owner (and ref)
   ```

1. **Deploy key** (read-only, only for this repo; GitHub does not let two repos share a deploy key):

   ```sh
   ssh-keygen -t ed25519 -N '' -C 'nxgans nexuragrid nxgans (read-only)' -f deploy_key
   gh repo deploy-key add deploy_key.pub -R NexuraGrid/nxgans -t "nxgans nexuragrid"
   gh repo deploy-key list -R NexuraGrid/nxgans      # must say read-only
   ```

2. **Secrets**: only the deploy key.

   ```sh
   umask 077
   { echo "nxgans:"; echo "  deploy_key: |"; sed 's/^/    /' deploy_key; } > nxgans.secrets.yaml
   rm deploy_key deploy_key.pub
   ```

   Optionally encrypt it: `nxgans secrets encrypt -R .age-recipients -o nxgans.secrets.yaml.age nxgans.secrets.yaml`.

3. **First plan** (changes nothing):

   ```sh
   nxgans plan -i inventory.yaml -s state.yaml --secrets nxgans.secrets.yaml --ask-become-pass
   ```

   Expected on the first run: the deploy key is installed, `origin` is set to
   `git@github.com:NexuraGrid/nxgans.git`, the tree is checked out detached at the tag, and
   `compose[nxgans-installer]: create stack from repo ... at <commit>`. The project name is the one the
   running container already uses, so compose replaces that container instead of starting a second one.

4. **Apply**:

   ```sh
   nxgans apply -i inventory.yaml -s state.yaml --secrets nxgans.secrets.yaml --ask-become-pass
   curl -s https://nxgans.nexuragrid.com/version      # the tag in ref
   ```

## Every release

```sh
git tag -a v1.3.0 -m "v1.3.0" && git push origin v1.3.0   # from an up-to-date main
```

Change `ref:` in `state.yaml` to the new tag, then run `plan` and `apply` as above. `plan` shows
`update <old> -> <new>` for the repo and `rebuild stack` for the installer.

## Notes

- Run `apply` with nxgans v1.2.0 or newer (`nxgans -V`): older builds fetch the tag without creating it in
  the clone, and the binaries then report `dev`.
- `ref` is a tag on purpose: a branch such as `main` would make the binaries report `vX.Y.Z-dev` as soon as
  a commit lands after the last tag.
- The tree is checked out **detached**: do not `git pull` by hand on the server; nxgans updates it.
  Files edited by hand on the server make the update fail with `modified on the host: <files>`, and any file
  in the tree that git does not ignore makes the binaries report `-dirty`.
- Deploy keys must be enabled for the NexuraGrid organization (they already are, for nxgnotes).
