# sudo and privileges (`become`)

Almost everything nxgans changes (packages, users, files in `/etc`, containers) needs **root**. There are two
ways to get it.

| Way | Inventory | When |
|-----|-----------|------|
| Log in as root | `user: root` (the default user) | root login over SSH is allowed (`PermitRootLogin`) |
| Log in as a normal user and use sudo | `user: admin`, `become: true` | the usual, safer setup |

## Find out how your sudo works

```sh
ssh myserver 'sudo -n true'
```

| You see | Your server | Run nxgans with |
|---------|-------------|-----------------|
| nothing | `NOPASSWD` for your user | `become: true` |
| `sudo: a password is required` | sudo asks for a password (most servers) | `become: true` and `--ask-become-pass` (or `NXGANS_BECOME_PASS`) |

## How `become` works

- Every command runs through `sudo -n` (never prompts).
- With a password, the **remote shell** reads it from stdin and passes it to sudo. It never appears on a
  command line or in uploaded files, and it is not passed to a `proxy_command`.
- The password is **checked once per host before anything runs**. A wrong one stops that host immediately
  (`the sudo password was rejected`), with no further attempts.
- `--ask-become-pass` asks once for all hosts. The prompt is `BECOME password (sudo):`.
- Files that belong to a regular user's folder, and git repos, run as that user with `runuser` (which needs
  root, so `become` or a root login is still required).

```yaml
defaults:
  user: admin
  become: true
hosts:
  - {name: web1, address: 10.0.0.5}
  - {name: legacy, address: 10.0.0.9, user: root, become: false}   # root login, no sudo
```

```sh
nxgans apply -i inventory.yaml -s state.yaml --ask-become-pass
```

> ⚠️ Many distributions **lock the account after 3 wrong sudo passwords** (`pam_faillock`, for example
> CachyOS, RHEL, Fedora). If a run says `the sudo password was rejected`, do not retry blindly. If you get
> locked, wait (usually 10 minutes) or run `faillock --reset` as root.

## Giving the SSH user passwordless sudo (optional)

If you prefer no password prompt, give **only the nxgans user** `NOPASSWD` (as root, with `visudo`):

```
# /etc/sudoers.d/admin-nxgans
admin ALL=(ALL) NOPASSWD: ALL
```

That is equivalent to root for anyone who gets that SSH key: protect the key accordingly.

## Windows

`become` is not supported on Windows hosts: connect as a member of the Administrators group
([Windows hosts](../windows.md)).

## Errors

| You see | Fix |
|---------|-----|
| `sudo needs a password on this host` | add `--ask-become-pass` |
| `the sudo password was rejected` | wrong password: stop and check it (faillock) |
| `... is not in the sudoers file` | the SSH user has no sudo; use another user or add it |
| `runuser: ... Permission denied` / `may not be used by non-root users` | a user-owned path needs root for `runuser`: set `become: true` or log in as root |
