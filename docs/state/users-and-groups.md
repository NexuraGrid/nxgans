# Users and groups

## `users`

```yaml
users:
  - name: deploy
    shell: /bin/bash
    groups: [app, www-data]
  - name: olduser
    state: absent
```

| Field | Default | Meaning |
|-------|---------|---------|
| `name` | | user name |
| `state` | `present` | `present` or `absent` |
| `shell` | left as is (the system default on create) | login shell, absolute path |
| `groups` | | supplementary groups the user must be in |

What it does:

| Situation | Command |
|-----------|---------|
| missing | `useradd -m [-s <shell>] [-G <groups>] <name>` (creates the home directory) |
| different shell | `usermod -s <shell> <name>` |
| missing from some `groups` | `usermod -aG <missing> <name>` |
| `state: absent` and the user exists | `userdel <name>` (**keeps the home directory**) |

- `groups` are **added, never removed**. To take a user out of a group, use `not_members` on the group.
- The groups in `groups` must exist: declare them in the `groups` section (created before users) or let a
  package create them.
- Passwords, UIDs and SSH keys are not managed by `users`. For `authorized_keys`, use a
  [template](templates.md) (see [password login](../connection/password-login.md#recommended-install-your-key-with-nxgans-then-drop-the-password)).

## `groups`

```yaml
groups:
  - name: app
  - name: developers
    members: [juan, ana]          # must be in the group
  - name: docker
    not_members: [juan]           # must not be in the group
  - name: legacy
    state: absent
```

| Field | Default | Meaning |
|-------|---------|---------|
| `name` | | group name |
| `state` | `present` | `present` or `absent` |
| `members` | | users added to the group (`gpasswd -a`) |
| `not_members` | | users removed from the group (`gpasswd -d`) |

- Users listed in **neither** set are left untouched (it is not an exact membership list).
- Groups to create run before `users`; memberships run after `users` (so the users exist); groups with
  `state: absent` run at the very end.
- `not_members` only sees **supplementary** members: a user whose primary group is that group still
  belongs to it.

## Example: an app user with restricted access

```yaml
groups:
  - name: app
  - name: docker
    not_members: [deploy]        # docker group = root on the host

users:
  - name: deploy
    shell: /bin/bash
    groups: [app]

files:
  - path: /srv/app
    state: directory
    owner: root
    group: app
    mode: "0750"
```

`plan` output on a fresh host:

```
  ~ group[app]: create group
  ~ user[deploy]: create user
  ~ file[/srv/app]: create directory
```

> Membership in `docker` is equivalent to root (`docker run -v /:/host ...`). Keep normal users out of it.
