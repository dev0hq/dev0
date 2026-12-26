# Upgrading from v7.x to v8.0.0

`dev0 v8.0.0` is the **Persistent Daemon Workbench** major release. It activates live `dev0d` ownership across proxies, SSH tunnels, scheduled encrypted backups, persistent PTY tabs, and an optional fail-closed MCP Hub v3; promotes `config.json` and `.dev0.json` to **`schemaVersion: 7`**; upgrades out-of-process plugins to **Plugin Protocol v6** streaming frames; adds flagship pure-Go **gRPC**, **SQL Query Plan Regression Diff**, and **Redis Cluster single-shard `MONITOR` / keyspace snapshot diff** tools; and enforces fail-closed **Ed25519ph** updater manifests plus blocking **SLSA** build provenance on stable tags.

::: tip Zero-loss `v4`/`v5`/`v6 → v7` auto-migration with `0600` backups
`config.json` upgrades losslessly from `schemaVersion: 4`, `5`, or `6` to `schemaVersion: 7` on first load, writing a timestamped `0600` backup (`config.v{4,5,6}.<YYYYMMDD-HHMMSS>.bak.json`) via `fsutil.WriteAtomicTemp`. Existing SQLite databases and OS keyring secrets remain intact.
:::

::: warning Direct `v3` auto-migration & `LockfileVersionV1` retired
`v8.0.0` retires direct `schemaVersion: 3` auto-migration (`< 4` is rejected with an explicit upgrade-via-`v7.x` error) and retires `LockfileVersionV1` (`.dev0.lock` v2 only). If you are upgrading from `v3.x` or older, launch **`v7.0.0` (`v7.x`)** once first to migrate your config to `schemaVersion: 6`, then upgrade to **`v8.0.0`**.
:::

## Breaking Changes & Surface Deltas

| Surface | v7.0.0 | v8.0.0 | Impact |
| --- | --- | --- | --- |
| **`dev0d` IPC** | Protocol v6 (`MinProtocolVersion = 5`, v4 retired) | **Protocol v7** (`MinProtocolVersion = 6`, **v5 retired**) | Persistent `pty.stream` tabs, optional daemon MCP Hub v3, `WindowSyncHub` v3 lease-heartbeat locks, `DBPoolBroker` v2 tx-safe eviction. **v5 clients rejected cleanly.** |
| **`config.json`** | `schemaVersion: 6` | **`schemaVersion: 7`** (`daemon.ownMCP`, `daemon.ownPTY`) | Lossless auto-migration from `v4`/`v5`/`v6` with `0600` backup; **`< 4` rejected** (`v3` bridge via `v7.x`). Deletes `schema_v3.go`, dead `migrateConfigToV5`, and legacy `network.webServer` promotion. |
| **`.dev0.json`** | `schemaVersion: 6` | **`schemaVersion: 7`** (declarative worktree templates) | Adds SHA-256 trusted `postCreate`/`preTeardown` hooks, default `cloneDb`/`redisPrefix`, Redis prefix cleanup, and PR-close teardown metadata. Deletes `workspace_v3.go`. |
| **`.dev0.lock`** | `v1` & `v2` | **`v2` only (`LockfileVersionV1` retired)** | Regenerate legacy lockfiles via `dev0 --cli workspace lock` on `v7.x` or `v8.0.0`. |
| **Plugin Protocol** | Protocol v5 (`v5`/`v4`/`v3` fallback) | **Protocol v6** (`MinPluginProtocolVersion = 4`, **v3 retired**) | Replaces single-shot 1 MiB `db.query.stream` `{chunks:[...]}` with incremental streaming frames (`db.query.stream.chunk` / `db.query.stream.end`). **v3 plugins rejected cleanly.** |
| **Encrypted Backups** | `DEV0ENC1` (128 MiB in-memory cap) | **`DEV0ENC2` streaming chunked AEAD** + `DEV0ENC1` restore | Removes the 128 MiB backup ceiling while preserving backward-compatible `DEV0ENC1` decryption. |
| **Supply Chain** | Optional updater signature & SLSA `continue-on-error` | **Required Ed25519ph updater manifests & blocking SLSA** | Stable `v8.0.0+` tags fail closed without `DEV0_UPDATER_PRIVKEY`/`PUBKEY` and provenance attestation. |
| **Quality Gates** | 36 fuzz targets / 7 E2E specs | **48 fuzz targets (4-way sharded)** / **12 E2E specs (39 tests)** | Blocking Linux/macOS/Windows CI, `docs:build`, `npm audit`, eager `index.js <= 80 kB / <= 26 kB gz`, and `go test -race`. |

## New `v8.0.0` Configuration Keys (`schemaVersion: 7`)

Both new daemon ownership flags default to `false` (safe opt-in):

```json
{
  "schemaVersion": 7,
  "daemon": {
    "enabled": true,
    "autoStart": true,
    "idleTimeoutSec": 300,
    "ownProxy": false,
    "ownTunnels": false,
    "ownScheduler": false,
    "ownPTY": false,
    "ownMCP": false
  }
}
```

