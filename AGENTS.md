# AGENTS.md

Instructions and repository map for AI coding agents working in `github.com/dev0hq/dev0`.

## Project Overview

`dev0` is a Windows-first local development workbench built with Go (`1.26.0`), Wails `v2.13.0`, Svelte `5`, and TypeScript. The GUI never runs elevated; `--sync-hosts` and `--trust-ca` in `main.go` handle privileged one-shot operations.

## Directory Map

- `main.go` — Wails bootstrap, embedded `frontend/dist`, elevated CLI flags (`--sync-hosts`, `--trust-ca`), and `--cli [sites|doctor|vhosts]`.
- `internal/app/` — Domain-split Wails-bound `App` facade (`app.go`, `app_services.go`, `app_sites.go`, `app_runtime.go`, `app_logs_pty.go`, `app_ssh.go`, `app_db.go`, `app_redis.go`, `app_http.go`, `app_githost.go`, `app_profiles.go`, `security.go`) and OS startup helpers. `AppVersion` lives in `internal/app/app.go`.
- `internal/config/` — `config.json` loading/paths (`ResolvePaths`), `Config.Clone()`, encrypted profile sync (`encrypted.go`), and declarative `ServiceManifest` loader (`services.d/*.json`).
- `internal/registry/` — Generic thread-safe `Registry[T]` shared by extensible subsystems.
- `internal/winproc/` — Shared Windows process helpers (`ConfigureHiddenWindow`, `ConfigureHiddenProcessGroup`, `JobObject`, `CappedBuffer`) with non-Windows stubs.
- `internal/fsutil/` — Shared capped reads (`ReadFileCapped`, `ReadDirCapped`), atomic temp writes (`WriteAtomicTemp`), and backup naming/pruning (`UniqueBackupPath`, `PruneBackups`).
- `internal/gitlocal/` — Hardened local Git status inspection (cached), diff, branches, checkout, fetch+checkout, pull, stash, and worktrees.
- `internal/services/` — Managed daemon lifecycle (`manager.go`), per-site watchers (`watchers.go`), and health probes/arg templating (`probes.go`).
- `internal/vhosts/` — Split `.test` site discovery (`discovery.go`), `.env` (`env.go`), hosts sync (`hosts.go`), Nginx/Apache generation (`nginx.go`, `write.go`), local CA/leaf TLS (`tls.go`), and UAC elevation helpers (`elevate_*.go`).
- `internal/downloader/` — Runtime release metadata and SHA-256 verified archive downloads.
- `internal/phpmgr/` — Installed PHP version discovery and `php.ini` patching.
- `internal/db/` — Database driver registry (MySQL, PostgreSQL, SQLite), backup, dump, import, row/ER editor (`editor.go`), schema diff, and production guard.
- `internal/redisx/` — Cursor-based `SCAN` Redis client and safe-mode helpers.
- `internal/ssh/` — Split SSH host manager (`manager.go`), TOFU `known_hosts` (`known_hosts.go`), client/keepalive/exec (`client.go`), port forwards (`tunnel.go`), SFTP (`sftp.go`), and PTY sessions (`pty.go`).
- `internal/githost/` — Read-only GitHub/GitLab PR/MR provider registry (tokens via Windows Credential Manager).
- `internal/httpclient/` — Local API request tester and webhook catcher/replayer.
- `internal/share/` — Tunnel provider registry (`cloudflared`, `ngrok`).
- `internal/pty/` — Local Windows ConPTY shell streaming.
- `internal/store/` — SQLite metadata store (`modernc.org/sqlite`), models, and keyring secret store (`zalando/go-keyring`).
- `internal/logs/`, `internal/ports/`, `internal/doctor/`, `internal/editors/`, `internal/importer/`, `internal/mailpit/`, `internal/scaffold/`, `internal/tray/` — Focused single-purpose subsystems.
- `frontend/src/App.svelte` — App shell routing, global appearance/shortcuts, modal orchestration, and `TitleBar` / `LogDrawer` composition.
- `frontend/src/lib/modules.ts` — Single source of truth for rail tabs, `keepAlive` flags, Settings module toggles, and command palette entries.
- `frontend/src/lib/backend.ts` — Typed bridge wrapping generated `frontend/wailsjs/go/app/App` bindings with browser preview fallbacks.
- `frontend/src/lib/types.ts` — Shared TypeScript interfaces with union narrowing aligned to Go JSON tags.
- `frontend/src/styles/tokens.css` — All theme tokens (`dark`, `light`, `compact`) and shared utility classes. No Tailwind CSS is used.
- `frontend/src/views/` & `frontend/src/components/` — Module views (with sub-components under `views/ssh/`, `views/services/`, `views/settings/`, `views/sites/`, `views/database/`) and shared UI modals/components.

## Key Extension Points

1. **New local service:** Add a `ServiceManifest` JSON file in `%AppData%\dev0\services.d\` (or edit `BuiltInServices()` in `internal/config/services.go`).
2. **New DB driver / Git host / share provider:** Register against the package's `registry.Registry[T]` (`internal/db`, `internal/githost`, `internal/share`).
3. **New UI module:** Add one entry to `MODULE_REGISTRY` in `frontend/src/lib/modules.ts` (set `keepAlive: true` if state must survive tab switches), update the `Icon.svelte` icon union if adding a new icon, add its ID to `DefaultEnabledModules` in `internal/config/config.go` and `FALLBACK_BOOT.config.enabledModules` in `frontend/src/lib/backend.ts`, create a view in `frontend/src/views/`, and route it in `frontend/src/App.svelte`.
4. **New backend method:** Export a method on `*app.App` in the matching domain file (`app_*.go`), regenerate bindings with `wails generate module`, mirror any new request/response types in `frontend/src/lib/types.ts`, and expose the call in `frontend/src/lib/backend.ts`.

## Conventions & Rules

- Keep module imports prefixed with `github.com/dev0hq/dev0/`.
- Put OS-specific code behind `*_windows.go` and `*_other.go` build pairs so non-Windows compilation/stubs remain clean.
- Never store tokens, SSH passwords, or DB passwords in `config.json` or SQLite; use `store.SecretStore` (Windows Credential Manager).
- Never elevate the main GUI process; isolate privileged actions into explicit one-shot CLI flags in `main.go`.
- Respect `DESIGN.md`: use CSS custom properties from `frontend/src/styles/tokens.css`, keep labels plain and developer-focused, and support `system` / `dark` / `light` themes plus `compact` / `comfortable` density.
- Do not modify `frontend/dist/` or `build/bin/` by hand; both are generated and gitignored.
- Do not add a `LICENSE` file or alter copyright/author metadata without explicit user instruction.

## Verification Commands

```powershell
# Go vet & tests
go vet ./...
go test ./...

# Frontend type-check, tests & production build
cd frontend
npm run check
npm test
npm run build
cd ..

# Full desktop build (requires Wails CLI)
wails build
```

Always run `go test ./...` for Go changes and `npm run check && npm run build` inside `frontend/` for frontend changes before reporting completion.
