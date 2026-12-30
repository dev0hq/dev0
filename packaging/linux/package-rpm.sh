#!/usr/bin/env bash
set -euo pipefail

# Build an RPM (.rpm) package bundling dev0, dev0d, .desktop entry, and icons.
# Usage:
#   packaging/linux/package-rpm.sh <tag> <arch> <dev0-bin> <dev0d-bin> <out-rpm>
# Example:
#   packaging/linux/package-rpm.sh v12.0.0 amd64 build/bin/dev0 build/bin/dev0d dist-release/dev0-v12.0.0-linux-amd64.rpm

if [[ $# -ne 5 ]]; then
  echo "Usage: $0 <tag> <arch> <dev0-bin> <dev0d-bin> <out-rpm>" >&2
  exit 1
fi

TAG="$1"
ARCH="$2"
DEV0_BIN="$3"
DEV0D_BIN="$4"
OUT_RPM="$5"

if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Invalid release tag format: $TAG" >&2
  exit 1
fi

case "$ARCH" in
  amd64) RPM_ARCH="x86_64" ;;
  arm64) RPM_ARCH="aarch64" ;;
  *)
    echo "Unsupported RPM arch: $ARCH (expected amd64 or arm64)" >&2
    exit 1
    ;;
esac

if ! command -v rpmbuild >/dev/null 2>&1; then
  echo "rpmbuild not found on PATH (install the 'rpm' package)" >&2
  exit 1
fi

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

FULL_VERSION="${TAG#v}"
if [[ "$FULL_VERSION" == *-* ]]; then
  RPM_VERSION="${FULL_VERSION%%-*}"
  PRERELEASE="${FULL_VERSION#*-}"
  RPM_RELEASE="0.1.${PRERELEASE//-/.}"
else
  RPM_VERSION="$FULL_VERSION"
  RPM_RELEASE="1"
fi

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

RPM_TOP="${WORK_DIR}/rpmbuild"
mkdir -p \
  "${RPM_TOP}/BUILD" \
  "${RPM_TOP}/BUILDROOT" \
  "${RPM_TOP}/RPMS" \
  "${RPM_TOP}/SOURCES" \
  "${RPM_TOP}/SPECS" \
  "${RPM_TOP}/SRPMS"

cp "$DEV0_BIN" "${RPM_TOP}/SOURCES/dev0"
cp "$DEV0D_BIN" "${RPM_TOP}/SOURCES/dev0d"
cp "$DESKTOP_FILE" "${RPM_TOP}/SOURCES/dev0.desktop"
cp "$ICON_PNG" "${RPM_TOP}/SOURCES/dev0.png"
cp "$ICON_SVG" "${RPM_TOP}/SOURCES/dev0.svg"

SPEC_FILE="${RPM_TOP}/SPECS/dev0.spec"
cat > "$SPEC_FILE" <<EOF
%global debug_package %{nil}
%define __strip /bin/true
%define _build_id_links none

Name:           dev0
Version:        ${RPM_VERSION}
Release:        ${RPM_RELEASE}
Summary:        Lightweight, Docker-free local and remote dev workbench
License:        MIT
URL:            https://github.com/dev0hq/dev0
Group:          Development/Tools
AutoReqProv:    no
Requires:       gtk4, webkitgtk6.0

%description
Bundles dev0 (desktop GUI & CLI) and dev0d (per-user runtime daemon) for
managing native pure-Go proxy, PHP, databases, Redis, Mailpit, SSH/SFTP,
HTTP/webhooks, plugins, and PR/MR reviews.

%install
rm -rf %{buildroot}
install -D -m 0755 %{_sourcedir}/dev0 %{buildroot}/usr/bin/dev0
install -D -m 0755 %{_sourcedir}/dev0d %{buildroot}/usr/bin/dev0d
install -D -m 0644 %{_sourcedir}/dev0.desktop %{buildroot}/usr/share/applications/dev0.desktop
install -D -m 0644 %{_sourcedir}/dev0.png %{buildroot}/usr/share/icons/hicolor/1024x1024/apps/dev0.png
install -D -m 0644 %{_sourcedir}/dev0.svg %{buildroot}/usr/share/icons/hicolor/scalable/apps/dev0.svg

%post
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications || :
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || :
fi

%postun
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications || :
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || :
fi

%files
/usr/bin/dev0
/usr/bin/dev0d
/usr/share/applications/dev0.desktop
/usr/share/icons/hicolor/1024x1024/apps/dev0.png
/usr/share/icons/hicolor/scalable/apps/dev0.svg
EOF

rpmbuild -bb --target "${RPM_ARCH}-linux" --define "_topdir ${RPM_TOP}" "$SPEC_FILE"

BUILT_RPM="$(find "${RPM_TOP}/RPMS" -name '*.rpm' -type f | head -n 1)"
if [[ -z "$BUILT_RPM" || ! -f "$BUILT_RPM" ]]; then
  echo "Expected built RPM not found under ${RPM_TOP}/RPMS" >&2
  exit 1
fi

mkdir -p "$(dirname "$OUT_RPM")"
cp "$BUILT_RPM" "$OUT_RPM"
echo "Built RPM package: $OUT_RPM"
