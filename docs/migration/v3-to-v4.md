# Upgrading from v3.x to v4.0.0

`dev0 v4.0.0` promotes the per-user **`dev0d` daemon (IPC Protocol v4)** to the default runtime host, promotes the pure-Go **`native` reverse proxy & FastCGI engine** to the default for fresh installs, locks the **Quiet Graphite Workbench v4** design system, and retires all `v2` schema shims and duplicate RPCs. Existing `v3.x` user data, SQLite databases, and OS keyring / Credential Manager secrets migrate losslessly.

::: tip Direct Upgrade from `v2.x` & `v3.x`
Starting in `v4.0.2`, `dev0` **auto-migrates both `schemaVersion: 2` and `schemaVersion: 3`** `config.json` and `.dev0.json` files directly to `schemaVersion: 4` losslessly (writing `config.v2.*.bak.json` / `config.v3.*.bak.json` first). Only legacy `v1` files (`< 2`) still require upgrading through `v2.5.0` or `v3.0.0` first.
:::

## Breaking Changes Summary

| # | Surface | v3.x | v4.0.0 | Migration & Backup |
| --- | --- | --- | --- | --- |
| 1 | **Runtime host (`dev0d` & IPC v4)** | In-process default; opt-in `dev0d` (`IPC v3`) | `dev0d` default per-user runtime owner (`IPC v4`); GUI is a thin client (`<= 300 ms` reconnect) | Tray adds **Quit GUI only** vs **Quit & stop stack**; emergency fallback `--in-process` kept through `v4.0.x` |
| 2 | **Default web proxy engine** | `"nginx"` | Fresh installs default `proxy.engine = "native"` | Upgraded `v3` configs preserve their existing `nginx` / `caddy` / `apache` choice unchanged |
| 3 | **`config.json` `schemaVersion: 4`** | `schemaVersion: 2` / `3` (`network.webServer` + `proxy.engine`) | `schemaVersion: 4` consolidates `network.webServer` → `proxy.engine`, adds structured `mcp` (`enabled`, `mode`, `port`), rejects `< v2` | Auto-backs up `v2`/`v3` to `config.v{2,3}.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) |
| 4 | **`.dev0.json` v4 & `.dev0.lock` v2** | `.dev0.json` v2/v3, `.dev0.lock` v1 (machine paths) | `.dev0.json` v4 (v2/v3 auto-adapted; v1 rejected), path-free `.dev0.lock` v2 default, `migratedFromV1` → `needsMigration` | `.dev0.lock` v1 still read cleanly; `workspace migrate` writes `.dev0.v{2,3}.*.bak.json` (`0600`) |
| 5 | **SQLite, RPCs & Secrets** | Shared `db_connections` for Redis; `db_query_bookmarks`; `RedisSlowLog`; `QueryLogs`; wiped HTTP secrets; inline `Devbox` host | Dedicated `redis_connections`; `saved_queries` only; `RedisSlowlog` & `QueryLogsV2` only; OS keyring `SecretRef` for HTTP auth/env; canonical `Devbox` v4 linked to `SSHHost`; SQLite `mcp_audit_log` & `reviews_inbox_cache` | Pre-migration SQLite backup `dev0.v3.<YYYYMMDD-HHMMSS>.bak.db`; lossless data migration |
| 6 | **Plugin Protocol v3 & Legacy v1 CSS** | Protocol v2 unidirectional; retired v1 CSS retained in `tokens.css` | Plugin Protocol v3 (Ed25519 signed registries, bidirectional `host.query`/`ui.panel.update`, OS resource caps); retired v1 CSS classes deleted | Protocol v2 adapter shim supported with deprecation notice during `v4.0.x` |

---

## 1. Global Config (`config.json` → `schemaVersion: 4`)

On first launch, `config.Load` ([`internal/config/config.go`](../../internal/config/config.go), [`internal/config/schema_v4.go`](../../internal/config/schema_v4.go)):

1. Rejects legacy `v1` files (`schemaVersion < 2`) with a clear error directing you to upgrade via `v2.5.0` or `v3.0.0` first.
2. Rejects unknown future versions (`schemaVersion > 4` or `< 0`) without touching disk.
3. For `schemaVersion: 2` and `schemaVersion: 3` files:
   - Preserves every existing setting — including your chosen `nginx`, `caddy`, or `apache` web server (`network.webServer` consolidated into `proxy.engine`; defaults unspecified engine to `"nginx"` instead of flipping existing installs to `"native"`).
   - Preserves your existing `daemon` settings (fresh installs default `daemon.enabled: true`, `daemon.autoStart: true`, `proxy.engine: "native"`).
   - Populates the structured `mcp` section (`enabled`, `mode`, `port`).
   - Atomically writes a timestamped backup `config.v{2,3}.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) inside `%AppData%\dev0\`.
   - Atomically rewrites `config.json` with `"schemaVersion": 4`. Subsequent launches do not create extra backups.

### Validate Read-Only Before Upgrading

```powershell
dev0.exe --cli config path
dev0.exe --cli config validate
```

- Against a `schemaVersion: 2` or `3` file: reports `"valid": true`, `"schemaVersion": 2|3`, `"needsMigrate": true`.
- Against a `schemaVersion: 4` file: reports `"valid": true`, `"schemaVersion": 4`.
- Against `< v2` files: reports `"valid": false` with exit code `1`.

---

## 2. Workspaces (`.dev0.json` v4 & Path-Free `.dev0.lock` v2)

- Existing `v2` and `v3` `.dev0.json` manifests auto-adapt cleanly in memory (`needsMigration: true` replaces the old `migratedFromV1` field).
- Legacy `v1` manifests are rejected — upgrade them with `v2.5.0` or `v3.0.0` `workspace migrate` first.
- `workspace lock` now emits **path-free `.dev0.lock` `version: 2`** by default so lockfiles no longer cause machine-specific path churn across teammates. Existing `version: 1` lockfiles remain readable.

```powershell
dev0.exe --cli workspace migrate C:\Users\you\www\myapp
dev0.exe --cli workspace lock C:\Users\you\www\myapp
dev0.exe --cli workspace doctor C:\Users\you\www\myapp
```

---

## 3. SQLite & RPC Cleanups

Before applying breaking v4 SQLite migrations, `dev0` snapshots `dev0.db` to `dev0.v3.<YYYYMMDD-HHMMSS>.bak.db`:

- **`db_query_bookmarks` → `saved_queries`:** Existing rows migrate losslessly into `saved_queries`, and legacy single-PK `UpdateDBRow` / `DeleteDBRow` RPCs are replaced by composite-key `UpdateDBRowByKey` / `DeleteDBRowByKey`.
- **`db_connections (redis)` → `redis_connections`:** Redis connections move into their own dedicated table (`ListRedisConnections`, `SaveRedisConnection`, `DeleteRedisConnection`), decoupling Redis completely from SQL connections. Duplicate `RedisSlowLog` is retired in favor of `RedisSlowlog`.
- **Logs:** Legacy `QueryLogs` is retired in favor of `QueryLogsV2` (backed by the bounded `25 MiB` session log index supporting `since:15m` and structured predicates such as `level:>=warn source:nginx`).
- **HTTP secrets:** Auth tokens and secret environment variables now store OS keyring `SecretRef` handles (`store.SecretStore`) instead of being wiped to `""` on save; `ToCurl` and SQLite history continue to redact secrets as `[REDACTED]`.
- **Remotes (`Devbox` v4):** Devboxes reference canonical `SSHHostID` entries; existing v3 devboxes with inline host/port/user auto-link on load. The host's SSH fingerprint is included in the canonical SHA-256 trust digest so host-key changes invalidate trust automatically.
- **MCP Audit & Reviews Cache:** Adds `mcp_audit_log` (1,000-row redacted ring) and `reviews_inbox_cache` for instant startup hydration.

---

## 4. `dev0d` Default Runtime & `--in-process` Emergency Fallback

In `v4.0.0`, `dev0` delegates local stack ownership to the per-user `dev0d` daemon over IPC Protocol v4 (Named Pipe / `0600` Unix socket, zero TCP listener):

- Closing the GUI leaves managed services, PHP pools, native proxy, and detachable PTY sessions alive unless you choose **Quit & stop stack** in the tray popover.
- Re-opening `dev0` reattaches to `dev0d` in `<= 300 ms`.
- Attach to any live daemon PTY from a terminal via `dev0.exe --cli attach <session>`.

### Emergency `--in-process` Fallback

If you need to bypass `dev0d` while troubleshooting or running in an isolated CI/sandbox environment, launch `dev0` with `--in-process` (retained through `v4.0.x`):

```powershell
dev0.exe --in-process
```

---

## 5. Rollback Drill (`v4.0.0` → `v3.4.x`)

If you need to revert cleanly to `v3.4.x`:

1. **Stop the stack and daemon:** Use **Quit & stop stack** in the tray popover (or run `dev0.exe --cli down` and stop `dev0d`).
2. **Restore `config.json` from the automatic v3 backup:**
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v3.<timestamp>.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
3. **Restore `dev0.db` from the pre-migration snapshot:**
   ```powershell
   Copy-Item "$env:APPDATA\dev0\dev0.v3.<timestamp>.bak.db" "$env:APPDATA\dev0\dev0.db" -Force
   ```
4. *(Optional)* For any workspace migrated on disk with `workspace migrate`, restore `.dev0.v3.<timestamp>.bak.json` back to `.dev0.json`:
   ```powershell
   Copy-Item .\myapp\.dev0.v3.<timestamp>.bak.json .\myapp\.dev0.json -Force
   ```
5. **Reinstall or launch the `v3.4.x` binary** from GitHub Releases and verify with `dev0.exe --cli doctor` and `dev0.exe --cli config validate`.
