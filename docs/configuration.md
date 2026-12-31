# Configuration Reference

`dev0` uses four JSON configuration surfaces:

1. Global workbench config: `%AppData%\dev0\config.json` (`schemaVersion: 11`)
2. Per-project workspace manifest: `<project>\.dev0.json` (`schemaVersion: 11`) + optional path-free `.dev0.lock` (`version: 2` only; `LockfileVersionV1` retired) + optional `.dev0.bundle` team bundle
3. Custom or overridden service manifests: `%AppData%\dev0\services.d\*.json` (`ServiceManifest` v3)
4. Optional extension packs & plugins: `%AppData%\dev0\packs.d\*.json` and `%AppData%\dev0\plugins.d\<id>\plugin.json` (`protocolVersion` `8–10`)

Secrets (API tokens, HTTP auth/env secrets, SSH passwords, DB/Redis passwords) are **never** stored in these files — they live in the OS keyring / Windows Credential Manager (`internal/store/secrets.go`).

Editor JSON Schemas: [`/schemas/config.v11.schema.json`](/schemas/config.v11.schema.json), [`/schemas/dev0.v11.schema.json`](/schemas/dev0.v11.schema.json), [`/schemas/plugin.v10.schema.json`](/schemas/plugin.v10.schema.json), and [`/schemas/service.v3.schema.json`](/schemas/service.v3.schema.json).

---

## 1. Global Config (`%AppData%\dev0\config.json`, `schemaVersion: 11`)

Schema source: [`internal/config/config.go`](../internal/config/config.go), [`internal/config/schema_v8.go`](../internal/config/schema_v8.go), [`internal/config/schema_v9.go`](../internal/config/schema_v9.go), [`internal/config/schema_v10.go`](../internal/config/schema_v10.go), and [`internal/config/schema_v11.go`](../internal/config/schema_v11.go). Missing files are generated automatically with safe defaults.

### Lossless `v8/v9/v10 → v11` Auto-Migration (`< v8` Rejected)

When `config.Load` reads `config.json`:

- **Legacy files with `schemaVersion < 8` are rejected** with an upgrade-via-`v11.x` message (`v7` retired in `v12.0.0`); `v8`, `v9`, and `v10` files auto-migrate losslessly to `schemaVersion: 11`.
- Preserves existing `proxy.engine` choice and explicit `false` booleans (`daemon.ownDataPlane` and `daemon.ownMCP` default to `true` only on fresh installs).
- Writes a timestamped `0600` backup (`config.v{8,9,10}.<YYYYMMDD-HHMMSS>.bak.json`) via `fsutil.UniqueBackupPath` + `fsutil.WriteAtomicTemp` before atomically rewriting `config.json` with `"schemaVersion": 11`.
- Unknown future versions (`schemaVersion > 11` or `< 0`) are rejected without modifying disk.
- Run `dev0.exe --cli config validate` to inspect any config file **read-only** without triggering migration.

### Sectioned v11 Structure (Fresh Install Defaults)

```json
{
  "schemaVersion": 11,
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
    "updateChannel": "stable",
    "globalHotkey": ""
  },
  "safety": {
    "safeModeDefault": true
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
    "idleTimeoutSec": 300,
    "ownProxy": false,
    "ownTunnels": false,
    "ownScheduler": false,
    "ownPTY": false,
    "ownMCP": true,
    "ownDataPlane": true
  },
  "remotes": {
    "defaultTimeoutSec": 30,
    "allowAutoTunnel": false
  },
  "proxy": {
    "engine": "native",
    "httpPort": 80,
    "httpsPort": 443,
    "trafficCapture": false,
    "fastCgiKeepAlive": true
  },
  "windowSync": {
    "enabled": true,
    "syncActiveWorkspace": true
  },
  "worktrees": {
    "autoCloneDb": false,
    "autoCleanup": true,
    "maxActive": 10
  }
}
```

### Section Keys

