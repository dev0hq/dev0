# AGENTS.md

Instructions and repository map for AI coding agents working in `github.com/dev0hq/dev0`.

## Project Overview

`dev0` is a Windows-first local development workbench built with Go (`1.26.0`), Wails `v3.1.0`, Svelte `5`, and TypeScript. The GUI never runs elevated; `--sync-hosts` in `main.go` handles privileged hosts file writes, while local CA trust runs non-elevated per-user via `certutil -user`.

## Directory Map

- `main.go` — Wails v3 bootstrap (`application.New`, `Services: appSvc.Services()`, `AssetFileServerFS`), embedded `frontend/dist`, elevated CLI flag (`--sync-hosts`), and dynamic `--cli` dispatch via `ModuleHost`.
- `internal/app/` — Slim shell facade (`app.go`, `shell_api.go`, `module.go`, `module_host.go`, `modules.go`, `security.go`, `mod_runtime.go`, `lifecycle.go`, `hotkeys.go`, `notifications.go`, `single_instance.go`, `streams.go`, `tray.go`, `updater.go`, `windows.go`, plus `arch_test.go`, `module_test.go`, `security_test.go`) plus self-contained backend modules (`mod_services.go`, `mod_sites.go`, `mod_logs.go`, `mod_ssh.go`, `mod_db.go`, `mod_redis.go`, `mod_http.go`, `mod_reviews.go`, `mod_terminal.go`, `mod_settings.go`). Each module exposes its own Wails RPC struct (`ServicesAPI`, `SitesAPI`, `SSHAPI`, `DBAPI`, `RedisAPI`, `HTTPAPI`, `ReviewsAPI`, `LogsAPI`, `TerminalAPI`, `ProfilesAPI`, plus core `ShellAPI` and `RuntimeAPI`). `AppVersion` lives in `internal/app/app.go`.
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
- `internal/store/` — SQLite metadata store (`modernc.org/sqlite`) with namespaced `module_migrations` (`ApplyModuleMigrations`, `SQL()`), models, and keyring secret store (`zalando/go-keyring`).
- `internal/logs/`, `internal/ports/`, `internal/doctor/`, `internal/editors/`, `internal/importer/`, `internal/mailpit/`, `internal/scaffold/` — Focused single-purpose subsystems.
- `frontend/src/App.svelte` — Dynamic shell consuming `DISCOVERED_MODULES`, lazy-loading views/modals, and passing `ShellContext`. Contains zero feature-specific imports.
- `frontend/src/lib/moduleTypes.ts`, `moduleRegistry.ts`, `moduleLoader.ts` — Module contract, pure Node-testable registry helpers, and Vite `import.meta.glob('../modules/*/index.ts')` auto-discovery.
- `frontend/src/lib/invoke.ts`, `coreApi.ts`, `version.ts`, & `fallbackBoot.ts` — Multi-service Wails v3 RPC helper (native WebView bridge detection), shell/runtime APIs (`ShellAPI`, `RuntimeAPI`) backed by `@wailsio/runtime` and `frontend/bindings/`, single frontend fallback version constant, and browser-preview fallback boot payload.
- `build/Taskfile.yml`, `build/windows/Taskfile.yml`, & `lefthook.yml` — Taskfile build/packaging shortcuts (`generate:bindings`, `build:frontend`, `build:server`, `package`) and local Git hooks mirroring CI & PR hygiene.
- `docs/` — Extended docs (`configuration.md`, `architecture.md`).
- `frontend/src/modules/<id>/` — Self-contained frontend modules (`index.ts`, `api.ts`, `View.svelte`, optional modal hosts).
- `frontend/src/lib/backend.ts` — Compatibility barrel composing `coreApi` + module `api.ts` exports.
- `frontend/src/lib/modules.ts` — Compatibility re-export of `moduleTypes.ts` and `moduleRegistry.ts`.
- `frontend/src/lib/types.ts` — Shared TypeScript interfaces with union narrowing aligned to Go JSON tags.
- `frontend/src/styles/tokens.css` — All theme tokens (`dark`, `light`, `compact`) and shared utility classes. No Tailwind CSS is used.
- `frontend/src/views/` & `frontend/src/components/` — Module views (with sub-components under `views/ssh/`, `views/services/`, `views/settings/`, `views/sites/`, `views/database/`) and shared UI modals/components.

