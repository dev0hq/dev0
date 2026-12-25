# Upgrading from v6.x to v7.0.0

`dev0 v7.0.0` rolls up the **`v6.1`–`v7.0`** cycle into a daemon-first, branch-isolated local & remote developer workbench:

- **Database Pro v2 (`v6.1`):** Inline FK lookup autocomplete & jump, visual multi-engine `EXPLAIN` viewer (with `confirmProd` on `ANALYZE`), workspace-shared `.dev0/queries/*.sql` repo SQL folder, scheduled `DEV0ENC1` `.sql.gz.enc` backups (OS keyring passphrase ref only), parameterized query prompts, and pinned result tabs.
- **Ephemeral Branch Worktree Stacks (`v6.2`):** 1-click `<branch>.<site>.test` + leaf TLS + optional isolated DB clone (SQLite copy, Postgres `TEMPLATE`, MySQL/MariaDB streaming clone — strictly refused on `prod`) + atomic `.env` rewrite with `0600` backup, PR/MR launch from `ReviewsView`, and `dev0 --cli worktree up|list|down`.
- **HTTP Studio v3, Request Trace & Live Plugin v4 Wiring (`v6.3`):** Insomnia v4 import/export, saved WS/SSE message templates, Proxy Tap replay & local webhook forwarding, opt-in correlated `RequestTraceDrawer`, and live `ui:tab`, `formatter:sql`/`formatter:redis`, and `mcp:tool` plugin runtime wiring.
- **MCP Hub v2 & Observability (`v6.4`):** 9 new MCP tools (`6` read-only + `3` write-gated), 3 new resources, 3 diagnostic prompts, in-memory non-prod session approval rules (`ExportMCPAuditLog`), 60s pure-SVG topology sparklines, saved log filter presets, and Mailpit quick-jump.
- **Cross-OS Packaging, Supply-Chain Hardening & Fuzz 36 (`v6.5`):** macOS `.dmg` + Homebrew cask automation, Linux `.AppImage` + `.deb`, SHA-pinned GitHub Actions, NSIS `3.13.0` pin, frontend npm CycloneDX SBOM, `0` npm high/critical vulns (incl. devDeps), **36** weekly Go fuzz targets, and **23** Playwright E2E specs.
- **Daemon-Owned Runtime, Schema v6 & Plugin Protocol v5 (`v7.0.0`):** `dev0d` **IPC Protocol v6** (`MinProtocolVersion = 5`), ownership toggles (`ownProxy`, `ownTunnels`, `ownScheduler`), `WindowSyncHub` v2, **`config.json` & `.dev0.json` `schemaVersion: 6`**, and **Plugin Protocol v5** (`log:parser`, `db:driver:stream`, `db.query.stream`).

::: tip Zero-loss `v3`/`v4`/`v5 → v6` auto-migration with `0600` backups
`config.json` upgrades losslessly from `schemaVersion: 3`, `4`, or `5` to `schemaVersion: 6` on first load, writing a timestamped `0600` backup (`config.v{3,4,5}.<YYYYMMDD-HHMMSS>.bak.json`) via `fsutil.WriteAtomicTemp`. Existing SQLite databases and OS keyring secrets remain intact.
:::

::: warning Direct `v2` auto-migration retired
`v7.0.0` retires direct `schemaVersion: 2` auto-migration (`< 3` is rejected with an upgrade-via-`v6.x` error). If you are upgrading from `v2.x`, launch **`v6.0.0`** once first to migrate your config to `v5`, then upgrade to **`v7.0.0`**.
:::

## Breaking Changes & Surface Deltas

| Surface | v6.0.0 | v7.0.0 | Impact |
| --- | --- | --- | --- |
| **`config.json`** | `schemaVersion: 5` | `schemaVersion: 6` (`daemon.ownProxy`, `daemon.ownTunnels`, `daemon.ownScheduler`, `worktrees`, `mcp.policy`) | Lossless auto-migration from `v3`/`v4`/`v5` with `0600` backup; **`v2` and `< 3` rejected** |
| **`.dev0.json`** | `schemaVersion: 5` | `schemaVersion: 6` (adds `queriesDir`, `worktree` template) | Existing `v3`/`v4`/`v5` manifests auto-adapt in memory; `< 3` rejected |
| **`dev0d` IPC** | Protocol v5 (`MinProtocolVersion = 4`) | **Protocol v6** (`MinProtocolVersion = 5`, v4 retired) | Adds `proxy.{status,reload}`, `tunnel.{up,down,list}`, `jobs.{list,trigger,history}`, `window.state.{set,get}` |
| **Plugin Protocol** | Protocol v4 (`v4`/`v3`/`v2` fallback) | **Protocol v5** (`v5`/`v4`/`v3` fallback, **v2 shim retired**) | Adds `log:parser` (`log.parse`) and `db:driver:stream` (`db.query.stream`) |
| **CLI (`--cli`)** | `CLIVersion: 3` | `CLIVersion: 3` + `worktree up\|list\|down` | Backward compatible JSON envelope |
| **Fuzz CI & E2E** | 26 fuzz targets / 11 E2E specs | **36 fuzz targets** / **23 E2E specs** | +10 v7 fuzzers covering plans, worktrees, Insomnia, tap redaction, MCP policy, IPC v6 & schema v6 |

