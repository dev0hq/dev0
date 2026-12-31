# Architecture Overview

`dev0` pairs a native Go backend (`github.com/dev0hq/dev0`) and per-user **`dev0d` runtime daemon** with a Svelte 5 + TypeScript frontend over Wails `v3.1.0`. The GUI process never runs elevated.

```mermaid
flowchart TD
    Main["main.go (bootstrap, --cli v6, --mcp, --sync-hosts, --in-process)"]
    Daemon["cmd/dev0d (default per-user runtime daemon, IPC v11, live DBPoolBroker v3, unified mcpcore Hub, WindowSyncHub v3)"]
    Shell["internal/app (App, ShellAPI, RuntimeAPI, ModuleHost, EventBus, capability interfaces)"]
    Mods["Backend Modules (services, sites, logs, ssh, db, redis, http, reviews, terminal, settings, workspaces, plugins, remotes)"]
    Core["Core & Foundation (config v11, bundle, store, registry, fsutil, winproc)"]
    Sub["Subsystems (daemon, mcpcore, remote, proxy, services, vhosts, workspace, plugins v10, db, redisx, ssh, httpclient, githost ForgeV2, share, pty, ...)"]
    FE["frontend/src (App.svelte thin shell + lazy overlays + auto-discovered modules/* + views/*)"]
    Bind["frontend/bindings (wails3 generated TS RPC & models) + HandleStream"]

    Main --> Shell
    Main --> Daemon
    Daemon --> Sub
    Shell --> Mods
    Mods --> Sub
    Mods --> Core
    Sub --> Core
    FE --> Bind
    Bind --> Shell
    Bind --> Mods
```

## Key Boundaries & Hard Ceilings

1. **Acyclic DAG (`depguard` in [`.golangci.yml`](../.golangci.yml)):**
   - Packages outside `internal/app/` and `main.go` must not import `internal/app`.
   - Foundation packages (`internal/fsutil`, `internal/registry`, `internal/winproc`) must not import other `internal/*` packages.
   - Enforced by `TestArchInternalImportBoundaries` in [`internal/app/arch_test.go`](../internal/app/arch_test.go).
2. **Modular file size ceilings (`internal/app/arch_test.go`):**
   - `TestArchMaxGoFileLOC` enforces **`<= 800 LOC`** across every non-test Go source file (zero exceptions).
   - `TestArchMaxSvelteFileLOC` enforces **`<= 450 LOC`** across every `frontend/src/**/*.svelte` component.
3. **Frontend bundle & design discipline (`Quiet Graphite Workbench v4`):**
   - Eager `index.js` stays **`<= 80 kB` raw / `<= 26 kB` gzip** via lazy-loaded overlays (`CommandPalette`, `LogDrawer`, `McpApprovalModal`, `ShellPopout`, `TrayPopover`), lazy CodeMirror 6 (`codeEditorEngine`), and `vendor-bits-ui` chunking.
   - Retired v1 CSS classes are deleted from `frontend/src/styles/tokens.css`; `frontend/src/lib/types.ts` re-exports Wails v3 generated models directly as type-only bindings.
4. **Least-privilege separation:**
   - `--sync-hosts` executes as an isolated one-shot process launched via UAC only when requested (`main.go`, `internal/vhosts/elevate_windows.go`). Local CA trust runs non-elevated per-user via `certutil -user`.
5. **OS isolation & Cross-Platform:**
   - Platform-specific code lives in `*_windows.go` / `*_other.go` pairs (enforced by `TestArchWindowsOtherPairs`).
   - Windows 10/11 (`amd64`/`arm64`), macOS (`arm64`/`amd64`), and Linux (`amd64`/`arm64`) all ship `dev0` + `dev0d` release artifacts with `GOOS=linux` and `GOOS=darwin` `go vet -tags purego ./internal/...` verified on every change.
