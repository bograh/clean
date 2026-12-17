#!/bin/sh
# Install clean from GitHub releases.
#
#   curl -fsSL https://raw.githubusercontent.com/bograh/clean/main/install.sh | sh
#
# Environment variables:
#   CLEAN_VERSION      version to install, e.g. v0.1.1 (default: latest release)
#   CLEAN_INSTALL_DIR  where to put the binary (default: ~/.local/bin)
set -eu

REPO="bograh/clean"
BINARY="clean"
INSTALL_DIR="${CLEAN_INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${CLEAN_VERSION:-}"

say() { printf '%s\n' "$*"; }
err() { printf 'error: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || err "'$1' is required but not installed"; }

need curl
need uname

# --- detect platform ---------------------------------------------------------
os=$(uname -s)
case "$os" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  MINGW* | MSYS* | CYGWIN*) os=windows ;;
  *) err "unsupported OS: $os" ;;
esac

arch=$(uname -m)
case "$arch" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) err "unsupported architecture: $arch" ;;
esac

# Rosetta: an x86_64 shell on Apple silicon should still get the native build.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] &&
  [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
  arch=arm64
fi

# --- resolve version ---------------------------------------------------------
if [ -z "$VERSION" ]; then
  # /releases/latest redirects to /releases/tag/<version>; no API token needed.
  url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") ||
    err "could not reach GitHub"
  VERSION=${url##*/}
  case "$VERSION" in
    v*) ;;
    *) err "no releases found for $REPO" ;;
  esac
fi
case "$VERSION" in v*) ;; *) VERSION="v$VERSION" ;; esac
num=${VERSION#v}

ext=tar.gz
[ "$os" = windows ] && ext=zip
archive="${BINARY}_${num}_${os}_${arch}.${ext}"
base="https://github.com/$REPO/releases/download/$VERSION"

# --- download & verify -------------------------------------------------------
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Downloading $BINARY $VERSION for $os/$arch..."
curl -fsSL -o "$tmp/$archive" "$base/$archive" ||
  err "download failed: $base/$archive (does version $VERSION exist?)"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" ||
  err "could not download checksums.txt"

expected=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
[ -n "$expected" ] || err "$archive not listed in checksums.txt"
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$archive" | awk '{ print $1 }')
elif command -v shasum >/dev/null 2>&1; then
  actual=$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')
else
  err "need sha256sum or shasum to verify the download"
fi
[ "$expected" = "$actual" ] || err "checksum mismatch for $archive"

# --- install -----------------------------------------------------------------
bin="$BINARY"
if [ "$os" = windows ]; then
  need unzip
  unzip -q "$tmp/$archive" -d "$tmp"
  bin="$BINARY.exe"
else
  tar -xzf "$tmp/$archive" -C "$tmp" "$BINARY"
fi

mkdir -p "$INSTALL_DIR" 2>/dev/null || true
if [ -w "$INSTALL_DIR" ]; then
  install -m 755 "$tmp/$bin" "$INSTALL_DIR/$bin" 2>/dev/null ||
    { cp "$tmp/$bin" "$INSTALL_DIR/$bin" && chmod 755 "$INSTALL_DIR/$bin"; }
else
  say "$INSTALL_DIR is not writable; using sudo"
  need sudo
  sudo mkdir -p "$INSTALL_DIR"
  sudo install -m 755 "$tmp/$bin" "$INSTALL_DIR/$bin"
fi

say "Installed $("$INSTALL_DIR/$bin" --version) to $INSTALL_DIR/$bin"

case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *)
    say ""
    say "$INSTALL_DIR is not on your PATH. Add this to your shell profile:"
    say "  export PATH=\"$INSTALL_DIR:\$PATH\""
    ;;
esac
