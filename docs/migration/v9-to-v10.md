# Upgrading from v9.x to v10.0.0

> [!IMPORTANT]
> `v10.0.0` is a **major release** completing the daemon-native workbench transition across `dev0d` IPC v9, `schemaVersion: 9` manifests, Plugin Protocol v8, CLI v5, and unified Streamable HTTP MCP. Always back up `%AppData%\dev0\` before upgrading and keep your `v9.x` installer available for rollback.

## Summary of Breaking Changes

| Surface | v9.x | v10.0.0 | Retirement / Action |
| --- | --- | --- | --- |
| **`dev0d` IPC** | Protocol v8 (`MinProtocolVersion = 7`) | **Protocol v9** (`MinProtocolVersion = 8`) | **IPC v7 retired.** Rejects `v7` and older with an upgrade-via-`v9.x` hint. Mandatory per-stream credits on all multiplexed streams. |
| **Daemon Ownership Defaults** | `ownDataPlane: false`, `ownMCP: false` | **`ownDataPlane: true`, `ownMCP: true`** on fresh installs | Preserves `--in-process` emergency fallback and existing explicit `false` values on upgraded configs. |
| **MCP HTTP Transport** | Streamable HTTP + legacy `/mcp/events` SSE | **Unified Streamable HTTP** (`2025-03-26` / `2025-06-18`) with `Last-Event-ID` | **Legacy `/mcp/events` SSE endpoint retired.** Point MCP clients at `/mcp`. `ErrMCPNoGUIApprover` remains strictly fail-closed. |
| **`config.json` & `.dev0.json`** | `schemaVersion: 8` (`v5`–`v7` auto-migrated) | **`schemaVersion: 9`** (`v6`–`v8` auto-migrated) | **Direct `v5` migration retired.** `< v6` must upgrade via `v9.x` first. Adds per-workspace `activeOverlay` schema and `service.v3.schema.json`. |
| **Plugin Protocol** | Protocol v7 (`MinPluginProtocolVersion = 5`) | **Protocol v8** (`MinPluginProtocolVersion = 6`) | **Plugin v5 retired** (`ErrPluginProtocolV5Retired`). Removes unpinned self-signed registry fallback; requires Ed25519 or TOFU-pinned registries and cross-OS sandbox enforcement (incl. macOS). |
| **CLI** | `CLIVersion = 4` | **`CLIVersion = 5`** | Adds `--cli daemon stop`, `--cli db plan-check`, `--cli mail`, `--cli analytics`, and `--cli schema export`. |

## Pre-Upgrade Checklist

1. Run `dev0 --cli doctor` on `v9.x` and clear every `v10.0.0` deprecation warning (`config.json`, `.dev0.json`, IPC v7, Plugin v5, unpinned plugin registries, legacy `/mcp/events` URLs).
2. Confirm `dev0` and `dev0d` versions match before upgrading.
3. Back up `%AppData%\dev0\config.json` (or `~/.config/dev0/config.json`) and your SQLite metadata DB:
   - Windows PowerShell:
     ```powershell
     Copy-Item "$env:APPDATA\dev0\config.json" "$env:APPDATA\dev0\config.v9.manual.bak.json"
     Copy-Item "$env:APPDATA\dev0\dev0.db" "$env:APPDATA\dev0\dev0.v9.manual.bak.db"
     ```
   - macOS / Linux:
     ```sh
     cp ~/.config/dev0/config.json ~/.config/dev0/config.v9.manual.bak.json
     cp ~/.config/dev0/dev0.db ~/.config/dev0/dev0.v9.manual.bak.db
     ```
4. If you have any `schemaVersion: 5` config or workspace manifest, launch `v9.x` once so it migrates cleanly to `v8` before installing `v10.0.0`.
5. Update any external MCP client configs referencing `http://127.0.0.1:<port>/mcp/events` to use Streamable HTTP at `/mcp`.

## Flagship v10.0.0 Capabilities

