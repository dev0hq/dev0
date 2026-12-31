#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
cd "$REPO_ROOT"

BASHRC="${HOME}/.bashrc"
mkdir -p "$HOME"
touch "$BASHRC"
sed -i '/case \$- in/,/esac/d' "$BASHRC" 2>/dev/null || true

persist_bashrc_line() {
  local line="$1"
  if ! grep -qxF "$line" "$BASHRC" 2>/dev/null; then
    printf '\n%s\n' "$line" >> "$BASHRC"
  fi
}

# 1. Linux Wails v3 native dependencies (needed for go vet ./..., golangci-lint, go test -race ./...)
SUDO=""
if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
  SUDO="sudo"
fi

if [ "$(uname -s)" = "Linux" ] && command -v apt-get >/dev/null 2>&1; then
  if ! command -v pkg-config >/dev/null 2>&1 || ! pkg-config --exists gtk4 webkitgtk-6.0 2>/dev/null || ! command -v rpmbuild >/dev/null 2>&1; then
    echo "==> Installing Linux Wails v3 GTK4 / WebKitGTK 6.0 headers and rpm..."
    $SUDO env DEBIAN_FRONTEND=noninteractive apt-get update -qq
    $SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      build-essential \
      desktop-file-utils \
      pkg-config \
      rpm \
      libgtk-4-dev \
      libwebkitgtk-6.0-dev
  else
    echo "==> Linux Wails v3 GTK4 / WebKitGTK 6.0 headers and rpm already present."
  fi
fi

# 2. Go toolchain pinned in go.mod
WANT_GO="$(awk '/^go / {print $2; exit}' go.mod)"
if [ -z "$WANT_GO" ]; then
  echo "ERROR: could not read Go version from go.mod" >&2
  exit 1
fi
if ! command -v go >/dev/null 2>&1; then
  echo "ERROR: go binary not found in PATH" >&2
  exit 1
fi
GOT_GO="$(GOTOOLCHAIN="go${WANT_GO}" go version)"
echo "==> Go: ${GOT_GO}"
if [[ "$GOT_GO" != *"go${WANT_GO}"* ]]; then
  echo "ERROR: expected Go ${WANT_GO}, got: ${GOT_GO}" >&2
  exit 1
fi

GOBIN_DIR="$(go env GOBIN)"
if [ -z "$GOBIN_DIR" ]; then
  GOBIN_DIR="$(go env GOPATH)/bin"
fi
mkdir -p "$GOBIN_DIR"
export PATH="${GOBIN_DIR}:${PATH}"
persist_bashrc_line "export PATH=\"${GOBIN_DIR}:\$PATH\""

# 3. Node version pinned in .nvmrc
WANT_NODE="$(tr -d '[:space:]' < .nvmrc)"
if [ -z "$WANT_NODE" ]; then
  echo "ERROR: could not read Node version from .nvmrc" >&2
  exit 1
fi
CUR_NODE="$(node -v 2>/dev/null || true)"
if [ "$CUR_NODE" != "v${WANT_NODE}" ]; then
  if [ -d /opt/nvm ]; then
    NVM_DIR="/opt/nvm"
  else
    NVM_DIR="${NVM_DIR:-$HOME/.nvm}"
  fi
  if [ -s "${NVM_DIR}/nvm.sh" ]; then
    echo "==> Ensuring Node v${WANT_NODE} via nvm (${NVM_DIR})..."
    nvm_rc=0
    set +eu
    # shellcheck source=/dev/null
    source "${NVM_DIR}/nvm.sh" && nvm install "$WANT_NODE" && nvm alias default "$WANT_NODE" >/dev/null && nvm use "$WANT_NODE" >/dev/null || nvm_rc=$?
    set -eu
    if [ "$nvm_rc" -ne 0 ]; then
      echo "ERROR: nvm failed to install/use Node v${WANT_NODE} (exit ${nvm_rc})" >&2
      exit "$nvm_rc"
    fi
    NODE_BIN_DIR="${NVM_DIR}/versions/node/v${WANT_NODE}/bin"
    if [ -d "$NODE_BIN_DIR" ]; then
      if [ -L "${NVM_DIR}/current" ] && [ -w "$NVM_DIR" ]; then
        ln -sfn "${NVM_DIR}/versions/node/v${WANT_NODE}" "${NVM_DIR}/current"
      fi
      export PATH="${NODE_BIN_DIR}:${PATH}"
      persist_bashrc_line "export PATH=\"${NODE_BIN_DIR}:\$PATH\""
    fi
  else
    node -e '
      const want = process.argv[1].split(".").map(Number);
      const got = process.versions.node.split(".").map(Number);
      for (let i = 0; i < 3; i++) {
        if ((got[i] || 0) > (want[i] || 0)) process.exit(0);
        if ((got[i] || 0) < (want[i] || 0)) process.exit(1);
      }
      process.exit(0);
    ' "$WANT_NODE" || {
      echo "ERROR: Node v${WANT_NODE} required (found ${CUR_NODE:-missing}) and nvm.sh not available" >&2
      exit 1
    }
  fi
