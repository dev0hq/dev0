# AGENTS.md

Instructions and repository map for AI coding agents working in `github.com/dev0hq/dev0`.

## Project Overview

`dev0` is a Windows-first local development workbench built with Go (`1.26.12`), Wails `v3.1.0`, Svelte `5`, and TypeScript. The GUI never runs elevated; `--sync-hosts` in `main.go` handles privileged hosts file writes, while local CA trust runs non-elevated per-user via `certutil -user`.

## Directory Map

- `main.go` — Wails v3 bootstrap (`application.New`, `Services: appSvc.Services()`, `AssetFileServerFS`), embedded `frontend/dist`, elevated CLI flag (`--sync-hosts`), `--in-process` emergency fallback bypassing `dev0d`, and dynamic `--cli` dispatch via `ModuleHost`.
- `cmd/dev0d/` — Default headless per-user runtime daemon (`main.go`) listening exclusively on a Windows Named Pipe (SDDL DACL) or `0600` Unix socket (zero TCP listener) speaking IPC Protocol v6 (`MinProtocolVersion = 5` negotiation; v4 retired).
- `internal/daemon/` — IPC Protocol v6 wire framing (`ipc.go`, `ipc_v5.go`, `ipc_v6.go`, `4-byte` big-endian length prefix, `1 MiB` cap, `DisallowUnknownFields`), `MinProtocolVersion = 5` negotiation, runtime ownership controllers (`proxy_owner.go`, `tunnel_owner.go`, `scheduler_owner.go`), `DBPoolBroker` (`db_pool_broker.go`: `db.pool.{list,evict,stats}`), `WindowSyncHub` v2 (`window_sync.go`, `window_sync_v2.go`: `window.{register,list,broadcast}`, `window.state.{set,get}`), multiplexed streaming, detachable PTY mux (`pty_mux.go`), server & event fan-out (`server.go`), client (`client.go`), platform transports (`transport_windows.go`, `transport_other.go`), and fuzz targets (`fuzz_test.go`, `fuzz_v7_test.go`).
- `internal/remote/` — Canonical `Devbox` v4 spec linked to `SSHHostID` & fail-closed SHA-256 `TrustStore` (`devbox.go`, incl. `sshHostFingerprint`), `systemd --user` / `supervisord` / `docker-compose` / `pm2` allowlisted command builders & parsers (`services.go`), live bounded redacted log streaming (`logs.go`), and loopback-only tunnel runner/validator with `confirmProd` guard (`tunnels.go`).
- `internal/proxy/` — Pure-Go reverse proxy (default web engine on fresh installs) & streaming PHP FastCGI v1 client with optional `FCGI_KEEP_CONN` pool (`server.go`, `fcgi.go`, `fcgi_pool.go`), front-controller `/index.php` fallback, atomic lock-free `RouteTable` & document-root confinement (`router.go`), dynamic SNI TLS 1.2+ with H2 ALPN & LRU cache (`tls_sni.go`), tap hook, and `FuzzProxyRouter` / `FuzzFastCGIRecord` (`fuzz_test.go`).
- `internal/app/` — Slim shell facade (`app.go`, `app_ops.go`, `shell_api.go`, `module.go` with capability interfaces `ConfigStore`/`SiteReader`/`ServiceController`/`DBResolver`/`RuntimeProvider`, `event_bus.go` typed lock-free `EventBus`, `module_host.go`, `modules.go`, `security.go`, `mod_runtime.go`, `daemon_bridge.go`, `daemon_bridge_v7.go`, `proxy_bridge.go`, `lifecycle.go`, `hotkeys.go`, `notifications.go`, `single_instance.go`, `streams.go`, `streams_http.go`, `tray.go`, `updater.go`, `windows.go`, `cli_v19.go`, `cli_v2.go` `CLIVersion: 3`, `cli_top.go`, `cli_top_watch.go`, `cli_attach.go`, `cli_vault.go`, `mcp_server.go`, `mcp_v2.go`, `mcp_db_v5.go`, `mcp_v6.go`, `mcp_policy_v7.go`, `mcp_hub.go`, `mcp_audit_store.go`, plus `arch_test.go`, `module_test.go`, `security_test.go`, `migration_v{2,3,4}_test.go`, `event_bus_test.go`, `fuzz_v7_test.go`) plus self-contained backend modules (`mod_services.go`, `mod_topology.go`, `mod_topology_v7.go`, `mod_sites.go`, `mod_sites_worktree.go`, `mod_logs.go`, `mod_logs_presets.go`, `mod_ssh.go`, `mod_db.go`, `mod_db_ops.go`, `mod_db_v2.go`, `mod_db_objects.go`, `mod_db_admin.go`, `mod_db_tx.go`, `mod_db_v6.go`, `mod_db_v7.go`, `mod_redis.go`, `mod_redis_v2.go`, `mod_redis_collections.go`, `mod_redis_streams.go`, `mod_redis_telemetry.go`, `mod_redis_v6.go`, `mod_http.go`, `mod_http_capture.go`, `mod_http_v6.go`, `mod_http_v7.go`, `mod_trace.go`, `mod_reviews.go`, `mod_terminal.go`, `mod_settings.go`, `mod_search_v2.go`, `mod_windows_v6.go`, `mod_windows_v7.go`, `mod_workspaces.go`, `mod_workspaces_overlay.go`, `mod_plugins.go`, `mod_plugins_v7.go`, `mod_remotes.go`). Every non-test Go file stays `<= 800 LOC` (`TestArchMaxGoFileLOC`, zero grandfathered entries) and every `.svelte` file stays `<= 450 LOC` (`TestArchMaxSvelteFileLOC`, zero grandfathered entries). Each module exposes its own Wails RPC struct (`ServicesAPI`, `SitesAPI`, `SSHAPI`, `DBAPI`, `RedisAPI`, `HTTPAPI`, `ReviewsAPI`, `LogsAPI`, `TerminalAPI`, `ProfilesAPI`, `WorkspacesAPI`, `PluginsAPI`, `RemotesAPI`, plus core `ShellAPI` and `RuntimeAPI`; `16` services / `569` methods / `297` models in `v7.0.0`, `36` fuzz targets). `AppVersion` lives in `internal/app/app.go`.
- `internal/config/` — `config.json` `schemaVersion: 6` sectioned layout (`schema_v6.go`, `schema_v5.go`, `schema_v4.go`, lossless v3/v4/v5 auto-migration + `config.v{3,4,5}.*.bak.json`, `< v3` rejected, read-only `ValidateFile`, `daemon.own*`, `worktrees`, `mcp.policy`, `windowSync`, `activeOverlay`), `.dev0.json` v6 workspace manifest (`workspace_v6.go`, `workspace_v5.go`, `workspace_v4.go`, v3/v4/v5 auto-adapt, `overlays`, `queriesDir`, `worktree`), `.dev0.bundle` zero-secret SHA-256 team bundles (`bundle.go`, incl. `.dev0/queries/*.sql` metadata), `.dev0.vault` `scrypt` + AES-256-GCM encrypted workspace secret bundles (`vault.go`), paths (`ResolvePaths`), `Config.Clone()`, encrypted profile sync (`encrypted.go`), and declarative `ServiceManifest` v2 loader (`services.d/*.json`, `presets.go`).
- `internal/workspace/` — Declarative workspace inspection, path-free cross-OS `.dev0.lock` v2 generation & drift detection (`lockfile.go`), `.dev0/queries/*.sql` repo SQL frontmatter parser (`queries.go`), fail-closed SHA-256 trust store (`trust.go`), and workspace doctor (`workspace.go`).
- `internal/plugins/` — Tier A declarative JSON packs (`packs.go` for `packs.d/`), Tier B out-of-process stdio JSON-RPC Plugin Protocol v5 (`manifest.go`, `rpc.go`, `protocol_v3.go`, `protocol_v4.go`, `protocol_v5.go`, `supervisor.go` for `plugins.d/`, `v5`/`v4`/`v3` fallback negotiation, `v2` shim retired), capability bridges (`capabilities.go` for `db:driver`, `db:driver:stream`, `log:parser`, `ui:panel`, `ui:tab`, `formatter:sql`, `formatter:redis`, `mcp:tool`, `http:loopback`, `read:*`), OS sandbox caps (`sandbox_windows.go`, `sandbox_other.go`), and Ed25519-verified SHA-256 registry (`registry.go`, `registry_sig.go`).
- `internal/registry/` — Generic thread-safe `Registry[T]` shared by extensible subsystems.
- `internal/winproc/` — Shared Windows process helpers (`ConfigureHiddenWindow`, `ConfigureHiddenProcessGroup`, `JobObject`, `CappedBuffer`) with non-Windows stubs.
- `internal/fsutil/` — Shared capped reads (`ReadFileCapped`, `ReadDirCapped`), atomic temp writes (`WriteAtomicTemp`), and backup naming/pruning (`UniqueBackupPath`, `PruneBackups`).
- `internal/gitlocal/` — Hardened local Git status inspection (cached), diff, branches, checkout, fetch+checkout, pull, stash, and worktrees (`gitlocal.go`, `ops.go`).
- `internal/services/` — Split managed daemon engine (`manager.go`, `env.go`, `status.go`, `supervisor.go`, `lifecycle.go`), per-site watchers (`watchers.go`), health probes/arg templating (`probes.go`), concurrent PHP pools (`php_pools.go`), and cron scheduler (`scheduler.go`).
- `internal/vhosts/` — Split `.test` site discovery (`discovery.go`), `.env` (`env.go`), hosts sync (`hosts.go`), Nginx/Caddy/Apache generation (`nginx.go`, `caddy.go`, `apache.go`, `write.go`), loopback DNS (`dns.go`), project task discovery (`tasks.go`), local CA/leaf TLS (`tls.go`), and UAC elevation helpers (`elevate_*.go`).
- `internal/downloader/` — Runtime release metadata and SHA-256 verified archive downloads.
- `internal/phpmgr/` — Installed PHP version discovery, `php.ini` patching, and ABI-checked extension DLL installs (`dlls.go`).
- `internal/db/` — Split database driver engine (`driver.go`, `sqlite.go`, `mysql.go`, `mariadb.go`, `postgres.go`, `mssql.go`, `schema.go`, `query.go`, `databases.go`, `objects.go`, `filter.go`, `tx.go`, `server_info.go`), DDL inspector & designer (`ddl.go`, `ddl_edit.go`, `ddl_designer.go`), row-level data diff/sync (`data_diff.go`), AES-256-GCM encrypted backups (`backup_enc.go`), streaming SQL dump & export (`dump.go`, `dump_advanced.go`, `export.go`, `export_rows.go`), CSV/JSON import (`import.go`, `import_data.go`), row/ER editor (`editor.go`), schema diff (`diff.go`), and production guard (`guard.go`).
- `internal/redisx/` — Cursor-based `SCAN` Redis client (`redisx.go`, `commands.go`, `cluster.go`, `redis.UniversalClient` standalone/sentinel/cluster), collections & streams (`collections.go`, `streams.go`, `streams_v2.go`), Lua/Pipeline (`lua.go`), live bounded `MONITOR` (`monitor.go`), prefix memory tree (`prefix_mem.go`), module telemetry (`modules_telemetry.go`), Pub/Sub streaming (`pubsub.go`), draft/detailed testing (`test_detailed.go`), memory/slowlog diagnostics (`stats.go`), and safe-mode helpers.
- `internal/ssh/` — Split SSH host manager (`manager.go`), read-only `~/.ssh/config` parser (`sshconfig.go`), TOFU `known_hosts` (`known_hosts.go`), client/keepalive/exec (`client.go`), port forwards (`tunnel.go`), SFTP (`sftp.go`, `sftp_edit.go`), Ed25519 keygen (`keygen.go`), and PTY sessions (`pty.go`).
- `internal/githost/` — Multi-forge PR/MR provider registry (`github.go`, `gitlab.go`, `bitbucket.go`, `gitea.go`, `azuredevops.go`, `writer.go`, `writer_providers.go`; tokens via Windows Credential Manager).
- `internal/httpclient/` — Local API request tester (`httpclient.go`), OpenAPI 3 / Postman v2.1 import & export (`import.go`, `openapi_import.go`), response extractors (`extractors.go`), response diffing (`diff.go`), GraphQL introspection & WS/SSE realtime client (`graphql.go`, `graphql_introspect.go`, `realtime.go`), collection runner/rules/vars/trace (`runner.go`, `rules.go`, `vars.go`, `trace.go`), opt-in loopback HTTP traffic inspector proxy (`capture.go`), and webhook catcher/replayer.
- `internal/share/` — Tunnel provider registry (`cloudflared`, `ngrok`, `zrok`, `localtunnel`).
- `internal/pty/` — Local Windows ConPTY shell streaming (`stream_windows.go`) and POSIX controlling PTY via `github.com/creack/pty` (`stream_other.go`).
- `internal/store/` — SQLite metadata store (`modernc.org/sqlite`) with namespaced `module_migrations` (`ApplyModuleMigrations`, `SQL()`), models, and keyring secret store (`zalando/go-keyring`).
- `internal/logs/`, `internal/ports/`, `internal/doctor/`, `internal/editors/`, `internal/importer/`, `internal/mailpit/`, `internal/scaffold/` (`scaffold.go`, `templates.go`, `wordpress.go`) — Focused single-purpose subsystems.
- `frontend/src/App.svelte` — Dynamic shell consuming `DISCOVERED_MODULES`, lazy-loading views/modals, and passing `ShellContext`. Contains zero feature-specific imports.
- `frontend/src/lib/moduleTypes.ts`, `moduleRegistry.ts`, `moduleLoader.ts` — Module contract, pure Node-testable registry helpers, and Vite `import.meta.glob('../modules/*/index.ts')` auto-discovery.
- `frontend/src/lib/invoke.ts`, `coreApi.ts`, `version.ts`, & `fallbackBoot.ts` — Multi-service Wails v3 RPC helper (native WebView bridge detection), shell/runtime APIs (`ShellAPI`, `RuntimeAPI`) backed by `@wailsio/runtime` and `frontend/bindings/`, single frontend fallback version constant, and browser-preview fallback boot payload.
- `build/Taskfile.yml`, `build/windows/Taskfile.yml`, & `lefthook.yml` — Taskfile build/packaging shortcuts (`generate:bindings`, `build:frontend`, `build:server`, `package`) and local Git hooks mirroring CI & PR hygiene.
- `docs/` — VitePress docs site (`index.md`, `configuration.md`, `architecture.md`, `migration/{v1-to-v2,v2-to-v3,v3-to-v4,v4-to-v5,v5-to-v6,v6-to-v7}.md`, `guide/{daemon,database,modules,remotes,native-proxy,workspaces,plugins,plugin-authoring,mcp}.md`, `reference/{cli,benchmarks}.md`, `public/schemas/*.{v2,v3}.schema.json`).
- `frontend/src/modules/<id>/` — Self-contained frontend modules (`index.ts`, `api.ts`, `View.svelte`, optional modal hosts), including `frontend/src/modules/remotes/` for Remote SSH Devboxes. *(v1 compatibility barrels `frontend/src/lib/backend.ts` and `frontend/src/lib/modules.ts` were retired in `v2.0.0`.)*
- `frontend/src/lib/types.ts` — Shared TypeScript interfaces with union narrowing aligned to Go JSON tags.
- `frontend/src/styles/tokens.css` — All theme tokens (`dark`, `light`, `compact`) and shared utility classes for the Quiet Graphite Workbench v4 design system. No Tailwind CSS is used.
- `frontend/src/views/` & `frontend/src/components/` — Decomposed module views (`views/{database,reviews,redis,http,settings,sites,logs,ssh,terminal}/`, each `.svelte <= 450 LOC`), including the HeidiSQL-style `views/database/` 8-tab workbench (`DbConnectionDbTree.svelte`, `DbConnectionGroupTree.svelte`, `DbConnectionSshTab.svelte`, `DbWorkspaceTabs.svelte`, `DbObjectsPane.svelte`, `DbTableDesignerPane.svelte`, `DbDataPane.svelte`, `DbQueryWorkspace.svelte`, `DbDataDiffPane.svelte`, `DbBackupsPane.svelte`, `DbServerPane.svelte`, `DbSqlActivityLog.svelte`, `DbQuickJumpDialog.svelte`, `DbTransferDialog.svelte`, `DbEncryptedRestoreDialog.svelte`, `dbGridStats.ts`), shell components (`components/shell/`), lazy-loaded CodeMirror engine (`components/ui/codeEditorEngine.ts` + `UiCodeEditor.svelte`), and shared UI primitives.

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
- Keep Windows resource objects arch-scoped as `dev0_windows_amd64.syso` and `dev0_windows_arm64.syso` (never commit an unconstrained root `dev0.syso`, which breaks macOS/Linux linking).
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
