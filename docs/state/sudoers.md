# Sudo rules (`sudoers`)

```yaml
sudoers:
  - name: juan-restart-nginx
    user: juan
    nopasswd: true
    commands:
      - /usr/bin/systemctl restart nginx
      - /usr/bin/systemctl reload nginx
  - name: ops-logs
    group: ops                     # %ops in sudoers
    commands: [/usr/bin/journalctl -u nginx]
  - name: old-rule
    state: absent
```

| Field | Meaning |
|-------|---------|
| `name` | the rule is written to `/etc/sudoers.d/nxgans-<name>` |
| `state` | `present` (default) or `absent` (deletes the file) |
| `user` **or** `group` | who gets the rule (exactly one) |
| `commands` | absolute command paths, with their exact arguments |
| `nopasswd` | `true` adds `NOPASSWD:` |

How it is written: the content is sent to a temporary file in `/etc/sudoers.d/` (a dotted name sudo
ignores), owned by `root:root` with mode `0440`, **validated with `visudo -cf`** and only then moved into
place. A rule sudo would reject is never installed. The file looks like:

```
# Managed by nxgans. Do not edit by hand.
juan ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx, /usr/bin/systemctl reload nginx
```

- `name` uses `a-z`, `0-9`, `_` and `-`. At least one command is required.
- Commands run as `root` (`ALL=(root)`). They must be absolute paths on a single line. `,` `:` `=` `\` `#` are escaped.
- **A bare path (`/usr/bin/systemctl`) allows any arguments.** `*`, `?` and `[...]` are wildcards. Always
  list the exact arguments you want to allow.
- Granting sudo on package managers (`apt`, `dnf`), editors, shells or `docker` is equivalent to root.

```
  ~ sudoers[juan-restart-nginx]: create sudo rule: juan ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx, /usr/bin/systemctl reload nginx
```