| Section | Key | Type | Fresh Default | Notes |
| --- | --- | --- | --- | --- |
| *(root)* | `schemaVersion` | `int` | `11` | Must be `11` on disk (`8`/`9`/`10` auto-migrate losslessly; `< 8` rejected) |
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
| `desktop` | `updateChannel` | `"stable" \| "prerelease"` | `"stable"` | Release channel checked by the in-app updater |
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
| `daemon` | `ownProxy` | `bool` | `false` | Transfer reverse proxy listener ownership to `dev0d` (`proxy.{status,reload}`) |
| `daemon` | `ownTunnels` | `bool` | `false` | Keep loopback SSH port-forward tunnels alive inside `dev0d` (`tunnel.{up,down,list}`) |
| `daemon` | `ownScheduler` | `bool` | `false` | Run cron and scheduled encrypted backups inside `dev0d` (`jobs.{list,trigger,history}`) |
| `daemon` | `ownPTY` | `bool` | `false` | Host persistent detachable PTY sessions in `dev0d` `pty_mux` (`pty.stream`, cap `32`) |
| `daemon` | `ownMCP` | `bool` | `true` | Host unified Wails-free MCP Hub in `dev0d` (mutating calls fail closed without GUI approver) |
| `daemon` | `ownDataPlane` | `bool` | `true` | Host live DB/Redis pools and credit-flow-controlled streams in `dev0d` (`DBPoolBroker` v3) |
| `mcp` | `policy` | `object` | `allowNonProdSessionRules: true`, `60`, `1000` | Bounds in-memory non-prod session rules and audit export rows (`maxSessionRuleTtlMin: 0–1440`, `auditExportMaxRows: 0–50000`) |
| `worktrees` | `autoCloneDb` / `autoCleanup` / `maxActive` | `bool` / `bool` / `int` | `false` / `true` / `10` | Ephemeral worktree stack defaults (`baseDir`, `domainSuffix`, `maxActive: 0–100`) |
| `remotes` | `defaultTimeoutSec` | `int` | `30` | Default SSH command timeout for remote devboxes (`0–3600`) |
| `remotes` | `allowAutoTunnel` | `bool` | `false` | Auto-start non-production devbox tunnels on attach (never production) |
| `proxy` | `engine` | `"native" \| "nginx" \| "caddy" \| "apache"` | `"native"` | Canonical proxy engine (replaces `network.webServer`; upgrades preserve prior choice) |
| `proxy` | `httpPort` | `int` | `80` | Loopback HTTP listener port (`1–65535`) |
| `proxy` | `httpsPort` | `int` | `443` | Loopback HTTPS listener port (`1–65535`) |
| `proxy` | `trafficCapture` | `bool` | `false` | Opt-in HTTP traffic capture tap (`256 KiB` cap) |
| `proxy` | `fastCgiKeepAlive` | `bool` | `true` | Reuse FastCGI PHP connections in the native proxy (`FCGI_KEEP_CONN` pool) |
| `windowSync` | `enabled` | `bool` | `true` | Enables live multi-window sync via `dev0d` IPC v11 (`WindowSyncHub` v3) |
| `windowSync` | `syncActiveWorkspace` | `bool` | `true` | Syncs active workspace selection across open `dev0` windows |
| *(root)* | `activeOverlay` | `string` | `""` | Optional active `.dev0.json` v11 overlay name (`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`) |

---

## 2. Per-Project Manifest (`.dev0.json` v11), Lockfile (`.dev0.lock` v2) & `.dev0.bundle`

Schema source: [`internal/config/workspace_v11.go`](../internal/config/workspace_v11.go), [`internal/config/workspace_v10.go`](../internal/config/workspace_v10.go), [`internal/config/workspace_v9.go`](../internal/config/workspace_v9.go), [`internal/config/workspace_v8.go`](../internal/config/workspace_v8.go), [`internal/config/bundle.go`](../internal/config/bundle.go), and [`internal/workspace/lockfile.go`](../internal/workspace/lockfile.go).