6. **Module discovery:**
   - Backend modules register once in `builtinModules()` ([`internal/app/modules.go`](../internal/app/modules.go)).
   - Frontend modules under `frontend/src/modules/<id>/index.ts` are auto-discovered via `import.meta.glob` in `frontend/src/lib/moduleLoader.ts` and organized into 4 LeftRail clusters (`Local Stack`, `Data & API`, `Remote & Shell`, `Inspect & Code`).
7. **Streaming & RPC:**
   - Typed RPC uses Wails v3 generated bindings under `frontend/bindings/`.
   - High-throughput live feeds use `HandleStream`: `pty:local`, `pty:ssh`, `logs:live`, `redis:pubsub`, `http:ws`, and `http:sse`.

See [AGENTS.md](../AGENTS.md) for the complete directory map.

## What Changed in `v12.0.0`

- **IPC v11, Schema v11 & Plugin v10:** `MinProtocolVersion = 10` (retires `v9`, exposes `ipc.v11.status` and `ipc.v11.capabilities`); lossless `v8/v9/v10 → v11` `config.json` & `.dev0.json` auto-migration with `0600` backups (retires direct `v7`, rejects `< v8`, publishes `config.v11`, `dev0.v11`, and `plugin.v10` JSON schemas); Plugin Protocol v10 (`MinPluginProtocolVersion = 8`, retires `v7`).
- **Consolidated Runtime & Headroom:** Pruned duplicate MCP SSE/session wrappers (`mcp_sse.go`) in favor of `internal/mcpcore` types directly; made local `DBPoolBroker` lazy when `dev0d` owns the data plane; packed `frontend/dist` into `embed.tar.gz` and decoupled `internal/runtimescan` from `internal/downloader`.
- **Waves 1–4 Delivered in `v12.0.0`:** End-to-end CDC streaming over `dev0d`, zero-copy `dev0_file_vtab` analytics up to `1 GiB`, CLI v6 `doctor --fail-on-err/--strict`, live POSIX Unix-socket FastCGI + TLS/H2 tests, kernel-enforced Linux `RLIMIT` / `setpriv --no-new-privs` sandbox tests, native `.rpm` packaging, field-level `.dev0.bundle` / `.dev0.vault` conflict resolution UI, and Plugin trust audit UI.

## What Changed in `v10.0.0`

- **IPC v9 & Default Daemon Ownership:** `MinProtocolVersion = 8` (retires `v7`), mandatory per-stream credits on all multiplexed streams, `daemon.ownDataPlane` & `daemon.ownMCP` enabled by default on fresh installs (`--in-process` fallback preserved), live `DBPoolBroker` v3 pools/streams inside `dev0d`, and unified Wails-free `internal/mcpcore/` Hub (Streamable HTTP `2025-03-26` / `2025-06-18` with `Last-Event-ID`, legacy `/mcp/events` retired).
- **Schema v9, Plugin v8 & CLI v5:** Lossless `v6/v7/v8 → v9` `config.json` & `.dev0.json` auto-migration with `0600` backups (retires direct `v5`, rejects `< v6`), per-workspace `activeOverlay`, and unified `service.v3.schema.json`; Plugin Protocol v8 (`MinPluginProtocolVersion = 6`, retires `v5`, mandatory Ed25519/TOFU registries, macOS sandbox); CLI v5 (`daemon stop`, `db plan-check`, `mail`, `analytics`, `schema export`).
- **Wave 0–3 Security, Data & Quality Milestones:** Closed Wave 0 P0/P1 SQL/updater/registry/proxy/parser/OOM/race issues; streaming zero-plaintext `DEV0ENC2`, MSSQL parity, zero-binary SMTP fallback & gRPC v2 live streams; streaming Parquet/NDJSON analytics, pure-Go local CDC, Timeline v2 (OTLP/Chrome-Trace), and multi-engine persisted Plan Drift; `noctx` enabled, `0` Svelte 5.63 warnings (`--fail-on-warnings`), `72` fuzz targets (`4×18`), `38` FE unit files (`216/216`), `24` E2E specs, paired signed `dev0 + dev0d` co-updates, and Cosign/Sigstore integration.