fi
echo "==> Node: $(node -v)"

# 4. Go CLI tools: wails3, golangci-lint, govulncheck
WANT_WAILS="$(awk '/github\.com\/wailsapp\/wails\/v3 / {print $2; exit}' go.mod)"
if [ -z "$WANT_WAILS" ]; then
  echo "ERROR: could not read Wails v3 version from go.mod" >&2
  exit 1
fi
WAILS_VER_OUT="$(wails3 version 2>&1 || true)"
if ! command -v wails3 >/dev/null 2>&1 || [[ "$WAILS_VER_OUT" != *"${WANT_WAILS#v}"* ]]; then
  echo "==> Installing wails3@${WANT_WAILS}..."
  go install "github.com/wailsapp/wails/v3/cmd/wails3@${WANT_WAILS}"
else
  echo "==> wails3 ${WANT_WAILS} already installed."
fi

GOLANGCI_LINT_VER="2.16.0"
GCL_VER_OUT="$(golangci-lint --version 2>&1 || true)"
if ! command -v golangci-lint >/dev/null 2>&1 || [[ "$GCL_VER_OUT" != *"${GOLANGCI_LINT_VER}"* ]]; then
  echo "==> Installing golangci-lint v${GOLANGCI_LINT_VER}..."
  OS_NAME="$(uname -s)"
  UNAME_ARCH="$(uname -m)"
  GCL_ARCH=""
  case "$UNAME_ARCH" in
    x86_64|amd64) GCL_ARCH="amd64" ;;
    aarch64|arm64) GCL_ARCH="arm64" ;;
  esac
  if [ "$OS_NAME" = "Linux" ] && [ -n "$GCL_ARCH" ]; then
    (
      tmp="$(mktemp -d)"
      trap 'rm -rf "$tmp"' EXIT
      archive="golangci-lint-${GOLANGCI_LINT_VER}-linux-${GCL_ARCH}.tar.gz"
      checksums="golangci-lint-${GOLANGCI_LINT_VER}-checksums.txt"
      base_url="https://github.com/golangci/golangci-lint/releases/download/v${GOLANGCI_LINT_VER}"
      curl -fsSL "${base_url}/${archive}" -o "${tmp}/${archive}"
      curl -fsSL "${base_url}/${checksums}" -o "${tmp}/${checksums}"
      (cd "$tmp" && grep " ${archive}$" "$checksums" | sha256sum -c -)
      tar -xzf "${tmp}/${archive}" -C "$tmp" --strip-components=1 "golangci-lint-${GOLANGCI_LINT_VER}-linux-${GCL_ARCH}/golangci-lint"
      install -m 0755 "${tmp}/golangci-lint" "${GOBIN_DIR}/golangci-lint"
    )
  else
    go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v${GOLANGCI_LINT_VER}"
  fi
else
  echo "==> golangci-lint v${GOLANGCI_LINT_VER} already installed."
fi

GOVULNCHECK_VER="v1.11.0"
if ! command -v govulncheck >/dev/null 2>&1; then
  echo "==> Installing govulncheck@${GOVULNCHECK_VER}..."
  go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VER}"
