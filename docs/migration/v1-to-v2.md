# Upgrading from v1.9.0 to v2.0.0

`dev0 v2.0.0` modernizes configuration, CLI output, internal architecture, and extensibility while migrating existing user state losslessly. No sites, databases, or Credential Manager secrets are deleted during upgrade.

## What Changes Automatically

| Surface | v1.9.0 | v2.0.0 | Backup / Escape Hatch |
| --- | --- | --- | --- |
| `%AppData%\dev0\config.json` | Flat JSON (no `schemaVersion`) | Sectioned `schemaVersion: 2` JSON | Auto-backs up to `config.v1.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) |
| `<project>\.dev0.json` | Flat v1 manifest | `schemaVersion: 2` with `runtimes`, `tasks`, `database`, `routes` | Auto-backs up to `.dev0.v1.<YYYYMMDD-HHMMSS>.bak.json` on `workspace migrate` |
| `dev0.exe --cli` | Raw JSON stdout, error text stderr | Unified v2 envelope (`ok`, `version`, `command`, `data`, `error`) | Pass `--legacy-json` anywhere in CLI args |
| SQLite `dev0.db` | Existing tables preserved | Adds `trusted_workspaces`, `plugin_approvals`, and `saved_queries` (v2) | Copy `dev0.db` before upgrading if you want a snapshot |

## 1. Global Config (`config.json` → `schemaVersion: 2`)

On first launch, `config.Load` ([`internal/config/schema_v2.go`](../../internal/config/schema_v2.go)) detects unversioned or `schemaVersion: 1` files and migrates them automatically:

1. Decodes all v1 fields (preserving explicit `false` overrides of default-`true` booleans like `minimizeToTray`, `notificationsEnabled`, and `safeModeDefault`, plus legacy `disabledModules` migration).
2. Writes a timestamped backup `config.v1.<YYYYMMDD-HHMMSS>.bak.json` inside `%AppData%\dev0\` via atomic temp write (`0600`).
3. Rewrites `config.json` in canonical sectioned v2 format (`ui`, `network`, `runtimes`, `backupsAndLogs`, `desktop`, `safety`, `mcp`, `modules`, `overrides`).
4. Future reloads do not create additional backups. Future schema versions (`schemaVersion > 2`) are rejected without mutating disk.

Inspect your config before migrating (strictly read-only — zero disk mutation):

```powershell
dev0.exe --cli config path
dev0.exe --cli config validate
```

When run against a v1 file, `config validate` reports `"valid": true`, `"schemaVersion": 1`, and `"needsMigrate": true` without rewriting the file or creating a backup.

See [Configuration Reference](../configuration.md) for the full sectioned layout.

## 2. Project Manifests (`.dev0.json` v2)

Existing v1 `.dev0.json` files continue to load via `AdaptProjectManifestV1`. To upgrade a project file explicitly:

```powershell
dev0.exe --cli workspace migrate C:\Users\you\www\myapp
dev0.exe --cli workspace lock C:\Users\you\www\myapp
dev0.exe --cli workspace doctor C:\Users\you\www\myapp
```

`workspace migrate` creates `.dev0.v1.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) before atomically writing the canonical v2 `.dev0.json`. Workspaces declaring executable `watchers`, `tasks`, or `hooks` require fail-closed trust approval (pinned by manifest SHA-256) before `dev0` runs them. See [Declarative Workspaces](../guide/workspaces.md).

## 3. CLI v2 JSON Envelope (`--legacy-json`)

All `--cli` commands now return a uniform JSON envelope with `version: 2`:

```json
{
  "ok": true,
  "version": 2,
  "command": "status",
  "data": {}
}
```

On failure, `ok` is `false`, `error` contains the message, stdout remains valid JSON, and the process exits with code `1`. Scripts that expect raw v1 JSON output on stdout (and error text on stderr) can pass `--legacy-json`:

```powershell
dev0.exe --cli sites --legacy-json
```

See [CLI & Helper Flags](../reference/cli.md).

## 4. Breaking Internal Changes (Contributors & Fork Maintainers)

- **Capability interfaces & `EventBus`:** `internal/app/module.go` now exposes narrow capability interfaces (`ConfigStore`, `SiteReader`, `ServiceController`, `DBResolver`, `RuntimeProvider`) satisfied by `*app.Deps`, plus an optional typed in-process `Deps.Bus *EventBus` (`internal/app/event_bus.go`).
- **Retired frontend compatibility shims:** `frontend/src/lib/backend.ts` and `frontend/src/lib/modules.ts` have been deleted. Import module APIs from `frontend/src/modules/<id>/api.ts`, shell/runtime APIs from `frontend/src/lib/coreApi.ts`, and module contract/registry helpers from `frontend/src/lib/moduleTypes.ts` and `frontend/src/lib/moduleRegistry.ts`.
- **New built-in modules:** `builtinModules()` now registers `workspaces` (`DefaultEnabled: true`) and `plugins` (`DefaultEnabled: false` — opt-in).
- **Split backend & frontend monoliths:** `internal/db/driver.go` and `internal/services/manager.go` were split into focused files (`<= 500 LOC`), and all major Svelte views plus `App.svelte` were decomposed under `frontend/src/views/<area>/` and `frontend/src/components/shell/`. `TestArchMaxGoFileLOC` enforces no new `> 1,000 LOC` non-test Go files.

## 5. Clean Rollback to `v1.9.0`

If you need to revert to `v1.9.0`:

1. Stop all running services and quit `dev0` from the system tray.
2. Restore your v1 config backup inside `%AppData%\dev0\`:
   ```powershell
   Copy-Item "$env:APPDATA\dev0\config.v1.<timestamp>.bak.json" "$env:APPDATA\dev0\config.json" -Force
   ```
3. *(Optional)* For any project migrated with `workspace migrate`, restore `.dev0.v1.<timestamp>.bak.json` back to `.dev0.json`.
4. Install or run the `v1.9.0` binary (for example, download `dev0-v1.9.0-windows-amd64.exe` from GitHub Releases). Existing `v1.9.0` tables in `dev0.db` remain intact; the new `trusted_workspaces`, `plugin_approvals`, and `saved_queries` tables are ignored safely by `v1.9.0`.
