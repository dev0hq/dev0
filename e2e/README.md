# dev0 E2E Smoke Suite

Standalone Playwright smoke tests that run against the headless `dev0-server` binary. This directory is intentionally isolated from `frontend/package.json`.

> **Security note:** `dev0-server` binds `http://127.0.0.1:18080` with **no authentication**. Keep it bound to loopback only and never expose port `18080` on a shared network.

## Prerequisites

- Go `1.26+`
- Node.js `22+`
- Built frontend assets in `frontend/dist` (`cd frontend && npm run build`)

## 1. Install Playwright (standalone, outside `frontend/`)

```powershell
# Run in a temporary directory or inside e2e/ (do not commit node_modules)
npm --prefix e2e install --no-save @playwright/test
npx --prefix e2e playwright install chromium
```

## 2. Build and start `dev0-server`

Windows PowerShell:

```powershell
Set-Location frontend
npm run build
Set-Location ..
go build -tags server -o build/bin/dev0-server.exe .
./build/bin/dev0-server.exe
```

Linux / macOS:

```bash
(cd frontend && npm run build)
go build -tags server -o build/bin/dev0-server .
./build/bin/dev0-server
```

`dev0-server` listens on `http://127.0.0.1:18080` by default (configured in `main.go`).

## 3. Run the smoke suite

In a second terminal while `dev0-server` is running:

```powershell
npx --prefix e2e playwright test --config e2e/playwright.config.mjs
```

Optional environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `E2E_BASE_URL` | `http://127.0.0.1:18080` | Target URL of the running `dev0-server` instance |
| `E2E_SCREENSHOT_DIR` | `e2e/screenshots` | Directory where smoke screenshots are written |

Example with overrides:

```powershell
$env:E2E_BASE_URL = 'http://127.0.0.1:18080'
$env:E2E_SCREENSHOT_DIR = 'build/bin/e2e-screenshots'
npx --prefix e2e playwright test --config e2e/playwright.config.mjs
```

## What `smoke.spec.mjs` checks

1. App boots cleanly with zero `console.error` or uncaught `pageerror` events and no `.fatal` startup banner.
2. Primary module rail navigates cleanly across Services, Sites, Logs, SSH, Databases, Redis, HTTP, Reviews, Terminal, Settings, and Workspaces (verifying `aria-current="page"` and visible view content).
3. `Ctrl+K` opens the Command Palette dialog, focuses the filter input, and `Escape` closes it.
4. Command Palette toggles `data-resolved-theme` between `light` and `dark`, then restores the initial theme.
