# nxgans remote compatibility: any login shell, sudo with password

Objective: make nxgans work on the user's server (fish login shell, sudo with password). Branch: `feat/remote-compat`. Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1 (found on the server): commands must work whatever the login shell is (fish observed: `/etc/os-release (línea 1): Uso no soportado de ‘=’. En fish...`). The SSH transport runs every command through POSIX `sh`.
- S2: "Vamos con la opcion 1: 1. (Recomendado) Agrego a nxgans un flag --ask-become-pass, que pide la contraseña de sudo una vez y se la pasa a sudo -S por stdin. No se cambia nada del servidor, y sirve para cualquier servidor con sudo con contraseña."
  - S2a: `--ask-become-pass` prompts once (no echo) and uses the password for every host with `become: true`.
  - S2b (assumption, safety): the password never appears on a command line, is never fed to the managed command (no leak into uploaded files even with NOPASSWD rules), and a wrong password is a clear error, not a command exit code.
  - S2c (assumption): `NXGANS_BECOME_PASS` provides the password non-interactively (CI).

## Tasks

- [x] T1 (S1) SSH transport runs commands via `sh -c` with base64 payload — inline — commit "fix(ssh): run commands through sh"
- [ ] T2 (S2) become password: prompt, env, safe sudo wrapper — inline

Route evidence: sequential units, no parallel writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "Vamos con la opcion 1: ..." (S2). Server facts (read-only inspection of `sshhouse`): CachyOS, login shell /bin/fish, sudo requires a password, pacman, ~20 production containers; demo must not touch them.
- L2: T1 evidence: fake SSH server now executes commands with /bin/sh (stronger than echo); RED: wrapper test failed with the raw command; GREEN 9 pkgs ok. Fish verification pending in E2E.
