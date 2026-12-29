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
| `E2E_WORKERS` | `2` on CI, auto locally | Parallel Playwright worker count (supports `--shard=X/Y`) |

Example with overrides:

```powershell
$env:E2E_BASE_URL = 'http://127.0.0.1:18080'
$env:E2E_SCREENSHOT_DIR = 'build/bin/e2e-screenshots'
npx --prefix e2e playwright test --config e2e/playwright.config.mjs
```

## Spec Files (30 files / 125 tests)

| Spec file | Tests | Coverage |
| --- | --- | --- |
| `smoke.spec.mjs` | 6 | Clean boot & 64px Quiet Graphite frame, 4-cluster `LeftRail` navigation, Remotes landmark check, lazy `Ctrl+K` Command Palette (`Escape` close), dark/light themes + compact/comfortable densities, and `768x640` / 200% zoom overflow guard. |
| `database.spec.mjs` | 3 | Connections-only sidebar & 8 workspace tabs, full 8-tab sweep with dark/light screenshots, and nested folder grouping, inline SSH creation, & pre-save connection test. |
| `v6.spec.mjs` | 2 | Services Stack Topology & Global Search v2 palette; Redis v2 tabs, HTTP v2 spec dialog & response sub-tabs, DB Data Diff/`Ctrl+P`, and Workspaces overlays/bundle. |
| `v7.spec.mjs` | 3 | Stack Topology v7 worktree nodes/filter/sparklines, Logs saved filter presets save/delete cycle, and StatusBar Mailpit quick-jump with dark/light + compact overflow guard. |
| `v8.spec.mjs` | 4 | Clean `v8.0.0` studio sweep (HTTP, Database, Redis), Command Palette filter/`Escape` close, Settings dark/light layout guard at `1024x680`, and shell navigation/statusbar accessibility check. |
| `worktrees.spec.mjs` | 3 | Worktree badges & sidebar filter, Launch Worktree Stack dialog domain/clone preview, and production DB refusal banner with disabled launch. |
| `backups-explain.spec.mjs` | 3 | Visual `EXPLAIN` plan & sequential scan warning, named SQL parameter prompt, and `.dev0/queries` repo SQL drawer + Backup Schedules tab. |
| `mcp-plugins.spec.mjs` | 3 | Wildcard MCP rule blocking & non-prod session rules, filtered redacted MCP audit log JSON/CSV export, and daemon ownership toggles (legacy `IPC v6` spec label) + Request Trace drawer from HTTP Traffic. |
| `updater-settings.spec.mjs` | 3 | Ed25519 trust badge & update check flow, unsigned checksum-only badge & signature error surface, and About metadata / auto-check toggle / global hotkey field. |
| `redis-studio.spec.mjs` | 3 | Redis toolbar modes & connection selector, Stats & Slowlog / Lua & Pipeline tab sweep, and filtered prefix memory pattern controls. |
| `http-studio.spec.mjs` | 3 | Keyring-backed persistent Cookie Jar dialog, REST/GraphQL/WS/SSE protocol switcher, and Multipart body builder. |
| `reviews-ci.spec.mjs` | 3 | PR list & scope switcher, structured CI Checks panel with expandable run annotations, and Files/Conversation tab switching. |
| `daemon-settings.spec.mjs` | 4 | Daemon ownership toggles (`ownProxy`, `ownTunnels`, `ownScheduler`, `ownPTY`, `ownMCP`), IPC protocol status copy, update channel selector, and MCP settings guards. |
| `grpc-graphql.spec.mjs` | 4 | Pure-Go gRPC tester pane (`Fields`/`Headers`/`Trailers`/`Raw`, cancel/timeout), GraphQL WS subscription pane, and unified HTTP tab controls. |
| `logs-alerts-plugins.spec.mjs` | 4 | Logs alert rules dialog, saved watch sets & export controls, and Plugin Tab host lifecycle. |
| `plan-diff-tx.spec.mjs` | 4 | SQL Plan Diff pane reset/comparison controls, DB pinned transaction controls (`SAVEPOINT`/isolation), and Data Diff v2 / backup keyring dialogs. |
| `redis-snapshots.spec.mjs` | 4 | Redis keyspace snapshot capture/diff table, cluster shard monitor controls, and prefix memory tree navigation. |
| `v9.spec.mjs` | 6 | Integrated `v9`-track smoke sweep across studios, settings, deprecation surfacing, flagship v9 features, and compact/dark layout guards. |
| `mail-fallback.spec.mjs` | 5 | Zero-binary pure-Go SMTP fallback workbench, inbox command palette access, unread statusbar state, narrow viewport, and tab switching. |
| `plan-drift.spec.mjs` | 5 | SQLite Plan Drift Diff workspace tab, Query/Diff round-trip, connection tree, narrow viewport, and landmark preservation. |
| `file-analytics.spec.mjs` | 5 | Pure-Go File Analytics SQL tab under Database Query workspace, overflow guards at `1280x720` and `1024x680`, and tablist persistence. |
| `grpc-streaming.spec.mjs` | 5 | Live gRPC streaming mode rendering, Reflect button presence, HTTP mode cycling (`gRPC`/`Traffic`/`Client`), and narrow viewport guards. |
| `daemon-dataplane.spec.mjs` | 5 | `daemon.ownDataPlane` toggle, IPC protocol status copy (currently asserts `/IPC v8/` pending UI text bump), enable gating, AI & MCP Hub round-trip, and narrow viewport layout. |
| `v10-readiness.spec.mjs` | 5 | Integrated `v10.0.0` readiness matrix sweep across studios, light/dark theme switching, landmarks at `1024x680`, and Settings upgrade prep. |
| `workspaces-vault.spec.mjs` | 5 | Workspaces sidebar/listbox discovery, filter search, narrow `1024x680` layout guard, and shell landmarks across Workspaces/Sites switching. |
| `remotes-matrix.spec.mjs` | 5 | Remotes empty/populated devbox matrix, single `main` landmark check, sidebar filtering, `Sync`/`New devbox` toolbar actions, and narrow `1024x680` guard. |
| `plugins-registry.spec.mjs` | 5 | Plugins/Packs/Registry tablist sweep, mocked approved plugin card rendering, narrow `1024x680` layout guard, and shell landmark preservation. |
| `terminal-workspace.spec.mjs` | 5 | Terminal toolbar/command input, split pane controls, text entry safety, narrow `1024x680` layout guard, and navigation return check. |
| `ssh-hosts.spec.mjs` | 5 | Saved SSH sessions sidebar, mock host listing, filter & clear cycle, empty host list state, and narrow `1024x680` layout guard. |
| `sites-discovery.spec.mjs` | 5 | Discovered local sites rendering, filter & empty state, narrow `1024x680` guard, and light/dark theme overflow checks. |
