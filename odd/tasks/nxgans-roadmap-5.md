# nxgans roadmap 5: more package managers, ProxyCommand, directories, password login

Objective: close the four "Next" items found on the first real setup. Branch: `feat/more-package-managers` (later units on their own branches from main). Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "Soporte de pacman (Arch, CachyOS) en packages. Es lo más urgente. Es el "real problem 4": el primer plan falló con no supported package manager found on host (need apt-get, dnf or yum)".
  - S1a (assumption): pacman is detected automatically like apt/dnf/yum; install `pacman -S --noconfirm --needed`, remove `pacman -R --noconfirm`.
  - S1b (assumption): pacman cannot install an arbitrary version from the repositories, so `version` on a pacman host is a clear error, not a silent different version.
- S2: "ojo tenemos que poder manejar pacman, apt, DNF / YUM, Flatpak , AppImage, winget y esas cosas listo la idea es estar preparado apra cualquier caso". User decision: "Linux primero (Recommended)": zypper and apk join auto-detection; Flatpak and AppImage are explicit per entry; winget goes to the ROADMAP as Windows host support.
- S3: "ProxyCommand / jump hosts por SSH (Cloudflare Access, bastiones). Es el "real problem 2": ssh myserver conecta pero nxgans no, porque ignora el ProxyCommand cloudflared .... Ahora hay que abrir un túnel a mano a 127.0.0.1:2222."
  - S3a (assumption): inventory `proxy_command` (defaults or host) runs locally with `sh -c`, OpenSSH tokens %h %p %r %%; its stdin/stdout carry the SSH connection.
  - S3b (assumption): inventory `jump: [user@]host[:port]` (defaults or host), like `ssh -J`, same key and known_hosts; the bastion host key is verified.
  - S3c (assumption): host keys are always verified against `address`, also through a proxy or a bastion; both settings on one host is an error; a host route replaces the default one; `none` disables the default.
  - S3d (assumption, needed for S3 in practice): host key algorithms are chosen from the key types in known_hosts (former ROADMAP item), so a single trusted key type connects.
- S4: "Creación de directorios en files (state: directory, con owner y mode), para no tener que hacer mkdir a mano."
  - S4a (assumption): missing parents are created like `mkdir -p`; existing parents get the same root-owned check as files; a path that exists and is not a directory is an error; entries without state behave exactly as before.
- S5: "Login SSH con contraseña para cuando todavía no está configurada la llave."
  - S5a (assumption): `--ask-ssh-pass` prompts once ("SSH password: ", no echo) and `NXGANS_SSH_PASS` provides it non-interactively, mirroring `--ask-become-pass` / `NXGANS_BECOME_PASS`; the same password is used for every selected host.
  - S5b (assumption): the key is still tried first when it can be read and parsed; the password is offered next through both `password` and `keyboard-interactive` auth (many servers only enable the latter). When the key file is missing or unusable and a password was given, login uses the password only. Without a password, behavior and error messages are exactly as before.
  - S5c (assumption, safety): the password never appears on a command line, in output, or in files; host keys are still always verified; the jump host (if any) gets the same auth methods.

## Tasks

- [x] T1 (S1) pacman in `packages` — inline — commit "feat(modules): support pacman in package module"
- [x] T2a (S2) zypper and apk auto-detected in `packages` — inline — commit "feat(modules): support zypper and apk in package module"
- [x] T2b (S2) Flatpak packages (explicit) — inline — commit "feat(modules): add flatpak apps to packages"
- [x] T2c (S2) AppImage downloads with mandatory sha256 — inline — commit "feat(modules): add appimages with mandatory sha256"
- [x] T2d (S2) ROADMAP: Windows hosts / winget — inline — same commit as T2c
- [x] T3 (S3) SSH ProxyCommand / jump hosts — inline, high risk (security: SSH transport) → independent verifier — commit "feat(ssh): connect through proxy_command or a jump host"
- [x] T4 (S4) `files` state: directory — inline — commit "feat(modules): create directories with files state: directory"
- [x] T5 (S5) SSH password login — delegated (writer trigger: context backstop), high risk (credentials) → independent verifier — commit "feat(ssh): log in with a password when no key is set up"

Route evidence: sequential units, no parallel writers, no context backstop → inline.

Follow-ups (from native review advisories, not started):
- F1 (WARNING) demo `plan` on a fresh host: templates under /srv/nxgans-demo/www fail in plan because the directory is only created by apply (docs/try-on-your-server.md 1.4).
- F2 (WARNING) AppImage download has no time limit (curl/wget can hang): add a connect/overall timeout.
- F3 (SUGGESTION) wget fallback does not pin https on redirects (sha256 still guards integrity); flatpak info treats any error as "not installed"; proxyConn.Close has no direct test.

## Log

