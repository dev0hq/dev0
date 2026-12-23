# Upgrading from v4.x / v5.x to v6.0.0

`dev0 v6.0.0` unifies the **Data, Redis, HTTP Studio, Topology, Workspaces, Daemon, and Plugin** layers into a cohesive multi-window engineering workbench:

- **Database Pro:** MariaDB & Microsoft SQL Server (MSSQL) drivers, row-level **Data Diff & Sync**, **`Ctrl+P` Quick Jump** catalog search, grid selection statistics, AES-256-GCM encrypted `.sql.gz.enc` backups, and `db query` / `db diff` CLI verbs.
- **Redis v2:** Folder grouping, pre-save draft connection testing (`redisTestConnectionDraft`), Lua script & Pipeline batch runner, `:` prefix memory tree, and bounded live `MONITOR` streaming.
- **HTTP Studio v2:** OpenAPI 3 / Postman v2.1 import & OpenAPI 3.0.3 export, declarative variable extractors (`jsonpath`/`header`/`regex`), pinned baseline response diffing, and 1-click GraphQL schema introspection.
- **Stack Topology & Workspaces v5:** Layered SVG **Stack Topology** graph (`Sites → Proxy → PHP Pools/Services → DB/Redis/Tunnels`), declarative `.dev0.json` v5 **Overlays**, and secret-free SHA-256 verified **`.dev0.bundle`** team bundles.
- **Global Search v2 & Multi-Window Sync:** Server-backed `GlobalSearchV2` in `Ctrl+K`, `dev0d` **IPC Protocol v5** (DB pool broker + non-blocking window sync hub), and **Plugin Protocol v4** (`ui:tab`, `formatter:sql`, `formatter:redis`, `mcp:tool`).

::: tip Zero-loss auto-migration with `0600` backups
`config.json` upgrades losslessly from `schemaVersion: 2`, `3`, or `4` to `schemaVersion: 5` on first load, writing a timestamped `0600` backup (`config.v{2,3,4}.*.bak.json`) via `fsutil.WriteAtomicTemp`. Existing `dev0.db` tables and OS keyring credentials remain intact.
:::

## What Changed

| Surface | v4.x / v5.x | v6.0.0 | Impact |
| --- | --- | --- | --- |
| **`config.json`** | `schemaVersion: 4` | `schemaVersion: 5` (`windowSync`, optional `activeOverlay`) | Lossless auto-migration from `v2`/`v3`/`v4` with `0600` backup; `v1` rejected |
| **`.dev0.json`** | `schemaVersion: 4` | `schemaVersion: 5` (adds declarative `overlays`) | Existing `v4` manifests remain valid; `MigrateWorkspaceFileV5` creates atomic backup |
| **Team Bundles** | *(none)* | `.dev0.bundle` (`TeamBundleSchemaVersion = 1`) | Rejects secret keys/inline credentials/PEMs; constant-time SHA-256 check on import |
| **`dev0d` IPC** | Protocol v4 | Protocol v5 (`MinProtocolVersion = 4` negotiation) | Adds `db.pool.{list,evict,stats}` and `window.{register,list,broadcast}` handlers |
| **Plugin Protocol** | Protocol v3 | Protocol v4 (`v4`/`v3`/`v2` fallback) | Adds `ui:tab`, `formatter:sql`, `formatter:redis`, and `mcp:tool` capabilities |
| **DB Engines** | MySQL, PostgreSQL, SQLite | Adds **MariaDB** (`3306`) & **MSSQL** (`1433`) | Default ports wired in connection dialog and backend drivers |
| **CLI (`--cli db`)** | `list`, `databases`, `objects`, `schema`, `processes` | Adds `query <connId> <sql> [--format json\|csv\|table]` and `diff <srcId> <tgtId> <table>` | Backward compatible JSON envelope (`CLIVersion: 3`) |
| **Fuzz CI** | 18 targets | **26 weekly Go fuzz targets** | Adds DB, HTTP, bundle, and IPC v5 fuzz coverage |

## Safety & Secret Guardrails in v6.0.0

- **Team bundles (`.dev0.bundle`)** enforce `DisallowUnknownFields`, recursive forbidden-key scanning (`password`, `secret`, `secretRef`, `token`, `dsn`, `privateKey`, etc.), inline credential/Bearer/PEM regex rejection, zero `SecretRef` import, and fail-closed 64-hex SHA-256 verification.
- **Workspace overlays** apply `SafeMode = true` by default and require `confirmProd = true` confirmation when targeting `prod` / `production` / `live` overlays.
- **Encrypted DB backups (`.sql.gz.enc`)** use AES-256-GCM; passphrases are cleared immediately in UI state pre/post RPC and never written to disk or SQLite.
- **Redis `MONITOR`** enforces `confirmProd = true` on **every** production connection (including read-only prod connections due to server load), caps client output at 200 lines, and auto-stops after 5 minutes.
- **Data Diff sync** disables **Apply sync** when the target connection is `readOnly` and requires `confirmProd` on production targets.

## Upgrade Checklist

1. Stop `dev0` cleanly (**Quit & stop stack** from the tray so `dev0d` restarts on the IPC v5 binary).
2. Update via Scoop (`scoop update dev0`), the Windows installer, or the release archive.
3. Launch `dev0` and confirm `config.json` migrated to `"schemaVersion": 5` with a `config.v4.*.bak.json` backup in `%AppData%\dev0\`.
4. Open **Services → Topology** to verify the live dependency graph and press **`Ctrl+K`** to verify Global Search v2 hits.
5. *(Optional)* Run `dev0.exe --cli db list` and `dev0.exe --cli config validate` to confirm headless tooling.

## Rollback to `v5.1.0`

1. Quit `dev0` completely (**Quit & stop stack**).
2. Restore your pre-upgrade backup:
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v4.*.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
3. Reinstall `v5.1.0` from [GitHub Releases](https://github.com/dev0hq/dev0/releases/tag/v5.1.0) (or `scoop reset dev0@5.1.0`).
4. Relaunch `dev0.exe`. Existing SQLite tables and OS keyring secrets remain intact. (If you created `mariadb`/`mssql` connections in v6, switch or remove them before querying in `v5.1.0`.)

See [Configuration Reference](../configuration.md), [Database Workbench](../guide/database.md), and [CLI & Helper Flags](../reference/cli.md).