- **`daemon.ownPTY`:** Routes interactive terminal tabs through `dev0d` `pty_mux` (`pty.stream`) so shells survive GUI restarts, reloads, and window swaps, with active workspace overlay env injection.
- **`daemon.ownMCP`:** Hosts the loopback MCP Hub v3 server inside `dev0d` emitting `notifications/tools/list_changed` and `notifications/resources/updated`. **Invariant:** Any mutating tool call strictly fails closed with `ErrMCPNoGUIApprover` whenever no GUI approver is attached.

## Flagship `v8.0.0` Studio Features (All Lazy-Loaded, `CGO_ENABLED=0`)

- **Pure-Go HTTP/2 gRPC Reflection & Unary Tester (`internal/httpclient/grpc.go`, `HttpGrpcPane.svelte`):** Zero `protoc`/CGO dependencies using Go stdlib `net/http` `Protocols` (`h2` & loopback `h2c`), ServerReflection v1/v1alpha discovery, protobuf wire-level JSON/base64/hex payload encoding & decoding, strict `netguard` SSRF protection (loopback/`*.test` only for plaintext `h2c`), TLS 1.2+, 4 MiB payload/response caps, and metadata secret redaction.
- **SQL Query Plan Regression Diff (`internal/db/explain_diff.go`, `DbPlanDiffPane.svelte`):** Compares baseline and candidate `ExplainPlanResult` trees (cost delta, row delta, seq-scan regressions, added/removed index usage, verdict & summary).
- **Redis Cluster Single-Shard `MONITOR` & Keyspace Snapshot Diff (`internal/redisx/snapshot.go`, `RedisSnapshotPane.svelte`):** Redacted JSONL keyspace snapshots (`SCAN`-only, `0600` atomic writes via `fsutil.WriteAtomicTemp`), snapshot diffing with optional TTL-drift ignore, and single-shard `MONITOR` strictly gated by `redisx.ValidateCommand` (Safe Mode & ReadOnly) and unified `db.IsProdEnv` `confirmProd`.

## Retired Shims (`v8.0.0`)

- **`dev0d` IPC Protocol v5** (`MinProtocolVersion = 6`; restart `dev0d` cleanly via **Quit & stop stack**).
- **Direct `config.json` & `.dev0.json` `schemaVersion: 3` migration** (`schema_v3.go`, `workspace_v3.go`, dead `migrateConfigToV5`, legacy `network.webServer` promotion). Upgrade via `v7.x` first if still on `< v4`.
- **`.dev0.lock` `LockfileVersionV1`** (use `.dev0.lock` v2 only).
- **Plugin Protocol v3** (`MinPluginProtocolVersion = 4`; upgrade out-of-process plugins to v4–v6, using streaming `db.query.stream.chunk` / `db.query.stream.end` for large result sets).

## Upgrade Checklist

1. If currently on **`v3.x` or older**, install and launch **`v7.0.0` (`v7.x`)** once to migrate `config.json` to `schemaVersion: 6` before installing `v8.0.0`.
2. Stop `dev0` completely (**Quit & stop stack** from the tray so `dev0d` restarts on IPC Protocol v7).
3. Install `v8.0.0` via Scoop (`scoop update dev0`), WinGet, Homebrew, the Windows installer, or release archive (`.dmg` / `.AppImage` / `.deb` / `.tar.gz`).
4. Verify `config.json` migrated to `"schemaVersion": 7` and a timestamped `config.v6.*.bak.json` (`0600`) backup exists in `%AppData%\dev0\`.
5. Run `dev0d.exe -version` (confirm `ipc v7`), `dev0.exe --cli config validate`, and `dev0.exe --cli doctor`.
6. Check any installed Tier B plugins speak **Plugin Protocol v4–v6** (`dev0.exe --cli plugin list` / `plugin negotiate`).

## Rollback Drill (to `v7.0.0`)

1. Quit `dev0` completely (**Quit & stop stack**).
2. Restore your pre-upgrade `v6` configuration backup:
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v6.*.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
3. Reinstall `v7.0.0` from [GitHub Releases](https://github.com/dev0hq/dev0/releases/tag/v7.0.0) (or `scoop reset dev0@7.0.0`).
4. Confirm `dev0d.exe -version` reports `ipc v6` and relaunch `dev0.exe`.
5. Note on backups: `DEV0ENC1` backups remain readable on both `v7.0.0` and `v8.0.0`. Any new **`DEV0ENC2`** streaming backups written on `v8.0.0` require `v8.0.0+` (or `v7.2.0+` compatibility builds) to restore; keep your pre-upgrade `DEV0ENC1` archive until rollback window closes.
6. Additive SQLite tables remain safely ignored by `v7.0.0`, and OS keyring secrets remain intact.

> **Verified `v8.0.0` baseline (`7871345`):** `dev0.exe` `44.79 MB` stripped (`61.53 MB` unstripped), `dev0d.exe` `22.59 MB` stripped (`32.27 MB` unstripped), eager `index.js` `72.95 kB` raw / `24.18 kB` gz, **`16` services / `649` Wails methods / `348` models**, **`48` fuzz targets**, **`79/79` frontend unit tests**, and **`12` E2E specs (`39` tests)**.

See [Configuration Reference](../configuration.md), [Headless Daemon (`dev0d`)](../guide/daemon.md), [Plugin Authoring Guide](../guide/plugin-authoring.md), [MCP Server Guide](../guide/mcp.md), and [CLI & Helper Flags](../reference/cli.md).