## Key Extension Points

1. **New local service:** Add a `ServiceManifest` JSON file in `%AppData%\dev0\services.d\` (or edit `BuiltInServices()` in `internal/config/services.go`).
2. **New DB driver / Git host / share provider:** Register against the package's `registry.Registry[T]` (`internal/db`, `internal/githost`, `internal/share`).
3. **New full-stack module (2 steps, zero shell edits):**
   - **Backend:** Add `internal/app/mod_<id>.go` implementing `Module` (plus optional `Migrator`, `Starter`, `Bootstrapper`, `ProfileSection` / `ProfileBundleContributor`, `CLIProvider`, `RPCBinder`, `ConfigAware`), then add its constructor to `builtinModules()` in `internal/app/modules.go` and run `wails3 generate bindings -ts -d frontend/bindings`.
   - **Frontend:** Add `frontend/src/modules/<id>/{index.ts, api.ts, View.svelte}` (using `iconComponent` if adding a custom icon so `Icon.svelte` stays untouched). `moduleLoader.ts` auto-discovers it on build.
4. **New method on an existing module:** Add the exported method to that module's `<Domain>API` struct in `internal/app/mod_<id>.go`, regenerate bindings with `wails3 generate bindings -ts -d frontend/bindings`, mirror types in `frontend/src/lib/types.ts`, and expose the wrapper in `frontend/src/modules/<id>/api.ts`.

## Conventions & Rules

- Keep module imports prefixed with `github.com/dev0hq/dev0/`.
- Put OS-specific code behind `*_windows.go` and `*_other.go` build pairs so non-Windows compilation/stubs remain clean.
- Never store tokens, SSH passwords, or DB passwords in `config.json` or SQLite; use `store.SecretStore` (Windows Credential Manager).
- Never elevate the main GUI process; isolate privileged actions into explicit one-shot CLI flags in `main.go`.
- Respect `DESIGN.md`: use CSS custom properties from `frontend/src/styles/tokens.css`, keep labels plain and developer-focused, and support `system` / `dark` / `light` themes plus `compact` / `comfortable` density.
- Respect `.golangci.yml` `depguard` rules: subsystems must not import `internal/app`, and foundation packages (`internal/fsutil`, `internal/registry`, `internal/winproc`) must not import other `internal/*` packages.
- Do not modify `frontend/dist/` or `build/bin/` by hand; both are generated and gitignored.
- Do not alter copyright/author metadata or relicense `LICENSE` without explicit user instruction.

## Verification Commands

```powershell
# Go format, vet, lint, tests & headless server compile
gofmt -l .
go vet ./...
golangci-lint run --timeout=5m
go test ./...
go build -tags server -o build/bin/dev0-server-ci.exe .

# Frontend format, lint, type-check, tests & production build
cd frontend
npm run format:check
npm run lint
npm run lint:css
npm run check
npm test
npm run build
cd ..

# Regenerate Wails v3 TypeScript bindings
wails3 generate bindings -ts -d frontend/bindings

# Full desktop build (production, no console window)
go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .
```

Always run `go test ./...` for Go changes and `npm run check && npm run build` inside `frontend/` for frontend changes before reporting completion.

## End-to-End Delivery Workflow

Follow [`.agents/skills/dev0-ship/SKILL.md`](.agents/skills/dev0-ship/SKILL.md) for the full branch → implement → verify → signed commit → PR → release runbook (and [`RELEASING.md`](RELEASING.md) for release cadence and tag rules).

## PR Review

Always review every pull request (and re-review updated PRs) using [`.agents/skills/dev0-pr-review/SKILL.md`](.agents/skills/dev0-pr-review/SKILL.md) before approving or merging. It enforces read-only local safety, hygiene checks, Go/Svelte/security checklists, cross-file impact tracing in a detached worktree, confirm-before-posting, and batched GitHub review comments.