- **`schemaVersion: 11`** advances the workspace floor to `v8` (retires direct `v7` migration) while keeping per-workspace `activeOverlay` support and v8+ worktree templates (`postCreate`/`preTeardown` SHA-256 trusted hooks, default `cloneDb`/`redisPrefix`, Redis prefix cleanup, and PR-close teardown metadata). Production overlays (`prod` / `production` / `live`) enforce `confirmProd = true` and `safeMode = true` by default; DB cloning is refused fail-closed on `prod`.
- Supports `runtimes`, `services`, `database`, `routes`, `watchers`, `tasks`, `env`, `hooks`, `logFiles`, `remote`, `proxy`, `overlays`, `activeOverlay`, `queriesDir`, and `worktree`.
- Existing `v8`, `v9`, and `v10` manifests auto-adapt losslessly in memory (`needsMigration: true`); `workspace migrate` writes an atomic `0600` backup (`.dev0.v{version}.<YYYYMMDD-HHMMSS>.bak.json`) before upgrading to canonical v11 JSON. Manifests `< v8` (incl. `v7`–`v2`), negative, or `> v11` are rejected.
- **`.dev0.bundle` (`TeamBundleSchemaVersion = 1`)** exports sanitized, secret-free team bundles (`DisallowUnknownFields`, recursive forbidden-key & inline credential/PEM rejection, constant-time 64-hex SHA-256 verification on import; zero `SecretRef` entries imported).
- `workspace lock` emits **path-free `.dev0.lock` `version: 2`** only (`LockfileVersionV1` retired in `v8.0.0`, omitting machine-local absolute binary paths to prevent Git churn across teammates).

See [Declarative Workspaces](./guide/workspaces.md), [Remote SSH Devboxes](./guide/remotes.md), and [Native Go Proxy & FastCGI](./guide/native-proxy.md).

---

## 3. Service Manifest (`%AppData%\dev0\services.d\*.json`, v3)

Schema source: `ServiceManifest` in [`internal/config/services.go`](../internal/config/services.go) and presets in [`internal/config/presets.go`](../internal/config/presets.go).

- 6 built-in defaults: `nginx`, `php`, `mysql`, `postgres`, `redis`, `mailpit`.
- 5 opt-in presets: `caddy`, `meilisearch`, `minio`, `mongodb`, `apache` (installed via **Services → Add Preset**).
- `ServiceManifest` v3 optional fields (`/schemas/service.v3.schema.json`): `readiness`, `gracefulStopSignal`, `envFromVault`, `memoryLimitMb`, `cpuLimitPct`, and `cmd:` probes (enforced via Windows Job Objects / POSIX rlimits where supported).
- Max manifest size: `512 KiB` per file (`200` files max).
- Blocked `env` keys: `PATH`, `COMSPEC`, `PATHEXT`, `SYSTEMROOT`, `WINDIR`, `APPDATA`, `USERPROFILE`, `HOME`, `PHPRC`, `PHP_INI_SCAN_DIR`.

---

## 4. Updater Signing & Redis Topology

- **Free Ed25519ph + Cosign/Sigstore updater signing:** release CI reads `DEV0_UPDATER_PRIVKEY` and `DEV0_UPDATER_PUBKEY` (GitHub Repository **Secrets**) and runs `scripts/sign-update` to emit paired signed `dev0 + dev0d` `manifest.json` (`sha512` / `ed25519ph`) across Windows, macOS, and Linux artifacts, with conditional Cosign/Sigstore keyless verification/signing alongside Ed25519ph. Signed builds fail closed on invalid keys; unsigned builds verify against `SHA256SUMS.txt`.
- **Dedicated `redis_connections` table:** Redis connections live in their own SQLite table (`mode`: `""` / `"standalone"` / `"sentinel"` / `"cluster"`, `masterName`, `sentinelAddrs`, `clusterAddrs`, opt-in RESP3 toggle) backed by `redis.UniversalClient`. Passwords stay strictly in the OS keyring / Windows Credential Manager.