## What Changed in `v9.0.0`

- **Schema v8 & Retired `v4` / Flat Mirrors:** Lossless `v5/v6/v7 → v8` `config.json` & `.dev0.json` auto-migration adding opt-in `daemon.ownDataPlane` with atomic `0600` backups (`< v5` rejected); canonical `mcp.enabled` and `proxy.engine` only; `DEV0ENC2` write-only (preserving `DEV0ENC1` restore).
- **`dev0d` IPC Protocol v8, `DBPoolBroker` v3 & MCP Hub v4:** IPC v8 (`MinProtocolVersion = 7`, v6 retired) adds stream flow-control credits, `daemon.config.reload`, unified `SchedulerOwner` (`scheduled_jobs` + `db_backup_schedules`), POSIX `SO_PEERCRED`/`LOCAL_PEERCRED`, and PTY auto-reap TTL. Optional `DBPoolBroker` v3 hosts shared DB/Redis pools, pinned transactions, and live streams inside `dev0d`. MCP Hub v4 implements Streamable HTTP `2025-03-26` with IPC-relayed GUI approval (`ErrMCPNoGUIApprover`).
- **Plugin Protocol v7, CLI v4 & Devbox v5:** Plugin v7 (`MinPluginProtocolVersion = 5`, v4 retired) adds `db.query.stream.cancel`, flow-control credits, Ed25519 registry verification by default, and OS sandbox caps. CLI v4 retires `--legacy-json` and unifies `plugin`/`plugins`. Devbox v5 canonicalizes `env` and retires legacy `TrustSSHHostKey`.
- **Flagship `v9.0.0` Studio Capabilities (All Lazy-Loaded, `CGO_ENABLED=0`):** Unified Request-to-Data Trace Timeline (HTTP ↔ SQL ↔ Redis ↔ Logs ↔ Mailpit), pure-Go local file SQL analytics (`modernc.org/sqlite`), gRPC v2 (`.proto` schema JSON mapping + bounded server-streaming), built-in pure-Go loopback SMTP/MIME fallback with offline SPF/DKIM diagnostics & safe loopback link checks, and SQLite schema/`EXPLAIN` plan drift snapshots.

## What Changed in `v8.0.0`

- **Schema v7 & Retired `v3` Auto-Migration (`internal/config/{schema_v7,workspace_v7}.go`):** Lossless `v4/v5/v6 → v7` `config.json` auto-migration adding `daemon.ownPTY` and `daemon.ownMCP` with atomic `0600` backups (`< v4` rejected); `.dev0.json` v7 adds declarative worktree templates; `.dev0.lock` v2 only (`LockfileVersionV1` retired).
- **`dev0d` IPC Protocol v7 & Plugin Protocol v6 (`internal/daemon/`, `internal/plugins/protocol_v6.go`):** IPC v7 (`MinProtocolVersion = 6`, v5 retired) adds `DBPoolBroker` v2 (tx-protected eviction), `WindowSyncHub` v3 (lease-heartbeat locks), persistent PTY multiplexing, and optional fail-closed MCP Hub v3 (`ErrMCPNoGUIApprover`). Tier B plugins negotiate Protocol v6 (`v6`/`v5`/`v4` fallback, v3 retired) with incremental `db.query.stream.chunk` / `db.query.stream.end` streaming.
- **Data, API & Reliability Baseline:** Adds pure-Go gRPC (`mod_http_grpc.go`), SQL Explain Plan Regression Diff (`mod_db_plan_diff.go`), Redis Cluster single-shard `MONITOR` & redacted keyspace snapshot diff (`mod_redis_snapshot.go`), `DEV0ENC2` streaming backups, **`16` Wails services / `649` methods / `348` models**, **`48` sharded Go fuzz targets**, **`79/79` frontend unit tests**, and **`12` Playwright E2E specs (`39` tests)**.

