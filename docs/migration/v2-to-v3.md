# Upgrading from v2.x to v3.0.0

`dev0 v3.0.0` introduces the optional headless `dev0d` daemon (IPC Protocol v3), declarative Remote SSH Devboxes, an optional pure-Go reverse proxy and PHP FastCGI engine (`native`), and `schemaVersion: 3` for both `config.json` and `.dev0.json`. Existing `v2.x` user data, SQLite databases, and OS keyring / Credential Manager secrets migrate losslessly.

::: warning Upgrade Path from `v1.x`
`v3.0.0` **drops all `v1` config, manifest, and `--legacy-json` readers**. If you are still on `v1.9.x`, upgrade through `v2.5.x` first so your `config.json` and `.dev0.json` files are migrated to `schemaVersion: 2`.
:::

## Breaking Changes Summary

| Surface | v2.5.x | v3.0.0 | Backup / Notes |
| --- | --- | --- | --- |
| `%AppData%\dev0\config.json` | `schemaVersion: 2` (v1 auto-migrated) | `schemaVersion: 3` adds `daemon`, `remotes`, `proxy`; **rejects v1 (`0` or `1`)** | Auto-backs up v2 to `config.v2.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) |
| `<project>\.dev0.json` | `schemaVersion: 2` (v1 adapted) | `schemaVersion: 3` adds `remote`, `proxy`; **rejects v1 (`0` or `1`)** | Auto-backs up v2 to `.dev0.v2.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) on `workspace migrate` |
| `dev0.exe --cli` | Envelope `version: 2`, deprecated `--legacy-json` | Envelope `version: 3`; **`--legacy-json` removed** (returns error envelope + exit code `1`) | Parse the JSON envelope (`ok`, `version`, `command`, `data`, `error`) |
| Headless daemon IPC | In-process only | Optional `dev0d` binary speaking **IPC Protocol v3** (`v: 3`, length-prefixed JSON, `1 MiB` cap) | Per-user Named Pipe / `0600` Unix socket only; zero TCP listener |
| SQLite `dev0.db` | v2 tables | Adds `trusted_remotes` and `remote_devboxes` (`remotes` module v1) | Copy `dev0.db` before upgrading if you want a snapshot |

## 1. Global Config (`config.json` → `schemaVersion: 3`)

On first launch, `config.Load` ([`internal/config/config.go`](../../internal/config/config.go), [`internal/config/schema_v3.go`](../../internal/config/schema_v3.go)):

1. Rejects legacy flat `v1` files (`schemaVersion` omitted, `0`, or `1`) with:
   `config schemaVersion 1 is no longer supported in v3.0.0; upgrade through v2.5.x first`
