#!/usr/bin/env bash
set -euo pipefail

# Build a Linux AppImage bundling dev0, dev0d, .desktop entry, and icons.
# Usage:
#   packaging/linux/package-appimage.sh <tag> <arch> <dev0-bin> <dev0d-bin> <out-appimage>
# Optional env:
#   APPIMAGETOOL — path to appimagetool binary (defaults to `appimagetool` on PATH).
# Example:
#   packaging/linux/package-appimage.sh v7.0.0 amd64 build/bin/dev0 build/bin/dev0d dist-release/dev0-v7.0.0-linux-amd64.AppImage

if [[ $# -ne 5 ]]; then
  echo "Usage: $0 <tag> <arch> <dev0-bin> <dev0d-bin> <out-appimage>" >&2
  exit 1
fi

TAG="$1"
ARCH="$2"
DEV0_BIN="$3"
DEV0D_BIN="$4"
OUT_APPIMAGE="$5"

if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Invalid release tag format: $TAG" >&2
  exit 1
fi

case "$ARCH" in
  amd64) APPIMAGE_ARCH="x86_64" ;;
  arm64) APPIMAGE_ARCH="aarch64" ;;
  *)
    echo "Unsupported AppImage arch: $ARCH (expected amd64 or arm64)" >&2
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

TOOL="${APPIMAGETOOL:-appimagetool}"
if [[ "$TOOL" != */* ]]; then
  if ! command -v "$TOOL" >/dev/null 2>&1; then
    echo "appimagetool not found (set APPIMAGETOOL or install on PATH)" >&2
    exit 1
  fi
elif [[ ! -x "$TOOL" ]]; then
  echo "APPIMAGETOOL is not executable: $TOOL" >&2
  exit 1
fi

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

APPDIR="${WORK_DIR}/dev0.AppDir"
mkdir -p \
  "${APPDIR}/usr/bin" \
  "${APPDIR}/usr/share/applications" \
  "${APPDIR}/usr/share/icons/hicolor/1024x1024/apps" \
  "${APPDIR}/usr/share/icons/hicolor/scalable/apps"

install -m 0755 "$DEV0_BIN" "${APPDIR}/usr/bin/dev0"
install -m 0755 "$DEV0D_BIN" "${APPDIR}/usr/bin/dev0d"
install -m 0644 "$DESKTOP_FILE" "${APPDIR}/dev0.desktop"
install -m 0644 "$DESKTOP_FILE" "${APPDIR}/usr/share/applications/dev0.desktop"
install -m 0644 "$ICON_PNG" "${APPDIR}/dev0.png"
install -m 0644 "$ICON_PNG" "${APPDIR}/usr/share/icons/hicolor/1024x1024/apps/dev0.png"
install -m 0644 "$ICON_SVG" "${APPDIR}/usr/share/icons/hicolor/scalable/apps/dev0.svg"
ln -sf dev0.png "${APPDIR}/.DirIcon"

cat > "${APPDIR}/AppRun" <<'EOF'
#!/bin/sh
set -eu
HERE="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
export PATH="${HERE}/usr/bin:${PATH}"
exec "${HERE}/usr/bin/dev0" "$@"
EOF
chmod 0755 "${APPDIR}/AppRun"

mkdir -p "$(dirname "$OUT_APPIMAGE")"
# Use --appimage-extract-and-run when TOOL is itself an AppImage (CI runners lack FUSE2).
export ARCH="$APPIMAGE_ARCH"
if [[ "$TOOL" == *.AppImage ]]; then
  "$TOOL" --appimage-extract-and-run "$APPDIR" "$OUT_APPIMAGE"
else
  "$TOOL" "$APPDIR" "$OUT_APPIMAGE"
fi
chmod 0755 "$OUT_APPIMAGE"
echo "Built AppImage: $OUT_APPIMAGE"
