# Configuration Reference

`dev0` uses four JSON configuration surfaces:

1. Global workbench config: `%AppData%\dev0\config.json` (`schemaVersion: 2`)
2. Per-project workspace manifest: `<project>\.dev0.json` (`schemaVersion: 2`) + optional `.dev0.lock`
3. Custom or overridden service manifests: `%AppData%\dev0\services.d\*.json`
4. Optional extension packs & plugins: `%AppData%\dev0\packs.d\*.json` and `%AppData%\dev0\plugins.d\<id>\plugin.json`

Secrets (API tokens, SSH passwords, DB passwords) are **never** stored in these files — they live in the OS keyring / Windows Credential Manager (`internal/store/secrets.go`).

Editor JSON Schemas: [`/schemas/dev0.v2.schema.json`](/schemas/dev0.v2.schema.json) and [`/schemas/service.v2.schema.json`](/schemas/service.v2.schema.json).

---

## 1. Global Config (`%AppData%\dev0\config.json`, `schemaVersion: 2`)

Schema source: [`internal/config/config.go`](../internal/config/config.go) and [`internal/config/schema_v2.go`](../internal/config/schema_v2.go). Missing files are generated automatically with safe defaults.

### Lossless v1 → v2 Auto-Migration

When `config.Load` encounters an unversioned or `schemaVersion: 1` flat JSON file:

- Decodes every v1 field (including explicit `false` overrides of default-`true` booleans `minimizeToTray`, `notificationsEnabled`, and `safeModeDefault`, plus legacy `disabledModules`).
- Writes a timestamped backup `config.v1.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) via `fsutil.UniqueBackupPath` + `fsutil.WriteAtomicTemp`.
- Rewrites `config.json` atomically in the canonical sectioned v2 layout below. Subsequent reloads do not create additional backups.
- Unknown future versions (`schemaVersion > 2` or `< 0`) are rejected without modifying disk.
- Run `dev0.exe --cli config validate` to inspect any v1 or v2 file **read-only** without triggering migration.

### Sectioned v2 Structure

```json
{
  "schemaVersion": 2,
  "ui": {
    "theme": "system",
    "accentOverride": "",
    "density": "comfortable",
    "fontSize": 14,
    "translucentBackdrop": false
  },
  "network": {
    "wwwRoots": ["C:\\Users\\you\\www"],
    "tld": "test",
    "bindAddress": "127.0.0.1",
    "webServer": "nginx",
    "dnsEnabled": false,
    "dnsPort": 5353
  },
  "runtimes": {
    "runtimeDir": "%AppData%\\dev0\\runtimes",
    "activePhp": "",
    "defaultEditor": "",
    "customEditors": [],
    "profiles": []
  },
  "backupsAndLogs": {
    "backupDir": "%AppData%\\dev0\\backups",
    "backupRetention": 10,
    "backupSchedule": "",
    "logRotateMaxMb": 10,
    "logRotateKeep": 3
  },
  "desktop": {
    "launchAtStartup": false,
    "startMinimized": false,
    "autoStartServices": false,
    "autoStartTray": false,
    "minimizeToTray": true,
    "notificationsEnabled": true,
    "autoCheckUpdates": false,
    "globalHotkey": ""
  },
  "safety": {
    "safeModeDefault": true
  },
  "mcp": {
    "enabled": false
  },
  "modules": {
    "enabledModules": [
      "services", "sites", "logs", "ssh", "database",
      "redis", "http", "reviews", "terminal", "settings", "workspaces"
    ],
    "disabledModules": []
  },
  "overrides": {
    "keybindings": {
      "palette": "Ctrl+K",
      "logs": "Ctrl+`",
      "refresh": "Ctrl+R"
    },
    "hooks": {},
    "servicePorts": {},
    "serviceBinaries": {},
    "siteNodeVersions": {}
  }
}
```

### Section Keys

| Section | Key | Type | Default | Notes |
| --- | --- | --- | --- | --- |
| *(root)* | `schemaVersion` | `int` | `2` | Must be `2` on disk (`1` / omitted auto-migrates) |
| `ui` | `theme` | `"system" \| "dark" \| "light"` | `"system"` | UI appearance mode |
| `ui` | `accentOverride` | `string` | `""` | Optional accent color override |
| `ui` | `density` | `"compact" \| "comfortable"` | `"comfortable"` | Table and row vertical spacing |
| `ui` | `fontSize` | `int` | `14` | Clamped to `12`–`18` |
| `ui` | `translucentBackdrop` | `bool` | `false` | Optional Windows 11 Mica backdrop |
| `network` | `wwwRoots` | `string[]` | `["%UserProfile%\\www"]` | Directories scanned for `.test` projects |
| `network` | `tld` | `string` | `"test"` | Normalized lowercase hostname label |
| `network` | `bindAddress` | `string` | `"127.0.0.1"` | Strictly loopback (`127.0.0.1` or `::1`) |
| `network` | `webServer` | `"nginx" \| "caddy" \| "apache"` | `"nginx"` | Selected vhost/TLS config generator (`SyncVhosts`) |
| `network` | `dnsEnabled` | `bool` | `false` | Non-elevated wildcard loopback UDP DNS responder |
| `network` | `dnsPort` | `int` | `5353` | Loopback DNS port (`53` or `1024–65535`) |
| `runtimes` | `runtimeDir` | `string` | `%AppData%\dev0\runtimes` | Downloaded portable runtimes |
| `runtimes` | `activePhp` | `string` | `""` | Active PHP version ID |
| `runtimes` | `defaultEditor` | `string` | `""` | Editor ID used by open-in-editor actions |
| `runtimes` | `customEditors` | `EditorConfig[]` | `[]` | `{ id, name, path, args? }` |
| `runtimes` | `profiles` | `StackProfile[]` | `[]` | `{ name, activePhp?, defaultEditor?, enabledServices?, webServer?, nodeVersion?, servicePorts? }` |
| `backupsAndLogs` | `backupDir` | `string` | `%AppData%\dev0\backups` | Database backup directory |
| `backupsAndLogs` | `backupRetention` | `int` | `10` | Max backups retained per schedule |
| `backupsAndLogs` | `backupSchedule` | `string` | `""` | `off` \| `hourly` \| `daily` |
| `backupsAndLogs` | `logRotateMaxMb` | `int` | `10` | Range `1–512` |
| `backupsAndLogs` | `logRotateKeep` | `int` | `3` | Range `1–20` |
| `desktop` | `launchAtStartup` | `bool` | `false` | OS autostart registration |
| `desktop` | `startMinimized` | `bool` | `false` | Start hidden to tray |
| `desktop` | `autoStartServices` | `bool` | `false` | Start enabled services on launch |
| `desktop` | `autoStartTray` | `bool` | `false` | Keep tray active on startup |
| `desktop` | `minimizeToTray` | `bool` | `true` | Hide `main` window to tray on close |
| `desktop` | `notificationsEnabled` | `bool` | `true` | Native OS notifications |
| `desktop` | `autoCheckUpdates` | `bool` | `false` | Periodic GitHub Releases check |
| `desktop` | `globalHotkey` | `string` | `""` | System-wide shortcut accelerator |
| `safety` | `safeModeDefault` | `bool` | `true` | Default Redis/DB safe mode state |
| `mcp` | `enabled` | `bool` | `false` | Enables opt-in `dev0.exe --mcp` read-first bridge |
| `modules` | `enabledModules` | `string[]` | 11 defaults | Built-ins + `workspaces`; `plugins` is opt-in (`DefaultEnabled: false`) |
| `modules` | `disabledModules` | `string[]` | `[]` | Explicitly disabled module IDs (takes precedence) |
| `overrides` | `keybindings` | `Record<string, string>` | `palette`, `logs`, `refresh` | In-app shortcut accelerators |
| `overrides` | `hooks` | `Record<string, string>` | `{}` | Optional global lifecycle commands |
| `overrides` | `servicePorts` | `Record<string, int>` | `{}` | Per-service port overrides (`1–65535`) |
| `overrides` | `serviceBinaries` | `Record<string, string>` | `{}` | Per-service executable path overrides (no UNC) |
| `overrides` | `siteNodeVersions` | `Record<string, string>` | `{}` | Per-site Node.js version overrides |

---

## 2. Per-Project Manifest (`.dev0.json` v2)

Schema source: [`internal/config/workspace_v2.go`](../internal/config/workspace_v2.go) and [`/schemas/dev0.v2.schema.json`](/schemas/dev0.v2.schema.json).

v2 adds `schemaVersion: 2`, `runtimes` (`php`, `node`, `composer`), `tasks[]`, `database` (`engine`, `name`, `seedCommand`), and `routes[]`, plus fail-closed trust approval (`trusted_workspaces`) and `.dev0.lock` drift detection. v1 manifests continue to load via `AdaptProjectManifestV1`. See [Declarative Workspaces](./guide/workspaces.md) for the full example and CLI commands.

---

## 3. Service Manifest (`%AppData%\dev0\services.d\*.json`)

Schema source: `ServiceManifest` in [`internal/config/services.go`](../internal/config/services.go), presets in [`internal/config/presets.go`](../internal/config/presets.go), and [`/schemas/service.v2.schema.json`](/schemas/service.v2.schema.json).

- 6 built-in defaults: `nginx`, `php`, `mysql`, `postgres`, `redis`, `mailpit`.
- 5 opt-in presets: `caddy`, `meilisearch`, `minio`, `mongodb`, `apache` (installed via **Services → Add Preset**).
- Max manifest size: `512 KiB` per file (`200` files max).
- Blocked `env` keys: `PATH`, `COMSPEC`, `PATHEXT`, `SYSTEMROOT`, `WINDIR`, `APPDATA`, `USERPROFILE`, `HOME`, `PHPRC`, `PHP_INI_SCAN_DIR`.

---

## 4. Updater Signing & Redis Topology

- **Free Ed25519ph updater signing:** release CI reads `DEV0_UPDATER_PRIVKEY` and `DEV0_UPDATER_PUBKEY` (GitHub Repository **Secrets**) and runs `scripts/sign-update` to emit a Wails v3.1.0 `manifest.json` (`sha512` / `ed25519ph`). Signed builds configure `endpoint.Provider` and fail closed on invalid keys; unsigned builds skip signing cleanly with a CI notice and use `SHA256SUMS.txt`.
- **Redis connection topology (`DBConnection`):** supports `mode` (`""` / `"standalone"` / `"sentinel"` / `"cluster"`), `masterName`, `sentinelAddrs`, and `clusterAddrs` backed by `redis.UniversalClient` (DB index fixed to `0` in cluster mode). Passwords stay strictly in the OS keyring / Windows Credential Manager.