2. Rejects unknown future versions (`schemaVersion > 3` or `< 0`) without modifying disk.
3. For `schemaVersion: 2` files:
   - Decodes every existing v2 field losslessly.
   - Populates defaults for the three new sections:
     - `daemon`: `{ "enabled": false, "autoStart": false, "idleTimeoutSec": 300 }`
     - `remotes`: `{ "defaultTimeoutSec": 30, "allowAutoTunnel": false }`
     - `proxy`: `{ "engine": "<webServer>", "httpPort": 80, "httpsPort": 443, "trafficCapture": false }` (inherits `network.webServer` if it is `nginx`, `caddy`, `apache`, or `native`; defaults to `"nginx"`).
   - Writes a timestamped backup `config.v2.<YYYYMMDD-HHMMSS>.bak.json` inside `%AppData%\dev0\` via atomic temp write (`0600`).
   - Atomically rewrites `config.json` with `"schemaVersion": 3`. Subsequent reloads do not create extra backups.

### Validate Before Upgrading (Read-Only)

`config validate` never modifies disk or creates backups:

```powershell
dev0.exe --cli config path
dev0.exe --cli config validate
```

- Against a `schemaVersion: 2` file: reports `"valid": true`, `"schemaVersion": 2`, and `"needsMigrate": true`.
- Against a `schemaVersion: 3` file: reports `"valid": true`, `"schemaVersion": 3` (with `needsMigrate` omitted).
- Against a `schemaVersion: 1` (or unversioned) file: reports `"valid": false`, `"error": "config schemaVersion 1 is no longer supported in v3.0.0; upgrade through v2.5.x first"`, and exits with code `1`.

See [Configuration Reference](../configuration.md) for the complete v3 layout.

## 2. Project Manifests (`.dev0.json` → `schemaVersion: 3`)

`LoadWorkspaceManifest` and `ParseWorkspaceManifest` ([`internal/config/workspace_v3.go`](../../internal/config/workspace_v3.go)):

- **Auto-adapt `v2` manifests in memory** (`migratedFromV2 = true`) without failing existing repos.
- **Reject `v1` manifests** (`schemaVersion < 2`) with:
  `workspace manifest v1 is no longer supported in v3.0.0; upgrade through v2.5.x first`
- **Reject future versions** (`schemaVersion > 3` or `< 0`).

To upgrade a project manifest on disk explicitly:

```powershell
dev0.exe --cli workspace migrate C:\Users\you\www\myapp
dev0.exe --cli workspace lock C:\Users\you\www\myapp
dev0.exe --cli workspace doctor C:\Users\you\www\myapp
```

`workspace migrate` creates `.dev0.v2.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) first, then writes the canonical `schemaVersion: 3` `.dev0.json` atomically (`0644`). Already-v3 manifests are left untouched.

## 3. CLI v3 Envelope (`--legacy-json` Removed)

`CLIVersion` is now `3` ([`internal/app/cli_v2.go`](../../internal/app/cli_v2.go)):

```json
{
  "ok": true,
  "version": 3,
  "command": "status",
  "data": {}
}
```

Passing `--legacy-json` anywhere in CLI arguments now fails closed with exit code `1`, writes `--legacy-json was removed in v3.0.0; use the JSON envelope output` to `stderr`, and emits a JSON error envelope (`ok: false`, `version: 3`) to `stdout`.

Update any automation scripts to read `.data` (and check `.ok` / `.error`) from the JSON envelope. See [CLI & Helper Flags](../reference/cli.md).

## 4. New Opt-In Subsystems

All new `v3.0.0` subsystems preserve existing `v2.x` defaults:

- **`dev0d` daemon (`daemon.enabled: false`):** optional headless per-user process over Named Pipe / Unix socket. See [Headless Daemon (`dev0d`)](../guide/daemon.md).
- **Remote SSH Devboxes (`RemotesModule`):** declarative SSH devboxes with fail-closed SHA-256 `trusted_remotes` pinning, `systemd --user` / `supervisord` control, and loopback-only tunnel validation. See [Remote SSH Devboxes](../guide/remotes.md).
- **Native Go Proxy (`proxy.engine: "nginx"` default):** opt-in 4th selectable engine (`"native"`) alongside `nginx`, `caddy`, and `apache`. See [Native Go Proxy & FastCGI](../guide/native-proxy.md).

## 5. Clean Rollback to `v2.5.x`

If you need to revert to `v2.5.x`:

1. Stop all running services, stop `dev0d` if running, and quit `dev0` from the system tray.
2. Restore your v2 config backup inside `%AppData%\dev0\`:
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v2.<timestamp>.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
3. *(Optional)* For any project migrated with `workspace migrate`, restore `.dev0.v2.<timestamp>.bak.json` back to `.dev0.json`:
   ```powershell
   Copy-Item .\myapp\.dev0.v2.<timestamp>.bak.json .\myapp\.dev0.json -Force
   ```
4. Install or run the `v2.5.0` binary from GitHub Releases. Existing v2 tables in `dev0.db` remain intact; the new `trusted_remotes` and `remote_devboxes` tables are safely ignored by `v2.5.x`.