## What Changed in `v7.0.0`

- **Schema v6 & Retired `v2` Auto-Migration (`internal/config/{schema_v6,workspace_v6}.go`):** Lossless `v3/v4/v5 → v6` `config.json` auto-migration (`daemon.ownProxy`, `daemon.ownTunnels`, `daemon.ownScheduler`, `worktrees`, `mcp.policy`) with atomic `0600` backups (`< v3` rejected); `.dev0.json` v6 adds `queriesDir` and `worktree` template fields; `.dev0.bundle` includes credential-free `.dev0/queries/*.sql` metadata.
- **`dev0d` IPC Protocol v6 & Plugin Protocol v5 (`internal/daemon/`, `internal/plugins/protocol_v5.go`):** IPC v6 (`MinProtocolVersion = 5`, v4 retired) adds `proxy.{status,reload}`, `tunnel.{up,down,list}`, `jobs.{list,trigger,history}`, and `WindowSyncHub` v2 (`window.state.{set,get}`). Tier B plugins negotiate Protocol v5 (`v5`/`v4`/`v3` fallback, v2 shim retired) adding `log:parser` (`log.parse`) and `db:driver:stream` (`db.query.stream`).
- **Database Pro v2 & Ephemeral Worktree Stacks (`mod_db_v7.go`, `mod_sites_worktree.go`):** FK lookup autocomplete/jump, visual multi-engine `EXPLAIN` (`confirmProd` on `ANALYZE`), `.dev0/queries/*.sql`, scheduled `DEV0ENC1` backups (keyring ref only), parameterized query prompts, pinned result tabs, and `<branch>.<site>.test` + leaf TLS + non-prod DB clone + atomic `.env` rewrite stacks launched from **Sites**, **Reviews**, or `--cli worktree`.
- **HTTP Studio v3, Request Trace, Live Plugin v4 Wiring & MCP Hub v2 (`mod_http_v7.go`, `mod_trace.go`, `mod_plugins_v7.go`, `mcp_v6.go`, `mcp_policy_v7.go`):** Insomnia v4 import/export, WS/SSE templates, Proxy Tap replay, correlated lazy `RequestTraceDrawer`, live `PluginTabHost` / SQL & Redis formatters / `mcp:tool` federation, 9 new MCP tools + 3 resources + 3 prompts, non-prod session policies, redacted JSON/CSV audit export, 60s pure-SVG topology sparklines, and saved log filter presets.
- **Cross-OS Packaging, Supply Chain, Fuzz 36 & E2E 23:** macOS `.dmg` + Homebrew cask, Linux `.AppImage` + `.deb`, SHA-pinned workflows, NSIS `3.13.0`, frontend CycloneDX SBOM, `0` npm high/critical vulns (incl. devDeps), **36** weekly Go fuzz targets, and **23/23** Playwright E2E specs.

## What Changed in `v6.0.0`

