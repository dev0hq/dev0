#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
cd "$REPO_ROOT"

REQUIRE_SIGNING=0
for arg in "$@"; do
  case "$arg" in
    --require-signing)
      REQUIRE_SIGNING=1
      ;;
    -h|--help)
      echo "Usage: $0 [--require-signing]"
      exit 0
      ;;
    *)
      echo "ERROR: unknown argument: $arg" >&2
      exit 1
      ;;
  esac
done

FAIL=0
ok()   { printf '[OK]   %s\n' "$1"; }
warn() { printf '[WARN] %s\n' "$1"; }
fail() { printf '[FAIL] %s\n' "$1"; FAIL=1; }

# 1. Go
WANT_GO="$(awk '/^go / {print $2; exit}' go.mod)"
if command -v go >/dev/null 2>&1; then
  GO_VER="$(go version)"
  if [[ "$GO_VER" == *"go${WANT_GO}"* ]]; then
    ok "go: ${GO_VER}"
  else
    fail "go: ${GO_VER} (expected go${WANT_GO})"
  fi
else
  fail "go: missing"
fi

# 2. Node
WANT_NODE="$(tr -d '[:space:]' < .nvmrc)"
if command -v node >/dev/null 2>&1; then
  NODE_VER="$(node -v)"
  if [ "$NODE_VER" = "v${WANT_NODE}" ]; then
    ok "node: ${NODE_VER}"
  else
    fail "node: ${NODE_VER} (expected v${WANT_NODE})"
  fi
else
  fail "node: missing"
fi

# 3. wails3
WANT_WAILS="$(awk '/github\.com\/wailsapp\/wails\/v3 / {print $2; exit}' go.mod)"
if command -v wails3 >/dev/null 2>&1; then
  WAILS_VER="$(wails3 version 2>&1 | tr '\n' ' ' | sed 's/  */ /g; s/ *$//')"
  if [[ "$WAILS_VER" == *"${WANT_WAILS#v}"* ]]; then
    ok "wails3: ${WAILS_VER}"
  else
    fail "wails3: ${WAILS_VER} (expected ${WANT_WAILS})"
  fi
else
  fail "wails3: missing"
fi

# 4. golangci-lint
if command -v golangci-lint >/dev/null 2>&1; then
  GCL_VER="$(golangci-lint --version 2>&1 | head -n 1)"
  if [[ "$GCL_VER" == *"version 2."* ]]; then
    ok "golangci-lint: ${GCL_VER}"
  else
    fail "golangci-lint: ${GCL_VER} (expected v2.x)"
  fi
else
  fail "golangci-lint: missing"
fi

# 5. govulncheck
if command -v govulncheck >/dev/null 2>&1; then
  GOVULN_VER="$(govulncheck -version 2>&1 | awk '/^Scanner:/ {print $2; found=1} END {if (!found) print "installed"}')"
  ok "govulncheck: ${GOVULN_VER}"
else
  fail "govulncheck: missing"
fi

# 6. Git commit signing (non-sensitive check only)
GPGSIGN="$(git config --get commit.gpgsign 2>/dev/null || true)"
GPGFORMAT="$(git config --get gpg.format 2>/dev/null || true)"
if [ "$GPGSIGN" = "true" ]; then
  ok "git commit.gpgsign=true (gpg.format=${GPGFORMAT:-openpgp})"
elif [ "$REQUIRE_SIGNING" -eq 1 ]; then
  fail "git commit.gpgsign is '${GPGSIGN:-unset}' (required; set DEV0_SIGNING_KEY_B64 to enable SSH commit signing)"
else
  warn "git commit.gpgsign unset (set DEV0_SIGNING_KEY_B64 to enable SSH commit signing)"
fi

# 7. Workspace node_modules
for dir in frontend docs e2e; do
  if [ -d "${dir}/node_modules" ]; then
    ok "${dir}/node_modules present"
  else
    fail "${dir}/node_modules missing"
  fi
done

if [ "$FAIL" -ne 0 ]; then
  exit 1
fi