## Daemon Ownership Toggles (`config.json` v6)

Control which long-lived subsystems `dev0d` owns across GUI restarts (`Quit GUI only` vs `Quit & stop stack`):

```json
{
  "daemon": {
    "enabled": true,
    "autoStart": true,
    "idleTimeoutSec": 300,
    "ownProxy": false,
    "ownTunnels": false,
    "ownScheduler": false
  },
  "worktrees": {
    "autoCloneDb": false,
    "autoCleanup": true,
    "maxActive": 10
  },
  "mcp": {
    "enabled": false,
    "mode": "read-only",
    "port": 0,
    "policy": {
      "allowNonProdSessionRules": true,
      "maxSessionRuleTtlMin": 60,
      "auditExportMaxRows": 1000
    }
  }
}
```

- **`daemon.ownProxy`:** Keeps the reverse proxy listener owned by `dev0d` (`proxy.status`, `proxy.reload`).
- **`daemon.ownTunnels`:** Keeps loopback SSH port-forward tunnels alive across GUI restarts (`tunnel.up`, `tunnel.down`, `tunnel.list`).
- **`daemon.ownScheduler`:** Runs cron and scheduled `DEV0ENC1` backups inside `dev0d` (`jobs.list`, `jobs.trigger`, `jobs.history`).
- **Fail-closed MCP approvals:** Even when `dev0d` owns background runtime services, any mutating MCP call returns `ErrMCPNoGUIApprover` whenever no GUI window is attached.

## Retired Shims

- **Config / Workspace `v2` auto-migration:** Removed (`schemaVersion < 3` fails fast with an explicit message to upgrade via `v6.x`).
- **`dev0d` IPC Protocol v4:** Removed (`MinProtocolVersion = 5`; restart `dev0d` cleanly via **Quit & stop stack** when upgrading).
- **Plugin Protocol v2 adapter shim:** Removed (`MinPluginProtocolVersion = 3`; v5/v4/v3 plugins continue to negotiate cleanly).

## Safety & Secret Guardrails in v7.0.0

- **Worktree DB cloning** refuses `prod` / `production` connections fail-closed across SQLite, Postgres, and MySQL/MariaDB.
- **Scheduled encrypted backups** store only an OS keyring passphrase reference in SQLite `db_backup_schedules` — zero plaintext passphrases on disk or in logs.
- **MCP session rules** (`allow-once` / `allow-for-session`) live strictly in memory, require exact tool names (no wildcards), apply only to non-production targets, and never bypass `confirmProd` or `ErrMCPNoGUIApprover`.
- **`.dev0/queries/*.sql`** and **`.env` rewrites** enforce path-traversal/symlink checks and atomic writes (`fsutil.WriteAtomicTemp`) with `0600` backups.
- **Insomnia v4 exports**, **request traces**, and **MCP audit exports** redact sensitive headers/secrets and neutralize CSV formula injection.

## Upgrade Checklist

1. Stop `dev0` completely (**Quit & stop stack** from the tray so `dev0d` restarts on IPC Protocol v6).
2. Update via Scoop (`scoop update dev0`), WinGet, Homebrew, the Windows installer, or release archive (`.dmg` / `.AppImage` / `.deb` / `.tar.gz`).
3. Verify `config.json` migrated to `"schemaVersion": 6` with a `config.v5.*.bak.json` backup in `%AppData%\dev0\`.
4. Run `dev0d.exe -version` (confirm `ipc v6`) and `dev0.exe --cli config validate`.
5. Run `dev0.exe --cli doctor` and verify **Services → Topology**, **Sites → Worktrees**, and **Databases → Explain**.

## Rollback Drill (to `v6.0.0`)

1. Quit `dev0` completely (**Quit & stop stack**).
2. Restore your pre-upgrade `v5` configuration backup:
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v5.*.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
3. Reinstall `v6.0.0` from [GitHub Releases](https://github.com/dev0hq/dev0/releases/tag/v6.0.0) (or `scoop reset dev0@6.0.0`).
4. Confirm `dev0d.exe -version` reports `ipc v5` and relaunch `dev0.exe`.
5. *(Optional)* Any new SQLite tables created in `v7.0.0` (`db_backup_schedules`, `worktree_stacks`, `http_realtime_templates`, `log_filter_presets`) are additive and safely ignored by `v6.0.0`. Existing OS keyring secrets remain intact.

See [Configuration Reference](../configuration.md), [Headless Daemon (`dev0d`)](../guide/daemon.md), [Plugin Authoring Guide](../guide/plugin-authoring.md), and [CLI & Helper Flags](../reference/cli.md).
