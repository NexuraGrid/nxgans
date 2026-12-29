# Packages, Flatpak and AppImages

## `packages` (system)

```yaml
packages:
  - name: nginx                     # installed
  - name: telnet
    state: absent                   # removed
  - name: git
    version: "1:2.39.5-0+deb12u1"   # pinned (apt syntax)
```

| Field | Default | Meaning |
|-------|---------|---------|
| `name` | | package name |
| `state` | `present` | `present` or `absent` |
| `version` | | exact version to install; a different installed version is changed to it |
| `manager` | `system` | `system` (detected per host) or `flatpak` |
| `remote` | | Flatpak only |

The package manager is **detected per host**, so the same state works on mixed fleets:

| Manager | Distributions | `version` |
|---------|---------------|-----------|
| `apt-get` | Debian, Ubuntu | supported (`1.22.1-9`) |
| `dnf` | Fedora, RHEL 8+, Rocky, Alma | supported (`1.20.1` or `1.20.1-14.el9`) |
| `yum` | RHEL 7, CentOS | supported |
| `zypper` | openSUSE, SLES | supported |
| `pacman` | Arch, CachyOS, Manjaro | refused (only the repository version) |
| `apk` | Alpine | refused (only the repository version) |

Behaviour:

- **apt** lists are refreshed only when an install fails.
- **pacman** never refreshes alone (that would be a partial upgrade): keep the host up to date with
  `pacman -Syu`.
- **`absent`** removes the package (apt keeps config files).
- **Availability is checked in `plan`.** Before an install, `plan` checks that a repository has the package,
  also as a name other packages provide (`vim` on dnf, `sh` or a group such as `xorg` on pacman). A wrong
  name fails in `plan` (for example `not found in the apt package lists`). It only fails when the host's
  package lists exist and do not have it; with no lists yet (apt never updated, no pacman sync database, no
  apk index), on yum, or when the check itself errors, the install goes ahead. Version pins are not checked.
- Packages run **first**, so the same apply can install `git`, `curl`, `docker.io` or `flatpak` for the
  sections that need them.

Not supported yet: rpm versions with an epoch (`1:2.3`), and yum downgrades that exit 0 without downgrading
(see the [roadmap](../../ROADMAP.md)).

On a host with none of these managers every entry fails with
`no supported package manager found on host (need apt-get, dnf, yum, zypper, pacman or apk)`; leave
`packages` out of that host's state.

### One command for several installs

`apply` installs consecutive packages with a single command (apt, dnf, pacman). If that command
fails, it installs them one by one, so the error is reported on the package that caused it. Packages with a
`version`, removals and hosts with yum, zypper or apk keep one command per package. `plan -v` and `apply -v` list the
command of each package. A package that adds a repository (such as `epel-release`) is installed in the same
command as the following ones when those are already available without it.

## Flatpak apps (`manager: flatpak`)

```yaml
packages:
  - name: flatpak                  # the system package first
  - name: org.mozilla.firefox
    manager: flatpak               # from flathub
  - name: com.example.App
    manager: flatpak
    remote: my-remote              # must already exist on the host
  - name: org.gimp.GIMP
    manager: flatpak
    state: absent
```

- System-wide install (`flatpak install --system`); `name` is the application ID.
- `remote` defaults to `flathub`, which is added when missing. Other remotes must already exist.
- `version` is refused.
- Flatpak apps run right after system packages, so list `flatpak` itself in the same state.
- An error from `flatpak info` other than "not installed" fails the entry instead of planning an install.
- Refused on Windows.

## AppImages

```yaml
appimages:
  - name: obsidian
    url: https://github.com/obsidianmd/obsidian-releases/releases/download/v1.7.7/Obsidian-1.7.7.AppImage
    sha256: 0123456789abcdef...    # 64 hex characters, required
  - name: old-tool
    state: absent
```

| Field | Meaning |
|-------|---------|
| `name` | installed as `/opt/appimages/<name>.AppImage`, mode `0755`, owned by root |
| `state` | `present` (default) or `absent` (deletes the file) |
| `url` | must be `https://` |
| `sha256` | required; the content must match |

How it is installed:

1. Downloaded with `curl` (or `wget`) to a temporary file.
2. The sha256 is checked; **a wrong hash changes nothing**.
3. Only then it replaces the installed file.

- A different hash on the host means the file is replaced.
- A stalled download fails instead of hanging (curl: 30 s to connect, or under 1 KB/s for 60 s; wget: 60 s
  without data). The temporary file is removed on any failure, also when the session is cut.
- `/opt/appimages` must be owned by root and not writable by others; an installed file owned by another
  user is given back to root.
- Runs after `packages`, so `curl` can be installed in the same apply.
- Known limit: the `wget` fallback does not pin https on redirects (the sha256 still guards the content).

Get the hash locally: `curl -fsSL <url> | sha256sum`.

## Windows (winget)

On `os: windows` hosts, `packages` uses winget and `name` is the winget package ID. See
[Windows hosts](../windows.md#packages-winget).
