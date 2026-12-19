# dev0

[![CI](https://github.com/dev0hq/dev0/actions/workflows/ci.yml/badge.svg)](https://github.com/dev0hq/dev0/actions/workflows/ci.yml)
![Platform](https://img.shields.io/badge/platform-Windows%2010%2F11-1f6feb)
![Go](https://img.shields.io/badge/go-1.26+-00ADD8)

**A lightweight, Docker-free local dev workbench for Windows.**  
Manage Nginx, PHP, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, `.test` sites, SSH/SFTP, SQL databases, Redis keys, and PR/MR reviews from one native Go + Wails desktop app.

---

## Why dev0?

- **No Docker daemon required** — runs native Windows binaries inside managed Job Objects that clean up cleanly on exit.
- **Uses what you already have** — auto-detects runtimes from Laragon, Scoop, Chocolatey, or `PATH`, or downloads SHA-256 verified portable archives.
- **Config-driven by default** — add custom services with a single JSON file in `services.d/`; tweak theme, density, modules, editors, profiles, and hooks in `config.json`.
- **Least-privilege design** — the main GUI never runs as Administrator. Only one-shot actions (`--sync-hosts` and `--trust-ca`) request UAC elevation.
- **Secrets stay out of plain text** — API tokens, SSH passwords, and DB credentials are stored in Windows Credential Manager, never in `config.json` or SQLite.

## What's Inside

| Module | What it does |
| --- | --- |
| **Services** | Start, stop, restart, and health-probe Nginx, PHP-CGI/FPM, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, and any custom `services.d/*.json` daemon. |
| **Sites** | Auto-discovers `.test` projects, shows Git branch/dirty badges, switches PHP versions, scaffolds apps, edits `.env` and `.dev0.json`, manages local TLS certs, watchers, and share tunnels (`cloudflared` / `ngrok`). |
| **Logs** | Unified live tail across services and app events, plus a collapsible bottom drawer (``Ctrl+` ``). |
| **SSH & SFTP** | Multi-tab SSH sessions, bastion hosts, SFTP file browser, port-forward tunnels, and reusable deploy snippets. |
| **Databases** | MySQL, PostgreSQL, and SQLite explorer (including over SSH) with backups, dumps, imports, schema diff, and read-only production guards. |
| **Redis** | Cursor-based `SCAN` namespace browser, TTL editor, and safe-mode console. |
| **Reviews** | Read-only GitHub and GitLab PR/MR inbox using PATs from Windows Credential Manager. |
| **Terminal** | Local Windows ConPTY tabs rooted at any project directory. |
| **Doctor & Mailpit** | Built-in environment diagnostics modal and Mailpit inbox viewer accessible from the titlebar and status bar. |

## Performance & Comparison

`dev0` avoids both the **VM/WSL 2 overhead of Docker Desktop** and the **bundled-Chromium overhead of Electron** by pairing a native Go binary with Windows WebView2 and running local daemons directly inside Windows Job Objects.

| Feature | dev0 | Laragon | XAMPP | Docker Desktop |
| --- | --- | --- | --- | --- |
| **Runtime model** | Native Windows binaries (Job Objects) | Native Windows binaries | Native Windows binaries | Linux VM / WSL 2 containers |
| **Desktop shell** | Go + Wails + system WebView2 *(no Chromium bundle)* | Native Windows GUI | Native control panel | Electron + daemon |
| **Binary / stack footprint** | `~32 MB` app binary; downloads only runtimes you need *(or reuses existing)* | Lightweight app; bundles or adds runtimes | Heavy all-in-one bundle (Apache, MariaDB, PHP, Perl) | Large installer + VM disk image + idle daemon RAM |
| **Custom services** | Declarative `services.d/*.json` manifests | Manual / menu-based | Fixed stack | `docker-compose.yml` |
| **Auto `.test` + local TLS** | Built-in (`--sync-hosts`, `--trust-ca`) | Built-in | Manual config | Manual proxy / certs |
| **Built-in DB, Redis, SSH & PR tools** | Yes (SQL, Redis, SSH/SFTP, ConPTY, PR/MR inbox) | Relies on external tools (e.g., HeidiSQL, Cmder) | phpMyAdmin only | Separate tools |
| **Least-privilege GUI** | Never runs GUI as Admin | Often needs Admin for hosts/services | Often needs Admin for services/ports | Privileged backend service |

### Measured Footprint (Local Baseline)

Measured on Windows 11 Pro (`10.0.26300`), Intel Core i5-1235U, `31.7 GB` RAM — using **Private Working Set** (`WorkingSetPrivate`, closest to Windows Task Manager) and **Total Working Set** across each app's full process tree:

| Metric | Value | Notes |
| --- | --- | --- |
| **`dev0.exe` binary size** | `32.2 MB` | Embedded frontend bundle is `~149 kB` gzipped |
| **`dev0` startup (window handle)** | `887 ms` median | 3 runs: `1045 ms`, `887 ms`, `629 ms` (WebView2 first paint follows briefly after) |
| **`dev0` backend only (idle)** | `10.9 MB` PrivWS | `41.5 MB` Total WS (`dev0.exe` × 1) |
| **`dev0` WebView2 shell (idle)** | `98.6 MB` PrivWS | `339.6 MB` Total WS (`msedgewebview2.exe` × 6) |
| **`dev0` total GUI (idle, no services)** | `109.5 MB` PrivWS | `381.1 MB` Total WS (3-run median: `383.8 MB` Total WS) |
| **`laragon.exe` GUI only** *(same PC)* | `6.6 MB` PrivWS | `44.4 MB` Total WS (already-running instance; child processes `httpd`, `redis-server`, `mysqld`, and helpers added `571.7 MB` PrivWS) |

> **Honest takeaway:** Laragon's native Win32 GUI uses less idle RAM than `dev0`'s WebView2 shell (`6.6 MB` vs `109.5 MB` PrivWS). In practice, local databases like `mysqld.exe` (`538.1 MB` PrivWS in the snapshot above) dominate total stack memory, and `dev0` trades `~100 MB` of WebView2 RAM to replace separate DB/Redis/SSH/terminal apps while still avoiding Docker/WSL 2 VM overhead. XAMPP and Docker Desktop were not installed on this machine and are not listed.

Reproduce the Private Working Set breakdown locally in PowerShell:

```powershell
$all = Get-CimInstance Win32_Process
$perf = Get-CimInstance Win32_PerfFormattedData_PerfProc_Process
$byId = @{}; foreach ($pf in $perf) { $byId[[int]$pf.IDProcess] = $pf }
$roots = $all | Where-Object { $_.Name -eq 'dev0.exe' }
$ids = New-Object 'System.Collections.Generic.HashSet[int]'
$q = New-Object 'System.Collections.Generic.Queue[int]'
foreach ($r in $roots) { if ($ids.Add([int]$r.ProcessId)) { $q.Enqueue([int]$r.ProcessId) } }
while ($q.Count -gt 0) {
  $p = $q.Dequeue()
  foreach ($c in ($all | Where-Object { $_.ParentProcessId -eq $p })) {
    if ($ids.Add([int]$c.ProcessId)) { $q.Enqueue([int]$c.ProcessId) }
  }
}
$all | Where-Object { $ids.Contains([int]$_.ProcessId) } |
  Group-Object Name |
  ForEach-Object {
    $priv = ($_.Group | ForEach-Object { [double]$byId[[int]$_.ProcessId].WorkingSetPrivate } | Measure-Object -Sum).Sum
    $tot  = ($_.Group | Measure-Object WorkingSetSize -Sum).Sum
    "{0} x{1}: PrivWS={2:N1} MB | TotalWS={3:N1} MB" -f $_.Name, $_.Count, ($priv/1MB), ($tot/1MB)
  }
```

## Install

> Requires **Windows 10/11 (x64)** with Microsoft Edge **WebView2 Runtime** (preinstalled on Windows 11; the NSIS installer checks for it on Windows 10).

### Option 1: Windows Installer *(Recommended)*

1. Download `dev0-vX.Y.Z-windows-amd64-installer.exe` from [**GitHub Releases**](https://github.com/dev0hq/dev0/releases/latest).
2. *(Optional)* Verify the checksum against `SHA256SUMS.txt`:
   ```powershell
   Get-FileHash .\dev0-vX.Y.Z-windows-amd64-installer.exe -Algorithm SHA256
   ```
3. Run the installer. It adds Start Menu and Desktop shortcuts.

> **SmartScreen note:** Releases are currently unsigned. If Windows SmartScreen prompts, click **More info** -> **Run anyway** after verifying the SHA-256 hash.

### Option 2: Portable Executable

Download `dev0-vX.Y.Z-windows-amd64.exe` from [**GitHub Releases**](https://github.com/dev0hq/dev0/releases/latest), place it in any folder (for example `C:\Tools\dev0\`), and run it directly. All state is stored in `%AppData%\dev0\`.

### Option 3: Build from Source

Until the first tagged release is published, build locally with Go `1.26+`, Node.js `22+`, and Wails v3 CLI (`v3.1.0`):

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
git clone https://github.com/dev0hq/dev0.git
cd dev0

cd frontend
npm ci
npm run build
cd ..

wails3 generate bindings -ts -d frontend/bindings
go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .
```

Output binary: `build\bin\dev0.exe`. Run `wails3 run` for development, or `go build -tags server -o build/bin/dev0-server.exe .` for headless server mode. For local AI/UI testing, build with `go build -tags mcp` and configure `WAILS_MCP_HOST` (default `127.0.0.1`).

## First 5 Minutes

1. **Launch `dev0`** — default config is created automatically under `%AppData%\dev0\config.json` (bound to `127.0.0.1`, TLD `.test`, safe mode **ON**, theme set to **system**).
2. **Run Doctor** — click **Doctor** in the titlebar (or press `Ctrl+K` -> `Run dev0 doctor diagnostics`) to verify runtimes, ports, and paths.
3. **Start your stack** — open **Services**. Existing installs are detected automatically; missing runtimes can be downloaded as SHA-256 verified portable archives.
4. **Point to your projects** — open **Settings** and confirm your project root (defaults to `%UserProfile%\www`). Projects appear automatically under **Sites** as `<folder>.test`.
5. **Sync hosts & TLS (when needed)** — use the hosts/cert actions in **Sites** to approve one-shot UAC elevation for `--sync-hosts` or `--trust-ca`.

### Keyboard Shortcuts

| Shortcut | Action |
| --- | --- |
| `Ctrl+K` | Open command palette |
| ``Ctrl+` `` | Toggle bottom system log drawer |

## Add a Custom Service (`services.d`)

Drop a JSON file into `%AppData%\dev0\services.d\` (for example, `caddy.json`), then press `Ctrl+K` -> **Reload services.d manifests**:

```json
{
  "id": "caddy",
  "name": "Caddy",
  "category": "web",
  "binaryNames": ["caddy.exe"],
  "defaultPorts": [2019, 8080],
  "argsTemplate": ["run", "--config", "{{.ConfigFile}}"],
  "logPaths": ["{{.LogsDir}}/caddy.log"],
  "healthProbe": "http:http://127.0.0.1:2019/config/",
  "enabled": true
}
```

Use an existing ID (`nginx`, `php`, `mysql`, `postgres`, `redis`, `mailpit`) to override a built-in manifest.

## Data Layout

All user data lives in `%AppData%\dev0\`:

| Path | Contents |
| --- | --- |
| `config.json` | Theme (`system`/`dark`/`light`), density, font size, `wwwRoots`, TLD, bind address, modules, keybindings, hooks, profiles |
| `dev0.db` | Local SQLite store (sites, SSH hosts, DB connections, snippets, Git accounts) |
| `services.d/` | Custom or overridden `ServiceManifest` JSON files |
| `runtimes/` | Downloaded portable runtime binaries |
| `logs/` | Managed daemon logs |
| `backups/` | Database backups |
| `certs/` | Local CA and `.test` TLS certificates |

## Tech Stack

- **Backend:** Go `1.26`, Wails `v3.1.0`, `modernc.org/sqlite`, `pgx/v5`, `go-sql-driver/mysql`, `go-redis/v9`, `pkg/sftp`, `golang.org/x/crypto`, `zalando/go-keyring`
- **Frontend:** Svelte `5`, TypeScript `5.6`, Vite `7`, `@xterm/xterm`, CSS custom property tokens (`frontend/src/styles/tokens.css`)

## Documentation

- [CONTRIBUTING.md](CONTRIBUTING.md) — Setup, extension points, checks, and PR workflow
- [DESIGN.md](DESIGN.md) — Warm Graphite Workbench tokens, layout shell, and UI rules
- [RELEASING.md](RELEASING.md) — Tag-driven releases, installer packaging, and future Scoop/winget channels
- [SECURITY.md](SECURITY.md) — Private vulnerability reporting and security boundaries
- [AGENTS.md](AGENTS.md) — Codebase map and guardrails for AI coding agents

## License

License TBD. No license is currently granted to use, copy, modify, or distribute this repository until a `LICENSE` file is added.
