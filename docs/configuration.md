# Configuration Reference

`dev0` uses three JSON configuration surfaces:

1. Global workbench config: `%AppData%\dev0\config.json`
2. Optional per-project manifest: `<project>\.dev0.json`
3. Custom or overridden service manifests: `%AppData%\dev0\services.d\*.json`

Secrets (API tokens, SSH passwords, DB passwords) are **never** stored in these files — they live in Windows Credential Manager (`internal/store/secrets.go`).

---

## 1. Global Config (`%AppData%\dev0\config.json`)

Schema source: [`internal/config/config.go`](../internal/config/config.go). Missing files are generated automatically with safe defaults.

| Key | Type | Default | Notes |
| --- | --- | --- | --- |
| `theme` | `"system" \| "dark" \| "light"` | `"system"` | UI appearance mode |
| `accentOverride` | `string` | `""` | Optional accent color override |
| `density` | `"compact" \| "comfortable"` | `"comfortable"` | Table and row vertical spacing |
| `fontSize` | `int` | `14` | Clamped to `12`–`18` |
| `wwwRoots` | `string[]` | `["%UserProfile%\\www"]` | Directories scanned for `.test` projects |
| `tld` | `string` | `"test"` | Normalized lowercase hostname label |
| `bindAddress` | `string` | `"127.0.0.1"` | Strictly loopback (`127.0.0.1` or `::1`) |
| `runtimeDir` | `string` | `%AppData%\dev0\runtimes` | Downloaded portable runtimes |
| `backupDir` | `string` | `%AppData%\dev0\backups` | Database backup directory |
| `backupRetention` | `int` | `10` | Max backups retained per schedule |
| `backupSchedule` | `string` | `""` | `off` \| `hourly` \| `daily` |
| `activePhp` | `string` | `""` | Active PHP version ID |
| `defaultEditor` | `string` | `""` | Editor ID used by open-in-editor actions |
| `customEditors` | `EditorConfig[]` | `[]` | `{ id, name, path, args? }` |
| `profiles` | `StackProfile[]` | `[]` | `{ name, activePhp?, defaultEditor?, enabledServices? }` |
| `launchAtStartup` | `bool` | `false` | OS autostart registration |
| `startMinimized` | `bool` | `false` | Start hidden to tray |
| `autoStartServices` | `bool` | `false` | Start enabled services on launch |
| `autoStartTray` | `bool` | `false` | Keep tray active on startup |
| `minimizeToTray` | `bool` | `true` | Hide `main` window to tray on close |
| `notificationsEnabled` | `bool` | `true` | Native Windows Toast notifications |
| `autoCheckUpdates` | `bool` | `false` | Periodic GitHub Releases check |
| `translucentBackdrop` | `bool` | `false` | Optional Windows 11 Mica backdrop |
| `globalHotkey` | `string` | `""` | System-wide shortcut accelerator |
| `safeModeDefault` | `bool` | `true` | Default Redis/DB safe mode state |
| `enabledModules` | `string[]` | all 10 built-ins | `services`, `sites`, `logs`, `ssh`, `database`, `redis`, `http`, `reviews`, `terminal`, `settings` |
| `disabledModules` | `string[]` | `[]` | Explicitly disabled module IDs (takes precedence over `enabledModules`) |
| `keybindings` | `Record<string, string>` | ``{ palette: "Ctrl+K", logs: "Ctrl+`", refresh: "Ctrl+R" }`` | In-app shortcut accelerators |
| `hooks` | `Record<string, string>` | `{}` | Optional global lifecycle commands |
| `servicePorts` | `Record<string, int>` | `{}` | Per-service port overrides keyed by service ID (`1–65535`) |
| `serviceBinaries` | `Record<string, string>` | `{}` | Per-service executable path overrides keyed by service ID (no UNC paths) |
| `siteNodeVersions` | `Record<string, string>` | `{}` | Per-site Node.js version overrides persisted by `SetSiteNodeVersion` |
| `webServer` | `"nginx" \| "caddy" \| "apache"` | `"nginx"` | Selected vhost/TLS config generator (`SyncVhosts`) |
| `dnsEnabled` | `bool` | `false` | Enable non-elevated wildcard loopback UDP DNS responder |
| `dnsPort` | `int` | `5353` | Loopback DNS port (`53` or `1024–65535`; default `5353` requires no elevation) |

---

## 2. Per-Project Manifest (`.dev0.json`)

Schema source: `ProjectManifest` and `WatcherSpec` in [`internal/config/config.go`](../internal/config/config.go).

