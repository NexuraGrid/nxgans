#!/bin/sh
# Installs the nxgans binary for this machine (Linux or macOS):
#
#   curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh
#
# Environment:
#   NXGANS_INSTALL_DIR  where to put nxgans (default: /usr/local/bin as root,
#                       ~/.local/bin otherwise)
#   NXGANS_BASE_URL     where to download from (default: https://nxgans.nexuragrid.com)
#
# Running it again updates nxgans in place. Everything runs inside main, so a
# download cut halfway through runs nothing.
set -eu

say() { printf 'nxgans: %s\n' "$*" >&2; }
fail() { say "$*"; exit 1; }

fetch() {
  if command -v curl > /dev/null 2>&1; then
    curl -fsSL --retry 3 --connect-timeout 30 -o "$2" "$1" || fail "download failed: $1"
  elif command -v wget > /dev/null 2>&1; then
    wget -q --tries=3 --timeout=60 -O "$2" "$1" || fail "download failed: $1"
  else
    fail "curl or wget is required"
  fi
}

sha256() {
  if command -v sha256sum > /dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum > /dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    fail "sha256sum or shasum is required to check the download"
  fi
}

main() {
  base=${NXGANS_BASE_URL:-https://nxgans.nexuragrid.com}
  base=${base%/}

  case $(uname -s) in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "unsupported system $(uname -s); on Windows run: npm i -g $base/download" ;;
  esac
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "unsupported architecture $(uname -m)" ;;
  esac

  if [ -n "${NXGANS_INSTALL_DIR:-}" ]; then
    dir=$NXGANS_INSTALL_DIR
  elif [ "$(id -u)" = 0 ]; then
    dir=/usr/local/bin
  else
    dir=$HOME/.local/bin
  fi

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 130' INT TERM

  say "downloading nxgans for $os/$arch from $base"
  fetch "$base/bin/$os-$arch/nxgans" "$tmp/nxgans"
  fetch "$base/bin/SHA256SUMS" "$tmp/SHA256SUMS"

  # Catches a truncated or corrupted download (both files come from the same server).
  want=$(awk -v f="$os-$arch/nxgans" '$2 == f {print $1}' "$tmp/SHA256SUMS")
  [ -n "$want" ] || fail "no checksum for $os-$arch in $base/bin/SHA256SUMS"
  got=$(sha256 "$tmp/nxgans")
  [ "$got" = "$want" ] || fail "checksum mismatch for $os-$arch/nxgans (got $got, want $want)"

  mkdir -p "$dir" || fail "cannot create $dir (set NXGANS_INSTALL_DIR or run as root)"
  # Copy next to the target, then rename: a running nxgans is never half-written.
  cp "$tmp/nxgans" "$dir/.nxgans.$$" || fail "cannot write to $dir (set NXGANS_INSTALL_DIR or run as root)"
  chmod 0755 "$dir/.nxgans.$$"
  mv -f "$dir/.nxgans.$$" "$dir/nxgans"

  say "installed $("$dir/nxgans" -V) to $dir/nxgans"
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) say "$dir is not in your PATH; add it, for example: export PATH=\"$dir:\$PATH\"" ;;
  esac
}

main "$@"
