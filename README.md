<p>
  <img src="build/icon.svg" width="64" height="64" alt="dev0 logo" />
</p>

# dev0

[![CI](https://github.com/dev0hq/dev0/actions/workflows/ci.yml/badge.svg)](https://github.com/dev0hq/dev0/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/dev0hq/dev0?color=57b8a8)](https://github.com/dev0hq/dev0/releases/latest)
[![Docs](https://img.shields.io/badge/docs-dev0hq.github.io%2Fdev0-e5a93b)](https://dev0hq.github.io/dev0/)
![Platform](https://img.shields.io/badge/platform-Windows%2010%2F11%20%7C%20macOS%2FLinux%20Beta-1f6feb)
![Go](https://img.shields.io/badge/go-1.26+-00ADD8)
[![License: MIT](https://img.shields.io/badge/license-MIT-yellow.svg)](LICENSE)

**A lightweight, Docker-free local and remote dev workbench.**  
Manage a native pure-Go proxy (or Nginx/Caddy/Apache), PHP, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, `.test` sites, declarative workspaces, SSH/SFTP, Remote Devboxes, SQL databases, HTTP/webhooks, plugins, and PR/MR reviews from one native Go + Wails desktop app backed by the per-user `dev0d` daemon.

![dev0 preview cycling through Services, Sites, Databases, HTTP & Webhooks, and Light theme](docs/assets/demo.gif)

<details>
<summary>Full-size screenshots (Services, Sites, Databases, HTTP & Webhooks, Light theme)</summary>

#### Services (Dark theme)
![dev0 Services view in dark mode with sample data](docs/assets/services-dark.png)

#### Sites (`.test` discovery, Git badges, TLS, `.env`)
![dev0 Sites view in dark mode with sample data](docs/assets/sites-dark.png)

#### Databases (MySQL, PostgreSQL, SQLite, Safe Mode)
![dev0 Databases view in dark mode with sample data](docs/assets/database-dark.png)

#### HTTP & Webhooks (local API client & webhook catcher/replayer)
![dev0 HTTP and Webhooks view in dark mode with sample data](docs/assets/http-dark.png)

#### Services (Light theme)
![dev0 Services view in light mode with sample data](docs/assets/services-light.png)

</details>

> *Preview captured from the real Svelte 5 UI using synthetic sample data.*

## Contents

- [Why dev0?](#why-dev0)
- [What's Inside](#whats-inside)
- [Performance & Comparison](#performance--comparison)
- [Install](#install)
- [First 5 Minutes](#first-5-minutes)
- [Migrating from Laragon or XAMPP](#migrating-from-laragon-or-xampp)
- [Safe Mode & Guardrails](#safe-mode--guardrails)
- [CLI & Helper Flags](#cli--helper-flags)
- [Per-Project Config (`.dev0.json`)](#per-project-config-dev0json)
- [Add a Custom Service (`services.d`)](#add-a-custom-service-servicesd)
- [Desktop Shell & Config Reference](#desktop-shell--config-reference)
- [Data Layout](#data-layout)
- [Upgrading & FAQ](#upgrading--faq)
- [Troubleshooting](#troubleshooting)
- [Privacy & Network Activity](#privacy--network-activity)
- [Documentation](#documentation)
- [License](#license)

---

## Why dev0?

- **No Docker daemon required** — runs native Windows binaries inside managed Job Objects that clean up cleanly on exit.
- **Uses what you already have** — auto-detects runtimes from Laragon, Scoop, Chocolatey, or `PATH`, or downloads SHA-256 verified portable archives.
- **Config-driven by default** — add custom services with a single JSON file in `services.d/`; tweak theme, density, modules, editors, profiles, and hooks in `config.json`.
- **Least-privilege design** — the main GUI never runs as Administrator. Only the one-shot `--sync-hosts` helper requests UAC elevation.
- **Secrets stay out of plain text** — API tokens, SSH passwords, and DB credentials are stored in Windows Credential Manager, never in `config.json` or SQLite.
- **Zero tracking or telemetry** — no analytics, ads, crash reporting, or background phone-home requests (`autoCheckUpdates` defaults to `false`).

## What's Inside

| Module | What it does |
| --- | --- |
| **Services** | Start, stop, restart, topological `dependsOn` readiness, health-probe latency, layered SVG **Stack Topology** graph (`Table \| Topology`, conflict highlights, layer filters), native Job Object CPU/RAM telemetry, auto-restarting multi-worker PHP-CGI pools, local cron scheduled jobs, `ServiceManifest` v2 resource limits, and loopback MinIO/S3 & Meilisearch inspectors — plus opt-in presets (`caddy`, `meilisearch`, `minio`, `mongodb`, `apache`), Node/NVM & Composer PHAR manager, and PHP ABI/extension DLL manager. |
| **Sites** | Auto-discovers `.test` projects with subdomain aliases, **ephemeral branch worktree stacks** (`<branch>.<site>.test` + leaf TLS + optional non-prod DB clone + atomic `.env` rewrite), optional non-elevated loopback wildcard DNS, **native pure-Go proxy & FastCGI engine** (default on fresh installs; Nginx/Caddy/Apache remain selectable) with `/index.php` front-controller fallback, SNI TLS 1.2+ H2 auto-renewal, CodeMirror 6 `.env`/config editor, auto-discovered tasks, local Git write ops & worktrees, scaffolds, watchers, and share tunnels (`cloudflared` / `ngrok` / `zrok` / `localtunnel`). |
| **Logs** | Unified virtualized live tail across local services, multi-file merged logs, and remote devbox streams (`logs:live`), **saved filter presets** (`log_filter_presets`), bounded `25 MiB` rotating session index (`QueryLogsV2` with `since:15m` and structured predicates), clickable JSON field chips, stack-trace error grouping, Caddy/Symfony parsers, `.jsonl` export, and unified StatusBar log drawer (``Ctrl+` ``). |
| **SSH & SFTP** | Multi-tab SSH sessions, bastion hosts, FIDO2 `sk-*` key recognition, allowlisted `ProxyCommand` templates (`aws ssm`, `cloudflared access ssh`, `ssh -W`), opt-in agent forwarding, unified `~/.ssh/config` `Include`/`ProxyJump` import, full SFTP browser with mtime-safe CodeMirror 6 editor, Ed25519 key generator, daemon-owned `-L`/`-R`/`-D` saved tunnels (`ownTunnels`), and multi-host deploy snippets. |
| **Databases** | HeidiSQL-style multi-schema **MySQL / MariaDB**, **PostgreSQL**, **MSSQL**, and **SQLite** workbench (SSH & `db:driver` / remote-tunneled DBs): nested folder grouping (`Folder \| Env \| Flat`), `Ctrl+P` Quick Jump, inline SSH tunnel creation/bastion/TOFU retry, pre-save draft testing, opt-in prod write unlock, expandable Server → Databases tree, 8-tab workspace (`Database \| Table \| Data \| Query \| ER \| Diff [Schema \| Data] \| Backups \| Server`), inline Table Designer, Power Data Grid (FK autocomplete & jump, selection stats, Visual/Raw `WHERE`, multi-sort, `Copy As`), **visual multi-engine `EXPLAIN` & multi-engine Plan Drift / `--cli db plan-check`**, **streaming Parquet/NDJSON local file SQL analytics** (`sqlite3_interrupt` cancel), **opt-in pure-Go local CDC (`DbLiveChangesPane`)**, **`.dev0/queries/*.sql` repo SQL**, parameterized prompts, pinned `(connID, dbName)` tx tabs, streaming Data Diff v2, **zero-plaintext streaming `DEV0ENC2` backups** (keyring ref only; `DEV0ENC1` restore compatible), `--cli db`, read-only MCP tools, and Safe Mode/`confirmProd` guards. |
| **Redis** | Dedicated `redis_connections` table with folder grouping & pre-save draft testing, cursor-based `ForEachMaster` Cluster/Sentinel/Standalone `SCAN` tree & bulk delete, `db0–db15` switcher, typed Hash/List/Set/ZSet editors, Streams v2/v3, live Pub/Sub, **Lua & Pipeline** batch runner, filtered `:` **prefix memory tree**, bounded live **`MONITOR` & Cluster single-shard `MONITOR`** (Safe Mode + `confirmProd`), **redacted JSONL keyspace snapshot diff**, plugin `formatter:redis`, opt-in RESP3, 2s telemetry, and Safe Mode console. |
| **HTTP & Webhooks** | Multi-tab REST / **pure-Go HTTP/2 gRPC v2 (`.proto` schema & live streaming)** / GraphQL (1-click **schema introspection** & WS subscriptions) / WebSocket / SSE client (saved WS/SSE templates), OpenAPI 3 / Postman v2.1 / **Insomnia v4** / **HAR 1.2** import & export, persistent keyring Cookie Jar, KV Params/Headers/Multipart, Collections/History/Environments (`{{var}}` interpolation), OS keyring `SecretRef` secrets, sequential Collection Runner (`--cli http run`), `httptrace` waterfall, declarative `jsonpath`/`header`/`regex` extractors, pinned baseline **response diff**, live Traffic Inspector + **Proxy Tap replay & Request-to-Data Timeline v2 (OTLP/Chrome-Trace export)**, and webhook catcher/mock/HMAC/forward rules. |
| **Reviews** | Interactive `ForgeV2` PR/MR reviews across GitHub, GitLab, Bitbucket, Gitea, Forgejo, and Azure DevOps: conversation threads, line-anchored inline diff comments, CI check-run diff annotations, 1-click **Launch Worktree Stack** & disposable `git worktree` checkout, SQLite offline inbox cache, opt-in ETag refresh, CLI (`--cli reviews`), and OS keyring tokens. |
| **Terminal** | Detachable `dev0d` PTY multiplexer (`64 KiB/session` scrollback ring, `dev0 --cli attach <session>`), Windows ConPTY + POSIX controlling PTY, live-preserving horizontal/vertical split panes, per-site PHP/Node/workspace env injection, lazy `@xterm/addon-web-links` & `@xterm/addon-search`, OSC 7/133 titles/markers, and SQLite Runner history. |
| **Doctor & Mailpit** | Built-in environment diagnostics (stack RAM, cross-OS CA trust, `dev0d`, native proxy, plugin & remote drift with one-click jumps) and Mailpit inbox viewer with built-in zero-binary loopback **SMTP fallback** (attachments, tags, HTML audit, offline MIME/SPF/DKIM diagnostics), StatusBar quick-jump, Headers tab, and one-click OTP/link quick-copy. |
| **Workspaces & Plugins** | Declarative `.dev0.json` v11 manifests (**Overlays**, per-workspace `activeOverlay`, `queriesDir`, declarative **`worktree`** templates), secret-free SHA-256 verified **`.dev0.bundle`** team bundles with field-level conflict resolution, path-free `.dev0.lock` v2 (`LockfileVersionV1` retired), fail-closed `trusted_workspaces` approval, live `workspace up/down/switch` & `Ctrl+K` Global Search v2 (FTS5), and `.dev0.vault` secret bundles; opt-in Tier A `packs.d/` packs and Tier B **Plugin Protocol v10** out-of-process stdio JSON-RPC plugins (streaming `db.query.stream.{chunk,end,cancel,credit}`, capability-scoped session tokens, Linux `PR_SET_NO_NEW_PRIVS` + `RLIMIT_CPU`/`RLIMIT_AS`, mandatory Ed25519/Cosign or TOFU-pinned registries, cross-OS sandboxing incl. macOS; `v8`–`v9` fallback, **v7 retired**). |
| **Remotes, `dev0d` & MCP Hub** | Canonical `Devbox` v5 linked to `SSHHost` (pinning `sshHostFingerprint` + `Env` hash in SHA-256 trust), `systemd`/`supervisord`/`docker-compose`/`pm2` control, live `-f` remote log streaming, loopback tunnels + opt-in non-prod `allowAutoTunnel`; default per-user **`dev0d` daemon** (**IPC v11**, `MinProtocolVersion = 10`, v9 retired, `ownProxy`/`ownTunnels`/`ownScheduler`/`ownPTY`, **`ownDataPlane` & `ownMCP` enabled by default**, live **`DBPoolBroker` v3**, **`WindowSyncHub` v3**, Named Pipe / `0600` Unix socket with peer UID checks, zero TCP listener, `--in-process` fallback); unified Wails-free **`mcpcore` Hub** (`internal/mcpcore/http_handler.go`, `23/23` tools, `6/6` resources, `5/5` prompts, Streamable HTTP `2025-06-18` with `Last-Event-ID`, legacy `/mcp/events` retired, TTL-bounded non-prod session policies, paginated/redacted audit query & export, fail-closed `ErrMCPNoGUIApprover`). |

## Performance & Comparison

`dev0` avoids both the **VM/WSL 2 overhead of Docker Desktop** and the **bundled-Chromium overhead of Electron** by pairing a native Go binary with Windows WebView2 and running local daemons directly inside Windows Job Objects.

| Feature | dev0 | Laragon | XAMPP | Docker Desktop |
| --- | --- | --- | --- | --- |
| **Runtime model** | Native Windows binaries (Job Objects) | Native Windows binaries | Native Windows binaries | Linux VM / WSL 2 containers |
| **Desktop shell** | Go + Wails + system WebView2 *(no Chromium bundle)* | Native Windows GUI | Native control panel | Electron + daemon |
| **Binary / stack footprint** | `45.15 MiB` `dev0.exe` + `24.33 MiB` `dev0d.exe` (stripped `amd64` baseline); downloads only runtimes you need *(or reuses existing)* | Lightweight app; bundles or adds runtimes | Heavy all-in-one bundle (Apache, MariaDB, PHP, Perl) | Large installer + VM disk image + idle daemon RAM |
| **Custom services** | Declarative `services.d/*.json` manifests | Manual / menu-based | Fixed stack | `docker-compose.yml` |
| **Auto `.test` + local TLS** | Built-in (`--sync-hosts`, per-user CA trust) | Built-in | Manual config | Manual proxy / certs |
| **Built-in DB, Redis, SSH & PR tools** | Yes (SQL, Redis, SSH/SFTP, ConPTY, PR/MR inbox) | Relies on external tools (e.g., HeidiSQL, Cmder) | phpMyAdmin only | Separate tools |
| **Least-privilege GUI** | Never runs GUI as Admin | Often needs Admin for hosts/services | Often needs Admin for services/ports | Privileged backend service |

### Measured Footprint (v12.0.0 Binary / v1.0.0 Idle RAM Baseline)

Measured on Windows 11 Pro (`10.0.26300`), Intel Core i5-1235U, `31.7 GB` RAM — using **Private Working Set** (`WorkingSetPrivate`, closest to Windows Task Manager) and **Total Working Set** across each app's full process tree:

| Metric | Value | Notes |
| --- | --- | --- |
| **`dev0.exe` binary size (stripped)** | `45.15 MiB` | `-2.09 MiB` vs `v11.0.0` (`47.24 MiB`) via gzipped `embed.tar.gz` assets; within `<= 48 MiB` budget |
| **`dev0d.exe` binary size (stripped)** | `24.33 MiB` | Within `<= 25 MiB` budget (decoupled from `internal/downloader` via `internal/runtimescan`; `IPC v11`, live data plane, unified `mcpcore` Hub `23/23` tools) |
| **Eager frontend `index.js`** | `73.39 kB` raw / `24.19 kB` gzip | Budget `<= 80 kB / <= 26 kB gz`; `16` services / `689` methods / `3` enums / `379` models, **`84` fuzz targets**, **`322` unit tests (`52` files)**, **`30` E2E specs (`129` tests)**, **`0` Svelte warnings** |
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

> Requires **Windows 10/11 (`x64` or `arm64`)** with Microsoft Edge **WebView2 Runtime** (preinstalled on Windows 11; the NSIS installer checks for it on Windows 10 and prompts you to install the Evergreen Runtime if missing).

> **Frontend startup optimization (`v2.0.0`):** Extracting CodeMirror 6 into a lazy-loaded `codeEditorEngine` chunk (with dynamic `@codemirror/lang-sql` and `@codemirror/lang-json` imports) and splitting `bits-ui` / `@floating-ui` / `runed` into `vendor-bits-ui` cut eager `index-*.js` from `796.7 KB` down to `~75 KB` (`74.6 kB` raw / `24.9 kB` gzip).

### Option 1: Windows Installer *(Recommended)*

1. Download `dev0-v12.0.0-windows-amd64-installer.exe` (or `dev0-v12.0.0-windows-arm64-installer.exe`) from [**GitHub Releases**](https://github.com/dev0hq/dev0/releases/latest).
2. *(Optional)* Verify the checksum against `SHA256SUMS.txt`:
   ```powershell
   Get-FileHash .\dev0-v12.0.0-windows-amd64-installer.exe -Algorithm SHA256
   ```
3. Run the installer. It adds Start Menu and optional Desktop shortcuts.

> **SmartScreen & updater signing:** Windows binaries are currently not Authenticode-signed (if SmartScreen prompts, click **More info** → **Run anyway** after verifying `SHA256SUMS.txt`). In-app updates support paired signed `dev0 + dev0d` **Ed25519ph** manifest signing (`manifest.json`, plus optional Cosign/Sigstore keyless verification) for Windows `amd64`/`arm64` artifacts.

### Option 2: Portable Executable & macOS / Linux Artifacts

- **Windows:** Download `dev0-v12.0.0-windows-amd64.exe` (or `dev0-v12.0.0-windows-arm64.exe`) from [**GitHub Releases**](https://github.com/dev0hq/dev0/releases/latest), place it in any folder (for example `C:\Tools\dev0\`), and run it directly. All state is stored in `%AppData%\dev0\`.
- **macOS & Linux:** Release workflows publish macOS `.dmg` & `.tar.gz` (`arm64`/`amd64`), automated Homebrew cask (`dev0hq/homebrew-tap`), and Linux `.AppImage`, `.deb`, `.rpm` & `.tar.gz` (`amd64`/`arm64`) bundling both `dev0` and `dev0d` (verified against `SHA256SUMS.txt`, with real POSIX controlling PTY via pure-Go `github.com/creack/pty`).

### Option 3: Scoop / WinGet

```powershell
scoop bucket add dev0 https://github.com/dev0hq/scoop-bucket
scoop install dev0/dev0
```

Scoop publishes both `64bit` (`amd64`) and `arm64` manifests. WinGet manifests (`dev0hq.dev0`) and automated CI submission notes live in [packaging/README.md](packaging/README.md).

### Option 4: Build from Source

Build locally with Go `1.26+`, Node.js `22+`, and Wails v3 CLI (`v3.1.0`):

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

Output binary: `build\bin\dev0.exe`. Run `wails3 run` for development, or `go build -tags server -o build/bin/dev0-server.exe .` for headless server mode (binds `127.0.0.1:18080` with no authentication — keep loopback-only). For local AI/UI testing only (never release builds), build with `go build -tags mcp` and configure `WAILS_MCP_HOST` (default `127.0.0.1`). Task shortcuts are also available in [build/Taskfile.yml](build/Taskfile.yml) (`generate:bindings`, `install:frontend:deps`, `build:frontend`, `build:server`, `package`).

### Option 5: Set Up with an AI Agent (Antigravity, etc.)

<details>
<summary>Copy-paste prompt to install, verify, and prepare <code>dev0</code> automatically</summary>

```text
Set up dev0 (https://github.com/dev0hq/dev0) on this Windows machine and get everything ready:

1. Check prerequisites: Windows 10/11 x64, Microsoft Edge WebView2 Runtime, Go 1.26+, and Node.js 22+. Report anything missing before installing it.
2. Download the latest installer (`dev0-vX.Y.Z-windows-amd64-installer.exe`) and `SHA256SUMS.txt` from https://github.com/dev0hq/dev0/releases/latest (or install via `scoop bucket add dev0 https://github.com/dev0hq/scoop-bucket; scoop install dev0/dev0`). Verify the SHA-256 hash matches with `Get-FileHash`, and tell me before running the installer.
3. Detect any existing local stacks (C:\laragon, D:\laragon, C:\xampp, D:\xampp, Scoop/Chocolatey PHP, MySQL, Postgres, Redis, Nginx) and note any ports already listening (80, 443, 3306, 5432, 6379, 8025).
4. Run `dev0.exe --cli doctor` and `dev0.exe --cli sites` (without elevating) and print a short summary of what works, what is missing, and any port conflicts.
5. Launch `dev0.exe` non-elevated. Do NOT run `--sync-hosts` automatically, do NOT ask for passwords or API tokens in chat, and tell me the exact one-click actions left for me in the UI.
```

</details>

## First 5 Minutes

1. **Launch `dev0`** — default config is created automatically under `%AppData%\dev0\config.json` (bound to `127.0.0.1`, TLD `.test`, safe mode **ON**, theme set to **system**).
2. **Run Doctor** — click **Doctor** in the titlebar (or press `Ctrl+K` -> `Run dev0 doctor diagnostics`) to verify runtimes, ports, and paths.
3. **Start your stack** — open **Services**. Existing installs are detected automatically; missing runtimes can be downloaded as SHA-256 verified portable archives.
4. **Point to your projects** — open **Settings** and confirm your project root (defaults to `%UserProfile%\www`). Projects appear automatically under **Sites** as `<folder>.test`.
5. **Sync hosts & TLS (when needed)** — use **Sync hosts** in **Sites** for one-shot UAC elevation (`--sync-hosts`) and **Trust CA** to add the local `.test` Root CA to your current user's certificate store.

### Keyboard Shortcuts

| Shortcut | Action |
| --- | --- |
| `Ctrl+K` | Open command palette (`keybindings.palette`) |
| ``Ctrl+` `` | Toggle bottom system log drawer (`keybindings.logs`) |
| `Ctrl+R` | Refresh active view (`keybindings.refresh`) |

## Migrating from Laragon or XAMPP

You do not need to reinstall PHP, MySQL, or Apache to try `dev0`. Use the external stack importer in **Settings** (`internal/importer`) to scan standard paths (`C:\laragon`, `D:\laragon`, `C:\xampp`, `D:\xampp`, or any custom directory you select), merge discovered `www`/`htdocs` project roots into `config.json`, and optionally install `services.d/apache.json`.

## Safe Mode & Guardrails

Safe Mode is **enabled by default** (`safeModeDefault: true`) to prevent accidental damage against shared or staging instances:

- **SQL (`internal/db/guard.go`):** Safe Mode blocks `DROP`, `TRUNCATE`, `ALTER`, write `PRAGMA`, and `EXPLAIN ANALYZE`. Marking a connection **Read-only** additionally blocks writes such as `UPDATE` and `DELETE`.
- **Redis (`internal/redisx/`):** Safe Mode blocks `FLUSHDB`, `FLUSHALL`, `CONFIG`, `SHUTDOWN`, `DEBUG`, `SLAVEOF`, `REPLICAOF`, `EVAL`, `EVALSHA`, and `SCRIPT` (use `SCAN` instead of `KEYS`). Read-only connections enforce a strict allowlist.
- **Secrets (`internal/store/secrets.go`):** API tokens, SSH passwords, and DB credentials are kept in Windows Credential Manager rather than `config.json` or SQLite.

## CLI & Helper Flags

`dev0.exe` exposes `--cli` commands returning a unified v6 JSON envelope (`{ ok, version: 6, command, data, error }`; `--legacy-json` was removed in `v9.0.0`) without starting the GUI or single-instance lock:

```powershell
dev0.exe --cli doctor                     # Run stack diagnostics
dev0.exe --cli protocol-floor             # Report active CLI/IPC/Plugin/Schema floor versions (v6)
dev0.exe --cli schema-validate            # Validate config/workspace JSON against v10 floor
dev0.exe --cli plugin-verify-sig          # Verify plugin registry Ed25519/Cosign signature
dev0.exe --cli daemon stop                # Gracefully stop the running dev0d daemon
dev0.exe --cli db plan-check              # CI exit-code gate for SQL EXPLAIN plan drift
dev0.exe --cli mail                       # Inspect local Mailpit / SMTP fallback messages
dev0.exe --cli analytics                  # Run read-only local Parquet/CSV/NDJSON SQL analytics
dev0.exe --cli schema export              # Export v10/v9/v3 JSON schemas
dev0.exe --cli top --table                # Live services, watchers, RAM/CPU & dev0d status
dev0.exe --cli config validate            # Read-only config.json v7/v8/v9->v10 validation (<v7 rejected)
dev0.exe --cli worktree up myapp feat-x --clone-db # Provision <branch>.<site>.test + cloned non-prod DB
dev0.exe --cli worktree list myapp        # List active ephemeral branch worktree stacks
dev0.exe --cli worktree down myapp feat-x # Tear down worktree stack, route, and cloned DB
dev0.exe --cli remote list                # List saved remote SSH devboxes
dev0.exe --cli remote status staging-eu   # Verify SHA-256 trust & query remote services
dev0.exe --cli workspace status .         # Inspect .dev0.json v10, trust, and .dev0.lock v2 drift
dev0.exe --cli workspace up .             # Start declared services & watchers (trust required)
dev0.exe --cli workspace down .           # Stop active workspace watchers
dev0.exe --cli workspace switch .         # Bring up workspace and persist as active
dev0.exe --cli workspace lock .           # Generate deterministic .dev0.lock
dev0.exe --cli plugins verify             # Verify Tier B plugin SHA-256 & approvals
dev0.exe --cli up                         # Start all auto-start local services
dev0.exe --cli down                       # Stop all running services and watchers
dev0.exe --cli diag                       # Write a secret-redacted diagnostic .zip bundle
dev0.exe --mcp --allow                    # Opt-in MCP bridge (unified Streamable HTTP /mcp)
```

Privileged one-shot helper flag (invoked via UAC when triggered from the GUI; paths are validated strictly inside `%AppData%\dev0\`):

- `dev0.exe --sync-hosts <payload.json>` — updates the managed Windows `hosts` block (loopback addresses only, `<= 1 MiB` payload).

Local Root CA trust (**Trust CA** in **Sites**) runs non-elevated via `certutil.exe -user -addstore Root` so the `.test`-constrained CA always installs into the active user's Root store.

## Per-Project Config (`.dev0.json`)

Check an optional `.dev0.json` v11 manifest into any project root (see [docs/guide/workspaces.md](docs/guide/workspaces.md); published schema: [`docs/public/schemas/dev0.v11.schema.json`](docs/public/schemas/dev0.v11.schema.json)):

```json
{
  "schemaVersion": 11,
  "name": "My App",
  "domain": "myapp.test",
  "runtime": "php",
  "editor": "vscode",
  "docRoot": "public",
  "runtimes": { "php": "8.3", "node": "22", "composer": "2" },
  "services": ["nginx", "php", "mysql", "redis"],
  "database": { "engine": "mysql", "name": "myapp_local" },
  "routes": [{ "path": "/api", "proxyPass": "http://127.0.0.1:8000" }],
  "watchers": [{ "name": "vite", "command": "npm run dev", "autoStart": true }],
  "tasks": [{ "name": "test", "command": "php artisan test" }],
  "logFiles": ["storage/logs/laravel.log"],
  "env": { "APP_ENV": "local" },
  "hooks": { "afterStart": "echo started" }
}
```

Executable `watchers`, `tasks`, and `hooks` require fail-closed trust approval pinned by manifest SHA-256 (`trusted_workspaces`). Full field details live in [docs/configuration.md](docs/configuration.md) and [docs/guide/workspaces.md](docs/guide/workspaces.md).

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

Use an existing ID (`nginx`, `php`, `mysql`, `postgres`, `redis`, `mailpit`) to override a built-in manifest. Optional fields include `detectGlobs`, `env`, `downloadUrl`, `downloadSha256`, and `version`. Manifests are capped at `512 KiB` (`200` files max), and protected environment keys (`PATH`, `COMSPEC`, `PATHEXT`, `SYSTEMROOT`, `WINDIR`, `APPDATA`, `USERPROFILE`, `HOME`, `PHPRC`, `PHP_INI_SCAN_DIR`) are rejected.

## Desktop Shell & Config Reference

- **Tray & popover:** Live status dot, quick start/stop actions, and a tray-anchored popover (`autoStartTray`, `minimizeToTray`, `startMinimized`).
- **Windows integration:** Optional launch at startup (`launchAtStartup`), native Windows Toast notifications (`notificationsEnabled`), system-wide hotkey (`globalHotkey`), drag-and-drop file targets, single-instance handoff with encrypted IPC, and optional Windows 11 Mica backdrop (`translucentBackdrop`).
- **Multi-window & updates:** Independent pop-out windows (`/?window=module`) for all **9 modules** (**Services**, **Sites**, **Logs**, **SSH**, **Databases**, **Redis**, **HTTP**, **Reviews**, **Terminal**) plus **Mailpit**, with per-window chrome controls, isolated PTY sessions, and window-scoped file drop/context-menu events. Open them from the titlebar pop-out button, right-clicking a rail icon, per-connection/host/tab pop-out buttons, or `Ctrl+K` (`Pop out ... window`). Also includes a built-in Wails v3 updater (`autoCheckUpdates`) with optional free **Ed25519ph** manifest signature verification (`DEV0_UPDATER_PUBKEY`, fail-closed).
- **Profiles & hooks:** Switchable stack presets, encrypted/secret-free profile export/import, and per-lifecycle shell hooks.

See [docs/configuration.md](docs/configuration.md) for the full `config.json` key table.

## Data Layout

All user data lives in `%AppData%\dev0\`:

| Path | Contents |
| --- | --- |
| `config.json` | Global workbench config (`schemaVersion: 10` sectioned layout; auto-migrates v7/v8/v9 losslessly, rejects `< v7`) |
| `config.v{7,8,9}.*.bak.json` | Automatic timestamped backup (`0600`) created during v7/v8/v9 → v10 config migration |
| `dev0.db` | Local SQLite store (`sites`, `ssh_hosts`, `db_connections`, `redis_connections`, `snippets`, `git_accounts`, `query_history`, `saved_queries`, `db_backup_schedules`, `worktree_stacks`, `http_realtime_templates`, `log_filter_presets`, `trusted_workspaces`, `trusted_remotes`, `remote_devboxes`, `plugin_approvals`, `mcp_audit_log`, `kv_state`, `schema_migrations`, `module_migrations`) |
| `services.d/` | Custom or overridden `ServiceManifest` JSON files |
| `packs.d/` | Tier A declarative JSON extension packs (zero executable code) |
| `plugins.d/` | Tier B out-of-process stdio JSON-RPC plugins (`plugin.json` + SHA-256 verified binary) |
| `runtimes/` | Downloaded portable runtime binaries |
| `logs/` | Managed daemon logs |
| `backups/` | Database backups |
| `certs/` | Local CA and `.test` TLS certificates |

## Upgrading & FAQ

- **Does upgrading wipe my sites, config, or databases?** No. All user state lives under `%AppData%\dev0\` and secrets stay in Windows Credential Manager, separate from the executable or installer directory.
- **Can I keep using my existing Laragon / XAMPP binaries?** Yes. `dev0` detects existing installs automatically and can run side-by-side without replacing them (just avoid binding two web/DB servers to the same port).
- **How do I update?** Use the built-in updater check (or **Settings** → `autoCheckUpdates`), download the latest release from GitHub Releases, or run `scoop update dev0`.

## Troubleshooting

- **Port `80`, `443`, or `3306` already in use:** Open **Services** to inspect which PID owns the port, stop the conflicting process, or assign a free port.
- **Blank window or missing WebView2 on Windows 10:** Install the Microsoft Edge WebView2 Evergreen Runtime and relaunch `dev0.exe`.
- **SmartScreen warning:** Releases are currently unsigned. Verify the SHA-256 hash against `SHA256SUMS.txt`, then click **More info** -> **Run anyway**.
- **HTTPS warning on `.test` sites:** Trigger **Trust CA** from **Sites** and approve the Windows Root certificate confirmation dialog (constrained to `.test`).
- **Reset / full uninstall:** Stop all services, quit `dev0` from the tray, uninstall the app (or delete the portable `.exe`), delete `%AppData%\dev0\`, and remove saved `dev0` entries in Windows Credential Manager.

## Privacy & Network Activity

`dev0` collects **no telemetry, analytics, usage metrics, or automatic crash reports**, and requires no account or cloud sync. The WebView CSP enforces `connect-src 'self'`, so the UI cannot contact external hosts directly.

Outbound connections happen only for actions you explicitly enable or trigger:

- **Update checks** — anonymous GitHub Releases checks when you click check or enable `autoCheckUpdates` (default: `false`).
- **Downloads & scaffolding** — official runtime archives (`downloader`) or WordPress archives (`scaffold`) when you install/scaffold them.
- **Developer integrations** — GitHub, GitLab, Bitbucket, Gitea, Forgejo, and Azure DevOps APIs in **Reviews**, SSH/SFTP/remote DBs, share tunnels (`cloudflared` / `ngrok` / `zrok` / `localtunnel`), and URLs you send in **HTTP & Webhooks**.

## Scope & Known Limitations

- **Windows 10/11 (`x64` and `arm64`)** is the primary supported desktop platform. **macOS (`arm64` / `amd64`) & Linux (`amd64`)** ship `.tar.gz` release artifacts with POSIX controlling PTY (`github.com/creack/pty`, pure Go / zero CGO), cross-OS CA checks in Doctor, and `ci.yml` cross-platform `vet` + headless `server` builds.
- Release binaries are currently not Authenticode-signed (SmartScreen prompt until code signing is enabled; fail-closed **Ed25519ph** manifest signing secures Windows in-app updates via `DEV0_UPDATER_PUBKEY`).
- No Docker/WSL container orchestration is included.

## Tech Stack

- **Backend:** Go `1.26`, Wails `v3.1.0` (desktop RPC, `HandleStream` for `pty:local` / `pty:ssh` / `logs:live` / `redis:pubsub`, tray, notifications, updater), `UserExistsError/conpty`, `modernc.org/sqlite`, `pgx/v5`, `go-sql-driver/mysql`, `go-redis/v9`, `pkg/sftp`, `golang.org/x/crypto`, `zalando/go-keyring`
- **Frontend:** Svelte `5`, TypeScript `5.6`, Vite `8`, `bits-ui`, CodeMirror 6 (`@codemirror/*`), `@xterm/xterm`, `@xterm/addon-fit`, CSS custom property tokens (`frontend/src/styles/tokens.css`)

## Documentation

- [Documentation Site (GitHub Pages)](https://dev0hq.github.io/dev0/) — Guides, module walkthrough, CLI reference, benchmarks, and troubleshooting
- [docs/configuration.md](docs/configuration.md) — `config.json` v11, `.dev0.json` v11, `.dev0.bundle`, `.dev0.lock` v2, and `services.d/*.json` (`service.v3`) schemas
- [docs/guide/database.md](docs/guide/database.md) — HeidiSQL-style Database Workbench (FK lookup, visual `EXPLAIN`, multi-engine Plan Drift & `--cli db plan-check`, streaming Parquet/NDJSON analytics, pure-Go CDC, repo SQL, zero-plaintext `DEV0ENC2` streaming backups, MariaDB/MSSQL, streaming Data Diff v2)
- [docs/migration/v11-to-v12.md](docs/migration/v11-to-v12.md) — Upgrading from `v11.x` to `v12.0.0` (schema v11, IPC v11, Plugin v10, `mcpcore` consolidation, Waves 1–4 highlights, rollback drill)
- [docs/migration/v10-to-v11.md](docs/migration/v10-to-v11.md) — Upgrading from `v10.x` to `v11.0.0` (schema v10, IPC v10, Plugin v9, CLI v6, proxy `h2c`/Unix-socket FastCGI, rollback drill)
- [docs/migration/v9-to-v10.md](docs/migration/v9-to-v10.md) — Upgrading from `v9.x` to `v10.0.0` (schema v9, IPC v9, Plugin v8, CLI v5, unified Streamable HTTP, rollback drill)
- [docs/migration/v8-to-v9.md](docs/migration/v8-to-v9.md) — Upgrading from `v8.x` to `v9.0.0` (schema v8, IPC v8, Plugin v7, CLI v4, Devbox v5, `DEV0ENC2`-only writes, rollback drill)
- [docs/migration/v7-to-v8.md](docs/migration/v7-to-v8.md) — Upgrading from `v7.x` to `v8.0.0` (schema v7, IPC v7, Plugin v6 streaming, retired v3/`LockfileVersionV1`/v5 shims, rollback drill)
- [docs/migration/v6-to-v7.md](docs/migration/v6-to-v7.md) — Upgrading from `v6.x` to `v7.0.0` (schema v6, IPC v6, Plugin v5, retired v2 shims, rollback drill)
- [docs/migration/v5-to-v6.md](docs/migration/v5-to-v6.md) — Upgrading from `v4.x`/`v5.x` to `v6.0.0` (auto-migration, IPC v5, Plugin v4, `.dev0.bundle`, rollback)
- [docs/migration/v4-to-v5.md](docs/migration/v4-to-v5.md) — Upgrading from `v4.x` to `v5.0.0` (zero-loss upgrade, new CLI/MCP tools, rollback)
- [docs/migration/v3-to-v4.md](docs/migration/v3-to-v4.md) — Upgrading from `v3.x` to `v4.0.0` (breaking changes, auto-migration, `--in-process` fallback, rollback drill)
- [docs/migration/v2-to-v3.md](docs/migration/v2-to-v3.md) — Upgrading from `v2.5.x` to `v3.0.0`
- [docs/guide/daemon.md](docs/guide/daemon.md) — Default per-user `dev0d` daemon (IPC v11, `ownDataPlane`/`ownMCP` default on, `WindowSyncHub` v3, `DBPoolBroker` v3, Named Pipe / Unix socket)
- [docs/guide/remotes.md](docs/guide/remotes.md) — Remote SSH Devboxes (`Devbox` v5, `systemd`/`supervisord`/`docker-compose`/`pm2`, SHA-256 trust pinning)
- [docs/guide/native-proxy.md](docs/guide/native-proxy.md) — Pure-Go reverse proxy & PHP FastCGI engine (`"native"` default on fresh installs, `h2c` & Unix-socket FastCGI)
- [docs/architecture.md](docs/architecture.md) — Module host, DAG boundaries, `<= 800`/`<= 450` LOC ceilings (target `<= 700`/`<= 400`), and **84 fuzz targets**
- [CONTRIBUTING.md](CONTRIBUTING.md) — Setup, hooks, extension points, CI parity, and PR workflow
- [DESIGN.md](DESIGN.md) — Quiet Graphite Workbench v4 locked tokens, 64px frame, and UI rules
- [RELEASING.md](RELEASING.md) — Tag-driven cross-OS releases, CycloneDX SBOM, SLSA provenance, and rollback notes
- [packaging/README.md](packaging/README.md) — Scoop, WinGet, and Homebrew Cask templates (bundling `dev0` + `dev0d`)
- [SECURITY.md](SECURITY.md) — Private vulnerability reporting and security boundaries
- [CHANGELOG.md](CHANGELOG.md) — Notable changes by release
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) — Community standards
- [AGENTS.md](AGENTS.md) — Codebase map and guardrails for AI coding agents

## License

[MIT](LICENSE) — © 2026 Bikash Shrestha.