| Key | Type | Purpose |
| --- | --- | --- |
| `name` | `string` | Display name override |
| `domain` | `string` | Domain override (e.g., `myapp.test`) |
| `runtime` | `string` | Runtime override (`php`, `node`, etc.) |
| `phpVersion` | `string` | Project-specific PHP version |
| `editor` | `string` | Project-specific editor ID |
| `proxyPort` | `int` | Reverse-proxy target port |
| `docRoot` | `string` | Relative document root (e.g., `public`) |
| `services` | `string[]` | Service IDs required by this site |
| `watchers` | `WatcherSpec[]` | `{ name, command, workDir?, autoStart? }` |
| `logFiles` | `string[]` | Extra log files tailed for this site |
| `env` | `Record<string, string>` | Non-secret environment hints |
| `hooks` | `Record<string, string>` | Per-site lifecycle commands |

Example:

```json
{
  "name": "My App",
  "domain": "myapp.test",
  "runtime": "php",
  "phpVersion": "8.3",
  "docRoot": "public",
  "services": ["nginx", "php", "mysql", "redis"],
  "watchers": [
    { "name": "vite", "command": "npm run dev", "autoStart": true },
    { "name": "queue", "command": "php artisan queue:work" }
  ],
  "logFiles": ["storage/logs/laravel.log"]
}
```

---

## 3. Service Manifest (`%AppData%\dev0\services.d\*.json`)

Schema source: `ServiceManifest` in [`internal/config/services.go`](../internal/config/services.go) and opt-in presets in [`internal/config/presets.go`](../internal/config/presets.go). The 6 built-in defaults (`nginx`, `php`, `mysql`, `postgres`, `redis`, `mailpit`) remain clean; 5 opt-in presets (`caddy`, `meilisearch`, `minio`, `mongodb`, `apache`) can be installed atomically into `services.d/` via **Services → Add Preset**. Use a built-in ID to override defaults, or a new lowercase ID matching `^[a-z0-9][a-z0-9_-]*$`.

| Key | Type | Notes |
| --- | --- | --- |
| `id` | `string` | Required unique identifier |
| `name` | `string` | Display name |
| `category` | `string` | `web`, `runtime`, `database`, `cache`, `mail`, `search`, or `custom` |
| `binaryNames` | `string[]` | Executable names to locate |
| `detectGlobs` | `string[]` | Optional glob paths for auto-detection |
| `defaultPorts` | `int[]` | Ports managed and inspected |
| `argsTemplate` | `string[]` | Startup arguments (supports `{{.ConfigFile}}`, `{{.LogsDir}}`, etc.) |
| `env` | `Record<string, string>` | Non-protected env vars |
| `logPaths` | `string[]` | Daemon log files to tail |
| `healthProbe` | `string` | `tcp:<port>` or `http:<url>` |
| `downloadUrl` | `string` | Optional portable archive URL |
| `downloadSha256` | `string` | SHA-256 digest for archive verification |
| `version` | `string` | Optional version label |
| `enabled` | `bool` | Whether the service is active |
| `dependsOn` | `string[]` | Service IDs started before this service (reverse order on stop) |
| `restartPolicy` | `string` | `never` \| `on-failure` \| `always` (capped exponential backoff) |
| `autoStart` | `bool` | Optional per-service auto-start override |
| `stopBinary` | `string` | Optional helper executable in the same directory as the daemon binary (filename only; no `:`, `/`, or `\`) |
| `stopArgs` | `string[]` | Optional graceful shutdown arguments before Job Object termination |
| `stopTimeoutSec` | `int` | Seconds to wait for graceful stop before forcing exit |

### Guardrails

- Max manifest size: `512 KiB` per file (`200` manifest files max).
- Blocked `env` keys: `PATH`, `COMSPEC`, `PATHEXT`, `SYSTEMROOT`, `WINDIR`, `APPDATA`, `USERPROFILE`, `HOME`, `PHPRC`, `PHP_INI_SCAN_DIR`.

---

## 4. Updater Signing & Redis Topology

- **Free Ed25519ph updater signing:** release CI reads `DEV0_UPDATER_PRIVKEY` and `DEV0_UPDATER_PUBKEY` (GitHub Repository **Secrets**) and runs `scripts/sign-update` to emit a Wails v3.1.0 `manifest.json` (`sha512` / `ed25519ph`). Signed builds configure `endpoint.Provider` and fail closed on invalid keys; unsigned builds skip signing cleanly with a CI notice and use `SHA256SUMS.txt`. Zero paid Authenticode is required.
- **Redis connection topology (`DBConnection`):** supports `mode` (`""` / `"standalone"` / `"sentinel"` / `"cluster"`), `masterName`, `sentinelAddrs`, and `clusterAddrs` backed by `redis.UniversalClient` (DB index is fixed to `0` in cluster mode). Passwords stay strictly in Windows Credential Manager.
- **Log rotation & opt-in MCP (`config.json`):** `logRotateMaxMb` (default `10`, range `1–512`), `logRotateKeep` (default `3`, range `1–20`), and `mcpEnabled` (default `false` — enables `dev0.exe --mcp` read-first stdio bridge).
- **Stack profiles (`profiles[]`):** extended `StackProfile` fields `webServer` (`nginx` / `caddy` / `apache`), `nodeVersion`, and `servicePorts` are applied atomically via `ApplyStackProfile`.
