# Upgrading from v8.x to v9.0.0

> [!IMPORTANT]
> `v9.0.0` is a **major release** introducing breaking platform upgrades across `dev0d` IPC, configuration manifests, Plugin Protocol, CLI v4, and Remote Devbox schemas. Always test the upgrade on a workstation backup first and keep the `v8.4.x` installer available for rollback.

## Summary of Breaking Changes

| Surface | v8.x | v9.0.0 | Retirement / Action |
| --- | --- | --- | --- |
| **`dev0d` IPC** | Protocol v7 (`MinProtocolVersion = 6`) | **Protocol v8** (`MinProtocolVersion = 7`) | **IPC v6 retired.** Restart `dev0d` after updating both `dev0` and `dev0d`. |
| **`config.json` & `.dev0.json`** | `schemaVersion: 7` (v4–v6 auto-migrated) | **`schemaVersion: 8`** (v5–v7 auto-migrated) | **Direct v4 migration and flat `mcpEnabled`/`webServer` mirrors retired.** `< v5` must upgrade via `v8.4.x` first. |
| **Plugin Protocol** | Protocol v6 (`v4`–`v6` negotiated) | **Protocol v7** (`MinPluginProtocolVersion = 5`) | **Plugin v4 retired.** Adds `db.query.stream.cancel`, flow-control credits, Ed25519 registry verification by default, and OS sandbox caps. |
| **CLI** | `CLIVersion = 3` (`--legacy-json` deprecated) | **`CLIVersion = 4`** | **`--legacy-json` removed.** `plugin`/`plugins` unified; interactive TTY commands omit JSON envelopes unless `--json` is passed. |
| **Remote Devbox & SSH** | Devbox v4 / `TrustSSHHostKey` deprecated | **Devbox v5 / SSH v5** | Trust hash canonicalizes `env`; challenge-only TOFU; `-R` `localAddr` loopback-only by default. |
| **Encrypted Backups** | `DEV0ENC1` & `DEV0ENC2` | **`DEV0ENC2` write-only** | `DEV0ENC1` **restore remains supported**; all new backups write streaming `DEV0ENC2`. |

## Pre-Upgrade Checklist

1. Run `dev0 --cli doctor` on `v8.4.x` and clear every `v9-deprecations` warning (`config.json`, `.dev0.json`, flat mirrors, IPC v6, Plugin v4, `--legacy-json`, `DEV0ENC1`).
2. Confirm `dev0` and `dev0d` versions match before upgrading.
3. Back up `%AppData%\dev0\config.json` (or `~/.config/dev0/config.json`) and your SQLite metadata DB:
   - Windows PowerShell:
     ```powershell
     Copy-Item "$env:APPDATA\dev0\config.json" "$env:APPDATA\dev0\config.v8.manual.bak.json"
     Copy-Item "$env:APPDATA\dev0\dev0.db" "$env:APPDATA\dev0\dev0.v8.manual.bak.db"
     ```
4. If you have any `schemaVersion: 4` config or workspace manifest, launch `v8.4.x` once so it migrates cleanly to `v7` before installing `v9.0.0`.

## Flagship v9.0.0 Capabilities

- **Shared Data Plane (`daemon.ownDataPlane`, opt-in):** `dev0d` hosts warm DB/Redis pools, pinned transactions, and live streams (`DBPoolBroker` v3) shared across GUI windows, `--cli`, and MCP. `--in-process` emergency fallback remains available.
- **MCP Hub v4 (Streamable HTTP `2025-03-26`):** Supports `Mcp-Session-Id`, `POST`/`GET`/`DELETE /mcp`, JSON & SSE responses, `Origin`/`Host` loopback checks, live `tools/list_changed` & `resources/updated` broadcasts, and fail-closed daemon-to-GUI approval relay (`ErrMCPNoGUIApprover`).
- **Unified Request-to-Data Trace Timeline:** Pure-SVG/CSS timeline correlating Proxy/HTTP captures ↔ SQL queries ↔ Redis commands ↔ `SessionIndex` logs ↔ Mailpit emails with zero external collectors.
- **Pure-Go Local File SQL Analytics:** Read-only SQL joins over local CSV, JSONL, and Redis keyspace JSONL snapshots via in-memory `modernc.org/sqlite` (`CGO_ENABLED=0`, zero Docker/DuckDB, strict UNC/traversal refusal, 64 MiB cap).
- **gRPC v2:** `.proto` schema-aware JSON field mapping + bounded server-streaming RPCs over pooled HTTP/2 with strict `netguard` SSRF enforcement.
- **Built-In Pure-Go Loopback SMTP Fallback & Plan Drift Snapshots:** Optional zero-binary loopback SMTP/MIME capture engine with offline MIME/SPF/DKIM diagnostics and safe loopback-only link checking, plus SQLite schema + `EXPLAIN QUERY PLAN` drift regression alerts.

## Automated Upgrade Steps

1. Install `v9.0.0` (atomic `dev0.exe + dev0d.exe` co-update on Windows).
2. On first launch, `dev0` atomically upgrades `config.json` from `v5`/`v6`/`v7` → `v8`, creating a `0600` backup (`config.v7.<timestamp>.bak.json`).
3. Verify the running daemon and IPC v8 handshake:
   ```powershell
   dev0 --cli daemon pools
   dev0 --cli doctor
   ```
4. Update workspace `.dev0.json` manifests to `schemaVersion: 8` when ready (`v5`/`v6`/`v7` load with auto-migration).

## Tested Rollback Drill (`v9.0.0` → `v8.4.x`)

Use this procedure if you need to revert to `v8.4.x` after upgrading:

1. **Stop both processes cleanly:**
   ```powershell
   Stop-Process -Name dev0d -ErrorAction SilentlyContinue # POSIX: pkill dev0d
   Stop-Process -Name dev0 -ErrorAction SilentlyContinue
   ```
2. **Restore your `v8` config backup atomically:**
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v8.manual.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
   *(If you skipped the manual copy, pick the newest `config.v7.*.bak.json` in `%APPDATA%\dev0\`.)*
3. **Restore the SQLite metadata backup if reverting schema-changing workspace state:**
   ```powershell
   Copy-Item "$env:APPDATA\dev0\dev0.v8.manual.bak.db" "$env:APPDATA\dev0\dev0.db" -Force
   ```
4. **Reinstall `v8.4.x` binaries (`dev0.exe` and `dev0d.exe` together)** so IPC v7 matches on both sides.
5. **Verify clean rollback:**
   ```powershell
   dev0 --cli doctor
   dev0 --cli status
   ```
   Expected result: `config.json` reports `schemaVersion: 7`, `dev0d` responds cleanly on IPC v7, and OS keyring credentials remain intact (secrets are never stored in `config.json` or SQLite).

## Troubleshooting

- **`IPC protocol v6 retired`:** An older `dev0d` binary is still running. Stop it and launch the `v9.0.0` `dev0d` executable matching `dev0`.
- **`schemaVersion 4 cannot be migrated directly to v8`:** Install `v8.4.x`, open `dev0` once to migrate `v4 → v7`, then upgrade to `v9.0.0`.
- **`ErrMCPNoGUIApprover`:** `daemon.ownMCP` is enabled and no GUI window is attached to approve a mutating MCP call. Open `dev0` or keep calls read-only.
- **Plugin failed to start (`protocol v4 retired`):** Upgrade the Tier B plugin to Protocol v5–v7 and verify its Ed25519 signature.
