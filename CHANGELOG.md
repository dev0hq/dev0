# Changelog

All notable changes to `dev0` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [12.0.0] - 2026-12-30

Major release consolidating Waves 1–5: **IPC Protocol v11** (`MinProtocolVersion = 10`, retires `v9`), **`config.json` & `.dev0.json` `schemaVersion: 11`** (`v8/v9/v10 → v11`, retires direct `v7` migration, rejects `< v8`), **Plugin Protocol v10** (`MinPluginProtocolVersion = 8`, retires `v7`), pruned duplicate MCP SSE/session wrappers in favor of `internal/mcpcore`, lazy local `DBPoolBroker`, pre-gzipped `embed.tar.gz` binary headroom, end-to-end CDC streaming over `dev0d`, zero-copy `dev0_file_vtab` analytics up to `1 GiB`, CLI v6 `doctor --fail-on-err/--strict`, POSIX Unix-socket FastCGI & Linux sandbox enforcement tests, native `.rpm` packaging, field-level `.dev0.bundle` / `.dev0.vault` conflict resolution UI, and Plugin trust audit UI.

### Breaking Changes

- **IPC Protocol v11 (`MinProtocolVersion = 10`, retires `v9`):** Rejects IPC `v9` and older with an upgrade-via-`v11.x` hint; adds `ipc.v11.status` and `ipc.v11.capabilities` and drops `ipc.v8`/`ipc.v9` from `Server.Capabilities()`.
- **`config.json` & `.dev0.json` `schemaVersion: 11` (retires direct `v7` migration, rejects `< v8`):** Losslessly auto-migrates `v8`/`v9`/`v10` → `v11` with atomic `0600` backups (`config.v{8,9,10}.*.bak.json`, `.dev0.v{8,9,10}.*.bak.json`); removes `schema_v7.go`; publishes `config.v11.schema.json`, `dev0.v11.schema.json`, and `plugin.v10.schema.json`.
- **Plugin Protocol v10 (`MinPluginProtocolVersion = 8`, retires `v7`):** Rejects `v7` (`ErrPluginProtocolV7Retired`); negotiates `v8`–`v10` (`[8, 9, 10]` in `plugin.v10.schema.json`).
- **Consolidated MCP runtime & lazy `DBPoolBroker`:** Deleted `internal/app/mcp_sse.go` and duplicate session/notification wrappers in `internal/daemon` and `internal/app` in favor of `internal/mcpcore` types directly; initialized `DBModule.poolBroker` lazily via `ensureLocalPoolBroker()`.

### Added (Waves 2–4)

- **End-to-end CDC streaming over `dev0d`:** Hardened `cmd/dev0d/cdc_wiring.go` with `CheckOwned` ownership gating (`ErrDataPlaneNotOwned`), serialized `db.cdc.poll`, atomic session counters/status, and Postgres replication DSN construction; added `daemon_bridge_cdc.go` and `mod_db_cdc_dataplane.go` to pump credit-controlled `db.cdc.event` streams onto `db:cdc-event` with transparent in-process/`--in-process` fallback; updated `DbLiveChangesPane.svelte` (with extracted `cdcHelpers.ts`) to subscribe to live Wails events and display transport/mode badges.
- **Zero-copy file analytics (`dev0_file_vtab`):** Routed `RunFileAnalyticsQuery` through `RunFileAnalyticsVtabQuery` by default (`Mode: "auto" | "vtab" | "ingest"` + CLI `--mode`), lifted streaming vtab and inspect caps to `1 GiB` (`MaxAnalyticsVtabFileBytes`), added bounded JSONL schema sampling, `redis_jsonl` instant detection, mid-scan cancellation checks, atomic scan telemetry (`EngineMode`, `ZeroCopy`, `Spilled`, `RowsScanned`, `BytesRead`), and `> 64 MiB` CSV/JSONL/Parquet benchmarks & bounded-heap regression tests; updated `DbFileAnalyticsPane.svelte` and `DbFileAnalyticsTable.svelte` with engine mode selection and live telemetry badges.
- **Headless CLI v6 `doctor` & end-to-end checks:** Added `--fail-on-err`, `--strict`, and unknown-flag rejection to `dev0 --cli doctor` (preserving the full JSON report on exit `1`), plus extended doctor checks for daemon IPC protocol floor, config schema floor, and plugin signature policy (`Ed25519` / `Cosign` / `TOFU SHA-256`).
- **Linux/macOS Unix-socket FastCGI & proxy integration tests:** Added `internal/proxy/fcgi_integration_other_test.go` (`!windows`) covering end-to-end HTTPS (TLS 1.2+ SNI / HTTP/2 ALPN) → `proxy.Server` → `unix://` FastCGI (front-controller `/index.php`, `POST` `STDIN`, static passthrough, `.env`/traversal rejection), `KeepAlive` pooling & dead-socket recovery, and concurrent HTTP/2 `Reload` switching between TCP and `unix://` backends.
- **Linux plugin sandbox hardening & live enforcement tests:** Defaulted `CPUTimeLimitSec` to `3600` (`DefaultPluginCPUTimeLimitSec`) across POSIX/Windows sandboxes; updated `internal/plugins/prlimit_linux.go` to irreversibly clamp both `Cur` and `Max` via `SYS_PRLIMIT64`, return joined `unix.Prlimit` errors, and wrap Linux child launches with `setpriv --no-new-privs --` (when available) so uncooperative non-Go binaries inherit `PR_SET_NO_NEW_PRIVS`; added `internal/plugins/prlimit_linux_test.go` verifying `/proc/<pid>/limits`, `/proc/<pid>/status` `NoNewPrivs: 1`, cooperative `ApplySelfRLimitFromEnv`, and kernel `RLIMIT_CPU` termination.
- **Linux `.rpm` packaging:** Added `packaging/linux/package-rpm.sh` using native `rpmbuild` (mapping `amd64`/`arm64` → `x86_64`/`aarch64`, prerelease `0.1.<pre>` releases, `gtk4` / `webkitgtk6.0` deps) and wired `.rpm` build, inspection, and `stage-release` checks into `.github/workflows/release.yml` and `scripts/bootstrap-remote-env.sh`.
- **Team sync conflict resolution UX (`.dev0.bundle` & `.dev0.vault`):** Added field-level `changes` drift chips (fixing missing DB/Redis `folder` drift and surfacing read-only active workspace manifest / `.dev0/queries/*.sql` entries), `ImportDev0BundleWithOptions` (`overwrite | skip | keep_both`, `onlyIds`, `skipIds`, `skipped`), and `UnsealWorkspaceVaultWithOptions` (`overwrite | keep_local | merge`, `keepRemoved`, `selectedKeys`); extracted `WorkspaceBundleDiffList.svelte` (removing the `.slice(0, 12)` truncation with section filter pills, conflict policy selector, and per-item checkboxes); extended `WorkspacesVaultManageTabs.svelte` to reconcile vault diffs selectively into the OS keyring while clearing passphrases on mode switch, apply, close, and destroy; removed stale `as unknown as` casts in `frontend/src/modules/workspaces/api.ts`.
- **Zero-trust Plugin & registry audit UI:** Exposed non-secret `SessionTokenInfo` (`tokenId`, `issuedAt`, `expiresAt`, `capabilities`, `revoked`, `ttlSeconds`) and negotiated `features` on `PluginStatus`/`PluginInfo` plus `RevokePluginSessionToken`; wired `CheckRegistryUpdatesVerified` (fail-closed `any | ed25519 | cosign` verification with `keyFingerprint`, `tofuFirstSeen`, `cosignRekorIndex`, `verifiedAt`), `ClearRegistryBookmarkPin`, and `PinRegistryBookmarkKey`; replaced stale `v3`/`v2 compat` labels in `PluginCard.svelte` and extracted `PluginTrustSection.svelte` and `RegistryTrustControls.svelte` with a TOFU pin reset confirmation dialog.

### Fixed & Improved (Wave 1 & Wave 5)

- **UI & contrast polish:** Wired `activeConnId` and `onLog` from `DatabaseView` to `DbWorkspaceTabs` / `DbLiveChangesPane`; shortened CDC toolbar placeholders and made input widths flexible to stop truncation and button wrapping; replaced opacity-based `.btn-primary:disabled` styling with solid neutral tokens (`>= 5.6:1` contrast in light & dark themes); fixed `Settings → Appearance` default accent contrast badges (evaluating per-theme defaults, resolving `system` theme, and aligning canvas constants to `tokens.css`).
- **Daemon version parity, CLI v6 & `--in-process`:** Synced `cmd/dev0d/main.go` and `internal/daemon/server.go` fallback versions to `12.0.0-dev` via `scripts/bump-version.mjs` and `TestArchVersionParity`; unified `CLIVersion = 6` across all `--cli` envelopes and registered/dispatched `protocol-floor`, `schema-validate`, and `plugin-verify-sig` via `coreCLICommands` / `runCoreCLI`; guarded `useDaemonMCP` and both `daemonDataPlaneEndpoint` helpers against `--in-process`.
- **Security, reliability & Linux CI parity:** Cleared frontend moderate `minimatch` advisory (`GHSA-p9q2-3w37-w9wr`, `0` vulnerabilities across all levels); stabilized `internal/gitlocal` under parallel `-race` load (isolated git config env, `5s` inspect timeout, propagated `Diff` fallback error); fixed POSIX backslash globs in `internal/importer/importer.go`; resolved all 10 pre-existing Linux `golangci-lint` issues (incl. `os.OpenRoot` in `internal/doctor/proc_other.go`, `%w` wrapping in `peercred_linux.go`, `DialContext` in `agent_other.go`, `G115` guard in `telemetry_other.go`) and enabled Linux `golangci-lint` plus `./internal/importer/...` and `./internal/runtimescan/...` in `.github/workflows/ci.yml`.
- **Binary footprint headroom:** Packed embedded `frontend/dist` into a deterministic gzipped `embed.tar.gz` loaded via bounded `memAssetFS` (`assets_fs.go`), reclaiming **`> 2 MiB`** on stripped `dev0.exe`; extracted lightweight `internal/runtimescan` from `internal/downloader` so `cmd/dev0d` no longer depends on `internal/downloader` or `ulikunitz/xz`.
- **Docs & migration guide:** Added [`docs/migration/v11-to-v12.md`](docs/migration/v11-to-v12.md) with breaking-floor matrix and tested rollback drill; synced README, AGENTS, architecture, configuration, daemon, workspaces, plugins, CLI, and benchmarks docs to `v12.0.0`.

## [11.0.0] - 2026-12-30

Major runtime-floor and zero-trust release consolidating Waves 0–4: **IPC Protocol v10** (`MinProtocolVersion = 9`, retires `v8`), **`config.json` & `.dev0.json` `schemaVersion: 10`** (`v7/v8/v9 → v10`, retires `v6`, rejects `< v7`), **Plugin Protocol v9** (`MinPluginProtocolVersion = 7`, retires `v6`, capability-scoped session tokens, Linux `PR_SET_NO_NEW_PRIVS`, mandatory Ed25519/Cosign), **CLI v6**, unified headless `dev0d` providers & `internal/mcpcore/http_handler.go` (`23/23` tools, `6/6` resources, `5/5` prompts, Streamable HTTP `2025-06-18`), AST SQL policy engine & pure-Go CDC/SQLite vtab, native proxy `h2c` & Unix-socket FastCGI, paired signed `ApplyCoUpdate`, Parquet v2 codecs & spill, gRPC frame viewer & trace exports, **84** Go fuzz targets (`6×14` shards + PR `5s` smoke), **51** frontend unit test files (`318` tests), and **30** Playwright E2E specs (`125` tests, `fullyParallel` + 2× CI shards).

### Breaking Changes

- **IPC Protocol v10 (`MinProtocolVersion = 9`, retires `v8`):** Rejects IPC `v8` and older with an upgrade-via-`v10.x` hint; adds `ipc.v10.status` and `ipc.v10.capabilities` and wires CDC/v10 handlers in `dev0d`.
- **`config.json` & `.dev0.json` `schemaVersion: 10` (retires `v6`, rejects `< v7`):** Losslessly auto-migrates `v7`/`v8`/`v9` → `v10` with atomic `0600` backups (`config.v{7,8,9}.*.bak.json`, `.dev0.v{7,8,9}.*.bak.json`); publishes `config.v10.schema.json`, `dev0.v10.schema.json`, and `plugin.v9.schema.json`.
- **Plugin Protocol v9 (`MinPluginProtocolVersion = 7`, retires `v6`):** Rejects `v6` (`ErrPluginProtocolV6Retired`); adds short-lived capability-scoped session tokens (`DEV0_PLUGIN_SESSION_TOKEN`), Linux `PR_SET_NO_NEW_PRIVS` + CPU/RAM sandbox caps, and mandatory Ed25519/Cosign feed verification.
- **CLI v6 (`CLIVersionV6 = 6`):** Adds `protocol-floor`, `schema-validate`, and `plugin-verify-sig` structured JSON helpers.

### Added

- **Live Data Plane, MCP Parity & Data Tooling (Wave 1):** Wired `DBPoolBroker v3` routing and cursor-based `StreamSQL`; unified `dev0d`/in-process MCP parity on Streamable HTTP `2025-06-18` with full `23/23` tools, `6/6` resources, and `5/5` prompts; wired the CDC pane, Parquet analytics, multi-engine plan drift, and `0600` snapshots.
- **Paired Co-Updates, Plugin TOFU, Parquet v2 & gRPC/Trace (Wave 2):** Wired paired signed `dev0 + dev0d` `ApplyCoUpdate` with backup cleanup; wired Plugin TOFU registry pinning, fixed v7 stream EOF, and exposed UI bridges; added Parquet v2 codecs with disk spill, gRPC frame viewer, and trace exports; dropped `go-redis/v9` from `dev0d` via zero-dep `internal/redisguard`.
- **Daemon SMTP, Dotfile Parity, `php-fpm`, ForgeV2 & QA Expansion (Wave 3):** Added daemon SMTP fallback, async alerts, dotfile parity, and `php-fpm` integration; delivered ForgeV2 parity, overlays v9, SFTP queue, and bounded self-diff; expanded Go fuzz targets `72 → 84` (`6×14` shards + PR `5s` smoke), frontend unit tests `38 → 51` files (`318` tests), and Playwright E2E specs `24 → 30` (`125` tests, `fullyParallel` + 2× CI shards) with hotspot splits and eager `index.js` restored to `73.39 kB` raw / `24.18 kB` gz.
- **Headless Providers, Unified `mcpcore`, AST SQL Policy, CDC & Proxy `h2c` (Wave 4):** Added headless `dev0d` runtime providers and unified `internal/mcpcore/http_handler.go`; added AST SQL policy engine, pure-Go CDC streams, and SQLite vtab; added native proxy `h2c`/gRPC-Web and Unix-socket FastCGI (`unix:///path.sock`); added `docs/migration/v10-to-v11.md` and `v10` schema/Plugin `v9` JSON schemas.

### Security & Fixed

