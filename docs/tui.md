# Terminal UI (`nxgans tui`)

`plan` and `apply` work as always; the terminal UI is an extra, interactive way to run them.

```sh
nxgans tui -i inventory.yaml -s state.yaml [--secrets <file>]... [--age-key <file>] [--ask-ssh-pass] [--ask-become-pass]
```

It needs an interactive terminal; scripts and CI keep using `plan`/`apply`.

## Workflow

1. **Pick** all hosts, a group or one host, and press `enter` to run a plan. Nothing is changed yet. Resources
   that are read together ([how it works](how-it-works.md#speed-over-slow-links)) show up at the same time.
2. **Review** each host's changes and errors (`↑`/`↓` to scroll).
3. **Apply:** press `a` and confirm with `y`. Progress is shown per resource while it runs.

## Keys

| Key | Action |
|-----|--------|
| `enter` | run a plan for the selection |
| `↑` / `↓` | scroll |
| `a`, then `y` | apply |
| `e` | edit the inventory in `$VISUAL`, then `$EDITOR`, then `vi` |
| `esc` | discard a failed inventory edit |
| `q` | quit |
| `ctrl+c` during an apply | first warns; a second `ctrl+c` stops it (changes in progress may be left half-done) |

## Editing the inventory (`e`)

- You edit a **copy** next to the file. When you close the editor it is loaded the same way the session is
  (inventory, state and secrets), and only a copy that loads **and** changed replaces the file.
- If it does not load, the error is shown and the file stays untouched; press `e` to fix it or `esc` to
  discard your changes. If the editor fails while you fix it, your changes are kept.
- Saving writes the new content next to the file and renames it over it, so the file is never left
  half-written. It keeps the file's mode, owner and group. If the inventory is a symlink, its target is
  updated and the link stays.
- `e` is refused before the editor opens when the owner could not be kept (for example a file owned by another
  user while you are not root: `cannot keep the owner (uid …, gid …) of <file>`), or when the file has hard
  links (the other names would keep the old content).

## Passwords

Asked once, before the interface starts, and reused after an inventory edit. With `--ask-become-pass` the sudo
password is asked even if no host uses `become` yet, so hosts added by an edit get it.

## Exit code

`1` if an apply failed or was interrupted, `0` otherwise.