- **Live `dev0d` Data Plane & Unified `mcpcore` Hub (default on):** `dev0d` executes live DB/Redis pools and streams with mandatory IPC v9 credit flow control, runs the single Wails-free MCP Hub with `resources/subscribe`, `Accept` quality-weight negotiation, and bounded `Last-Event-ID` SSE replay, and gates `PTYMux` on `daemon.ownPTY` with exit-code propagation.
- **Zero-Plaintext Streaming `DEV0ENC2` & Full MSSQL Parity:** Streams backups directly through `io.Pipe()` into `WriteEncryptedBackupStreamFile` (zero plaintext `.sql.gz` on disk) and restores directly into `ImportSQLReader`, alongside full MSSQL workbench parity (`databases`, `ddl_designer`, `editor`, `dump_advanced`, and isolated `SHOWPLAN_XML`).
- **Streaming Parquet/NDJSON Analytics, Pure-Go CDC & Timeline v2:** Constant-RAM chunked file analytics with `sqlite3_interrupt` cancel and `.parquet`/NDJSON read/export, opt-in pure-Go local CDC (`pglogrepl`, MySQL binlog, SQLite WAL/`data_version`, Redis streams), Request-to-Data Timeline v2 with OTLP / Chrome-Trace export, and multi-engine persisted Plan Drift with `--cli db plan-check`.
- **Zero-Binary Mail Workbench & gRPC v2 Live Streams:** Built-in loopback SMTP fallback wired with attachments, tags, search-delete (`confirmProd`), HTML audit, and offline MIME/SPF/DKIM diagnostics; gRPC v2 unary `.proto` schema mapping and live `grpc:stream-frame` streaming.
- **Supply Chain & Toolchain Modernization:** Paired signed `dev0 + dev0d` co-update bundles with independent SHA-256 + Ed25519ph verification, Cosign/Sigstore keyless signing/verification step alongside Ed25519ph, mandatory signed/TOFU plugin registries, `noctx` enabled across Go packages, **0** Svelte 5.63 warnings (`--fail-on-warnings`), **72** Go fuzz targets (`4×18` shards), **38** frontend unit test files (`216/216`), and **24** Playwright E2E specs.

## Automated Upgrade Steps

1. Stop any running `v9.x` `dev0d` cleanly before replacing binaries (on `v9.x`, use `Stop-Process -Name dev0d -ErrorAction SilentlyContinue` or `pkill dev0d`).
2. Install `v10.0.0` (paired signed `dev0 + dev0d` co-update bundle on Windows, `.dmg`/`.tar.gz` on macOS, `.AppImage`/`.deb`/`.tar.gz` on Linux). Orphaned Windows `.bak-*` executables are cleaned up automatically on startup.
3. On first launch, `dev0` atomically upgrades `config.json` from `v6`/`v7`/`v8` → `v9`, creating a `0600` backup (`config.v8.<timestamp>.bak.json`).
4. Verify the running daemon, IPC v9 handshake, and CLI v5 commands:
   ```powershell
   dev0 --cli daemon pools
   dev0 --cli doctor
   dev0 --cli schema export
   dev0 --cli db plan-check
   ```
5. Update workspace `.dev0.json` manifests to `schemaVersion: 9` when ready (`v6`/`v7`/`v8` load with lossless auto-migration).

## Tested Rollback Drill (`v10.0.0` → `v9.x`)

Use this procedure if you need to revert to `v9.x` after upgrading:

1. **Stop `dev0d` and `dev0` cleanly (CLI v5 adds `daemon stop`):**
   ```powershell
   dev0 --cli daemon stop
   Stop-Process -Name dev0 -ErrorAction SilentlyContinue
   ```
   *(If `dev0d` is already unresponsive, use `Stop-Process -Name dev0d -ErrorAction SilentlyContinue` on Windows or `pkill dev0d` on POSIX.)*
2. **Restore your `v9` config backup atomically:**
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v9.manual.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
   *(If you skipped the manual copy, pick the newest `config.v8.*.bak.json` in `%APPDATA%\dev0\`.)*
3. **Restore the SQLite metadata backup if reverting schema-changing workspace state:**
   ```powershell
   Copy-Item "$env:APPDATA\dev0\dev0.v9.manual.bak.db" "$env:APPDATA\dev0\dev0.db" -Force
   ```
4. **Reinstall matching `v9.x` binaries (`dev0` and `dev0d` together)** so IPC v8 matches on both sides.
5. **Verify clean rollback:**
   ```powershell
   dev0 --cli doctor
   dev0 --cli status
   ```
   Expected result: `config.json` reports `schemaVersion: 8`, `dev0d` responds cleanly on IPC v8, and OS keyring credentials remain intact (secrets are never stored in `config.json` or SQLite).

## Troubleshooting

- **`IPC protocol v7 retired`:** An older `dev0d` binary is still running. Stop it (`dev0 --cli daemon stop` or kill `dev0d`) and launch the `v10.0.0` `dev0d` executable matching `dev0`.
- **`schemaVersion 5 cannot be migrated directly to v9`:** Install `v9.x`, launch `dev0` once to migrate `v5 → v8`, then upgrade to `v10.0.0`.
- **`404` on `/mcp/events`:** Legacy SSE endpoint `/mcp/events` was retired in `v10.0.0`. Switch your MCP client to unified Streamable HTTP at `/mcp` (supports `Last-Event-ID` replay).
- **`ErrMCPNoGUIApprover`:** `daemon.ownMCP` is enabled (default on fresh installs) and no GUI window is attached to approve a mutating MCP call. Open `dev0` or keep calls read-only.
- **Plugin failed to start (`protocol v5 retired` or unpinned registry):** Upgrade the Tier B plugin to Protocol v6–v8 and ensure its registry is Ed25519-signed or TOFU-pinned (unpinned self-signed fallback was removed).