- L1 (2026-11-13, user): "Ok hagamoslo en ese orden esas 4 cosas : [the four Next items] , ojo tenemos que poder manejar pacman, apt, DNF / YUM, Flatpak , AppImage, winget y esas cosas listo la idea es estar preparado apra cualquier caso, ya sabes comensemos por el punto 1 hasta el 4 por favor"
- L2: T1 evidence: 6 RED tests (install, installed, absent remove, absent noop, version refused, uppercase refused) failed on the old detect script; GREEN after implementation; `go vet ./...` and `go test ./...` ok. No `-y` on install to avoid Arch partial upgrades (documented). Not yet tried on the real CachyOS server.
- L3 (2026-11-13, user): chose "Linux primero (Recommended)" for S2.
- L4: T2a evidence: 8 RED tests failed, GREEN after implementation. E2E with the exact generated commands in containers: opensuse/leap:15.6 (detect zypper, install 0, rpm query, remove 0, missing 104), alpine:3.20 (detect apk, info -e 1 then 0, add/del 0), archlinux (after -Sy: install, --needed again 0, remove 0). An Arch host with an empty sync db fails with "target not found" (documented: keep hosts updated with pacman -Syu).
- L5: T2b evidence: modules.Flatpak (7 RED tests: install, installed, add missing flathub, other remote missing fails, no flatpak on host plans install, absent cases, invalid input) + 3 loader tests (order after packages, bad manager/remote/version/duplicate, manager: system default); all RED then GREEN; go test ./... ok. CLI probed in fedora:41: `--` accepted, info exit 1 when not installed, remote-add --if-not-exists idempotent, install of unknown app "Nothing matches". A full app install was not run (runtimes are hundreds of MB).
- L6: T2c evidence: 8 module RED tests (build failed), GREEN; loader tests RED proven by stashing load.go. E2E with the exact generated commands: debian:12 (curl) and alpine:3.20 (busybox wget): wrong hash exit 1 and nothing left in /opt/appimages; right hash installs mode 755 and query reports hash+755; wrong hash over an installed file keeps the old file. E2E found busybox wget has no --https-only: removed (url is validated https://, sha256 guards integrity). Risk: item 2 (downloads and installs an executable as root; sha256 + root-owned dir are the guards) → included in the end-of-feature independent verifier.
- L7: T3 evidence: 8 transport RED tests (build failed) + 2 inventory RED tests, GREEN; `go test -race` ok on ssh adapter. E2E with the built binary against a real OpenSSH (debian:12 container): plan direct / proxy_command (bash /dev/tcp) / jump (bastion = same sshd) all reach the host; apply via jump then plan via proxy "no changes"; empty known_hosts rejects all three ("key is unknown"); no leftover proxy processes. E2E showed "key mismatch" with a single trusted ed25519 key on all three routes (pre-existing, also direct) → S3d added with RED test (ecdsa+ed25519 server, ed25519 trusted) and GREEN; E2E rerun with only ed25519 trusted connects on all routes. Docs: README, setup-guide 2.5/3/6/real problem 2/troubleshooting/checklist, try-on guide 1.2/1.3, demo inventory uses proxy_command.
- L8: T4 evidence: 8 module RED tests (build failed) + 1 loader RED (proven by stashing load.go), GREEN; go test ./... ok. E2E against real OpenSSH (debian:12): apply creates /srv/nxg (root 755), /srv/nxg/app (root 755), /srv/nxg/app/data (juan:juan 750); second plan "no changes"; parent owned by juan refused; existing regular file refused "exists and is not a directory". Demo state now creates /srv/nxgans-demo/www, manual mkdir step removed from the guides.
- L9: independent verifier (T1-T3 range): S1 PASS, S2 PASS, S3a-c PASS, S3d FAIL. Blocker B1: hosts trusted only via `@cert-authority` regressed (narrowed HostKeyAlgorithms drop *-cert-v01 algorithms; KeyError.Want does not mark CA keys); passes on main. Advisories taken: compound proxy_command children survived Close (now own process group, killed as a group); %h/%r not escaped (now refused with shell characters, like OpenSSH 9.6 / CVE-2023-51385). Advisories left: AppImage temp file after hangup (root 0600), AppImage owner not checked, proxy dial error takes timeout+1s. Correction: verifier regression test committed (transport_cert_test.go) + 2 tests for the advisories, all RED (injection test proved the address ran as a command) then GREEN; go test -race ./... ok; GOOS=windows vet ok.
- L10: native review lineage review-8046e20898552b0e on main..ac98865, user chose "Revisar este cambio" (granted); lenses risk/resilience/reliability; approved and acknowledged (gentle-ai.review-acknowledged/v1). Advisories recorded as F1-F3. Reviewed boundary is now ac98865. T5 delegated to a bounded writer (writer trigger: long-session context backstop).
- L11: T5 evidence (writer): RED build failure then 7 RED tests (password with missing key, keyboard-interactive, key preferred + password fallback, wrong password auth error, jump with password, CLI prompt once, env var), 2 previous-behavior tests green; GREEN 9 new tests; go vet, go test ./..., -race ssh, GOOS=windows vet ok. Parent spot check: go test -race ssh+cli ok; diff inside allowed surfaces. Parent E2E (debian:12 sshd, PasswordAuthentication only, no key file): NXGANS_SSH_PASS apply ok; wrong password fails in 3.5s "unable to authenticate"; no password keeps the old "read ssh key" error.