else
  echo "==> govulncheck already installed."
fi

# 5. npm dependencies for frontend, docs, and e2e
install_npm_dir() {
  local dir="$1"
  local lock_file="${dir}/package-lock.json"
  local stamp_file="${dir}/node_modules/.dev0-lock.sha256"
  local lock_sha
  lock_sha="$(sha256sum "$lock_file" | awk '{print $1}')"
  if [ -d "${dir}/node_modules" ] && [ -f "$stamp_file" ] && [ "$(cat "$stamp_file")" = "$lock_sha" ]; then
    echo "==> ${dir}/node_modules up to date."
    return 0
  fi
  echo "==> Running npm ci in ${dir}/..."
  npm --prefix "$dir" ci --no-audit --no-fund
  printf '%s\n' "$lock_sha" > "$stamp_file"
}

install_npm_dir frontend
install_npm_dir docs
install_npm_dir e2e

# 6. Playwright Chromium for e2e
PW_DIR="${PLAYWRIGHT_BROWSERS_PATH:-$HOME/.cache/ms-playwright}"
PW_STAMP="${PW_DIR}/.dev0-chromium.sha256"
PW_SHA="$(sha256sum e2e/package-lock.json | awk '{print $1}')"
PW_BIN=""
if [ -d "$PW_DIR" ]; then
  PW_BIN="$(find "$PW_DIR" -maxdepth 4 -type f \( -name chrome -o -name headless_shell \) -print -quit 2>/dev/null || true)"
fi
if [ -f "$PW_STAMP" ] && [ "$(cat "$PW_STAMP")" = "$PW_SHA" ] && [ -n "$PW_BIN" ]; then
  echo "==> Playwright Chromium already installed."
else
  echo "==> Installing Playwright Chromium with system deps..."
  DEBIAN_FRONTEND=noninteractive npx --prefix e2e playwright install chromium --with-deps
  mkdir -p "$PW_DIR"
  printf '%s\n' "$PW_SHA" > "$PW_STAMP"
fi

# 7. Optional Git SSH commit signing wiring (DEV0_SIGNING_KEY_B64)
if [ -n "${DEV0_SIGNING_KEY_B64:-}" ]; then
  echo "==> Configuring Git SSH commit signing from DEV0_SIGNING_KEY_B64..."
  (
    umask 077
    mkdir -p "$HOME/.ssh"
    chmod 0700 "$HOME/.ssh"
    tmp_key="$HOME/.ssh/dev0_signing.tmp.$$"
    trap 'rm -f "$tmp_key"' EXIT
    printf '%s' "$DEV0_SIGNING_KEY_B64" | tr -d '[:space:]' | base64 -d > "$tmp_key"
    if [ ! -s "$tmp_key" ]; then
      echo "ERROR: DEV0_SIGNING_KEY_B64 decoded to an empty key" >&2
      exit 1
    fi
    if [ -n "$(tail -c 1 "$tmp_key" 2>/dev/null || true)" ]; then
      printf '\n' >> "$tmp_key"
    fi
    chmod 0600 "$tmp_key"
    mv -f "$tmp_key" "$HOME/.ssh/dev0_signing"
    if ssh-keygen -y -f "$HOME/.ssh/dev0_signing" > "$HOME/.ssh/dev0_signing.pub" 2>/dev/null; then
      chmod 0644 "$HOME/.ssh/dev0_signing.pub"
      signer_email="$(git config --get user.email || echo 'dev0@localhost')"
      printf '%s %s\n' "$signer_email" "$(cat "$HOME/.ssh/dev0_signing.pub")" > "$HOME/.ssh/allowed_signers"
      chmod 0600 "$HOME/.ssh/allowed_signers"
      git config --global gpg.ssh.allowedSignersFile "$HOME/.ssh/allowed_signers"
    fi
  )
  git config --global gpg.format ssh
  git config --global user.signingkey "$HOME/.ssh/dev0_signing"
  git config --global commit.gpgsign true
else
  echo "==> DEV0_SIGNING_KEY_B64 not set; skipping Git SSH commit signing setup."
fi

echo "==> dev0 remote environment bootstrap complete."