- **Schema v5, Overlays & Team Bundles (`internal/config/{schema_v5,workspace_v5,bundle}.go`, `internal/app/mod_workspaces_overlay.go`):** Lossless `v2/v3/v4 → v5` `config.json` auto-migration (`windowSync`, `activeOverlay`) with atomic `0600` backups; `.dev0.json` v5 `overlays` (`confirmProd` + `SafeMode` defaults); `.dev0.bundle` secret-free export/import with `DisallowUnknownFields`, recursive forbidden-key/credential/PEM scanning, and constant-time SHA-256 verification.
- **`dev0d` IPC Protocol v5 & Plugin Protocol v4 (`internal/daemon/`, `internal/plugins/protocol_v4.go`):** IPC v5 maintains `MinProtocolVersion = 4` negotiation and adds bounded 256-LRU `DBPoolBroker` (`db.pool.{list,evict,stats}`) plus non-blocking `WindowSyncHub` (`window.{register,list,broadcast}`). Tier B plugins negotiate Protocol v4 (`v4`/`v3`/`v2` fallback) with `ui:tab`, `formatter:sql`, `formatter:redis`, and `mcp:tool` capabilities.
- **Database Pro, Redis v2 & HTTP Studio v2:** Added MariaDB/MSSQL drivers, row-level `data_diff.go`, AES-256-GCM `backup_enc.go`, `Ctrl+P` `SearchDBCatalog`, pure `dbGridStats.ts`; Redis folders, draft testing, Lua/Pipeline runner, prefix memory tree, and bounded `MONITOR`; HTTP OpenAPI 3 / Postman v2.1 import & export, extractors, response diff, and GraphQL introspection.
- **Stack Topology, Global Search v2 & 26 Fuzz Targets:** Added `mod_topology.go` + `StackTopologyPane.svelte` layered SVG graph, `mod_search_v2.go` in `CommandPalette.svelte`, `mod_windows_v6.go` multi-window sync indicator in `ShellStatusBar.svelte`, and expanded weekly Go fuzzing from 18 to **26 targets**.

## What Changed in `v5.0.0`

- **HeidiSQL Database Workbench (`frontend/src/views/database/*`, `DatabaseView.svelte`):** Split the left sidebar into Connections & expandable Server → Databases tree only (`DbConnectionDbTree.svelte`), retired `DbTablesSidebar`, `DbBottomPane`, and `DbSchemaTable`, and introduced a right 8-tab workspace (`Database | Table | Data | Query | ER | Diff | Backups | Server`) with a collapsible `DbSqlActivityLog` strip, inline `DbTableDesignerPane` (`Columns | Indexes | Foreign Keys | Options | SQL`), `DbDataPane` (Raw `WHERE`, multi-sort, column resize, Copy As), `DbQueryWorkspace`, `DbServerPane`, and `DbTransferDialog` streaming SQL dump UI.
- **Database Core & App Modules (`internal/db/`, `internal/app/`):** Added `internal/db/{databases,objects,ddl_designer,export_rows,server_info,dump_advanced}.go`, keyed connection pools by `(connID, database)` via `WithDatabase`, added `ValidateWhereClause` + multi-column sort + optional `TotalCount`, added `internal/app/mod_db_{objects,admin}.go` RPCs (enforcing `ReadOnly` & `confirmProd`), expanded `--cli db` verbs, and added read-only MCP v5 tools in `internal/app/mcp_db_v5.go` (`db_list_databases`, `db_list_objects`, `db_table_schema`).

## What Changed in `v4.0.0`

- **Authoritative `dev0d` Runtime & IPC Protocol v4 (`cmd/dev0d`, `internal/daemon`, `internal/app/daemon_bridge.go`):** `dev0d` becomes the default per-user runtime host over Named Pipe / `0600` Unix socket (zero TCP listener) with IPC v4 capability handshakes, multiplexed event streaming, detachable PTY sessions (`64 KiB/session` scrollback ring, `dev0 --cli attach <session>`), and a bounded `25 MiB` rotating session log index (`QueryLogsV2`). Emergency `--in-process` fallback is retained through `v4.0.x`, and the tray distinguishes **Quit GUI only** from **Quit & stop stack**.
- **Native Go Proxy Default & Schema v4 (`internal/proxy`, `internal/config/{schema_v4,workspace_v4}.go`):** Fresh installs default `proxy.engine = "native"` (upgraded v3 configs preserve `nginx`/`caddy`/`apache`). `config.json` `schemaVersion: 4` consolidates `network.webServer` → `proxy.engine` and adds structured `mcp` config (`enabled`, `mode`, `port`). `.dev0.json` v4 & path-free `.dev0.lock` v2 drop `v2` schema shims. `ServiceManifest` v2 adds readiness, graceful stop signal, vault env, and memory/CPU cap fields.
- **Data, Redis, HTTP & Reviews Unification:**
  - **Database:** retires `db_query_bookmarks` (lossless migration to `saved_queries`, pre-migration `dev0.v3.*.bak.db`) and single-PK `UpdateDBRow`/`DeleteDBRow`; adds opt-in pinned session transactions (`BeginDBTx`/`CommitDBTx`/`RollbackDBTx` with 5-minute idle auto-rollback); unifies `db:driver` plugins & remote-tunneled DBs.
  - **Redis:** splits connections into dedicated `redis_connections` (zero `databaseApi` imports in Redis UI), retires duplicate `RedisSlowLog`, adds opt-in RESP3 + RedisJSON/RediSearch detection and 2s live telemetry EventBus feed (`redis:telemetry`).
  - **HTTP:** persists auth/env secrets safely via OS keyring `SecretRef` (never plaintext in SQLite/JSON/`ToCurl`), adds multi-tab request workbench and sequential Collection Runner (`dev0 --cli http run`).
  - **Reviews:** adds `ForgeV2` capability interface (cursor pagination, CI check-run diff annotations, SQLite `reviews_inbox_cache`).