- **Wave 0 P0 Security, Races, Parquet & Vhost Auto-Sync:** Fixed vhost auto-sync web configs, default server, and PHP `docRoot` (PR #44); hardened SQL guard dialect rules and Parquet bounds; resolved MCP/RESP2 races, IPC v9 wiring, and reload gates; fixed SFTP `confirmProd`, CLI `db`, v9 overlay, watcher, mail, HTTP, and vhosts issues; stopped running `MCPHub` and cleared token on reload disable; kept `NeedsMigration` relative to v8 while parsing v9; pinned `cosign-installer` and `.nvmrc`.

## [10.0.0] - 2026-12-29

Major daemon-native release consolidating Waves 0–4 (`v9.0.1` security/hardening through `v10.0.0`): **IPC Protocol v9** (`ownDataPlane` & `ownMCP` enabled by default, mandatory stream credits, unified Streamable HTTP retiring `/mcp/events`), **`config.json` & `.dev0.json` `schemaVersion: 9`** (retires direct `v5` migration, per-workspace `activeOverlay`, `service.v3`), **Plugin Protocol v8** (retires `v5`, mandatory Ed25519/TOFU registries, macOS sandbox), **CLI v5**, live `dev0d` data plane & unified Wails-free `mcpcore` Hub, zero-plaintext streaming `DEV0ENC2`, streaming Parquet/NDJSON analytics, pure-Go local CDC, Timeline v2, `noctx` enabled, **0** Svelte 5.63 warnings, **72** fuzz targets, **38** frontend unit test files (`216/216`), **24** Playwright E2E specs, paired signed `dev0 + dev0d` co-updates, and Cosign/Sigstore integration.

### Breaking Changes

- **IPC Protocol v9 (`MinProtocolVersion = 8`, retires `v7`):** Rejects IPC `v7` and older with an explicit upgrade-via-`v9.x` hint; enables `daemon.ownDataPlane` and `daemon.ownMCP` by default on fresh installs (`--in-process` fallback preserved); requires per-stream credits on all multiplexed streams; retires legacy `/mcp/events` SSE in favor of unified Streamable HTTP (`2025-03-26` / `2025-06-18`) with `Last-Event-ID`.
- **`config.json` & `.dev0.json` `schemaVersion: 9` (retires direct `v5` migration):** Losslessly auto-migrates `v6`/`v7`/`v8` → `v9` with atomic `0600` `.bak.json` backups; retires `schema_v5.go` and `workspace_v5.go` and rejects `< v6` with an upgrade-via-`v9.x` hint; adds per-workspace `activeOverlay` schema; publishes `config.v9.schema.json`, `dev0.v9.schema.json`, and unified `service.v3.schema.json`.
- **Plugin Protocol v8 (`MinPluginProtocolVersion = 6`, retires `v5`):** Rejects `v5` (`ErrPluginProtocolV5Retired`), removes unpinned self-signed registry fallback in favor of mandatory Ed25519 or TOFU-pinned registries, and enforces cross-OS sandboxing including macOS (`setrlimit` / process-group watchdog).
- **CLI v5 (`CLIVersion = 5`):** Adds `--cli daemon stop`, `--cli db plan-check` (CI exit-code gate), `--cli mail`, `--cli analytics`, and `--cli schema export`.

### Added

- **Live `dev0d` Data Plane & Unified `mcpcore` Hub (Wave 2):** Backed `DBPoolBroker` v3 with live `db.Manager` + `redisx` pools and SQL/Redis stream executors using `dev0d`'s `KeyringStore` over IPC credit flow control; unified the Wails-free MCP Hub inside `dev0d` (`internal/mcpcore/`, removed duplicate `mcp_daemon_v3.go`) with real `resources/subscribe`, `Accept` `q=` weight negotiation, and `event: message` + SSE `id:` + bounded `Last-Event-ID` replay ring (`ErrMCPNoGUIApprover` remains strictly fail-closed).
- **Streaming Parquet/NDJSON Analytics, Pure-Go CDC & Timeline v2 (Wave 3):** Replaced eager file analytics loading with constant-RAM chunked streaming, `context` + `sqlite3_interrupt` cancellation, and pure-Go `.parquet`/NDJSON read/export (with bounds-checked Thrift/Parquet decoding); added opt-in pure-Go local CDC readers (`pglogrepl`, MySQL binlog, SQLite WAL/`data_version`, Redis streams) with `DbLiveChangesPane.svelte` and `DBModule.Close()` cleanup; added Timeline v2 with OTLP/Chrome-Trace export and multi-engine persisted Plan Drift (SQLite, PostgreSQL, MySQL, MSSQL).
- **Zero-Binary Mail Workbench, gRPC v2 Live Streams & Wiring Parity (Wave 1):** Wired zero-binary loopback SMTP fallback (attachments, tags, search-delete with `ActiveOverlay` prod guard, HTML audit, offline MIME/SPF/DKIM diagnostics, unread count); persisted SQLite Plan Drift UI, File Analytics picker/cancel/export, and Query History search/delete/clear; wired gRPC v2 unary `.proto` mapping and live `grpc:stream-frame` streaming, `GetRequestTraceTimeline`, `QueryLogsV2`, `RedisSnapshotPane` fixes, GitLab `X-Next-Page` cursor pagination, per-workspace `ActiveOverlay`, and worktree UI options.
- **Zero-Plaintext Streaming `DEV0ENC2` & MSSQL Parity (Wave 1):** Refactored `ExportSQLAdvanced` to stream through `io.Pipe()` into `WriteEncryptedBackupStreamFile` with zero plaintext `.sql.gz` on disk and streaming restore into `ImportSQLReader`; isolated `SHOWPLAN_XML`/`STATISTICS XML` pool sessions and completed MSSQL workbench parity (`databases`, `ddl_designer`, `editor`, `dump_advanced`, system DB drop guards).
- **Runtime Parity, Paired Co-Updates & Cosign (Waves 2 & 4):** Aligned `PTYMux` / `pty.StreamManager` session cap at `32` with `ownPTY` gating and EOF exit-code propagation; fixed `Devbox` `-R`/`-D` fallback and tunnel keying; added POSIX `php-fpm` fallback, Homebrew discovery, atomic `php-fpm` config writes, zombie `Wait()` cleanup, and daemon `GetNativeProxyStatus()`; added paired signed `dev0 + dev0d` co-update bundles, PID exit wait, startup `.bak-*` orphan cleanup, and conditional Cosign/Sigstore keyless verification/signing in `release.yml`.
- **Quality, Lint & Cross-OS Release Gates (Waves 1 & 3):** Enabled `noctx` across Go packages and narrowed global `gosec` exclusions; eliminated all 304 Svelte 5.63 warnings (`svelte-check --fail-on-warnings` at **0 errors / 0 warnings**, Node `>=22.22.0` `.nvmrc`); expanded Go fuzz targets `60 → 72` (`4×18` shards), frontend unit tests `27 → 38` files (`216/216` pass), and Playwright E2E specs `18 → 24`; added macOS/Linux stripped binary caps, renamed `release-artifacts`, and fixed prerelease SLSA `manifest.json` attestation.

### Changed

- **Hotspot Splits (Wave 3):** Split 11 Go hotspot files under `680` LOC and 7 Svelte hotspot files under `400` LOC (incl. `RequestTraceDetailPane.svelte`, `DbObjectsPane.svelte`, `RedisSnapshotPane.svelte`, `LogsView.svelte`, `SiteWorktreeList.svelte`, `SshSftpTab.svelte`, `App.svelte`) with zero behavior changes.
- **Wave 4 Docs & Release Sync:** Added `docs/migration/v9-to-v10.md` with rollback drill, bumped app/daemon/package/Taskfile/Windows version metadata to `10.0.0`, and synced docs to `IPC v9`, `schemaVersion: 9`, `Plugin v8`, `CLI v5`, and `service.v3`.

### Security & Fixed

- **Wave 0 P0/P1 Security Hardening (`v9.0.1`):** Closed 5 SQL Safe Mode/RO/lexer bypasses (nested `/*` comments, dialect-gated dollar-quoting, quoted `PRAGMA` names, strict top-level RO verb allowlist, `ValidateWhereClause` double-quote desync); hardened co-updater `dev0d` verification, removed unpinned plugin registry fallback, injected `DEV0_RUNTIME_FEED_PUBKEY` with fail-closed stable tags, blocked native PHP proxy dotfiles (`/.env*`, `/.git/`, `/.ht*` while allowlisting `/.well-known/`), aligned `TunnelOwner` `IsProdEnv`, fixed `.proto` `[0]` panic, capped SMTP/SSE reads against OOM, fixed MCP `isProd` badge regression, gated worktree `envOverrides` behind `RequireTrusted`, and fixed symlink/path-traversal gaps across DB imports, analytics, backups, Redis snapshots, and log watchers.
- **Wave 0 Concurrency, Redaction, Platform & CI Fixes:** Fixed `TrafficProxy` Linux CI flake & `cappedCaptureReader` race, `pipeListener` `WaitGroup` race, Plugin v7 `readLoop` cancel deadlock, `Supervisor.Start` serialization, `Scheduler.RunNow` grandchild deadlock, `maxOwnedTunnels` order, `WindowSyncHub` rollback race, SQLite self-diff deadlock, SMTP close leak, daemon proxy toggle off, sticky `store.onceInit`, Redis `MONITOR` `ReadOnly` guard + safe-mode command list + snapshot/monitor/WS/log redaction, macOS non-admin CA trust, SSH `ProxyCommand` context/`JobObject`/half-close, live SFTP transfer progress, share tunnel routing, CI bindings drift check, `cmd/dev0d` smoke regex, `plugin.v7` / `service.v3` schemas, and `v8-to-v9.md` drift.

## [9.0.0] - 2026-12-26

### Breaking Changes

- **IPC Protocol v8 (`MinProtocolVersion = 7`, retires `v6`) & `config.json`/`.dev0.json` `schemaVersion: 8` (Wave 4):** Rejects IPC `v6` and older (`upgrade via dev0 v8.x (IPC v7 or newer)`); losslessly auto-migrates config/workspace `v5`/`v6`/`v7` -> `v8` with `0600` `.bak.json` backups and rejects `< v5`; removes `schema_v4.go`, `workspace_v4.go`, and flat `Config.MCPEnabled` / `Config.WebServer` mirrors (canonical `mcp.enabled` and `proxy.engine` only).
- **Plugin Protocol v7, CLI v4, Devbox/SSH v5 & `DEV0ENC2`-only writes (Wave 4):** Retires Plugin `v4` (`ErrPluginProtocolV4Retired`), removes `NegotiateProtocol{,V4,V5}`, adds `db.query.stream.{cancel,credit}`, requires Ed25519-signed registries by default (`allowUnsignedDev` opt-out); removes `--legacy-json` (`CLIVersion = 4`, adds `--json`, `daemon <mcp|pools|windows|pty|reload>`); bumps `DevboxSchemaVersion = 5` (`d.Env` hashed); retires `TrustSSHHostKey` / `TrustKnownHostsLine` (challenge-only TOFU) and `DEV0ENC1` write helpers (`DEV0ENC1` decrypt/restore retained).

### Added

- **Shared Data Plane (`DBPoolBroker` v3), IPC v8 & MCP Hub v4 (Wave 4):** Added opt-in `daemon.ownDataPlane` wired end-to-end across `config.v8`, `cmd/dev0d`, `daemon_bridge_v7`, and `SettingsDaemonSection.svelte`; added connection-level version lock (`BAD_VERSION`), per-stream credit flow control (`stream.credit`), guaranteed EOF on `stream.close`, live `daemon.config.reload` toggling (incl. `MCPHubV3.SetOwned`), unified overlap-locked `SchedulerOwner` (`task` + `backup`), Unix peer UID checks (`SO_PEERCRED`/`LOCAL_PEERCRED`), `PTYMux` background reaper, `FuzzDaemonIPCv8`, and MCP Hub v4 Streamable HTTP (`2025-03-26`, `Mcp-Session-Id`, `POST`/`GET`/`DELETE /mcp`, strict `ExpiresAt` relay check).
- **Trace Timeline, File SQL Analytics, gRPC v2, SMTP Fallback & Plan Drift (Wave 4):** Added unified HTTP ↔ SQL ↔ Redis ↔ Logs ↔ Mailpit Request-to-Data timeline (`RequestTraceTimeline.svelte`); pure-Go in-memory `modernc.org/sqlite` local file SQL analytics (`DbFileAnalyticsPane.svelte`, 64 MiB cap, `query_only`, CSV/JSONL/Redis-snapshot joins); pure-Go `.proto` parser + server-streaming gRPC v2 (`HttpGrpcProtoBar.svelte`, `HttpGrpcServicesPane.svelte`); pure-Go loopback SMTP fallback with offline MIME/SPF/DKIM diagnostics (`smtp_fallback.go`); DB plan drift snapshots & alerts (`plan_drift.go`); live `dev0d` CI smoke steps; `docs/migration/v8-to-v9.md` + synced v9 docs and `e2e/v9.spec.mjs` (`18` specs / `65` tests).
- **Schemas, Arch Gates, `main_test.go`, Locked E2E & QA Expansion (Wave 3):** Published `config.v7`, `dev0.v7`, and `plugin.v6` JSON schemas and updated `service.v2` (`readiness`, `gracefulStopSignal`, `envFromVault`, `memoryLimitMb`, `cpuLimitPct`, `cmd:` probes); added `TestArchJSONSchemaParity`, `TestArchNoRawWailsCallByName`, `TestArchBindingsSurfaceParity`, `TestArchWorkflowHygiene`, extended raw `os.WriteFile` checks to `cmd/` + `main.go`, and added 90% LOC soft warnings; added `main_test.go` (`extractInProcessFlag`, `securityHeadersMiddleware`, `isWithinDir` symlink/junction guards); locked `e2e/package-lock.json` (`@playwright/test` `1.66.1`), updated CI with bindings drift check, Playwright cache, Dependabot `/docs`+`/e2e`, `gosec` in `.golangci.yml` (`noctx` scheduled for `v9.1.0`), stripped size gates in `release.yml`, and `scripts/check-docs-sync.mjs`; expanded Go fuzz targets `48` -> `60` (4x15 shards in `fuzz.yml`), frontend unit suites `17` -> `27` (`156` tests), and Playwright E2E specs `12/39` -> `18/63`.
- **Forward `v9.0.0` Deprecations (Wave 3):** Populated `internal/config/deprecations.go` with 9 `RemoveIn: "v9.0.0"` notices and `V9DeprecationNotices()`; surfaced `CheckConfigDeprecations`, IPC v6, and Plugin v4 notices in `doctor` (`v9-deprecations`), and `CheckWorkspaceDeprecations` in `workspace.Inspection.Deprecations` + `Doctor`.
- **Data Studio Pro v4 (Wave 2):** Added shared dialect-aware SQL lexer (`lexer.go`/`lexer_stream.go`, 5-engine golden corpus incl. Postgres `$$` dollar-quoting); migrated scheduled and transfer encrypted backups to streaming `DEV0ENC2`, lifted `ImportSQLReader` 64 MiB cap with decompression caps and `os.TempDir()` staging, added `.enc` backup listing and standalone OS keyring ref CRUD (`DbEncryptedBackupV2Dialog.svelte`); keyed pinned transactions by `(connID, dbName)` with serialized savepoints; added collation-safe Data Diff v2 ordering, reverse-sync fix, `DbPlanDiffPane` reset, dead `QueryPlanView` removal, `getDBERDiagramInDatabase` fix, and rollback-safe streaming JSON/NDJSON batch imports; added MSSQL workbench parity (`OFFSET/FETCH`, `normalizeDDLEngine`, `Protocols: ["tcp"]` nil-conn panic fix, timeout-bounded `SHOWPLAN_XML`/`STATISTICS XML` cleanup) and hidden-window/TLS dump passthrough.
- **Redis Studio v3.5, Logs, Mailpit v2.5 & `store.DB` (Wave 2):** Aligned cluster shard `MONITOR` Safe Mode with standalone, added pipelined `CaptureKeyspaceSnapshot` with Save/Load RPCs (`RedisSnapshotDiffTable.svelte`), live `redis:monitor-line` + Stop, per-shard `prefix_mem` scan cursors, multi-host TLS detection, and `XAUTOCLAIM` `DeletedIDs`; reversed initial `SessionIndex` replay, wired live cached alert rules, fixed negated filters and filter-before-limit export (`ExportFileLogs`, 16 MiB cap), upgraded file watcher with `plugin:` parser/folding/rate-limiting, and added default watch-set auto-restore; normalized `0.0.0.0`/`::` Mailpit URLs, added `MailpitWebURL` RPC, WS reconnect backoff, `vbscript:`/`data:text/html` HTML audit flags, and Windows reserved-filename guards; cached `store.DB` schema init with `sync.Once`, cascaded schedule/`bakpass_*` SecretStore cleanup (`metaDB.SetSecretStore(secrets)` at startup), and switched `store/backup.go` to streaming `dev0.bak.*` snapshots with prune(5).
- **HTTP/gRPC/GraphQL WS & Trace Waterfall (Wave 2):** Unified HTTP pipeline and RFC 6265 Cookie Jar across requests/multipart/runner with lifted 20s client timeout, tab-scoped multipart files, loopback-only `*.test` SSRF-safe dialer, `jsonpath`/`regex` extractors, cascade deletes, consolidated `HttpImportSpecDialog` (cURL + collection override, removed `HttpRulesDialog`), and live `http:collection-progress`; added bounded H2 transport pooling and float/nested/frame-warning wire decoding for gRPC + `CancelGRPCRequest` and `HttpGrpcResponsePane.svelte`; added cancellable streaming `StartGraphQLWSSubscription` / `CancelGraphQLWSSubscription` (`HttpGraphqlSchemaBox.svelte`); optimized `ListRequestTraces` correlation, chronological span sorting, shared 256 KiB cap, and `UiDialog` migration.
- **Reviews ForgeV2, Worktrees/Vault CLI, FTS5 Search & Plugins v6 (Wave 2):** Added `ThreadID`/`Resolved`/`CanResolveThreads`, GitLab OAuth check-runs fix, GHES GraphQL URL fix, multi-account `multi:` cursor map, `ReviewsDraftReviewBar` reset, and post-merge worktree teardown; honored `cfg.Worktrees` settings with full rollback, standalone Redis prefix cleanup, `vault rotate|lock|diff|delete-key` CLI + keyring prune, bundle symlink checks, and overlay tunnel events; wired live 5s `StopTopologySampler` lifecycle (`mod_services.go` `Close()`), SQLite `search_v2_fts` FTS5 search with `queriesDir` scanning, `dev0:search-navigate` dispatch, MCP audit log viewer & `isProdEnv` badge; emitted `db:plugin-stream:{chunk,end}` and `plugins:tab-update` events, rotatable registry public key placeholder, and atomic `UpdateRegistryEntry` with rollback.
- **Live `dev0d` MCP Hub v3, full `DaemonFanOut` & `WindowSyncHub` v3 (Wave 1):** Added Wails-free `daemon.MCPHubV3` + `cmd/dev0d/mcp_wiring.go` (`wireDaemonMCPFromRuntime`) wired into `IPCv7Deps.MCP` with IPC-relayed GUI approval routing (`mcp.approval.request`/`mcp.approval.resolve`, failing closed with `ErrMCPNoGUIApprover` when no GUI approver is attached); mounted `/mcp/events` SSE on both in-process and daemon hubs; advertised `tools.listChanged` / `resources.subscribe` with notification helpers; subscribed `DaemonFanOut` to `proxy:tap`, `window.state`, `window.sync`, `db.pool.*`, and `mcp.*`; hardened `WindowSyncHub` v2/v3 rollback, lease pruning, conflict checks, and shell lock heartbeat/list wiring.
- **`dev0d` host parity, proxy CA/H2/FCGI hardening & PHP pool supervision (Wave 1):** Wired Vault env resolution, runtime bin dirs, SSH `ProxyCommand` lookup, and SQLite site aliases into `cmd/dev0d`; added `daemon.config.reload` live ownership refresh, per-job `SchedulerOwner` overlap locks, and in-process `db_backup_schedules` fallback; wired `UpstreamCAFile`, `ForceAttemptHTTP2`, `RedirectHTTPS`, `FastCGIMaxIdle`, validate-before-stop reloads, `ProxyTapEventFromTap` secret redaction, and idle FastCGI dead-socket probing (`netguard` dialer); switched PHP pools to per-worker supervision with stop await and idle timeout; tightened `allowedProbeCmds`, added cron Sunday `7`, rendered Nginx `site.Aliases`, validated local CA expiry/TLD, and bound DNS strictly to configured loopback IP.
- **Updater v2 & cross-OS runtime extractor (Wave 1):** Added hot-switchable `dynamicUpdaterProvider` and persisted `desktop.updateChannel` (`"stable"|"prerelease"`) in config schema v7; added `prereleaseManifestProvider` with Ed25519ph verification; added atomic Windows `dev0.exe + dev0d.exe` co-update helper (`ApplyCoUpdate`, version-verify & rollback); split safe `.zip`, `.tar.gz`/`.tgz`, pure-Go `.tar.xz`/`.txz` (`github.com/ulikunitz/xz`), and single-binary extraction into `internal/downloader/extract.go` with fail-closed Ed25519 runtime feed verification (`feeds_sig.go`).

### Changed

- **Pre-`v9.0.0` Hotspot Splits (Wave 3):** Split 12 Go files (`> 700` LOC -> 12 siblings) and 35 Svelte files (`> 400` LOC -> 40 siblings) with zero behavior or prop changes; every non-test Go file is now `<= 700` LOC (max `697`) and every `.svelte` file is now `<= 400` LOC (max `400`).

### Fixed

- **`DBPoolBroker` v2, `PTYMux` lifecycle & `MuxConn` hardening (Wave 1):** Wired `PinDaemonDBPoolTx`, `UnpinDaemonDBPoolTx`, `EvictDaemonDBPoolForce`, and `ReportDaemonDBPoolTelemetry` into `mod_db_tx.go`, removed the `evictPool` bypass in `mod_db.go`, invoked `onEvict` outside locks on LRU eviction, and made the DB idle reaper skip pinned transactions; fixed `attachDaemonPTY` to retain `clientID` on detach, auto-pruned exited `PTYMux` sessions, and wired `KillLocalPTY` / `ListDaemonPTYs` into the Terminal UI (`DaemonSessionsDialog.svelte`); added bounded cancelable backpressure (`ErrCodeSlowClient`) and consistent frame-version echoing in `MuxConn` / daemon server.

### Security

- **Daemon, proxy, plugin, remote & MCP P0 fixes (Wave 0):** Unlocked `PTYMux.Create` mutex on invalid overlay control chars; awaited `GetOverlappedResult` after `CancelIoEx` in Windows pipe transport (`waitConnect` / `pipeConn.doIO`); rejected NTFS alternate data streams (`:`), trailing dots/spaces, and `.php` static targets in `proxy.ResolveStaticPath` / `servePHP`; failed closed and stopped child processes when Plugin Protocol v6 negotiation fails (`ErrPluginProtocolV3Retired`); restricted `CallPluginAction` to `action.<ident>` with `checkPluginApproved`; included `Env` in `Devbox.CanonicalSpec` hash; sanitized task keys, removed `cmd.exe /C` shell invocation, and required `workspace.TrustStore` in `runCLISiteTask`; enforced loopback-only `-R` `localAddr` in `StartRemoteTunnel` and rejected UNC/device/non-regular paths in `InspectSSHKey`; enforced loopback `Host`/`Origin` checks on MCP HTTP handlers.
- **SQL Safe Mode, `IsProdEnv`, `confirmProd` & redaction (Wave 0):** Fixed MySQL `/*! ... */` executable comments, backslash/hash/bracket dialect lexing, 15 missing destructive SQL verbs, and `SELECT ... INTO` detection in `db.ValidateQuery`; unified `IsProdEnv` across Go (`db`, `remote`, `app`) and shared frontend `prodEnv.ts`; hardened `data_diff_stream` `WHERE` validation and `\n` CSV/TSV formula neutralization; forwarded `c.ReadOnly` in `StreamDBQueryViaPlugin`; fail-closed `ReadOnly`/`confirmProd` guards on legacy unconfirmed DB/SFTP writes; forced `EVAL_RO` in `RedisEvalLua` under Safe Mode without `confirmProd`; widened `redisx.RedactCommandArgs`, `store.Redact`, webhook SQLite writes, log JSON parsing, and HTTP runner error redaction.

### Fixed

- **MCP config, v7 manifests, tunnel IDs & proxy ownership (Wave 0):** Synced legacy `cfg.MCPEnabled` strictly to `cfg.MCP.Enabled` and fixed `SettingsAiMcpTab.svelte` (`var(--font-ui)`); enforced `MCP.Policy.AllowNonProdSessionRules`, `AuditExportMaxRows`, Redis prod guards, and v7 manifest loading in MCP policy checks; switched workspace overlays, bundles, `Inspect`/`Doctor`, and migrations to `schemaVersion: 7`; changed remote tunnel ID separator from `:` to `.` (matching `validTunnelIDRe`) and forwarded tunnel metadata; prevented duplicate in-process proxy startup when `dev0d` owns the proxy and set `PHPPort=0` for static sites; serialized `attachDaemonBridge` before `StartAll`, queried `activeBackend()` in `Bootstrap`/`mailpitStatus`, and fail-closed `MailpitDeleteAll` on prod/non-loopback targets.
- **UI, bindings, CI & docs drift (Wave 0):** Added `daemon.ownPTY` / `daemon.ownMCP` toggles and IPC v7 copy in `SettingsDaemonSection.svelte`; fixed `.ui-input` classes in `HttpGrpcPane.svelte`; eliminated all remaining raw `Call.ByName` calls in `frontend/src` in favor of typed wrappers; fixed `e2e/v8.spec.mjs` rail selector and Bootstrap route passthrough; updated `TestArchVersionParity` (`build/windows/info.json`), `build/windows/Taskfile.yml` (`dev0d.exe` + NSIS defines), `.github/workflows/release.yml` (binding order, fail-closed stable updater keys, manifest provenance), Go scaffold `go 1.26`, and synced v8.0.0 documentation and migration links.

## [8.0.0] - 2026-12-26

Major daemon-first release consolidating the **`v7.0.1`–`v8.0.0`** cycle: live `dev0d` ownership for Proxy, SSH Tunnels, Backup Scheduler, Persistent PTY tabs, and optional MCP Hub v3; IPC Protocol v7 (`MinProtocolVersion = 6`, retires `v5`); `config.json` / `.dev0.json` `schemaVersion: 7` (retires direct `< v4` and `LockfileVersionV1`); Plugin Protocol v6 incremental streaming (retires `v3`); Database Pro v3 (`DEV0ENC2` streaming backups, Data Diff v2, tx `SAVEPOINT`s, SQL query plan regression diff); Redis Studio v3 (consumer groups, filtered prefix scan, single-shard cluster `MONITOR`, keyspace snapshot diff); HTTP Studio v4 (HAR 1.2, keyring Cookie Jar, multipart builder, GraphQL WS, runner history, pure-Go gRPC reflection/unary tester, Trace Waterfall); Reviews CI checks/drafts, parallel topology probes, Global Search v2, Mailpit v2, MCP Hub v2.5 TTL policies, multi-OS runtime feeds, **48** sharded Go fuzz targets, and **12** Playwright E2E specs (`39` tests).

### Breaking Changes

- **`dev0d` IPC Protocol v7 (`MinProtocolVersion = 6`, retires `v5`):** Rejects IPC `v5` and older clients with an explicit upgrade error. Restart `dev0d` cleanly during upgrade.
- **`config.json` & `.dev0.json` `schemaVersion: 7` (retires direct `< v4` & `LockfileVersionV1`):** Losslessly auto-migrates `v4`, `v5`, and `v6` files with atomic `0600` backups (`config.v{4,5,6}.*.bak.json`); rejects `< v4` with an explicit upgrade-via-`v7.x` error. Removes `schema_v3.go`, `workspace_v3.go`, dead `migrateConfigToV5`, legacy `network.webServer` read promotion, and `LockfileVersionV1`.
- **Plugin Protocol v6 (`MinPluginProtocolVersion = 4`, retires `v3`):** Rejects `v3` (`ErrPluginProtocolV3Retired`) and legacy single-shot `db.query.stream` payloads in favor of incremental newline-delimited `db.query.stream.chunk` / `db.query.stream.end` notifications.

### Added

- **IPC v7, Persistent PTY Tabs, MCP Hub v3, WindowSyncHub v3 & DBPoolBroker v2 (`w4-ipc-v7`):** Wired `TerminalModule` to daemon `PTYMux` over `pty.stream` (detach-without-kill, scrollback replay, overlay env injection; opted in via `daemon.ownPTY`); added loopback daemon-hosted MCP Hub v3 (`POST /mcp` + `GET /mcp/events` SSE, strictly failing closed with `ErrMCPNoGUIApprover`, opted in via `daemon.ownMCP`); added TTL lease-heartbeat locks (`window.lock.{heartbeat,list}`) and strict `PublishStrict` state push in `WindowSyncHub` v3; added pinned-tx protection (`ErrPoolPinned`) and telemetry in `DBPoolBroker` v2.
- **Worktree Stack Templates & Plugin v6 Streaming (`w4-schema-plugin`):** Added declarative `WorkspaceWorktreeTemplateV7` (`redisPrefix`, SHA-256 `TrustStore`-verified `postCreate`/`preTeardown` hooks, `cloneDb`, `promptOnPrClose`, `db.IsProdEnv`/Safe Mode gated Redis prefix cleanup), `GetWorktreeTeardownPrompt`, `TeardownWorktreeStackWithOptions`, `daemon.ownMCP`/`daemon.ownPTY` (default `false`), and evolved `FuzzMigrateV5ToV6` -> `FuzzConfigSchemaV7` (48 fuzz targets).
- **Pure-Go gRPC, SQL Plan Diff, Redis Snapshots, E2E v8 & Migration Docs (`w4-flagship-docs`):** Added pure-Go HTTP/2 gRPC reflection & unary tester (`httpclient/grpc.go`, `mod_http_grpc.go`, lazy `HttpGrpcPane.svelte`, `netguard` SSRF + TLS 1.2+ + `store.Redact`), SQL query plan regression diff (`db/explain_diff.go`, `mod_db_plan_diff.go`, lazy `DbPlanDiffPane.svelte`), Redis Cluster single-shard `MONITOR` & redacted JSONL keyspace snapshot diff (`redisx/snapshot.go`, `mod_redis_snapshot.go`, lazy `RedisSnapshotPane.svelte`, Safe Mode + `db.IsProdEnv` guarded), `matchCronField("*")` bounds check fix, `e2e/v8.spec.mjs` (`12` specs / `39` tests), `docs/migration/v7-to-v8.md`, and synced v8 docs.
- **MCP Hub v2.5, Multi-OS Feeds & Updater UX (`w3-mcp-updater`):** Added TTL expiry on non-prod exact-tool MCP `sessionRules` (default `30m`, fail-closed, never bypassing `ErrMCPNoGUIApprover`/`confirmProd`), server-supplied `expiresAt`/`isProd` on `MCPPendingWrite`, inline `Allow once`/`Allow for session` controls with `PROD` warning badge (`McpApprovalModal.svelte`), and filtered/paginated `QueryMCPAuditLog` (`1,000`-row cap, `store.Redact`). Expanded `internal/downloader/releases.go` to `windows`/`darwin`/`linux` + `amd64`/`arm64` manifest feeds with mandatory checksum verification. Refreshed `internal/config/deprecations.go` `RemoveIn` entries to `v8.0.0`. Added `stable`/`prerelease` update channel selector (`SetUpdateChannel`), `shell:update-progress` download bar, and signature-failure recovery guidance in `SettingsGeneralTab.svelte`.
- **CI Gates, 4-Shard Fuzz 48 & 11 E2E Specs (`w3-qa-ci`):** Expanded `.github/workflows/ci.yml` with `docs:build`, frontend/docs `npm audit --audit-level=high`, eager `index-*.js` bundle budget (`<= 80 kB raw / <= 26 kB gz`), `-race` core job (`verify-race`), expanded Linux cross-OS tests, and `macos-15` smoke test. Sharded `.github/workflows/fuzz.yml` into 4x12 matrices + PR `5s` fuzz smoke; added **12** new Go fuzz targets (`36` -> `48` registered). Added **4** Playwright E2E specs (`updater-settings`, `redis-studio`, `http-studio`, `reviews-ci`; `7/23` -> `11/35`).
- **Database Pro v3 (`w2-db-pro`):** Added streaming chunked AEAD `DEV0ENC2` encrypted backups (`backup_enc_stream.go`, constant memory lifting `128 MiB` cap, OS keyring `PassphraseRef` only, backward-compatible `DEV0ENC1` magic-byte dispatch), Streaming Data Diff v2 (`data_diff_stream.go`, beyond `5,000` rows, rolling SHA-256 hashes, validated `WHERE` filter, bidirectional sync SQL gated by `ReadOnly`/`db.IsProdEnv`/`ValidateQuery`), and pinned session transactions (`tx.go` + `DbTxControls.svelte`: isolation level, read-only toggle, `SAVEPOINT`/`RELEASE`/`ROLLBACK TO`). Pre-split `explain_plan.go` (`782` -> `263` LOC).
- **Redis Studio v3, Logs & Mailpit v2 (`w2-redis-logs-mail`):** Added Redis consumer-group ops (`XGROUP CREATE/DESTROY`, `XCLAIM`, `XAUTOCLAIM`, lag alerts; Safe Mode + `db.IsProdEnv` guarded) and filtered prefix memory scan (`prefix_mem.go`); added redacted JSONL/formula-neutralized CSV log export (`logs/export.go`), per-workspace tail watch sets (`store/log_watches.go`), adaptive polling backoff (`100ms` -> `2s`), and saved regex alert rules (`mod_logs_alerts.go`); added Mailpit tags/filtering, bulk delete-by-search (`confirmRemote` required on non-loopback), pure-Go HTML link/accessibility audit (`&amp;` decode fix), and live WS/SSE refresh with polling fallback. Pre-split `RedisStreamsPanel.svelte`, `LogsFilterBar.svelte`, and `MailpitModal.svelte`.
- **HTTP Studio v4, Trace Waterfall & Proxy Upstream (`w2-http-trace`):** Added HAR 1.2 import/export (`har.go`), persistent workspace/env Cookie Jar (`http_cookies.go`, sensitive/HttpOnly fail-closed to `store.SecretStore`), multipart file-upload builder, GraphQL WS subscriptions (`graphql_ws.go`), redacted SQLite Collection Runner history & step diff (`http_runs.go`), lazy pure-CSS/SVG `RequestTraceWaterfall.svelte` with `.dev0trace.json` export & pinned SQLite traces (`request_traces.go`), and optional `ForceAttemptHTTP2` + local CA trust for `https://` path-route upstreams (`netguard.NewDialContext`).
- **Reviews, Topology, Search v2 & Workspaces (`w2-reviews-ws`):** Added structured CI check runs/annotations (`forge_v2.go`, `mod_reviews_checks.go`), inline thread resolve/unresolve, batch/draft review submission, and `WorktreeStack` badge linking; replaced serial topology dial probes with bounded-concurrency parallel probes (max `16`), added 5s sparkline sampler (`mod_topology_sampler.go`), cloned-DB edges, and missing-worktree-dir health state; expanded Global Search v2 (`worktrees`, `remotes`, standalone Redis, `.dev0/queries/*.sql`, fuzzy/recency ranking) and on-demand redacted terminal output previews (`LocalCommandHistoryWithPreview`); upgraded workspaces to v6 loader, disk `.dev0/queries/*.sql` export, `PreviewDev0Bundle` dry-run diff + deterministic upsert, and Vault key delete/lock/rotate/diff (`mod_workspaces_vault.go`).
- **Daemon-owned runtime (`dev0d`):** Added `LiveProxyHooks` and bounded non-blocking `ProxyTapRing` (`proxy:tap` fan-out with drop counter) wired into `cmd/dev0d`, shared `proxy.NewServerFromConfig` factory, `FastCGIKeepAlive: true` default in `ProxyConfig`, and HTTP-only fallback on HTTPS bind failure; wired live `TunnelOwner` (OS keyring credentials inside `dev0d`, zero SSH secrets over IPC, retryable `ErrTunnelAuthLocked`, aligned `local|remote|socks` kinds) and `SchedulerOwner` polling `db_backup_schedules` for `DEV0ENC1` backups; populated `DBPoolBroker` (`db.pool.upsert`/`db.pool.evicted`); wired all `daemon_bridge_v7` helpers across Sites, Remotes, DB, Doctor, and `ShellStatusBar` (`RuntimeAPI.ProbeDaemonStatus`, `RuntimeAPI.GetDaemonOwnershipStatus`); and routed window connection locks through `window.lock.{acquire,release}`.
- **PTY streaming, Plugin v5 & CLI v3:** Switched `cli_attach` to multiplexed `pty.stream` with raw mode and resize forwarding (`SIGWINCH` on POSIX, 500ms poll on Windows); activated `NegotiateProtocolV5` on `Supervisor.Start` with v4/v3 fallback; wired bounded fail-closed `log:parser` (`LogsAPI.ParseLogsWithPlugin`), guarded `db:driver:stream` (`DBAPI.StreamDBQueryViaPlugin`), and POSIX `DEV0_PLUGIN=1` rlimit enforcement; added CLI v3 subcommands `daemon {status,proxy,tunnels,jobs}` and `plugin {list,negotiate}` (`PluginsAPI.NegotiatePlugin`).

### Fixed

- **Security & prod guards:** Unified `db.IsProdEnv` across DB explain/v7, Redis collections/pipeline, and MCP prod checks; expanded `isMCPArgsTargetingProd` to cover `service_restart`, `workspace_up`, `worktree_provision`, and recursive `plugin:<id>:<tool>` arguments; added formula-injection neutralization to `formatRowsTSV`; extended `redactRedisArgs` (`MSET`, `MSETNX`, `HMSET`, `ACL SETUSER`, `MIGRATE ... AUTH/AUTH2`) and `store.Redact` (Slack, Stripe, AI token prefixes); fixed NTFS junction detection in `rejectSymlink` (`os.ModeIrregular`), step-syntax cron matching in `backup_schedule.go`, and WAL-safe `VACUUM INTO` snapshots in `CloneSQLiteFile`.
- **Runtime, trace & shell UI:** Fixed v4/v5 plugin protocol downgrade on `host.query`/`ui.panel.update` and added `MethodUITabUpdate` handling; wired `HTTPModule.RecordSQLActivity` from DB execution paths and added `HTTPAPI.GetRequestTraceStatus` so `RequestTraceDrawer.svelte` syncs with backend state; updated `cmd/dev0d` version to `7.0.0-dev` with `main_test.go`; adopted `UiDialog` in `ShellV7Drawers.svelte`; subscribed `ShellStatusBar.svelte` to `shell:window-state-v2`; tracked live PHP pool state on topology edges; and added worktree rollback on `CloneDatabase` failure.

### Changed

- **Pre-v8 hotspot refactors (`w3-splits-docs`):** Split 10 Go hotspot files (`<= 644` LOC) and 8 Svelte hotspot files (`<= 415` LOC) into cohesive helper files/components with zero behavior changes; replaced 4 raw scaffold writes in `mod_sites_scaffold.go` with `fsutil.WriteAtomicTemp`. Kept `vitepress` pinned at `^2.0.0-alpha.21` (`2.0.0` GA not yet published).
- **CI, arch tests & docs parity:** Switched `release.yml` to full `npm audit --audit-level=high`, pinned `govulncheck@v1.11.0`, added macOS/Linux `DEV0_UPDATER_PUBKEY` format validation, and enforced SLSA provenance attestation on stable tags; promoted `ci.yml` `verify-cross-platform` to blocking; updated `dev0.nsi` `EstimatedSize` to `57492` KB; added `TestArchFuzzTargetsRegistered`, `TestArchFrontendTestsListed`, and `TestArchVersionParity`; synced `AGENTS.md`, `README.md`, `docs/reference/benchmarks.md`, `packaging/README.md`, and `e2e/README.md`.

### Removed

- Retired legacy 1-hour unencrypted `DumpDatabaseNow` loop in `internal/app/mod_db.go` in favor of daemon-owned `SchedulerOwner` `DEV0ENC1` backup schedules.

## [7.0.0] - 2026-12-25

Major daemon-first release consolidating the **`v6.1`–`v7.0`** cycle: Database Pro v2 (FK lookup, multi-engine visual `EXPLAIN`, `.dev0/queries/*.sql`, scheduled `DEV0ENC1` backups, parameterized prompts, pinned tabs), ephemeral branch worktree stacks (`<branch>.<site>.test` + cloned non-prod DB), HTTP Studio v3 (Insomnia v4, WS/SSE templates, Proxy Tap replay, local request trace correlation), live Plugin Protocol v4 runtime wiring, MCP Hub v2 (9 new tools, 3 resources, 3 prompts, non-prod session policies, audit export), 60s pure-SVG topology sparklines, saved log filter presets, native cross-OS packaging (`.dmg`, `.AppImage`, `.deb`, Homebrew cask), SHA-pinned supply-chain CI with frontend CycloneDX SBOM and `0` npm high/critical vulns, **36** weekly Go fuzz targets, **23** Playwright E2E specs, **`config.json` / `.dev0.json` `schemaVersion: 6`**, **`dev0d` IPC Protocol v6**, and **Plugin Protocol v5**.

### Breaking Changes

- **`config.json` & `.dev0.json` `schemaVersion: 6`:** Losslessly auto-migrates `v3`, `v4`, and `v5` files with atomic `0600` backups (`config.v{3,4,5}.*.bak.json`). **Direct `v2` auto-migration is retired** (`schemaVersion < 3` fails with an explicit upgrade-via-`v6.x` error).
- **`dev0d` IPC Protocol v6 (`MinProtocolVersion = 5`):** Retires IPC Protocol v4. Restart `dev0d` cleanly (**Quit & stop stack**) during upgrade.
- **Plugin Protocol v5 (`MinPluginProtocolVersion = 3`):** Retires the legacy Protocol v2 adapter shim (`ErrPluginProtocolV2Retired`).

### Added

- **Database Pro v2 (`internal/db/`, `internal/workspace/queries.go`, `internal/store/db_backup_schedules.go`, `internal/app/mod_db_v7.go`, `frontend/src/views/database/`):**
  - Added parameterized `LookupDBFKValues` (capped at `50` rows) and debounced `DbFkAutocomplete.svelte` with `Ctrl+Click` FK jump in `DbDataPane.svelte`.
  - Added normalized multi-engine `ExplainDBQueryPlan` (`Postgres`, `MySQL`/`MariaDB`, `SQLite`, `MSSQL`) and `DbExplainPane.svelte` with cost/row bars, sequential-scan warnings, and `confirmProd` enforcement on `ANALYZE`.
  - Added workspace-shared `.dev0/queries/*.sql` frontmatter parser/sync (`DbRepoQueriesPanel.svelte`, included credential-free in `.dev0.bundle`), parameterized `:param` / `{{param}}` query prompts (`DbParamPromptDialog.svelte`), pinned result tabs, and plugin SQL formatting.
  - Added scheduled `DEV0ENC1` `.sql.gz.enc` backups (`backup_schedule.go`, `DbBackupSchedulesPanel.svelte`) storing OS keyring passphrase references only.
- **Ephemeral Branch Worktree Stacks (`internal/db/clone.go`, `internal/vhosts/env_rewrite.go`, `internal/store/worktree_stacks.go`, `internal/app/mod_sites_worktree.go`, `frontend/src/views/{sites,reviews}/`):**
  - Added 1-click `<branch>.<site>.test` + leaf TLS + optional isolated non-prod DB clone (SQLite copy, Postgres `TEMPLATE`, MySQL/MariaDB streaming clone — strictly refused on `prod`) + atomic `.env` rewrite with `0600` backup.
  - Added `SiteWorktreeDialog.svelte`, `SiteWorktreeList.svelte`, **Sites** worktree filters/badges, 1-click PR/MR launch/teardown from `ReviewsView`, and `dev0 --cli worktree up|list|down <site> [branch] [--clone-db]`.
- **HTTP Studio v3, Request Trace & Live Plugin v4 Wiring (`internal/httpclient/insomnia.go`, `internal/store/http_realtime.go`, `internal/app/{mod_http_v7,mod_trace,mod_plugins_v7}.go`, `frontend/src/views/http/`):**
  - Added Insomnia v4 import/export with secret redaction, saved WS/SSE message templates (`http_realtime_templates`), Proxy Tap replay, and loopback/`.test`-restricted webhook forwarding.
  - Added opt-in bounded Request Trace correlation ring (`ListRequestTraces`, `GetRequestTraceDetail`) and lazy-loaded `RequestTraceDrawer.svelte`.
  - Wired live Plugin Protocol v4 runtime hooks (`PluginTabHost.svelte` for `ui:tab`, `formatter:sql`, `formatter:redis`, and federated `mcp:tool` calls as `plugin:<id>:<tool>`).
- **MCP Hub v2, Observability & StatusBar Polish (`internal/app/{mcp_v6,mcp_policy_v7,mod_topology_v7,mod_logs_presets}.go`, `internal/store/log_presets.go`):**
  - Added 6 read-only MCP tools (`topology_get`, `db_explain`, `db_diff_schema`, `git_worktree_list`, `remote_services_status`, `proxy_recent_requests`), 3 write-gated tools (`worktree_provision`, `worktree_teardown`, `http_run_collection`), 3 resources (`dev0://topology`, `dev0://workspace/active`, redacted `dev0://site/{domain}/env`), and 3 diagnostic prompts (`diagnose_502`, `review_pr_locally`, `analyze_slow_sql`).
  - Added in-memory non-prod session rules (`SetMCPToolSessionRule`, `ListMCPToolSessionRules`, `ClearMCPToolSessionRules`; never bypasses `confirmProd` or `ErrMCPNoGUIApprover`) and redacted JSON/CSV `ExportMCPAuditLog` with formula-injection neutralization.
  - Added 60s pure-SVG topology sparklines & worktree nodes (`GetStackTopologySparklines`), saved SQLite log filter presets (`log_filter_presets`), and Mailpit quick-jump in `ShellStatusBar`.
- **Platform v7 (`internal/config/{schema_v6,workspace_v6}.go`, `internal/daemon/{ipc_v6,proxy_owner,tunnel_owner,scheduler_owner,window_sync_v2}.go`, `internal/plugins/protocol_v5.go`):**
  - Upgraded `config.json` to `schemaVersion: 6` (`daemon.ownProxy`, `daemon.ownTunnels`, `daemon.ownScheduler`, `worktrees`, `mcp.policy`) and `.dev0.json` to `schemaVersion: 6` (`queriesDir`, `worktree` template).
  - Upgraded `dev0d` to **IPC Protocol v6** (`proxy.{status,reload}`, `tunnel.{up,down,list}`, `jobs.{list,trigger,history}`, `window.state.{set,get}`) and `WindowSyncHub` v2 (`activeWorkspace`, `activeOverlay`, `detachedPanes`, `connectionLocks`).
  - Upgraded Tier B plugins to **Plugin Protocol v5** (`log:parser` / `log.parse`, `db:driver:stream` / `db.query.stream`, `v5`/`v4`/`v3` fallback).
- **Cross-OS Native Packaging, Supply Chain, Fuzz 36 & E2E 23:**
  - Added macOS `.app` + `.dmg` + automated `publish-homebrew` cask job (`packaging/homebrew/dev0.rb.tmpl`) and Linux `.AppImage` + `.deb` packaging (`packaging/linux/`).
  - Pinned all 11 unique GitHub Actions across all workflows to verified 40-char commit SHAs, pinned Chocolatey `nsis` `3.13.0` and `appimagetool` `1.9.1` (SHA-256), emitted `sbom-frontend.cdx.json` (CycloneDX 1.5), and cleared dev-dep `domutils` advisory via `postcss-html.htmlparser2` override (`npm audit --audit-level=high` = `0` vulnerabilities).
  - Added **10 new Go fuzz targets** (**36 total** in `.github/workflows/fuzz.yml`) and expanded Playwright E2E to **23/23** specs (`worktrees`, `backups-explain`, `mcp-plugins`, `v7`).
  - Authored [`docs/migration/v6-to-v7.md`](docs/migration/v6-to-v7.md) (with rollback drill), added Tier B DuckDB/analytics `db:driver` reference plugin template to `docs/guide/plugin-authoring.md`, regenerated arch-scoped Windows `.syso` objects, and synced all active docs.

### Fixed

- Fixed Svelte 5 `effect_update_depth_exceeded` in `DbParamPromptDialog.svelte` by wrapping `values` read in `untrack()`.
- Fixed async CodeMirror mount timing race in `e2e/backups-explain.spec.mjs`.
- Fixed JSON redaction regexes (`cookieRe`/`jsonKVRe`) in `internal/store/secrets.go` so redacted JSON remains valid.

## [6.0.0] - 2026-12-23

Major workbench release covering the full `v5.2`–`v6.0` cycle: MariaDB/MSSQL database drivers, row-level Data Diff & Sync, `Ctrl+P` Quick Jump, grid selection stats, AES-256-GCM encrypted backups, Redis v2 (Lua/Pipeline, prefix memory tree, live `MONITOR`), HTTP Studio v2 (OpenAPI 3 / Postman v2.1 import & export, extractors, response diff, GraphQL introspection), Stack Topology graph, `.dev0.json` v5 Overlays, secret-free `.dev0.bundle` team bundles, `schemaVersion: 5` config auto-migration, `dev0d` IPC Protocol v5, Plugin Protocol v4, Global Search v2, multi-window sync, and 26 weekly Go fuzz targets.

### Added

- **Database Pro (`internal/db/`, `internal/app/mod_db_v6.go`, `frontend/src/views/database/`):**
  - Added **MariaDB** (`3306`) and **MSSQL** (`1433`) drivers and default ports in `DbConnectionDialog.svelte`.
  - Added row-level **Data Diff & Sync** (`data_diff.go`, `DbSchemaDiffPane.svelte` `Schema Diff | Data Diff` toggle, `DbDataDiffPane.svelte`, `DbDataDiffResults.svelte`) with PK auto-detect, generated `SyncSQL`, target `readOnly` disable guard, and `confirmProd` protection.
  - Added **`Ctrl+P` Quick Jump** (`SearchDBCatalog`, `DbQuickJumpDialog.svelte`), pure grid selection stats (`dbGridStats.ts`, `dbGridStats.test.ts` wired into `frontend/package.json`, `DbSelectionStatsStrip.svelte`), and AES-256-GCM encrypted `.sql.gz.enc` backups/restore (`backup_enc.go`, `DbTransferDialog.svelte`, `DbEncryptedRestoreDialog.svelte`).
  - Expanded `--cli db` with `query <connId> <sql> [--format json|csv|table]` and `diff <srcId> <tgtId> <table>`.
- **Redis v2 (`internal/redisx/`, `internal/store/redis_v6.go`, `internal/app/mod_redis_v6.go`, `frontend/src/views/redis/`):**
  - Added connection folders (`SetRedisConnectionFolder`, `ListRedisConnectionFolders`), SSH tunnel badge, and pre-save draft connection testing (`RedisTestConnectionDraft` / `RedisTestConnectionDetailed`).
  - Added `Lua & Pipeline` tab (`lua.go`, `RedisLuaPipelinePane.svelte`, `EVAL_RO` badge on RO, max 100 pipeline commands) and `Memory & Monitor` tab (`prefix_mem.go`, `monitor.go`, `RedisMemoryTreePane.svelte`, `RedisMonitorStream.svelte` capped to 200 lines with 5-minute auto-stop and unconditional `confirmProd` on production connections including read-only).
- **HTTP Studio v2 (`internal/httpclient/`, `internal/app/mod_http_v6.go`, `frontend/src/views/http/`):**
  - Added OpenAPI 3 / Postman v2.1 collection import and OpenAPI 3.0.3 export (`openapi_import.go`, `HttpImportSpecDialog.svelte`).
  - Added declarative `jsonpath`/`header`/`regex` variable extractors (`extractors.go`, `HttpExtractorsPane.svelte`), pinned baseline unified/side-by-side response diff (`diff.go`, `HttpResponseDiffPane.svelte`), and 1-click GraphQL schema introspection (`graphql_introspect.go`, `HttpGraphqlPane.svelte`).
- **Stack Topology, Overlays & Team Bundles (`internal/config/`, `internal/app/`, `frontend/src/views/services/`, `frontend/src/modules/workspaces/`):**
  - Added live layered **Stack Topology** graph (`mod_topology.go`, `StackTopologyPane.svelte`, `Table | Topology` toggle in `ServicesToolbar.svelte`) with CSS-token SVG edges, port conflict highlights, layer filters, and inspector detail card.
  - Added `.dev0.json` v5 **Overlays** (`workspace_v5.go`, `WorkspaceOverlaysPanel.svelte`, `SafeMode = true` default, `confirmProd` on prod overlays) and secret-free SHA-256 verified **`.dev0.bundle`** export/import (`bundle.go`, `WorkspaceBundleDialog.svelte`, rejecting secret keys/inline credentials/PEMs with constant-time digest verification).
- **Platform v5/v4, Global Search v2 & Multi-Window Sync (`internal/config/schema_v5.go`, `internal/daemon/`, `internal/plugins/protocol_v4.go`, `internal/app/`):**
  - Upgraded `config.json` to `schemaVersion: 5` (`windowSync`, optional `activeOverlay`) with lossless `v2`/`v3`/`v4 → v5` auto-migration and atomic `0600` backups.
  - Upgraded `dev0d` to **IPC Protocol v5** (`ipc_v5.go`, `MinProtocolVersion = 4` negotiation, bounded 256-LRU `DBPoolBroker`, non-blocking `WindowSyncHub`) and Tier B plugins to **Plugin Protocol v4** (`ui:tab`, `formatter:sql`, `formatter:redis`, `mcp:tool` with `v4`/`v3`/`v2` fallback).
  - Added `GlobalSearchV2` (cap 60, redacted) in `CommandPalette.svelte`, multi-window sync indicator in `ShellStatusBar.svelte`, and synced pop-out tooltip in `TitleBar.svelte`.
- **Testing, Fuzz CI & Docs:**
  - Fixed `e2e/smoke.spec.mjs` visibility assertion (`:not(.hidden)`), added `e2e/v6.spec.mjs`, registered **8 new fuzz targets** in `.github/workflows/fuzz.yml` (**26 total**), wired `dbGridStats.test.ts` into `frontend/package.json`, added `docs/migration/v5-to-v6.md`, and updated reference docs.

## [5.1.0] - 2026-12-23

Adds DBeaver-style nested connection folder grouping, an inline SSH Tunnel tab with create-and-attach bastion creation and TOFU retry, opt-in production write unlock, and pre-save draft connection testing with latency, server version, SSH, and TLS telemetry. Zero breaking config or SQLite schema migrations.

### Added

- **Connection Folders & Detailed/Draft Test RPCs (`internal/store`, `internal/app/`):**
  - Added optional `folder` field on `DBConnection` with normalization, plus `TestDBConnectionDetailed` and `TestDBConnectionDraft` RPCs returning latency (`latencyMs`), `serverVersion`, `viaSsh`, and `tlsActive`.
- **Nested Connection Grouping Tree (`frontend/src/views/database/`):**
  - Added `dbConnGrouping.ts` (`folder` / `env` / `flat` modes, nested `/`-path merging, search across SSH bastion labels) and recursive `DbConnectionGroupTree.svelte` with persistent expand/collapse state, count badges, keyboard navigation, and `SSH: <hostLabel>` badges.
  - Wired `Folder | Env | Flat` mode toggles in `DbConnectionsPanel.svelte` and subtle `via SSH: <hostLabel>` metadata in `DatabaseView.svelte` toolbar.
- **SSH Tunnel Tab, Inline Host Creation & Pre-Save Testing (`DbConnectionDialog.svelte`, `DbConnectionSshTab.svelte`):**
  - Added `General | SSH Tunnel` tabs with `Folder / Group` datalist autocomplete, `Direct (no SSH) | Saved SSH host | Create & attach` inline bastion creator (OS Keyring secrets, optional jump host, immediate secret clearing), and pre-save **Test connection** footer button with inline latency/version/SSH/TLS status and `Trust host key & retry` TOFU flow.
  - Production environment defaults `readOnly` to `true` while permitting explicit opt-in write unlock with inline warning banner (`PROD` vs `PROD RO`).
- **Docs & E2E:**
  - Updated `docs/guide/database.md` and `README.md`, and expanded `e2e/database.spec.mjs` with nested folder grouping, mode switching, inline SSH Tunnel creation, and pre-save connection testing coverage.

## [5.0.0] - 2026-12-23

Major **Database Workbench** overhaul delivering a HeidiSQL-style split layout, server-level multi-database connections, inline Table Designer, Power Data Grid, Server Admin console, streaming SQL dump dialog, expanded `db` CLI verbs, and three read-only MCP tools. Zero breaking `config.json` or SQLite schema migrations — existing `v4.x` connections open directly.

### Added

- **Server-Level Multi-DB Backend & Core APIs (`internal/db/`):**
  - Made `databaseName` optional for MySQL/PostgreSQL connections via `WithDatabase` and per-`(connID, database)` pooling (`driver.go`, plus `TotalCount` on `QueryResult`).
  - Added catalog management (`databases.go`: `ListDatabases`, `CreateDatabaseWithOptions`, `DropDatabase` blocking system DBs), object explorer (`objects.go`: tables/views/triggers/routines/events + DDL lookup), inline DDL designer & maintenance (`ddl_designer.go`: `GetTableFullSchema`, `BuildTableAlterBatchSQL`, `ApplyTableDDL`, allowlisted `MaintainTables`), validated Raw `WHERE` + multi-column sort + optional exact `COUNT(*)` (`filter.go`), row formatter (`export_rows.go`: `insert`/`update`/`tsv`/`markdown`/`csv`/`json`), server admin introspection (`server_info.go`), and pure-Go streaming SQL/gzip dump (`dump_advanced.go`).
  - Added `FuzzValidateWhereClause` and `FuzzBuildTableAlterBatchSQL` (`internal/db/fuzz_test.go`).
- **App RPCs, CLI Verbs & Read-Only MCP v5 Tools (`internal/app/`):**
  - Added `mod_db_objects.go` and `mod_db_admin.go` exposing catalog, object DDL, table designer, table maintenance (`ReadOnly` & `confirmProd` enforced incl. `optimize`), row formatting, database-scoped query/explain/edit RPCs, server process/variable/status/user inspection, process kill guards, and path-validated `ExportDBSQLAdvanced` with `db:export-progress` events.
  - Expanded `dev0.exe --cli db` with `list`, `databases <connId>`, `objects <connId> [database]`, `schema <connId> <table> [database]`, and `processes <connId>`.
  - Added read-only MCP v5 tools (`mcp_db_v5.go`): `db_list_databases`, `db_list_objects` (500-object cap), and `db_table_schema` (200-trigger cap).
- **HeidiSQL Database Workbench UI (`frontend/src/views/database/`):**
  - Rebuilt `DatabaseView.svelte` with a left Connections & expandable Server → Databases tree (`DbConnectionsPanel`, `DbConnectionDbTree` with pinning & system DB toggle; zero table lists under connections), right 8-tab workspace (`DbWorkspaceTabs`, `DbWorkspaceHost`: `Database | Table | Data | Query | ER | Diff | Backups | Server`), and collapsible `DbSqlActivityLog` strip (`Copy SQL`, `Open in Query`, `Clear`).
  - Added `DbObjectsPane` / `DbObjectsToolbar`, inline `DbTableDesignerPane` (`Columns | Indexes | Foreign Keys | Options | SQL`), `DbDataPane` (Visual/Raw `WHERE`, multi-sort, column resize/visibility, `Copy As`), `DbQueryWorkspace`, `DbServerPane` (`Processes | Variables | Status | Users`), `DbCreateDatabaseDialog`, and `DbTransferDialog`.
- **Docs & Migration:**
  - Added `docs/guide/database.md` and `docs/migration/v4-to-v5.md`, updated VitePress sidebar, CLI reference, architecture overview, README, and `DESIGN.md`.

### Changed

- Retired `DbTablesSidebar.svelte`, `DbBottomPane.svelte`, and `DbSchemaTable.svelte` in favor of the modular 8-tab HeidiSQL workbench panes.

## [4.0.2] - 2026-12-22

### Fixed

- **Direct `v2 → v4` Config & Workspace Auto-Migration:** Restored lossless automatic migration for `schemaVersion: 2` `config.json` and `.dev0.json` files (preserving `network.webServer` → `proxy.engine` and writing `0600` `config.v2.*.bak.json` / `.dev0.v2.*.bak.json` backups), fixing silent startup failures when upgrading directly from `v2.x` via Scoop (`internal/config/config.go`, `schema_v4.go`, `workspace_v4.go`, `deprecations.go`). Only `v1` (`< 2`) files remain rejected.
- **Visible Fatal GUI Startup Errors:** Added `app.ReportFatalStartupError` (`internal/app/startup_error_{windows,other}.go`, wired into `main.go`) to write `<BaseDir>/logs/startup-error.log` and show a native Windows error `MessageBoxW` when `-H windowsgui` fails to initialize instead of exiting silently.
- **`publish-scoop` PowerShell Syntax:** Fixed backtick-continued `.Replace(...)` method chaining in `.github/workflows/release.yml` (`3e69ef1`) so stable release tags auto-update `dev0hq/scoop-bucket` cleanly.

## [4.0.1] - 2026-12-22

### Fixed

- **Cross-OS Release Linking (`.syso` Arch Scoping):** Replaced the unconstrained root `dev0.syso` Windows COFF object with build-constrained `dev0_windows_amd64.syso` and `dev0_windows_arm64.syso` generated via `wails3 generate syso`, preventing Go from linking the Windows x86-64 COFF resource (`000000.o`) during native Linux `arm64` and macOS builds (`build/windows/Taskfile.yml`, `.github/workflows/release.yml`).

## [4.0.0] - 2026-12-22

Major platform, architecture, and design release completing the Quiet Graphite Workbench across all 13 tabs, promoting the per-user `dev0d` daemon (IPC Protocol v4) and pure-Go `"native"` reverse proxy to fresh-install defaults, introducing `schemaVersion: 4` configuration/manifests and Plugin Protocol v3, and removing legacy v1/v2 shims and duplicate RPCs. Existing `v3.x` installs migrate losslessly with automatic `0600` backups.

### Breaking Changes

- **`config.json` `schemaVersion: 4` & `.dev0.json` `schemaVersion: 4`:** Consolidated `network.webServer` → `proxy.engine` (`"native"` default on fresh installs; existing `v3.x` choices preserved with `config.v3.*.bak.json`), enabled `dev0d` by default (`--in-process` emergency fallback in `main.go`), and removed legacy `schema_v2.go` / `workspace_v2.go` shims (`< v3` files fail with an upgrade-via-`v3.4.x` message).
- **Path-Free `.dev0.lock` v2 & Model/RPC Cleanups:** Made cross-OS path-free `.dev0.lock` `version: 2` the default (retaining v1 read compatibility), renamed `workspace.Inspection.MigratedFromV1` → `NeedsMigration`, retired `LogsAPI.QueryLogs` (replaced by `QueryLogsV2`), retired single-PK `DBAPI.UpdateDBRow`/`DeleteDBRow` and `DBAPI.*QueryBookmark*` (losslessly migrated to `saved_queries`), retired duplicate `RedisAPI.RedisSlowLog`, and decoupled Redis connections into a dedicated `redis_connections` SQLite table with pre-migration `dev0.v3.*.bak.db` backups.
- **Retired Legacy v1 CSS:** Deleted all retired v1 `.page-head`, `.summary-strip`, `.metric*`, `.table-wrap`, `.panel*`, and `.empty-state` classes from `frontend/src/styles/tokens.css`.

### Added

- **IPC Protocol v4, Authoritative `dev0d` Daemon, PTY Mux & 25 MiB Log Index:**
  - Upgraded `internal/daemon/` to IPC Protocol v4 (`hello` capability handshake, multiplexed `FrameTypeStream`, graceful upgrade handoff), added detachable PTY session registry (`64 KiB/session` scrollback, `pty.create`/`attach`/`detach`/`write`/`resize`/`list`/`kill`, `dev0 --cli attach <session>`), added bounded rotating `25 MiB` session log index (`QueryLogsV2` with `since:15m` and structured `level:>=warn source:nginx` predicates), added `ServiceManifest` v2 (`readiness`, `gracefulStopSignal`, `envFromVault`, `memoryLimitMB`, `cpuLimitPct`), and split tray quit into `Quit GUI only` vs `Quit & stop stack`.
- **Database Transactions, Redis RESP3/Telemetry, HTTP Keyring Secrets & Runner, Reviews `ForgeV2`:**
  - Added opt-in pinned DB session transactions (`BeginDBTx`/`CommitDBTx`/`RollbackDBTx`/`GetDBTxStatus` with 5m idle auto-rollback) and unified `db:driver` + workspace/remote DB source discovery (`ListUnifiedDBSources`).
  - Added opt-in Redis RESP3 (`Protocol: 3`), RedisJSON/RediSearch module detection (`RedisDetectModules`), 2s `redis:telemetry` EventBus feed (`RedisTelemetryBar`), and `FuzzRedisClusterCursor`.
  - Upgraded HTTP secrets (auth tokens, sensitive headers, secret env vars) to OS keyring `SecretRef` with zero plaintext in SQLite and `[REDACTED]` cURL output, added 8-tab HTTP workbench (`HttpTabBar`), sequential Collection Runner (`RunHTTPCollection`, `dev0 --cli http run`), and `FuzzCollectionRunner`.
  - Added `ForgeV2` capability interface (cursor pagination + file+line CI check annotations `ListPRCheckAnnotations` for GitHub & GitLab) and `reviews_inbox_cache` SQLite startup hydration.
- **SSH FIDO2 & `ProxyCommand`, `Devbox` v4 Auto-Tunneling, Plugin Protocol v3 & SQLite MCP Audit:**
  - Added SSH FIDO2 (`sk-ssh-ed25519` / `sk-ecdsa-sha2-nistp256`) key recognition and allowlisted SHA-256 pinned `ProxyCommand` templates (`aws ssm`, `cloudflared access ssh`, `ssh -W`) via `ssh_host_options`.
  - Upgraded `remote.Devbox` to `SchemaVersion = 4` (pinning `SSHHostID` + `SSHHostFingerprint` in canonical SHA-256 spec so host-key rotation invalidates trust fail-closed) with `allowAutoTunnel` startup automation (skipping untrusted/prod devboxes).
  - Upgraded Tier B plugins to bidirectional JSON-RPC 2.0 **Protocol v3** (`host.query` + streaming `ui.panel.update` with v2 negotiation shim), Ed25519 signed `RegistryIndex` verification (`CheckSignedRegistryUpdates`), and OS sandbox resource caps (`JobObject` / POSIX process group + `RLIMIT_AS`).
  - Added SQLite-persisted redacted MCP audit log (`mcp_audit_log`, 1,000-row ring) and fail-closed headless approver guard (`ErrMCPNoGUIApprover`).
- **Bundle, Architecture, E2E, Packaging, SBOM & `v4.0.0` Docs:**
  - Lazy-loaded `CommandPalette`, `LogDrawer`, `McpApprovalModal`, and `ShellPopout` (shrinking eager `index.js` to `~66.6 kB` / `~22.0 kB` gzip), trimmed `frontend/src/lib/types.ts` via type-only Wails binding re-exports, and tightened `TestArchMaxSvelteFileLOC` to `<= 450 LOC` with **0 exceptions** across every `.svelte` file.
  - Expanded Playwright E2E matrix (`dark`/`light`, `compact`/`comfortable`, `1280×720`/`768×640`/200% zoom, 4 LeftRail clusters, a11y landmarks), reached **18/18** weekly fuzz targets, added CycloneDX 1.5 SBOM + `actions/attest-build-provenance@v2`, added Homebrew cask template + `dev0d` Scoop/Winget packaging, and authored `docs/migration/v3-to-v4.md` + updated all guides.
- **FastCGI Maturity, Multi-Worker PHP Pools, `dev0 top --watch` & Opt-In `dev0d` Supervision:**
  - Streamed `FCGI_STDIN` chunks directly from `req.Body` (`ErrFCGIBodyTooLarge` → `413`) with optional `FCGI_KEEP_CONN` idle connection pooling (`internal/proxy/fcgi_pool.go`) and automatic 30-day leaf TLS certificate renewal (`internal/vhosts/tls.go`).
  - Added multi-worker PHP pools (`1..4` workers, `StartPHPPoolWithWorkers`/`SetPHPPoolWorkers`), CLI verbs `services start-all|stop-all|pools|jobs`, inline Site Aliases editor, Loopback DNS toolbar status dot, auto-discovered project tasks, and per-site PHP/Node version selectors.
  - Added interactive `dev0 --cli top --watch` ANSI TUI (`1s` tick, CPU/RAM sparklines, start/stop/restart/tail controls) and opt-in `dev0d` supervision bridge (`ServiceBackend` / `DaemonServiceBackend`, `services.*`/`logs.recent`/`daemon.shutdown` RPCs, `GetDaemonStatus`/`StartDaemon`/`StopDaemon`).
  - Added portable `.dev0.lock` (`GenerateWorkspaceLockPortable`, `--portable`), `WorkspaceUp` remote tunnel & proxy activation, `WorkspacesModule.Bootstrap()`, built-in `caddy` & `symfony` log parsers, 8-file merged log tailing & `.jsonl` export, persisted redacted terminal Runner history (`terminal_runner_history`), pure-TS xterm clickable links, `Ctrl+F` search, OSC 7/133 titles/markers, and per-workspace tab layouts.
- **HTTP Timing/Rules, Redis Streams v2, SSH Agent Forwarding, Compose/PM2 Remotes, Reviews CLI, Plugins Snapshots & Vault CLI:**
  - Added `net/http/httptrace` timing waterfall (`dnsMs`/`tcpMs`/`tlsMs`/`ttfbMs`/`transferMs`), bi-directional query/header KV & Multipart editors, Request Rules / Response Tests (`EvaluateHTTPRules`), Traffic Inspector search/method/status filters + `"Save as Assertion"`, and GraphQL/WS/SSE auth headers drawer.
  - Added Redis Streams v2 (`XREVRANGE`, `XTRIM MAXLEN ~`, `XINFO GROUPS`, `XPENDING`, `XACK`), inline Pub/Sub `PUBLISH`, persisted redacted Redis console history (`redis_console_history`), and command signature hints.
  - Added opt-in per-host SSH `forwardAgent` (`default: false`, fail-closed when local agent unavailable) and `ssh:host-state` live eviction/disconnect events.
  - Added allowlisted `docker-compose` and `pm2` remote supervisors (`FuzzRemoteSupervisors`), `.dev0.json` v3 `remote` sync (`SyncWorkspaceRemotes`), Reviews CLI (`dev0 --cli reviews list|checks|diff`), opt-in ETag 60s background refresh, scoped secret-redacted Plugin host context snapshots (`read:sites`/`read:services`/`read:logs`), `dev0 --cli plugins start|stop|approve|revoke|uninstall`, detailed pack load errors (`FuzzPluginPanelSchema`), and `dev0 --cli vault seal|unseal|status`.
  - Expanded Doctor with `dev0d`, `native` proxy, `plugins.d` drift, and `trusted_remotes` drift checks + one-click action jumps, extended Ed25519ph `manifest.json` signing across Windows/macOS/Linux (`amd64`/`arm64`), registered 16 weekly fuzz targets in `.github/workflows/fuzz.yml`, and enforced `TestArchMaxSvelteFileLOC` (`<= 500 LOC`, zero exceptions) across all `.svelte` components.
- **Full Quiet Graphite Phase 3–4 Distill:**
  - Distilled all 13 tabs (`Services`, `Sites`, `Workspaces`, `Database`, `Redis`, `HTTP`, `Terminal`, `SSH`, `Remotes`, `Logs`, `Reviews`, `Plugins`, `Settings`) onto flat Rack Line hairlines, single primary CTAs, unified `<UiSplitPane>` master-detail layouts, and zero legacy `.panel`/`.table-wrap` wrappers (`App.svelte` trimmed to `464 LOC`, `DatabaseView.svelte` to `414 LOC`).
- **Quiet Graphite Workbench Phase 2 (Shell Minimalism & 13-Tab IA) & Linux `arm64` Packaging:**
  - Tightened shell vertical frame to `64 px` (`38 px` `TitleBar` + `26 px` unified `ShellStatusBar`), folded collapsed `LogDrawer` trigger (`Ctrl+\``) into the StatusBar (auto-hidden on `Logs`), quieted `WorkspaceSwitcher`, and updated `ShellSkeleton`, `CommandPalette`, and `TrayPopover`.
  - Grouped the 13-tab `ShellRail` into 4 labeled/divided clusters (`Local Stack`, `Data & API`, `Remote & Shell`, `Inspect & Code`) with `Settings` pinned at bottom and zero healthy/idle status dots.
  - Added Linux `arm64` (`dev0-vX.Y.Z-linux-arm64.tar.gz` bundling `dev0` + `dev0d`) to `.github/workflows/release.yml`.
- **Native Go Proxy Live, Service `DependsOn`, Virtualized Logs, Terminal Env & Workspace Vaults:**
  - Wired `internal/proxy.Server` end-to-end in `SitesModule` (`proxy_bridge.go`) with front-controller `/index.php` fallback, aliases, configurable loopback `BindAddress`, HTTP→HTTPS redirects, longest-prefix `PathRoutes`, and live tap forwarding into `HTTPModule.RecordProxyTap`.
  - Added topological `DependsOn` service startup with bounded readiness wait (`ProbeHealth`), allowlisted non-shell `cmd:` health probes, and `ProbeLatencyMs` telemetry.
  - Added windowed virtual scrolling (`<= 80` DOM rows) and clickable JSON `field-chip` filter pills in `LogsList`, unified live-stream file tailing, per-site PHP/Node/trusted `.dev0.json` env injection in PTY & `LocalShell.Run`, collapsed 2-bar Terminal chrome, `.dev0.vault` seal/unseal RPCs & modal, and trust-gated `hooks.onUp`/`onDown`.
- **Database, Redis & HTTP Workbench Power:**
  - Added multi-tab SQL editor (up to 8 tabs, statement-at-cursor `Ctrl+Enter`, `Shift+Alt+F` formatter), virtualized sortable/parameterized-filter `DbDataGrid` (`PreviewDBTableWithOptions`, `FuzzPreviewFilterSQL`), local rollback-wrapped `EXPLAIN ANALYZE` (`ExplainDBQueryAnalyze`), and DDL `RenameColumn` / `AlterColumnType` / `AddForeignKey`.
  - Added typed paginated Redis collection editors (`HSCAN`/`HSET`/`HDEL`, `LRANGE`/`LPUSH`/`RPUSH`/`LSET`/`LREM`, `SSCAN`/`SADD`/`SREM`, `ZRANGE`/`ZADD`/`ZREM` honoring Safe Mode & `confirmProd`), `JSON | Hex | Raw` string switcher, virtualized key/PubSub lists, and `UiToolbar` center tabs.
  - Added collapsible HTTP Collections/Saved/History sidebar, Environment selector + `{{var}}`/`sessionVars` interpolation (`FuzzHTTPVarInterpolate`, secret values never stored in `http_history`), Webhook Mock/HMAC/Forward Rules & per-event delete, and 3-mode (`Client | Webhooks | Traffic`) HTTP workbench.
- **SSH SFTP CRUD, Remotes Live Logs, 6-Forge Review Threads, Plugins Lifecycle, Settings 6-Section IA & Mutating MCP Hub:**
  - Unified SSH SFTP editing on CodeMirror (`sftpWriteText`) with `Upload`, `Download`, `New folder`, `Rename`, `Chmod`, and `Delete` (`confirmProd`-guarded).
  - Added bounded cancellable `StreamRemoteLogs`/`StopRemoteLogStream` (`journalctl -f` / `supervisorctl tail -f`, `store.Redact`, max 4 streams) multiplexed into `logs:live`.
  - Extended `GetPullRequestThread` & `PostInlineReviewComment` to Gitea, Forgejo, Bitbucket, and Azure DevOps (6-forge parity), plus one-click `"Checkout in new worktree…"` (`CheckoutBranchWorktree`) and post-merge worktree cleanup.
  - Added symlink-safe `UninstallPlugin`/`UninstallPack`, registry update diffing, SHA-verified opt-in `autoStart`, and saved registry bookmarks with `"Official dev0 Registry"` preset.
  - Restructured Settings into 6 sections (`General & Daemon`, `Appearance` with WCAG AA contrast warning, `Stack & Network`, `Security & Vault`, inline `AI & MCP Hub` with pinned loopback port & client JSON copy, `Modules & Shortcuts`) and added 4 opt-in mutating MCP tools (`service_restart`, `workspace_up`, `db_write_query`, `redis_write_cmd`) with global EventBus-driven `<McpApprovalModal>`.
- **Quiet Graphite Workbench (Design Phase 1) & Cross-OS CI/Packaging:**
  - Refined `frontend/src/styles/tokens.css` to a 3-layer tonal surface system (`--bg-deep`, `--bg`, `--surface`/`--surface-2`), softened borders, tighter `4px`/`8px` radii, `.badge.err` error badge parity, borderless ghost secondary toolbar actions, and 2-weight `IBM Plex Sans` chrome (`DESIGN.md`, `PRODUCT.md`, `.unslop-anything/chart.md`).
  - Added accessible `<UiSafeModeBadge>` and `<UiMetaRow>` shared UI primitives wired across Database and Redis toolbars.
  - Added macOS Go 1.26 `-ld_classic` linker fallback + architecture verification, `dev0d` binary packaging across Windows (`amd64`/`arm64`), macOS (`arm64`/`amd64`), and Linux (`amd64`), Windows NSIS installer bundling/teardown of `dev0d.exe`, and a Playwright E2E smoke CI job against headless `dev0-server`.
- **Database, Redis & HTTP Workbench Upgrades:**
  - Added PostgreSQL multi-schema introspection and sidebar schema picker (`ListDBSchemas`, `ListDBTablesInSchema`), composite-PK & staged batch row edits (`ApplyDBBatchEditsConfirmed`, `PreviewDBBatchEditsSQL`) with `confirmProd` guard, configurable query timeout (`RunDBQueryWithTimeout`), `VALUES`/`TABLE`/`DESCRIBE`/`... RETURNING` result-set support, and `ExportSchemaDiffSQL`.
  - Added `RedisAPI.RedisTestConnection`, full Redis Cluster multi-shard `SCAN` (`ForEachMaster` composite cursors) and `SampleMemoryUsage`, `:` namespace tree view toggle, multi-select bulk delete (`RedisDeleteKeys` with `confirmProd`), and inline `INFO keyspace` `db0–db15` switcher.
  - Replaced 2-second polling timers in HTTP Webhooks & Traffic Inspector with live `EventBus` push events (`http:webhook-event`, `http:traffic-captured`).
- **SSH, Remotes, Reviews, Plugins & Settings Upgrades:**
  - Consolidated `~/.ssh/config` parsing into `internal/ssh/sshconfig.go` with bounded `Include` recursion/containment and `ProxyJump` resolution, promoted `SshConfigImportDialog`, exposed `-L`/`-R`/`-D` tunnels + Saved Tunnel Profiles (`ssh_saved_tunnels`), and added `ssh:tunnels-changed` eviction events.
  - Added `ListRemotesWithTrust`, `StartRemoteTunnels`, `StopRemoteTunnels`, and `--cli remote tunnels up|down` enforcing fail-closed SHA-256 trust, loopback-only binds, and `confirmProd`.
  - Added `GetPullRequestThread` and `PostInlineReviewComment` for GitHub and GitLab with `Conversation`/`Files` tabs and click-gutter `+` inline comment composer, plus compile-time `ReviewWriter` assertions and scope mappings across all 6 forge providers.
  - Added `CheckPluginDBQueryNoSQL` Safe Mode guard and wired `PluginDbQueryDrawer` / `PluginDbRunner` into both Plugins and Database views.
  - Added `proxy.httpPort`/`proxy.httpsPort` and `remotes.defaultTimeoutSec`/`remotes.allowAutoTunnel` controls in Settings, allowed `"native"` in `ApplyStackProfile`, and added `Switch workspace…` to the Command Palette.

### Fixed

- **Core Tabs (`sites`, `services`, `logs`, `terminal`, `workspaces`):**
  - Updated site scaffolding to emit valid `schemaVersion: 3` `.dev0.json` manifests, hardened PHP-CGI pools (`PHP_FCGI_MAX_REQUESTS=0` + bounded exponential auto-restart), validated scheduler `WorkDir` and aligned cron runs to `:00` boundaries with `RuntimeBinDirs` PATH injection.
  - Preserved structured log fields (`Details`, `Fields`, `Fingerprint`, `TSUnixMilli`) through `RingBuffer.AppendEntry` and sorted `TailMergedFiles` chronologically.
  - Kept `XTermPane` mounted across horizontal/vertical terminal split toggles, added `RuntimeBinDirs` + Job Object/PGID timeout containment to `LocalShell.Run`, and selected OS-native default shells.
  - Fixed `WorkspaceSwitch` to stop prior watchers after fail-closed trust verification, `WorkspaceUp` to start declared PHP pools, and `resolveWorkspaceRuntimes` to scan installed Node versions.
- **Lifecycle, A11y & Copy:**
  - Fixed `HTTPModule.Close()` to stop the loopback traffic capture proxy listener on shutdown.
  - Fixed `RedisView` test-connection call (previously routed to SQL `testDBConnection`), hydrated accurate remote trust badges on initial load, fixed nested `<main>` landmark in Remotes view, added keyboard-accessible grid cells in `DbDataGrid`, wired missing `forId` form labels, and normalized OS-neutral copy across SSH, Reviews, Settings, and Doctor.

## [3.0.0] - 2026-12-21

Major platform release adding the optional headless `dev0d` daemon (IPC Protocol v3), declarative Remote SSH Devboxes, an opt-in pure-Go reverse proxy & PHP FastCGI engine (`"native"`), and `schemaVersion: 3` configuration and workspace manifests. Existing `v2.x` user data migrates losslessly.

### Added

- **Headless Per-User Daemon (`cmd/dev0d`, `internal/daemon`):**
  - Added optional `dev0d` binary (`-socket`, `-version`, `-print-endpoint`) speaking IPC Protocol v3 (4-byte big-endian length prefix, strict JSON with `DisallowUnknownFields`, `1 MiB` frame cap, `ping`/`version`/`status`/`subscribe` fan-out).
  - Windows transport uses a Named Pipe (`\\.\pipe\dev0-<sidhash>`) with protected current-user SDDL DACL, `FILE_FLAG_FIRST_PIPE_INSTANCE`, and `PIPE_REJECT_REMOTE_CLIENTS`; POSIX transport uses a `0600` Unix socket inside a `0700` dir with UID checks and stale-socket probing. Zero TCP listener.
  - Added `--cli top [--table]` (`internal/app/cli_top.go`) for live service, watcher, RAM/CPU, goroutine, and non-blocking `dev0d` status snapshots.
- **Remote SSH Devboxes (`internal/remote`, `internal/app/mod_remotes.go`, `frontend/src/modules/remotes/`):**
  - Added `RemotesModule` (`RemotesAPI`, `trusted_remotes` & `remote_devboxes` migrations, `--cli remote <list|trust|revoke|status|service|tunnels>`).
  - Supports `systemd --user` and `supervisord` control over saved SSH hosts, declared-service allowlists, bounded redacted logs (`2000` lines / `256 KiB` / `8192` bytes/line via `store.Redact`), and loopback-only tunnel matrix validation with port-conflict detection.
- **Native Go Proxy & FastCGI Engine (`internal/proxy`):**
  - Added opt-in 4th selectable engine (`"native"` alongside `nginx`, `caddy`, `apache`; default stays `"nginx"`).
  - Includes strict loopback binding, `atomic.Pointer` zero-downtime `RouteTable` hot-swap, dynamic SNI TLS 1.2+ with HTTP/2 ALPN (`SNIStore`, `256`-entry LRU cache), WebSocket/SSE passthrough, pure-Go FastCGI v1 client with strict document-root confinement and `httpoxy` protection, and opt-in `256 KiB` traffic capture tap.
- **Schema v3 & Docs:**
  - Added `config.json` `schemaVersion: 3` (`daemon`, `remotes`, `proxy`) with lossless v2 auto-migration and timestamped `config.v2.*.bak.json` (`0600`) backup (`internal/config/schema_v3.go`).
  - Added `.dev0.json` v3 (`remote`, `proxy`) with in-memory v2 auto-adaptation and `.dev0.v2.*.bak.json` backup on `workspace migrate` (`internal/config/workspace_v3.go`).
  - Added VitePress guides for [`v2 → v3` migration](docs/migration/v2-to-v3.md), [headless `dev0d` daemon](docs/guide/daemon.md), [Remote SSH Devboxes](docs/guide/remotes.md), and [Native Go Proxy & FastCGI](docs/guide/native-proxy.md).

### Changed

- **`--cli` envelope bumped to `version: 3` (`CLIVersion = 3`).**
- **Updated `docs/configuration.md`, `docs/architecture.md`, `docs/reference/cli.md`, `README.md`, `AGENTS.md`, and sidebar navigation for `v3.0.0`.**

### Removed

- **`--legacy-json` CLI flag:** passing `--legacy-json` now fails closed with exit code `1`, writes a removal error to `stderr`, and emits a `version: 3` error envelope to `stdout`.
- **`v1` config and workspace manifest readers:** `config.json` and `.dev0.json` files with `schemaVersion < 2` are rejected with an upgrade message directing users through `v2.5.x` first.

### Security

- Enforced fail-closed constant-time SHA-256 `trusted_remotes` pinning before any remote SSH status, service, or log command; enforced `confirmProd` guard on `prod`/`production` remote devboxes and tunnels.
- Enforced OS-user isolation on `dev0d` IPC endpoints (`SDDL DACL` + owner SID verification on Windows, `0700`/`0600` + UID + symlink checks on POSIX) with zero network exposure.
- Enforced `docRoot` symlink/traversal confinement, `HTTP_PROXY` stripping, and strict CRLF/header validation in `internal/proxy`.
- Expanded fuzz suite to **12 targets** (`FuzzDaemonIPCFrame`, `FuzzProxyRouter`, `FuzzFastCGIRecord` added in `v3.0.0`).

## [2.5.0] - 2026-12-21

Consolidates Wave A1–A3 reliability fixes, cross-platform GA foundations (`v2.1`), live workspace orchestration & Plugin Runtime v2 (`v2.2`), in-GUI MCP Hub, visual DDL designer, `~/.ssh/config` import & `.dev0.vault` (`v2.3`), local HTTP traffic inspector (`v2.4`), and `v3.0.0` deprecation notices.

### Added

- **Cross-Platform GA Foundation (`v2.1`):**
  - Replaced pipe-backed non-Windows terminal stub in `internal/pty/stream_other.go` with a real POSIX controlling PTY via pure-Go `github.com/creack/pty` (`v1.1.24`, zero CGO, zero Windows binary growth) with `Resize` (`Setsize`) and `SIGTERM` → `SIGKILL` process-group teardown.
  - Enabled cross-OS Root CA trust inspection in `internal/doctor/doctor.go`.
  - Added `macos-release` (`arm64`/`amd64` `.tar.gz`) and `linux-release` (`amd64` `.tar.gz`) jobs to `.github/workflows/release.yml` and expanded CI `verify-cross-platform` with headless Linux/macOS `server` builds; kept fail-closed Ed25519ph manifest signing for Windows `.exe` artifacts.
- **Live Workspaces & Plugin Runtime v2 (`v2.2`):**
  - Added live `WorkspaceUp`, `WorkspaceDown`, `WorkspaceSwitch`, and `ActiveWorkspace` orchestration (`internal/app/mod_workspaces.go`, `--cli workspace <up|down|switch> [dir]`) with fail-closed trust checks on `up`/`switch`, `kv_state` persistence, and **TitleBar / Tray Switcher** (`WorkspaceSwitcher.svelte`, `TraySitesList.svelte`).
  - Added Plugin Runtime v2 bridges (`internal/plugins/capabilities.go`, `internal/app/mod_plugins.go`): `db:driver` (`QueryPluginDB` with SQL + NoSQL Safe Mode guards), schema-driven zero-HTML `ui:panel` (`RenderPluginPanel`, `PanelPreview.svelte`), and loopback-only `http:loopback` (`ProxyPluginLoopbackHTTP`).
  - Added read-only SHA-256 **Registry** (`internal/plugins/registry.go`, `ListPluginRegistry`, `InstallFromRegistry`, `RegistryTab.svelte`) with constant-time digest checks, zip-slip protection, and zero auto-enable/auto-approval, plus [`docs/guide/plugin-authoring.md`](docs/guide/plugin-authoring.md).
- **MCP Hub, DDL Designer, SSH Config Import & Vault (`v2.3`):**
  - Added in-GUI opt-in **MCP Loopback HTTP Hub** (`internal/app/mcp_hub.go`, `SettingsMcpHubModal.svelte`) bound to `127.0.0.1:0` with ephemeral `crypto/rand` Bearer auth, `read-only` / `interactive-write` mode selector, fail-closed live approval modal (`60s` timeout → deny), and redacted `200`-entry audit log ring buffer.
  - Added visual DDL/alter SQL designer & schema diff migration export (`internal/db/ddl_edit.go`, `TableDdlDesignerModal.svelte`), read-only `~/.ssh/config` parser/importer (`internal/ssh/sshconfig.go`), and `.dev0.vault` AES-256-GCM + `scrypt` encrypted workspace secret envelope (`internal/config/vault.go` with `FuzzVaultEnvelope`).
- **Local HTTP Traffic Inspector (`v2.4`):**
  - Added opt-in loopback HTTP traffic inspector proxy (`internal/httpclient/capture.go`, `internal/app/mod_http_capture.go`, `HttpTrafficPanel.svelte`) restricted to loopback/`*.test` targets with `256 KiB` body caps, sensitive header redaction, `200`-exchange ring buffer, and one-click **Replay in HTTP Client**.
- **Architecture Tightening & Docs:**
  - Split remaining `>800 LOC` Go files (`app_ops.go`, `mod_db_ops.go`, `github.go`, `gitlab.go`, `writer_providers.go`, `gitlocal/ops.go`, `redisx/commands.go`, `scaffold/{templates,wordpress}.go`) and tightened `TestArchMaxGoFileLOC` to `800 LOC` with zero grandfathered entries.
  - Decomposed remaining legacy Svelte monoliths (`ServicesView`, `SshInspectorDrawer`, `MailpitModal`, `XTermPane`, `ERDiagram`) so every `.svelte` stays `<= 550 LOC`.

### Fixed

- **GitLab & Reviews discovery:** Replaced invalid `reviewer_username=me` with `reviewer_id` + `assigned_to_me` dedup, added `All open` default scope tab across all 6 providers, added repeated/case-insensitive `/api/v4` (and `/api/v3`) normalization, `PRIVATE-TOKEN` → `Bearer` 401 fallback, `/diffs` → `/changes` fallback, self-hosted HTTPS RFC1918/RFC4193 support, and **Test connection** (`TestGitAccount`).
- **Services, Sites, Workspaces, Logs & Terminal:** Fixed tab audit issues across `mod_services*.go`, `mod_sites.go`, `mod_logs.go`, `internal/logs/watcher.go`, `internal/services/php_pools.go`, and corresponding Svelte views (extracted `GitWorktreesSection.svelte` and `WorkspacesSitePicker.svelte`).
- **Databases, Redis, HTTP, SSH, Plugins & Settings:** Fixed MySQL 4-col view `SHOW CREATE TABLE` scan, SQLite `pragma_index_list` error propagation, `MEMORY USAGE` error surfacing, race guards (`reqSeq`/`gqlSeq`/`memSeq`/`slowSeq`), `canEditRows` / `fkByColumn` table-mode guards, `toggleWH` error preservation, `SshV18Modals` sync/reset bugs, `Promise.allSettled` plugin loading, and `SettingsView` `mcpEnabled` dirty-state normalization.

### Deprecated

- **`--legacy-json` CLI flag:** Now prepends `deprecated: --legacy-json will be removed in v3.0.0; migrate to the v2 JSON envelope` to `stderr` (stdout JSON and exit codes unchanged). Scheduled for removal in **`v3.0.0`**.

## [2.0.0] - 2026-12-21

Major architecture, configuration, CLI, extensibility, and performance release covering all five `v2.0.0` pillars. Existing `v1.9.0` data, SQLite databases, and OS keyring / Credential Manager secrets migrate losslessly.

### Added

- **Pillar 1 — Config v2 & CLI v2:**
  - `config.json` `schemaVersion: 2` canonical sectioned layout (`ui`, `network`, `runtimes`, `backupsAndLogs`, `desktop`, `safety`, `mcp`, `modules`, `overrides`) in `internal/config/schema_v2.go`, preserving explicit `false` overrides of default-`true` booleans, writing timestamped `config.v1.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) backups on first load, rejecting `schemaVersion > 2`, and providing read-only `config.ValidateFile`.
  - Unified `--cli` v2 JSON envelope (`{ ok, version: 2, command, data, error }`) in `internal/app/cli_v2.go` with `--legacy-json` escape hatch, plus `config path` and strictly read-only `config validate` subcommands.
- **Pillar 2 — Modular Architecture & Frontend Performance:**
  - Typed, copy-on-write lock-free `EventBus` (`internal/app/event_bus.go`), narrow capability interfaces (`ConfigStore`, `SiteReader`, `ServiceController`, `DBResolver`, `RuntimeProvider`) satisfied by `*app.Deps` (`internal/app/module.go`), end-to-end v1 → v2 migration test (`internal/app/migration_v2_test.go`), and `TestArchMaxGoFileLOC` (`<= 1,000 LOC` cap for new non-test Go files).
  - Decomposed `internal/db/driver.go` (`driver.go`, `sqlite.go`, `mysql.go`, `postgres.go`, `schema.go`, `query.go`) and `internal/services/manager.go` (`manager.go`, `env.go`, `status.go`, `supervisor.go`, `lifecycle.go`) into focused files (`<= 500 LOC`).
  - Decomposed all major Svelte monoliths (`DatabaseView`, `ReviewsView`, `RedisView`, `HttpView`, `SettingsView`, `SitesView`, `LogsView`, `SshView`, `TerminalView`, and `App.svelte`) into cohesive sub-components (`<= 550 LOC`) under `views/<area>/` and `components/shell/`.
  - Extracted `codeEditorEngine.ts` with dynamic `@codemirror/lang-sql` and `@codemirror/lang-json` imports (`UiCodeEditor.svelte` `153 LOC`, zero static CodeMirror imports) and split `bits-ui` / `@floating-ui` / `runed` into `vendor-bits-ui` (`frontend/vite.config.ts`), cutting eager `index-*.js` from `796.7 KB` → `74.6 kB` (`24.9 kB` gzip).
- **Pillar 3 — Declarative Workspaces & Packs/Plugins:**
  - Added `internal/workspace`, `internal/config/workspace_v2.go`, `internal/app/mod_workspaces.go`, and public Draft 2020-12 JSON Schemas (`docs/public/schemas/dev0.v2.schema.json`, `service.v2.schema.json`) supporting `.dev0.json` v2 (`runtimes`, `tasks`, `database`, `routes`), deterministic `.dev0.lock` drift detection, fail-closed `trusted_workspaces` SHA-256 approval, and `--cli workspace <status|doctor|lock|migrate|trust-status> [dir]`.
  - Added `internal/plugins` and opt-in `internal/app/mod_plugins.go` (`DefaultEnabled: false`) supporting Tier A zero-code `packs.d/*.json` packs and Tier B out-of-process stdio JSON-RPC `plugins.d/<id>/` plugins with SHA-256 verification, strict capability allowlist, `plugin_approvals` opt-in, redacted stderr logging, and `--cli plugins <list|packs|verify [id]>`. MongoDB stays out-of-core as an optional preset/plugin.
- **Pillar 4 — MCP v2 & Database/Redis Tooling:**
  - Upgraded MCP server (`internal/app/mcp_v2.go`) with `resources` (`dev0://sites`, `dev0://services`, `dev0://logs/recent`), `prompts` (`diagnose_site`, `inspect_slow_query`), fail-closed `MCPPolicy` (`read-only` default vs `interactive-write` requiring `ConfirmWrite`), and loopback-only Streamable HTTP handler (`NewMCPLoopbackHandler`) with ephemeral constant-time Bearer auth and `1 MiB` body cap.
  - Added SQLite `saved_queries` migration v2 (`ListSavedQueries`, `SaveQuery`, `DeleteSavedQuery`) and `GetDBTableDDL` (`internal/db/ddl.go`, `internal/app/mod_db_v2.go`).
  - Added bounded `SCAN` + `MEMORY USAGE` sampler (`RedisMemoryStats`) and read-only `SLOWLOG` viewer (`RedisSlowlog`, capped at `128`) in `internal/redisx/stats.go` and `internal/app/mod_redis_v2.go`.
  - Added fuzz targets for MCP (`mcp_fuzz_test.go`), workspaces (`workspace/fuzz_test.go`), plugins (`plugins/fuzz_test.go`), and HTTP imports (`httpclient/import_fuzz_test.go`).
- **Pillar 5 — Documentation, Migration & POSIX Beta:**
  - Added VitePress guides for [v1 → v2 migration](docs/migration/v1-to-v2.md), [declarative workspaces](docs/guide/workspaces.md), and [packs & plugins](docs/guide/plugins.md); updated MCP, CLI, configuration, architecture, README, and `AGENTS.md`.
  - Verified clean non-Windows cross-platform parity via `GOOS=linux go vet -tags purego ./internal/...` (**macOS / Linux POSIX Beta**; Windows 10/11 remains primary).

### Breaking Changes

- **`--cli` output format:** stdout is now wrapped in the v2 JSON envelope (`ok`, `version: 2`, `command`, `data`, `error`). Pass `--legacy-json` anywhere in CLI args for v1 raw JSON stdout and error-text stderr.
- **`config.json` on-disk layout:** migrated automatically to sectioned `schemaVersion: 2` on first load (timestamped v1 backup preserved as `config.v1.<YYYYMMDD-HHMMSS>.bak.json` for rollback).
- **Retired frontend compatibility shims:** deleted `frontend/src/lib/backend.ts` and `frontend/src/lib/modules.ts`; import from `modules/<id>/api.ts`, `lib/coreApi.ts`, `lib/moduleTypes.ts`, and `lib/moduleRegistry.ts`.

### Migration Notes

- See [`docs/migration/v1-to-v2.md`](docs/migration/v1-to-v2.md) for upgrade verification (`dev0.exe --cli config validate`), `.dev0.json` v2 migration (`workspace migrate`), and clean rollback steps to `v1.9.0`.

### Security

- Enforced fail-closed trust approval (`trusted_workspaces`, constant-time SHA-256) before executing workspace-declared `watchers`, `tasks`, or `hooks`.
- Enforced fail-closed plugin approval (`plugin_approvals`, mandatory SHA-256 verification, capability allowlist, `1 MiB` JSON-RPC frame cap, redacted stderr logs) with `plugins` disabled by default.
- Enforced fail-closed `MCPPolicy` (`read-only` default), Safe Mode checks on all DB/Redis calls, loopback-only `RemoteAddr` checks, and constant-time ephemeral Bearer token validation on the Streamable HTTP MCP handler.
- Refused symlinks, traversal, and non-regular files across `.dev0.lock`, `packs.d/`, `plugins.d/`, and config backups (`0600`).

## [1.9.0] - 2026-12-20

### Added

- **Stack profile switching & local scheduled jobs:** extended `config.StackProfile` with `webServer`, `nodeVersion`, and `servicePorts` (`ApplyStackProfile` applies them atomically); added `internal/services/scheduler.go` (`@hourly`/`@daily`/`@every Nm`/5-field cron matcher, Windows Job Object supervised runner with overlap guard, timeout, and `64 KiB` output cap); added SQLite `scheduled_jobs` & `scheduled_job_runs` migrations and 5 `ServicesAPI` RPCs (`internal/app/mod_services_sched.go`); wired `ScheduledJobsModal.svelte` into `ServicesView.svelte`.
- **Expanded headless CLI & opt-in read-first MCP bridge:** added `up`, `down`, `status`, `run <site> <task>`, and `diag [outPath]` (secret-redacted `.zip` diagnostics bundle via `store.Redact`) in `internal/app/cli_v19.go`; added pure-stdlib JSON-RPC 2.0 MCP stdio server (`internal/app/mcp_server.go`) gated behind `config.MCPEnabled` (default `false`) or explicit `--mcp --allow`, exposing strictly read-only Safe-Mode-enforced tools (`doctor`, `services_status`, `sites_list`, `logs_tail`, read-only `db_query` / `redis_cmd`, `mailpit_list`); added opt-in MCP & log rotation controls in `SettingsSafetyTab.svelte`.
- **Zero-dep preset companion inspectors:** added pure-stdlib `internal/presetsinspect/` (minimal AWS SigV4 MinIO/S3 bucket/object lister and Meilisearch index/search client strictly restricted to loopback hosts via `netguard.IsLoopbackHost`); exposed 4 `ServicesAPI` RPCs (`internal/app/mod_services_inspect.go`) with session-only credentials and wired `PresetInspectModal.svelte` into `ServicesView.svelte`.
- **Go fuzz targets:** added `FuzzValidateQuery` (`internal/db`), `FuzzDNSHandleQuery` (`internal/vhosts`), `FuzzLogParsers` (`internal/logs`), and `FuzzServiceManifestValidate` (`internal/config`).

### Security

- Kept the local MCP bridge strictly opt-in (`mcpEnabled: false` by default) and enforced read-only + Safe Mode checks on every `db_query` and `redis_cmd` invocation regardless of connection flags.
- Redacted all secrets in `dev0.exe --cli diag` bundles, scheduled job outputs/errors, and MCP responses via `store.Redact`.
- Restricted MinIO/S3 and Meilisearch companion inspectors strictly to loopback hosts with `http.ErrUseLastResponse` and zero credential persistence.

## [1.8.0] - 2026-12-20

### Added

- **WebSocket, SSE & GraphQL client:** promoted `github.com/coder/websocket` and added `internal/httpclient/realtime.go` (`ValidateRealtimeURL`, `DialWebSocket` capped at `256 KiB`, `StreamSSE` with `netguard` SSRF protection for non-local targets) and `internal/httpclient/graphql.go` (`SendGraphQL`, `IntrospectGraphQL`); added Wails `HandleStream` endpoints `http:ws` and `http:sse` in `internal/app/streams_http.go`; exposed `SendGraphQL` & `IntrospectGraphQL` on `HTTPAPI`; wired `GraphQL | WS | SSE` modes via `HttpRealtimePanel.svelte`.
- **API import, extractors, assertions & local webhook routing:** added `internal/httpclient/import.go` (OpenAPI 3.x JSON, Postman v2.1 JSON, cURL parser capped at `2 MiB` & depth-checked) and `internal/httpclient/rules.go` (`EvaluateExtractors`, `EvaluateAssertions`, `MatchWebhookForwardRules`); added SQLite migration v2 (`http_extractors`, `http_assertions`, `webhook_forward_rules`) and `internal/app/mod_http_v18.go` RPCs (secret/sensitive extracted variables kept strictly in ephemeral session memory); added non-blocking local-only webhook auto-forwarding inside `wh.SetOnEvent`; added `HttpRulesDialog.svelte` Import `<UiDialog>`.
- **Inline SFTP editor, Ed25519 keygen & multi-host snippet runner:** added `internal/ssh/sftp_edit.go` (`SFTPReadText` capped at `2 MiB` rejecting symlinks/binary files, atomic `SFTPWriteTextAtomic` with mtime conflict detection, bounded `RunMultiHostSnippet`) and `internal/ssh/keygen.go` (`GenerateEd25519Key` with exclusive `0600`/`0644` creation); exposed `SFTPReadText`, `SFTPWriteText`, `GenerateSSHKey`, and `RunMultiHostSnippet` (with `confirmProd` production guards) in `internal/app/mod_ssh_v18.go`; wired `SshV18Modals.svelte` into `SshView.svelte`.
- **Split ConPTY panes & project task runner:** added `internal/vhosts/tasks.go` (`DiscoverProjectTasks` reading `package.json`, `composer.json`, `Makefile`, `Taskfile.yml`, and `artisan` via `fsutil.ReadFileCapped`); exposed `ListSiteTasks` on `SitesAPI`; added horizontal/vertical `<UiSplitPane>` split ConPTY panes with `2px` `--accent` focus indicator and project task selector in `TerminalView.svelte`.

### Security

- Guarded external WS/SSE targets with `netguard.NewDialContext`, enforced `256 KiB` message caps, and restricted webhook auto-forward targets strictly to local loopback / `*.test` URLs.
- Kept extracted secret/sensitive HTTP variables exclusively in ephemeral session memory (`[session-only]` returned to UI, never persisted to SQLite).
- Enforced `0600` exclusive creation without overwriting on Ed25519 SSH key generation, `2 MiB` regular-file + mtime conflict checks on SFTP inline edits, and explicit `confirmProd` guards on production SFTP writes and multi-host snippet runs.

## [1.7.0] - 2026-12-20

### Added

- **Concurrent per-site PHP pools:** added `internal/services/php_pools.go` (`StartPHPPool`, `StopPHPPool`, `StopAllPHPPools`, `ListPHPPools`, `SyncPHPPools`) managing dedicated loopback-bound PHP-CGI FastCGI pools per version inside Windows Job Objects; exposed `ListPHPPools`, `StartPHPPool`, `StopPHPPool`, and `SyncSitePHPPools` on `ServicesAPI`; added compact PHP Pools strip in `ServicesView.svelte` and resolved pool `:port` badges in `SitesView.svelte`.
- **Native Job Object CPU & RAM telemetry:** added `internal/winproc/telemetry_{windows,other}.go` querying `QueryInformationJobObject` and `GetProcessMemoryInfo` with zero PowerShell spawning; added `telemetryState` sampling (`memoryMb`, `cpuPercent`, `processCount`, 24-point `memoryHistory`) across `ServiceStatus`, `WatcherStatus`, and `PHPPoolStatus`; rendered tabular telemetry & inline SVG sparklines in `ServiceTable.svelte` and total managed stack RAM in `DoctorModal.svelte`.
- **Structured logs, error grouping & rotation:** added configurable `logRotateMaxMb` / `logRotateKeep` in `config.Config` wired to `openServiceLogWithRotation` (`fsutil.UniqueBackupPath` / `PruneBackups`); extended `logs.Entry` with redacted flat JSON `fields` and `fingerprint`; added `internal/logs/structured.go` (`GroupErrors`, `TailMergedFiles`, `parseAuto`); added SQLite `log_filter_presets` migration & 5 `LogsAPI` RPCs; added Grouped Errors toggle, JSON field chips, and saved filter presets in `LogsView.svelte`.
- **Mailpit headers, attachments & OTP quick-copy:** added `internal/mailpit/extras.go` (`GetHeaders`, `DownloadAttachment` capped at `25 MiB` with timeout/redirect blocking, `ExtractQuickActions` for OTP codes & verification/reset links); exposed `MailpitGetHeaders`, `MailpitExtractQuickActions`, and `MailpitSaveAttachment` (atomic writes to `%AppData%\dev0\downloads\mailpit`) on `ServicesAPI`; updated `MailpitModal.svelte` with `Headers` tab, attachment save buttons, and one-click OTP/link copy pills.
- **Database ergonomics wave 2:** added `internal/db/import_data.go` (`PreviewDataFile`, chunked parameterized streaming `ImportDataFile` for CSV/JSON/NDJSON with `Env == "production"` & read-only guards, `GetSchemaCompletion`, `ListForeignKeys`); exposed 4 new `DBAPI` RPCs; installed `@codemirror/autocomplete` (0 audit vulns) and wired schema-aware SQL completion into `UiCodeEditor.svelte`; added CSV/JSON Import `<UiDialog>`, JSON Cell Inspector editor, and one-click Foreign Key jump buttons in `DatabaseView.svelte`.

### Security

- Enforced loopback-only binds, non-UNC regular-file checks, and port-collision rejection for concurrent PHP pools.
- Redacted JSON log field values via `store.Redact` and validated all merged log paths via `validateTailLogPath`.
- Validated Mailpit message/part IDs against traversal, enforced `25 MiB` attachment caps with `http.ErrUseLastResponse`, and sanitized attachment filenames with `canonicalPath` + `fsutil.WriteAtomicTemp`.
- Enforced `BeginCriticalOp()`, `canonicalPath`, `readOnly`, and explicit `confirmProd` checks on streaming CSV/JSON database imports with parameterized batch inserts.

## [1.6.0] - 2026-12-20

### Added

- **Interactive PR/MR write actions & CI logs:** added `ReviewWriter` interface (`Approve`, `RequestChanges`, `PostComment`, `MergePR`, `GetCILogs`), `ReviewCapabilities`, and redacted `ScopeError` in `internal/githost/githost.go` and `internal/githost/writer.go`; exposed 6 new `ReviewsAPI` RPCs (`GetReviewCapabilities`, `ApprovePR`, `RequestChangesPR`, `PostPRComment`, `MergePR`, `GetPRChecksLogs`); regenerated Wails bindings, promoted `ReviewCapabilities` into `frontend/src/lib/types.ts`, and added interactive controls, `UiAlertDialog` confirmations (with required Request Changes comment and `UiSelect` merge strategy), CI logs viewer (`UiCodeEditor`), and actionable HTTP `403` scope-error banners in `ReviewsView.svelte` (calling `EvictAccount(acct.ID)` on every write mutation).
- **Multi-forge providers:** registered `bitbucket` (`internal/githost/bitbucket.go`), `gitea` & `forgejo` (`internal/githost/gitea.go`), and `azuredevops` (`internal/githost/azuredevops.go`) via `RegisterProvider`, all implementing `Provider`, `PaginatedProvider`, and `ReviewWriter` with `EvictAccount` invalidation and SSRF-safe clients; updated `SaveGitAccount` defaults/validation (`github`, `gitlab`, `bitbucket` defaulted; explicit `BaseURL` required for `gitea`, `forgejo`, `azuredevops`); and updated `ReviewsView.svelte` edit preservation, labels, BaseURL defaults/placeholders, and PAT scope hints for all 6 providers.
- **Documentation:** updated `docs/configuration.md`, `docs/architecture.md`, and `docs/reference/cli.md` for `v1.3.0`–`v1.6.0` additions (`siteNodeVersions`, `webServer`/`dnsEnabled`/`dnsPort`, `services.d/` presets, Ed25519ph updater manifest & `scripts/sign-update`, Redis topology modes, `internal/nodemgr`, `internal/phpmgr` DLLs, `internal/vhosts` loopback DNS & Caddy/Apache, `internal/share` `zrok`/`localtunnel` env-only auth, `redis:pubsub`, and multi-forge `ReviewWriter`).

### Security

- Kept all forge PATs strictly in `store.SecretStore` (Windows Credential Manager) and redacted raw/base64 tokens from errors via `store.Redact`.
- Enforced `ValidateBaseURL` and `netguard` SSRF protection across all providers, and stripped `Authorization`/`PRIVATE-TOKEN` headers on GitHub CI log redirects.

## [1.5.0] - 2026-12-20

### Added

- **Database power tools:** added multi-result-set SQL (`QueryResultSet`, `QueryResult.ResultSets`, `rows.NextResultSet()` capped at `maxResultSets=32` with `UiTabs` switcher in `DatabaseView.svelte`); added Safe Mode/Read-Only `EXPLAIN` (`ExplainDBQuery` + `QueryPlanView.svelte` normalizing SQLite, Postgres JSON, MySQL JSON, and fallback rows into `[]PlanNode`); added streaming 64 KiB disk export (`internal/db/export.go` `StreamExportQuery`, `ExportQueryToFile` for `csv`/`json`/`sql` >5,000 rows with `db:export-progress` events and atomic temp file write/rename); and added interactive pan/zoom SVG `ERDiagram.svelte` consuming `BuildERDiagram` with crow's-foot/one-tick markers and table highlighting.
- **Redis power tools:** refactored `internal/redisx` pool from `*redis.Client` to `redis.UniversalClient` supporting Standalone, Sentinel, and Cluster modes (DB 0 enforced in cluster mode, persisted on `store.DBConnection` with idempotent SQLite migration via `EnsureRedisTopologyColumns`); added Streams (`XRANGE`/`XADD`/`XDEL`), HyperLogLog (`PFCOUNT`/`PFADD`), and Bitmap (`BITCOUNT`/`GETBIT`/`SETBIT`) operations & panels (`RedisStreamsPanel.svelte`, `RedisProbabilisticPanel.svelte`); added live Pub/Sub streaming via Wails `HandleStream` endpoint `redis:pubsub` (`RedisPubSubPanel.svelte`, `PubSubRing(256)` drop-oldest backpressure, max 32 targets); exposed 8 new `RedisAPI` RPCs, regenerated Wails bindings, and promoted DB/Redis types into `frontend/src/lib/types.ts`.

### Security

- Strictly blocked `EXPLAIN ANALYZE`/`ANALYSE`/`FORMAT=ANALYZE` (including Postgres parenthesized options, MySQL, comments, and `=` bypasses) in Safe Mode and Read-Only mode (`internal/db/guard.go`), and validated inner SQL verbs.
- Guarded `ExportQueryToFile` with `BeginCriticalOp()`, `db.ValidateQuery(query, true, true)`, and `validateExportOutputPath` (`canonicalPath`, rejecting traversal, symlinks, UNC, relative, root, and Windows system paths).
- Preserved Safe Mode, `confirmProd` confirmations, and read-only command allowlist across all new Redis Streams, HyperLogLog, and Bitmap operations; drained all `len(cleanCh)`/`len(cleanPat)` subscription acknowledgements with capped early-message buffering before firing `onReady` (`internal/redisx/pubsub.go`).

## [1.4.0] - 2026-12-20

### Added

- **CodeMirror 6 workbench editor:** added local CodeMirror 6 packages (`@codemirror/{commands,lang-json,lang-sql,language,search,state,view}`, `@lezer/highlight`) and `UiCodeEditor.svelte` themed strictly to `tokens.css` variables (zero hex colors, zero hardcoded radii, custom `env`/`conf` modes, `Decoration.line` unified diff highlighting, `Ctrl+F` search panel, `Mod-Enter`/`Mod-S` hooks, clean teardown and loop guard). Wired into `SitesView.svelte` (`.env`, diff, manifest, vhost, hosts), `DatabaseView.svelte` (SQL), `HttpView.svelte` (JSON/body), and `ReviewsView.svelte` (read-only unified diff).
- **Subdomain aliases, loopback DNS & Caddy/Apache TLS:** added validated `Aliases []string` on `vhosts.Site` with idempotent SQLite migration (`aliases_json`) propagated through `ListSites()`, hosts sync, and leaf certificate SANs; added pure-stdlib non-elevated RFC 1035 UDP loopback DNS responder (`internal/vhosts/dns.go`, default `127.0.0.1:5353`, bounded 512B packets, pointer-loop rejection); added injection-safe Caddyfile (`internal/vhosts/caddy.go`) and Apache `<VirtualHost>` (`internal/vhosts/apache.go`) generators dispatched via `vhosts.SyncVhosts()` and `config.Config` (`webServer`, `dnsEnabled`, `dnsPort`); exposed 5 new `SitesAPI` RPCs and added **Web server & loopback DNS** controls in Settings.
- **Local Git write ops, 7 scaffolds & `zrok`/`localtunnel` auth:** added `StageFiles`, `UnstageFiles`, `Commit` (`-F -`), `Push`, `Fetch`, `DeleteBranch`, `ListWorktrees`, and `RemoveWorktree` in `internal/gitlocal/gitlocal.go` (preserving `safeGitConfigArgs`, `nonInteractiveEnv`, `--` separators, and main-worktree protection); added 7 offline framework scaffolds (`react`, `vue`, `svelte`, `nextjs`, `symfony`, `express`, `django`) in `internal/scaffold/scaffold.go` and `QuickAppModal.svelte`; registered `zrok` and `localtunnel` providers in `internal/share/`; exposed 12 new `SitesAPI` RPCs, regenerated Wails bindings, mirrored types in `frontend/src/lib/types.ts`, and mounted `GitWriteControls.svelte` and `TunnelAuthModal.svelte` in `SitesView.svelte`.

### Security

- Stored all tunnel provider auth tokens strictly in `store.SecretStore` (Windows Credential Manager) and passed them exclusively via process environment variables (`TUNNEL_TOKEN`, `NGROK_AUTHTOKEN`, `ZROK_ENABLE_TOKEN`, `LOCALTUNNEL_AUTH_TOKEN`), never CLI argv, config, SQLite, or RPC responses.
- Preserved existing loopback DNS listener on cross-port bind failures and surfaced `SaveConfig` errors instead of discarding them (`internal/app/mod_sites_vhosts.go`).
- Guarded `TunnelAuthModal.svelte` `onHasToken` lookups with a monotonic `tokenCheckSeq` counter to prevent stale async overwrites across rapid provider switches.

## [1.3.0] - 2026-12-20

### Added

- **Free Ed25519ph updater signing & CI:** added pure-stdlib `scripts/sign-update` signing/verification helper emitting Wails v3.1.0 `manifest.json` (`ed25519ph` / `sha512`), wired `.github/workflows/release.yml` using `DEV0_UPDATER_PRIVKEY` / `DEV0_UPDATER_PUBKEY` (gracefully skipping when unset), added fail-closed `decodeUpdaterPublicKey` and `endpoint.Provider` config in `internal/app/updater.go` (plus `updater_test.go`), and surfaced signed/unsigned status badges in Settings.
- **Windows ARM64 & WinGet CI:** added `windows-arm64` build & parameterized NSIS installer matrix (`APP_ARCH`, `APP_EXE_PATH`, `OUT_FILE`) in `.github/workflows/release.yml` and `build/windows/installer/dev0.nsi`, added `arm64` blocks to `packaging/scoop/dev0.json.tmpl` and `packaging/winget/dev0hq.dev0.installer.yaml`, and added `publish-winget` guarded by `WINGET_TOKEN` with Microsoft Authenticode signature verification of `wingetcreate.exe`.
- **Opt-in service preset gallery & release resolvers:** added `ServicePresets()` and atomic `InstallServicePreset()` in `internal/config/presets.go` (`caddy`, `meilisearch`, `minio`, `mongodb`, `apache`) while keeping `BuiltInServices()` at 6 defaults, added checksum-verified HTTPS resolvers for `caddy`, `meilisearch`, `composer`, and `node` in `internal/downloader/releases.go`, exposed `ListServicePresets` / `InstallServicePreset` on `ServicesAPI`, and added the **Add Preset** dialog in Services.
- **Node/NVM, Composer PHAR & PHP extension DLL manager:** added `internal/nodemgr/` (`ScanVersions`, `ReadSiteNodeVersion`, `DetectComposer`, mandatory SHA-256 HTTPS `InstallComposer`), added `internal/phpmgr/dlls.go` (`InspectABI`, `ListExtensionDLLs`, strict zip-slip/overflow-safe/ABI-checked `InstallExtensionDLL`), persisted `siteNodeVersions` in `config.Config`, exposed 8 new `ServicesAPI` RPCs, regenerated Wails bindings, mirrored types in `frontend/src/lib/types.ts`, and added the **Runtimes & Extensions** modal (`RuntimesModal.svelte`, `NodeRuntimesPanel.svelte`, `PhpExtensionsPanel.svelte`) with independent Node/PHP loading and error states.

### Security

- Verified Microsoft Authenticode signature (`Valid`, `O=Microsoft Corporation`) on downloaded `wingetcreate.exe` before invoking it with `WINGET_TOKEN` in `.github/workflows/release.yml`.
- Guarded `totalUncompressed` against `uint64` wraparound before adding `f.UncompressedSize64` when scanning PHP extension zip archives (`internal/phpmgr/dlls.go`).
- Kept `internal/app/updater.go` strictly fail-closed on non-empty/malformed `UpdaterPublicKeyBase64` with zero fallback to the unsigned GitHub provider.

## [1.2.0] - 2026-12-20

### Added

- **Warm Graphite Workbench UI Kit:** updated `DESIGN.md` (dials `VARIANCE 3 | MOTION 2 | DENSITY 9`, Rack Line Workbench signature element, 8 rules), expanded `tokens.css` (`wb-*`, `.btn-icon`, `.list-row`, `.sel-row`, `.form-field`, `.check-row`), zero-dep `Icon.svelte` (`1.75` stroke), `BrandMark.svelte`, and 14 `bits-ui` / Svelte 5 primitives under `frontend/src/components/ui/` (`UiButton`, `UiContextMenu`, `UiDialog`, `UiAlertDialog`, `UiDropdownMenu`, `UiEmptyState`, `UiFormField`, `UiPopover`, `UiSelect`, `UiSplitPane`, `UiStatusDot`, `UiTabs`, `UiToolbar`, `UiTooltip`).
- **Automated design guardrails:** ESLint bans native `<select>` elements across `frontend/src/`; Stylelint bans hardcoded `border-radius: Npx` outside `tokens.css`.
- **Desktop shell & all 10 views migrated:** calm `TitleBar` (`BrandMark`, `Doctor` icon, `"Search…"`), collapsible `56px`/`176px` navigation rail with persisted expand toggle and `UiContextMenu`, flat `TrayPopover` (`100dvh`), simplified user-facing copy, and unified hairline workbench layouts across Services, Sites, Logs, SSH, Databases, Redis, HTTP, Reviews, Terminal, Settings, and modals.
- **Interactive UI Kit docs & refreshed site:** added `docs/ui-kit.md` and `UiKitShowcase.vue` (live dark/light, comfortable/compact, and accent contrast preview), updated `docs/.vitepress/config.mts` sidebar and `Architecture` `activeMatch`, cleaned `WorkbenchHome.vue` (removed slot numbers/chips, linked `/ui-kit`, Warm Stone copy, uniform `1240×760`), recaptured all 5 `docs/assets/*.png` screenshots from the v1.2 UI with synthetic sample data, and documented `servicePorts`, `serviceBinaries`, `disabledModules`, lifecycle manifest fields, and all 11 `--cli` subcommands in `docs/{configuration,architecture,reference/cli}.md`.
- **PR review workflow:** added `.agents/skills/dev0-pr-review/` and linked it from `AGENTS.md` and `dev0-ship`.

### Fixed

- Fixed `SitesView.svelte` right-pane height (`flex-1`) so the `.env` editor fills available height, stopped runtime labels from wrapping onto two lines, and kept `+ Quick App` as the sole solid primary action (`Save .env` turns amber only when dirty).
- Moved per-service command palette entries from `frontend/src/App.svelte` into `frontend/src/modules/services/index.ts`, pruned unused `updater:` emits, and tuned dark `--red` from `#f0736f` to `#eb7672` (`<80%` saturation).
- Fixed Nginx WebSocket proxy header handling by replacing unconditional `Connection "upgrade"` with `map $http_upgrade $connection_upgrade` in `baseNginxConf` and legacy `nginx.conf` upgrades (`internal/vhosts/nginx.go`, `internal/vhosts/write.go`).

### Security

- Added `dbDeps()` nil-DB guards to all HTTP CRUD handlers and wrapped `DeleteHTTPCollection` in a SQL transaction (`internal/app/mod_http.go`).
- Required all composite primary key columns in `buildPKWhereClause` and checked `res.RowsAffected()` errors in `ApplyBatchEdits` (`internal/db/editor.go`).
- Verified SOCKS5 clients explicitly offer `0x00` NO AUTH before accepting (`internal/ssh/tunnel.go`).
- Rejected UNC prefixes in `CustomEditors[i].Path` (`internal/config/config.go`) and rejected `:`, `/`, `\`, `..`, and absolute paths in `StopBinary` (`internal/services/manager.go`).
- Pinned `govulncheck@v1.11.0` and added `docs` `npm audit --audit-level=high` to `.github/workflows/security-audit.yml`.

## [1.1.0] - 2026-12-20

### Security

- Kept SQL guard backslash escaping fail-closed for MySQL (`internal/db/guard.go`), restricted Redis read-only allowlist subcommands (`SLOWLOG GET|LEN`, `MEMORY USAGE|STATS|DOCTOR|HELP`, `LATENCY LATEST|HISTORY|GRAPH|DOCTOR|HELP`), redacted HTTP auth tokens/sensitive headers/env vars before SQLite persistence and cleared `HMACSecret` in `GetWebhookMock()`, quoted unsafe HTTP methods in `ToCurl`, closed leaked SSH agent pipe/socket handles after handshake, added symlink/size guards to SFTP transfers and custom `vhost.tmpl`, and enforced production `ConfirmModal` guards on Redis key mutations.

### Added

- Service lifecycle upgrades: `dependsOn` topological start/reverse stop ordering, `restartPolicy` (`never` / `on-failure` / `always`) with capped exponential backoff and crash/restart toast alerts, `autoStart`, graceful shutdown via `stopBinary`/`stopArgs`/`stopTimeoutSec` (with Job Object fallback), and live `ProbeHealth` status checks on running services.
- Config validation (`config.Validate`) invoked before normalization in `SaveConfig`, persistent `servicePorts` and `serviceBinaries` overrides in `config.json`, and `ServicesModule` `ConfigAware` syncing for live bind-address and override updates.
- Nginx vhost upgrades: HTTP → HTTPS `301` redirect, `http2 on;`, `client_max_body_size 100m;`, WebSocket `Upgrade`/`Connection` proxy headers, optional custom `conf/nginx/vhost.tmpl` template support, and bracketed IPv6 (`[::1]`) FastCGI/proxy upstream support.
- Sites, Logs, Doctor, Mailpit, Reviews & CLI upgrades: manual site registration (`sites` table + UI form), bounded nested project discovery, live log file tailing (`WatchFile`/`WatchLogFile`) + min-level filter + real regex errors + export/jump controls + `storage/logs` & manifest `logFiles` discovery, extended `Doctor` diagnostics (`nginx -t`, port conflicts, CLI tools, keyring health, cert expiry/thumbprint, `runtimes/` disk usage), Mailpit search/pagination/mark-read/raw `.eml`/copy/`j`/`k` navigation, parallel paginated GitHub/GitLab PR fetches with per-account errors & GitHub branch/CI enrichment, dynamic provider list + draft filter + sort + PAT toggle, side-by-side versioned runtime installs (`runtimes/<id>/<version>/`), expanded `--cli` commands (`services`, `db`, `backups`, `redis`, `ssh`, `logs`, `http`, `profiles`), and pop-out windows for all 9 modules.
- Database & Redis upgrades: query bookmarks, history search/clear/delete, DDL/indexes/triggers/row-count inspection, composite PK/`rowid` row editing + atomic batch edits, SSH-tunneled & gzipped/table-filtered dumps, SQL dump restore & single-backup delete, Redis 6+ ACL `Username`, quoted-arg `TokenizeCommand`, key CRUD (`SET`/`DEL`/`RENAME`/`TTL`), `INFO`/`SLOWLOG`, key-type filter, and backend `confirmProd` enforcement.
- HTTP & Webhooks upgrades: SQLite-backed collections, saved requests, history, environments, and persistent webhook events; Bearer/Basic/API-key auth helpers, multipart/form-data, request cancellation & timeout control, cURL export, and webhook response mocking with delay & HMAC-SHA256 verification.
- SSH & Terminal upgrades: SSH agent auth (Windows OpenSSH pipe / `SSH_AUTH_SOCK`), `keyboard-interactive` fallback, sibling `*-cert.pub` certificate loading, `~/.ssh/config` import, binary SFTP upload/download + `mkdir`/rename/delete/`chmod`, remote (`-R`) & SOCKS5 (`-D`) tunnels with saved profiles, backend `confirmProd` guard on destructive SSH commands, expanded Windows shells (WSL, MSYS2, Nushell, Scoop), ConPTY binary streaming for all shells, and inline `Ctrl+F` terminal scrollback search.
- Shell & installer polish: periodic update checking (`CheckInterval` = 6h when `autoCheckUpdates` is enabled) with `shell:update-*` and `dev0://` URI listeners, persisted window bounds/maximized state and theme-matched `BackgroundColour`, full `rem` base font-size scaling (`12–18 px`), Command Palette site cap removal + per-service Start/Stop/Restart actions, `TrayPopover` Clear & `+N more`, dynamic `LogDrawer`/Logs shortcut labels, pop-out Retry button, `860px` statusbar overflow handling, `bits-ui` `<UiDialog>` migration completed (all legacy `.veil` modals removed), `NSIS` optional Desktop shortcut & Add/Remove metadata, and scheduled `.github/workflows/security-audit.yml` (`govulncheck` + `npm audit`).

### Fixed

- Ensured Nginx config files, runtime directories, and `mime.types` upgrade cleanly (`internal/vhosts/write.go`, `internal/app/mod_services.go`).
- Configured built-in MySQL service manifest to shut down gracefully via `mysqladmin` (`internal/config/services.go`).
- Upgraded `SnapshotSQLite` to consistent online `VACUUM INTO` backups (`SnapshotSQLiteWithRetention`) respecting `cfg.backupRetention`, and switched `config.Save` to `fsutil.WriteAtomicTemp` with fsync.
- Updated built-in service templates and Mailpit unread polling (`UnreadCountForAddr`) to honor `{{.BindAddr}}`/`{{.ListenHost}}` (including `::1`) and port overrides.
- Fixed SQL guard backslash handling (`E'...'` vs standard/SQLite strings), `SchemaDiff` engine-specific quoting/drops/nullability/defaults/PKs, Redis `verify-ca` TLS verification, `RuntimeBinDirs` propagation to watchers, `TerminalView` initial shell flash, `XTermPane` writable `$derived` lint warning, `RuntimeInstallModal` premature validation errors, and stale legacy passphrase hint in `SettingsSafetyTab`.

## [1.0.1] - 2026-12-19

### Security

- Extracted a slim `ShellAPI` Wails RPC struct (`internal/app/shell_api.go`) so internal `App` lifecycle/wiring methods are no longer exposed in frontend bindings.
- Removed the all-zero AES key fallback in `LoadOrCreateInstanceKey`, surfaced Credential Manager read errors in `resolveConn`, and probed the OS keyring in `GetSecretsHealth()`.
- Serialized `known_hosts` reads/removals through `ssh.Manager`'s lock, validated `BackupDir`/`RuntimeDir`/`ImportSQLDump` with `canonicalPath`, and added `internal/netguard` private/metadata IP blocking to `githost` and WordPress scaffold HTTP clients.
- Made WordPress archive downloads fail closed when `.sha1` verification fails, and expanded `store.Redact` to cover `REDIS_PASSWORD`, `DB_PASS`, `DB_PASSWORD`, `X-Api-Key`, and JWTs.
- Removed the dead `--trust-ca` elevated helper flag (`certutil -user` installs per-user and should run non-elevated under the active account).
- Aligned encrypted profile minimum passphrase length to `12` characters for both export and import.

### Fixed

- Guarded quit requests while database imports/dumps are active (`ShouldQuit` confirmation prompt and `BeginCriticalOp()` in `ImportSQLText`).
- Fixed Sites → Terminal and Sites → HTTP navigation races by awaiting `selectView()` (including Svelte `tick()`) before emitting payloads.
- Passed `cfg.TLD` into `share.Manager.Start` so custom-TLD share tunnels succeed.
- Fixed `ApplyPHPIniPatch` duplicating active directives when a commented line appears above an active one.
- Generated `mime.types` and included it in Nginx `nginx.conf` so static assets serve with proper `Content-Type` headers.
- Fixed Wails headless server port collision by moving `ServerOptions.Port` from `8080` to `18080`.
- Fixed `XTermPane` error state on `ws.onerror`, `LogsView` JSON pretty-printing, `MailpitModal` error vs empty state, `DoctorModal` copy timer cleanup, `theme-init.js` `--accent-ink` flash, `Ctrl+R` (`shell:refresh`) fan-out, and dead `shell:navigate` emit.
- Added safe full/partial built-in service override support in `services.d/` matching docs, unified profile export/import keys (`dbConns`, plus `ImportProfile` and legacy `"connections"` compatibility), added `disabledModules` opt-out migration so future modules appear automatically, and added running-process checks to `dev0.nsi`.

### Changed

- Removed dead Go helpers (`db.RestoreSQLite`, `ssh.Manager.TrustHostKey`, `pty.LocalShell.History`), unused frontend RPC wrappers (`createSiteScaffold`, `startLocalPTY`, `trustSSHHostKey`, `listModules`), added `docs/.vitepress/dist` to `pr-hygiene.yml` artifact blocking, and added `scripts/bump-version.mjs` with a single `frontend/src/lib/version.ts` constant.

## [1.0.0] - 2026-12-19

### Added

- Modular `ModuleHost` backend (`internal/app/mod_*.go`) and lazy-loaded frontend modules (`frontend/src/modules/*/`).
- Wails v3.1.0 adoption: native system tray and popover, `HandleStream` binary/JSON endpoints (`pty:local`, `pty:ssh`, `logs:live`), Windows Toast notifications, global hotkey, config-driven keybindings, encrypted single-instance IPC, drag-and-drop targets, optional Windows 11 Mica backdrop, pop-out module windows, and GitHub Releases updater.
- HTTP & Webhook Catcher module (`mod_http.go`, `internal/httpclient`).
- `bits-ui` component primitives under `frontend/src/components/ui/`.
- CI, PR hygiene (`pr-hygiene.yml`), local `lefthook.yml` hooks, `golangci-lint` (`depguard`), `eslint`, `stylelint`, `prettier`, and `gitleaks` scanning.
- Per-user NSIS installer (`build/windows/installer/dev0.nsi`) with WebView2 detection, PE version metadata, and `HKCU` Uninstall registration.
- MIT license, Code of Conduct, configuration reference (`docs/configuration.md`), and architecture overview (`docs/architecture.md`).

### Changed

- Updated `README.md`, `CONTRIBUTING.md`, `SECURITY.md`, `RELEASING.md`, `AGENTS.md`, `DESIGN.md`, `build/README.md`, and `.github/` templates to match Wails v3.1.0 and current module layout.
- Removed unused template scaffolding, leftover Wails v2 files, and superseded snapshot docs.
