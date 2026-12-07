#!/bin/sh
# Build this checkout and install it as `lazysail-dev`, next to (never over)
# the released `lazysail`. Only works from a git checkout of lazysail, with Go.
#
#   scripts/install-dev.sh               build and install ~/.local/bin/lazysail-dev
#   scripts/install-dev.sh --uninstall   remove it
#
# LAZYSAIL_DEV_INSTALL_DIR overrides the install directory.
#
# lazysail-dev uses the same config, proxy, CA and hosts entries as lazysail:
# there is one port 443 and one hosts file, so it is the same tool running
# newer code. It refuses `update` and `uninstall`, which would act on the
# stable install.
set -eu

NAME="lazysail-dev"
INSTALL_DIR="${LAZYSAIL_DEV_INSTALL_DIR:-$HOME/.local/bin}"

say() { printf '%s\n' "$*"; }
die() { printf 'install-dev: %s\n' "$*" >&2; exit 1; }

root=$(cd "$(dirname "$0")/.." && pwd)
grep -qx 'module github.com/jnariai/lazysail' "$root/go.mod" 2>/dev/null ||
  die "run this from a lazysail checkout (git clone https://github.com/jnariai/lazysail)"
git -C "$root" rev-parse --is-inside-work-tree >/dev/null 2>&1 ||
  die "$root is not a git checkout; clone the repository instead of downloading an archive"

case "${1:-}" in
  --uninstall)
    if [ -e "$INSTALL_DIR/$NAME" ]; then
      rm -f "$INSTALL_DIR/$NAME"
      say "✓ Removed $INSTALL_DIR/$NAME"
    else
      say "$NAME is not installed in $INSTALL_DIR"
    fi
    exit 0
    ;;
  "") ;;
  *) die "unknown option $1 (use --uninstall or nothing)" ;;
esac

command -v go >/dev/null 2>&1 || die "Go is required (https://go.dev/dl); /usr/local/go/bin must be on PATH"

version="dev-$(git -C "$root" describe --tags --always --dirty 2>/dev/null || echo unknown)"
mkdir -p "$INSTALL_DIR"
tmp="$INSTALL_DIR/.$NAME.tmp.$$"
trap 'rm -f "$tmp"' EXIT

say "Building $NAME $version from $root…"
(cd "$root" && CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X main.version=$version -X main.channel=dev" \
  -o "$tmp" ./cmd/lazysail)
chmod 0755 "$tmp"
# Rename over the old binary, so a running lazysail-dev doesn't block it.
mv -f "$tmp" "$INSTALL_DIR/$NAME"
trap - EXIT

say "✓ Installed $("$INSTALL_DIR/$NAME" version) to $INSTALL_DIR/$NAME"
case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *) say "! $INSTALL_DIR is not on your PATH; add it to ~/.bashrc or ~/.zshrc" ;;
esac
say ""
say "Run it with: $NAME"
say "Rebuild after changes by running this script again."