- **SSH FIDO2, Canonical `Devbox` v4, Plugin Protocol v3 & SQLite MCP Audit:**
  - **SSH & Remotes:** recognizes FIDO2 `sk-*` keys and allowlisted `ProxyCommand` templates (`aws ssm`, `cloudflared access ssh`, `ssh -W`); canonical `Devbox` v4 references `SSHHostID` and pins `sshHostFingerprint` in SHA-256 trust; opt-in `allowAutoTunnel` (never auto-tunneling `production`).
  - **Plugins v3:** Ed25519-signed remote registry verification (`VerifyRegistrySignature`), bidirectional JSON-RPC 2.0 (`host.query` + `ui.panel.update`, v2 adapter shim kept for `v4.0.x`), and OS resource caps (`sandbox_windows.go`/`sandbox_other.go`).
  - **MCP Hub:** persists 1,000-row redacted `mcp_audit_log` in SQLite and fails closed on `interactive-write` when no GUI approver is connected.
- **Quiet Graphite Workbench v4 Lock & 18 Fuzz Targets:** Deleted all retired v1 CSS from `tokens.css`, locked `DESIGN.md` v4 & `docs/ui-kit.md`, trimmed `types.ts` via generated Wails bindings, cut eager `index.js` below `80 kB` / `26 kB` gz, expanded Playwright to dark/light + compact/comfortable + `768×640`/`1280×720`/`200%` zoom, added CycloneDX SBOM + SLSA build provenance in `release.yml`, and expanded weekly fuzzing to **18 targets** (`+FuzzRedisClusterCursor`, `+FuzzCollectionRunner`).

## Earlier Releases (`v1.9.0` → `v3.4.0`)

- **`v3.0.0` – `v3.4.0`:** Introduced `dev0d` IPC v3, Remote SSH Devboxes (`systemd`/`supervisord`/`docker-compose`/`pm2`), live pure-Go `native` proxy with `/index.php` front-controller & FastCGI keep-alive, interactive `dev0 top --watch`, `.dev0.vault` UI/CLI, mutating MCP tools with global approval dialog, Quiet Graphite Phases 1–4 distill across all 13 modules, and `16` weekly Go fuzz targets.
- **`v2.0.0` – `v2.5.0`:** Sectioned `config.json` v2, typed lock-free `EventBus`, narrow capability interfaces, lazy CodeMirror 6 (`codeEditorEngine`), declarative `.dev0.json` workspaces, Tier A `packs.d/` & Tier B `plugins.d/` runtime bridges, and MCP v2 resources/prompts.
- **`v1.9.0` & earlier:** Windows Job Object telemetry, PHP pools, cron scheduler, GraphQL/WS/SSE streams, SFTP inline editor, 6-forge `ReviewWriter`, and Ed25519ph updater manifests.
