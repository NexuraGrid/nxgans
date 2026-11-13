# nxgans roadmap 5: more package managers, ProxyCommand, directories, password login

Objective: close the four "Next" items found on the first real setup. Branch: `feat/more-package-managers` (later units on their own branches from main). Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "Soporte de pacman (Arch, CachyOS) en packages. Es lo más urgente. Es el "real problem 4": el primer plan falló con no supported package manager found on host (need apt-get, dnf or yum)".
  - S1a (assumption): pacman is detected automatically like apt/dnf/yum; install `pacman -S --noconfirm --needed`, remove `pacman -R --noconfirm`.
  - S1b (assumption): pacman cannot install an arbitrary version from the repositories, so `version` on a pacman host is a clear error, not a silent different version.
- S2: "ojo tenemos que poder manejar pacman, apt, DNF / YUM, Flatpak , AppImage, winget y esas cosas listo la idea es estar preparado apra cualquier caso". User decision: "Linux primero (Recommended)": zypper and apk join auto-detection; Flatpak and AppImage are explicit per entry; winget goes to the ROADMAP as Windows host support.
- S3: "ProxyCommand / jump hosts por SSH (Cloudflare Access, bastiones). Es el "real problem 2": ssh myserver conecta pero nxgans no, porque ignora el ProxyCommand cloudflared .... Ahora hay que abrir un túnel a mano a 127.0.0.1:2222."
- S4: "Creación de directorios en files (state: directory, con owner y mode), para no tener que hacer mkdir a mano."
- S5: "Login SSH con contraseña para cuando todavía no está configurada la llave."

## Tasks

- [x] T1 (S1) pacman in `packages` — inline — commit "feat(modules): support pacman in package module"
- [x] T2a (S2) zypper and apk auto-detected in `packages` — inline — commit "feat(modules): support zypper and apk in package module"
- [x] T2b (S2) Flatpak packages (explicit) — inline — commit "feat(modules): add flatpak apps to packages"
- [x] T2c (S2) AppImage downloads with mandatory sha256 — inline — commit "feat(modules): add appimages with mandatory sha256"
- [x] T2d (S2) ROADMAP: Windows hosts / winget — inline — same commit as T2c
- [ ] T3 (S3) SSH ProxyCommand / jump hosts — inline, high risk (security: SSH transport) → independent verifier
- [ ] T4 (S4) `files` state: directory — inline
- [ ] T5 (S5) SSH password login — inline, high risk (credentials) → independent verifier

Route evidence: sequential units, no parallel writers, no context backstop → inline.

## Log

- L1 (2026-11-13, user): "Ok hagamoslo en ese orden esas 4 cosas : [the four Next items] , ojo tenemos que poder manejar pacman, apt, DNF / YUM, Flatpak , AppImage, winget y esas cosas listo la idea es estar preparado apra cualquier caso, ya sabes comensemos por el punto 1 hasta el 4 por favor"
- L2: T1 evidence: 6 RED tests (install, installed, absent remove, absent noop, version refused, uppercase refused) failed on the old detect script; GREEN after implementation; `go vet ./...` and `go test ./...` ok. No `-y` on install to avoid Arch partial upgrades (documented). Not yet tried on the real CachyOS server.
- L3 (2026-11-13, user): chose "Linux primero (Recommended)" for S2.
- L4: T2a evidence: 8 RED tests failed, GREEN after implementation. E2E with the exact generated commands in containers: opensuse/leap:15.6 (detect zypper, install 0, rpm query, remove 0, missing 104), alpine:3.20 (detect apk, info -e 1 then 0, add/del 0), archlinux (after -Sy: install, --needed again 0, remove 0). An Arch host with an empty sync db fails with "target not found" (documented: keep hosts updated with pacman -Syu).
- L5: T2b evidence: modules.Flatpak (7 RED tests: install, installed, add missing flathub, other remote missing fails, no flatpak on host plans install, absent cases, invalid input) + 3 loader tests (order after packages, bad manager/remote/version/duplicate, manager: system default); all RED then GREEN; go test ./... ok. CLI probed in fedora:41: `--` accepted, info exit 1 when not installed, remote-add --if-not-exists idempotent, install of unknown app "Nothing matches". A full app install was not run (runtimes are hundreds of MB).
- L6: T2c evidence: 8 module RED tests (build failed), GREEN; loader tests RED proven by stashing load.go. E2E with the exact generated commands: debian:12 (curl) and alpine:3.20 (busybox wget): wrong hash exit 1 and nothing left in /opt/appimages; right hash installs mode 755 and query reports hash+755; wrong hash over an installed file keeps the old file. E2E found busybox wget has no --https-only: removed (url is validated https://, sha256 guards integrity). Risk: item 2 (downloads and installs an executable as root; sha256 + root-owned dir are the guards) → included in the end-of-feature independent verifier.
