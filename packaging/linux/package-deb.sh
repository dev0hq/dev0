#!/usr/bin/env bash
set -euo pipefail

# Build a Debian (.deb) package bundling dev0, dev0d, .desktop entry, and icons.
# Usage:
#   packaging/linux/package-deb.sh <tag> <arch> <dev0-bin> <dev0d-bin> <out-deb>
# Example:
#   packaging/linux/package-deb.sh v7.0.0 amd64 build/bin/dev0 build/bin/dev0d dist-release/dev0-v7.0.0-linux-amd64.deb

if [[ $# -ne 5 ]]; then
  echo "Usage: $0 <tag> <arch> <dev0-bin> <dev0d-bin> <out-deb>" >&2
  exit 1
fi

TAG="$1"
ARCH="$2"
DEV0_BIN="$3"
DEV0D_BIN="$4"
OUT_DEB="$5"

if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Invalid release tag format: $TAG" >&2
  exit 1
fi

case "$ARCH" in
  amd64|arm64) ;;
  *)
    echo "Unsupported Debian arch: $ARCH (expected amd64 or arm64)" >&2
    exit 1
    ;;
esac

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DESKTOP_FILE="${REPO_ROOT}/packaging/linux/dev0.desktop"
ICON_PNG="${REPO_ROOT}/build/appicon.png"
ICON_SVG="${REPO_ROOT}/build/icon.svg"

for req in "$DEV0_BIN" "$DEV0D_BIN" "$DESKTOP_FILE" "$ICON_PNG" "$ICON_SVG"; do
  if [[ ! -f "$req" ]]; then
    echo "Missing required file: $req" >&2
    exit 1
  fi
done

VERSION="${TAG#v}"
# Debian sorts '~' before release versions (e.g. 7.0.0~beta.1 < 7.0.0).
DEB_VERSION="${VERSION//-/\~}"

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

PKG_ROOT="${WORK_DIR}/dev0_${DEB_VERSION}_${ARCH}"
mkdir -p \
  "${PKG_ROOT}/DEBIAN" \
  "${PKG_ROOT}/usr/bin" \
  "${PKG_ROOT}/usr/share/applications" \
  "${PKG_ROOT}/usr/share/icons/hicolor/1024x1024/apps" \
  "${PKG_ROOT}/usr/share/icons/hicolor/scalable/apps"

install -m 0755 "$DEV0_BIN" "${PKG_ROOT}/usr/bin/dev0"
install -m 0755 "$DEV0D_BIN" "${PKG_ROOT}/usr/bin/dev0d"
install -m 0644 "$DESKTOP_FILE" "${PKG_ROOT}/usr/share/applications/dev0.desktop"
install -m 0644 "$ICON_PNG" "${PKG_ROOT}/usr/share/icons/hicolor/1024x1024/apps/dev0.png"
install -m 0644 "$ICON_SVG" "${PKG_ROOT}/usr/share/icons/hicolor/scalable/apps/dev0.svg"

INSTALLED_SIZE="$(du -sk "${PKG_ROOT}/usr" | awk '{print $1}')"

cat > "${PKG_ROOT}/DEBIAN/control" <<EOF
Package: dev0
Version: ${DEB_VERSION}
Section: devel
Priority: optional
Architecture: ${ARCH}
Installed-Size: ${INSTALLED_SIZE}
Depends: libc6, libgtk-4-1, libwebkitgtk-6.0-4
Maintainer: dev0hq <dev0hq@users.noreply.github.com>
Homepage: https://github.com/dev0hq/dev0
Description: Lightweight, Docker-free local and remote dev workbench
 Bundles dev0 (desktop GUI & CLI) and dev0d (per-user runtime daemon) for
 managing native pure-Go proxy, PHP, databases, Redis, Mailpit, SSH/SFTP,
 HTTP/webhooks, plugins, and PR/MR reviews.
EOF

cat > "${PKG_ROOT}/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
EOF

cat > "${PKG_ROOT}/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
EOF

chmod 0755 "${PKG_ROOT}/DEBIAN/postinst" "${PKG_ROOT}/DEBIAN/postrm"

mkdir -p "$(dirname "$OUT_DEB")"
dpkg-deb --build --root-owner-group "$PKG_ROOT" "$OUT_DEB"
echo "Built Debian package: $OUT_DEB"
