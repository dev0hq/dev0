# Configuration Reference

`dev0` uses four JSON configuration surfaces:

1. Global workbench config: `%AppData%\dev0\config.json` (`schemaVersion: 4`)
2. Per-project workspace manifest: `<project>\.dev0.json` (`schemaVersion: 4`) + optional path-free `.dev0.lock` (`version: 2`)
3. Custom or overridden service manifests: `%AppData%\dev0\services.d\*.json` (`ServiceManifest` v2)
4. Optional extension packs & plugins: `%AppData%\dev0\packs.d\*.json` and `%AppData%\dev0\plugins.d\<id>\plugin.json`

Secrets (API tokens, HTTP auth/env secrets, SSH passwords, DB/Redis passwords) are **never** stored in these files — they live in the OS keyring / Windows Credential Manager (`internal/store/secrets.go`).

Editor JSON Schemas: [`/schemas/dev0.v3.schema.json`](/schemas/dev0.v3.schema.json) and [`/schemas/service.v3.schema.json`](/schemas/service.v3.schema.json).

---

## 1. Global Config (`%AppData%\dev0\config.json`, `schemaVersion: 4`)

Schema source: [`internal/config/config.go`](../internal/config/config.go) and [`internal/config/schema_v4.go`](../internal/config/schema_v4.go). Missing files are generated automatically with safe defaults.

### Lossless v3 → v4 Auto-Migration (v1/v2 Removed)

When `config.Load` reads `config.json`:

- **Legacy `v1` and `v2` files (`schemaVersion < 3`) are rejected** in `v4.0.0` — upgrade through `v3.4.x` first.
- **`v3` sectioned files (`schemaVersion: 3`) migrate losslessly:**
  - Consolidates `network.webServer` into `proxy.engine`, **preserving your existing `nginx`, `caddy`, or `apache` choice unchanged**.
  - Preserves your existing `daemon` settings (fresh installs default `proxy.engine: "native"`, `daemon.enabled: true`, `daemon.autoStart: true`).
  - Populates the structured `mcp` section (`enabled`, `mode`, `port`).
  - Writes a timestamped backup `config.v3.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) via `fsutil.UniqueBackupPath` + `fsutil.WriteAtomicTemp`.
  - Atomically rewrites `config.json` with `"schemaVersion": 4`. Subsequent reloads do not create extra backups.
- Unknown future versions (`schemaVersion > 4` or `< 0`) are rejected without modifying disk.
- Run `dev0.exe --cli config validate` to inspect any config file **read-only** without triggering migration.

### Sectioned v4 Structure (Fresh Install Defaults)

```json
{
  "schemaVersion": 4,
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
    "enabled": false,
    "mode": "read-only",
    "port": 0
  },
  "modules": {
    "enabledModules": [
      "services", "sites", "workspaces", "database", "redis",
      "http", "terminal", "ssh", "remotes", "logs", "reviews", "settings"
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
  },
  "daemon": {
    "enabled": true,
    "autoStart": true,
    "idleTimeoutSec": 300
  },
  "remotes": {
    "defaultTimeoutSec": 30,
    "allowAutoTunnel": false
  },
  "proxy": {
    "engine": "native",
    "httpPort": 80,
    "httpsPort": 443,
    "trafficCapture": false
  }
}
```

### Section Keys

| Section | Key | Type | Fresh Default | Notes |
| --- | --- | --- | --- | --- |
| *(root)* | `schemaVersion` | `int` | `4` | Must be `4` on disk (`3` auto-migrates; `< 3` rejected) |
| `ui` | `theme` | `"system" \| "dark" \| "light"` | `"system"` | UI appearance mode |
| `ui` | `accentOverride` | `string` | `""` | Optional 6-digit hex accent override (live WCAG AA 4.5:1 guard in Settings) |
| `ui` | `density` | `"compact" \| "comfortable"` | `"comfortable"` | Table and row vertical spacing |
| `ui` | `fontSize` | `int` | `14` | Clamped to `12`–`18` |
| `ui` | `translucentBackdrop` | `bool` | `false` | Optional Windows 11 Mica backdrop |
| `network` | `wwwRoots` | `string[]` | `["%UserProfile%\\www"]` | Directories scanned for `.test` projects |
| `network` | `tld` | `string` | `"test"` | Normalized lowercase hostname label |
| `network` | `bindAddress` | `string` | `"127.0.0.1"` | Strictly loopback (`127.0.0.1` or `::1`) |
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
| `safety` | `safeModeDefault` | `bool` | `true` | Default Redis/DB/MCP safe mode state |
| `mcp` | `enabled` | `bool` | `false` | Enables opt-in `dev0 --mcp` and loopback MCP HTTP Hub |
| `mcp` | `mode` | `"read-only" \| "interactive-write"` | `"read-only"` | Default MCP Hub policy mode |
| `mcp` | `port` | `int` | `0` | `0` = ephemeral loopback port (`127.0.0.1:0`), or pinned `1024–65535` |
| `modules` | `enabledModules` | `string[]` | 12 defaults | Built-ins + `workspaces` + `remotes`; `plugins` is opt-in (`DefaultEnabled: false`) |
| `modules` | `disabledModules` | `string[]` | `[]` | Explicitly disabled module IDs (takes precedence) |
| `overrides` | `keybindings` | `Record<string, string>` | `palette`, `logs`, `refresh` | In-app shortcut accelerators |
| `overrides` | `hooks` | `Record<string, string>` | `{}` | Optional global lifecycle commands |
| `overrides` | `servicePorts` | `Record<string, int>` | `{}` | Per-service port overrides (`1–65535`) |
| `overrides` | `serviceBinaries` | `Record<string, string>` | `{}` | Per-service executable path overrides (no UNC) |
| `overrides` | `siteNodeVersions` | `Record<string, string>` | `{}` | Per-site Node.js version overrides |
| `daemon` | `enabled` | `bool` | `true` | Enables `dev0d` per-user runtime host (override with `--in-process`) |
| `daemon` | `autoStart` | `bool` | `true` | Automatically start `dev0d` when launching GUI or CLI |
| `daemon` | `idleTimeoutSec` | `int` | `300` | Range `0–86400` (`0` disables idle shutdown) |
| `remotes` | `defaultTimeoutSec` | `int` | `30` | Default SSH command timeout for remote devboxes (`0–3600`) |
| `remotes` | `allowAutoTunnel` | `bool` | `false` | Auto-start non-production devbox tunnels on attach (never production) |
| `proxy` | `engine` | `"native" \| "nginx" \| "caddy" \| "apache"` | `"native"` | Canonical proxy engine (replaces `network.webServer`; upgrades preserve prior choice) |
| `proxy` | `httpPort` | `int` | `80` | Loopback HTTP listener port (`1–65535`) |
| `proxy` | `httpsPort` | `int` | `443` | Loopback HTTPS listener port (`1–65535`) |
| `proxy` | `trafficCapture` | `bool` | `false` | Opt-in HTTP traffic capture tap (`256 KiB` cap) |

---

## 2. Per-Project Manifest (`.dev0.json` v4) & Lockfile (`.dev0.lock` v2)

Schema source: [`internal/config/workspace_v4.go`](../internal/config/workspace_v4.go) and [`internal/workspace/lockfile.go`](../internal/workspace/lockfile.go).

- `schemaVersion: 4` supports `runtimes`, `services`, `database`, `routes`, `watchers`, `tasks`, `env`, `hooks`, `logFiles`, `remote`, and `proxy`.
- Existing `v3` manifests auto-adapt cleanly in memory (`needsMigration: true`); `workspace migrate` backs up `.dev0.v3.<YYYYMMDD-HHMMSS>.bak.json` (`0600`) and writes canonical v4 JSON atomically. **Legacy `v1` and `v2` manifests are rejected in `v4.0.0`.**
- `workspace lock` emits **path-free `.dev0.lock` `version: 2`** by default (omitting machine-local absolute binary paths to prevent Git churn across teammates while remaining backward-compatible with `version: 1` lockfiles on read).

See [Declarative Workspaces](./guide/workspaces.md), [Remote SSH Devboxes](./guide/remotes.md), and [Native Go Proxy & FastCGI](./guide/native-proxy.md).

---

## 3. Service Manifest (`%AppData%\dev0\services.d\*.json`, v2)

Schema source: `ServiceManifest` in [`internal/config/services.go`](../internal/config/services.go) and presets in [`internal/config/presets.go`](../internal/config/presets.go).

- 6 built-in defaults: `nginx`, `php`, `mysql`, `postgres`, `redis`, `mailpit`.
- 5 opt-in presets: `caddy`, `meilisearch`, `minio`, `mongodb`, `apache` (installed via **Services → Add Preset**).
- `ServiceManifest` v2 optional fields: `readiness`, `gracefulStopSignal`, `envFromVault`, `memoryLimitMB`, and `cpuLimitPct` (enforced via Windows Job Objects / POSIX rlimits where supported).
- Max manifest size: `512 KiB` per file (`200` files max).
- Blocked `env` keys: `PATH`, `COMSPEC`, `PATHEXT`, `SYSTEMROOT`, `WINDIR`, `APPDATA`, `USERPROFILE`, `HOME`, `PHPRC`, `PHP_INI_SCAN_DIR`.

---

## 4. Updater Signing & Redis Topology

- **Free Ed25519ph updater signing:** release CI reads `DEV0_UPDATER_PRIVKEY` and `DEV0_UPDATER_PUBKEY` (GitHub Repository **Secrets**) and runs `scripts/sign-update` to emit a Wails v3.1.0 `manifest.json` (`sha512` / `ed25519ph`) across Windows, macOS, and Linux artifacts. Signed builds fail closed on invalid keys; unsigned builds verify against `SHA256SUMS.txt`.
- **Dedicated `redis_connections` table (`v4.0.0`):** Redis connections live in their own SQLite table (`mode`: `""` / `"standalone"` / `"sentinel"` / `"cluster"`, `masterName`, `sentinelAddrs`, `clusterAddrs`, opt-in RESP3 toggle) backed by `redis.UniversalClient`. Passwords stay strictly in the OS keyring / Windows Credential Manager.
