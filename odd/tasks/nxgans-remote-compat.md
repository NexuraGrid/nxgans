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
- [x] T2 (S2) become password: prompt, env, safe sudo wrapper — inline — commit "feat(become): sudo with password"

Route evidence: sequential units, no parallel writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "Vamos con la opcion 1: ..." (S2). Server facts (read-only inspection of `sshhouse`): CachyOS, login shell /bin/fish, sudo requires a password, pacman, ~20 production containers; demo must not touch them.
- L2: T1 evidence: fake SSH server now executes commands with /bin/sh (stronger than echo); RED: wrapper test failed with the raw command; GREEN 9 pkgs ok. Fish verification pending in E2E.
- L3: T2 evidence: behavioral tests with a fake sudo script + local sh transport (password never in uploaded content or argv, NOPASSWD no leak, wrong/no password → ErrAuth, exit codes pass through); RED observed; 9 pkgs ok. E2E Debian container with fish login shell + sudo password: no password → clear error; wrong → "password rejected"; right → plan/apply/plan "no changes"; password not found on disk. Added Verify (one sudo attempt per host) because pam_faillock locks after ~3 failures. x/term v0.48.0 added (accidental downgrade of x/crypto/x/term during `go get` was reverted).
- L4 (2026-11-11, user): "Ok sube todo por favor ya a github y dejame un archivo de como se hace donde me enseñes como puedo ponerlo a pruba con mi servidor y como configuro las cosas e spara seguir despues me tengo que ir pero ya mismo ayudame por favor y guardando todo en engram" → docs/try-on-your-server.md + examples/demo-server/. Not covered by an independent verifier (user asked to deliver now): pending.
