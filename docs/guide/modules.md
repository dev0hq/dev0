# Modules Overview

`dev0` ships with **13 backend modules** (`services`, `sites`, `logs`, `ssh`, `database`, `redis`, `http`, `reviews`, `terminal`, `settings`, `workspaces`, `remotes`, and opt-in `plugins`) registered through `ModuleHost` — `16` Wails RPC services / `532` methods / `265` models in `v6.0.0` — plus the **Doctor** diagnostics modal, **Global Search v2** (`Ctrl+K`), **Multi-Window Sync**, and **Mailpit** inbox viewer. Toggle visible modules using `enabledModules` in [`config.json`](/configuration).

## 1. Services & Stack Topology

Manage Nginx, PHP-CGI/FPM, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, and any custom `services.d/*.json` daemon (`ServiceManifest` v2), plus the pure-Go **native** reverse proxy (default on fresh installs).

![dev0 Services view in dark theme](../assets/services-dark.png)

- Runs daemons inside Windows Job Objects so child processes terminate cleanly on exit.
- **Stack Topology (`v6.0.0`):** layered SVG dependency graph (`Sites → Proxy → PHP Pools/Services → DB/Redis/Tunnels`) via `GetStackTopology` / `StackTopologyPane.svelte`.
- Displays port conflicts with owning PIDs and supports TCP (`tcp:<port>`) and HTTP (`http:<url>`) health probes.
- Shows a rail badge when a port conflicts or Mailpit has unread messages.

## 2. Sites

Auto-discovers local projects under `wwwRoots` and maps them to `<folder>.<tld>` (default `.test`).

![dev0 Sites view in dark theme](../assets/sites-dark.png)

- Git branch and dirty badges powered by hardened local Git inspection.
- Per-site PHP version switching, `.env` editor, and `.dev0.json` manifest editing.
- Background process watchers (for example `npm run dev` or `php artisan queue:work`).
- Local TLS certificate generation (per-user CA trust via `certutil -user`), one-shot UAC `--sync-hosts`, and share tunnels via `cloudflared` or `ngrok`.

## 3. Logs

Unified live tail across managed daemon logs and app events, backed by the `logs:live` stream.

- Level filtering, regex search, JSON pretty-printing, and stack-trace folding.
- Available both as a full view and as a collapsible bottom drawer (``Ctrl+` ``).

## 4. SSH & SFTP

Multi-tab SSH client with bastion host support, TOFU `known_hosts` verification, SFTP file browsing, local port-forward tunnels, and reusable deploy snippets.

- Passwords and passphrases live in Windows Credential Manager.
- Interactive terminals stream over `pty:ssh`.

## 5. Databases (`v6.0.0` HeidiSQL Workbench)

Explore **MySQL / MariaDB**, **PostgreSQL**, **Microsoft SQL Server (MSSQL)**, and **SQLite** databases directly or tunneled over SSH (`internal/db/`, `frontend/src/views/database/`).

![dev0 Databases view in dark theme](../assets/database-dark.png)

- **HeidiSQL-style split:** Connections & Server → Databases tree on the left; 8-tab right workspace (`Database | Table | Data | Query | ER | Diff | Backups | Server`) with collapsible SQL Activity Log.
- **Folder grouping, inline SSH & pre-save test:** Nested `/`-delimited folders (`Folder | Env | Flat`), inline **SSH Tunnel** tab with TOFU approval, and draft connection testing (`testDBConnectionDraft`).
- **Database Pro (`v6.0.0`):** MariaDB (`3306`) & MSSQL (`1433`) drivers, row-level **Data Diff & Sync**, **AES-256-GCM `.sql.gz.enc` backups**, **`Ctrl+P` Quick Jump** (`SearchDBCatalog`), and grid selection stats.
- **Safe Mode** is enabled by default and blocks destructive DDL; marking a connection **Read-only** blocks writes, and **Production** targets enforce `confirmProd`.

## 6. Redis (`v6.0.0` Redis v2)

Cursor-based `SCAN` namespace browser, key/TTL editor, and safe-mode console backed by dedicated `redis_connections` (`standalone`, `sentinel`, `cluster`, opt-in RESP3).

- **Redis v2 (`v6.0.0`):** Folder grouping, pre-save draft connection testing (`RedisTestConnectionDraft`), **Lua script & Pipeline batch runner**, `:` prefix memory tree (`RedisAnalyzePrefixMemory`), and bounded live **`MONITOR`** streaming (`confirmProd` required on prod, 200-line client cap, 5-min auto-stop).
- Uses `SCAN` instead of blocking `KEYS`; Safe Mode blocks `FLUSHDB`, `FLUSHALL`, `CONFIG`, `SHUTDOWN`, `DEBUG`, `SLAVEOF`, `REPLICAOF`, `EVAL`, `EVALSHA`, and `SCRIPT`.

## 7. HTTP & Webhooks (`v6.0.0` HTTP Studio v2)

Local API request tester, GraphQL/WS/SSE realtime client, opt-in loopback traffic inspector, and webhook catcher/replayer.

![dev0 HTTP and Webhooks view in dark theme](../assets/http-dark.png)

- **HTTP Studio v2 (`v6.0.0`):** **OpenAPI 3 / Postman v2.1** import & OpenAPI 3.0.3 export, declarative variable **extractors** (`jsonpath`/`header`/`regex`), pinned baseline **response diffing**, and 1-click **GraphQL schema introspection**.
- Collection Runner (`dev0.exe --cli http run`), OS keyring `SecretRef` auth secrets, and live `.test` webhook replay.

## 8. Reviews

Read-only GitHub Pull Request and GitLab Merge Request inbox.

- Personal Access Tokens are read exclusively from Windows Credential Manager.
- Zero write mutations against remote repositories.

## 9. Terminal

Local Windows ConPTY tabs rooted at any project directory, streamed over `pty:local`. Supports popping out into an independent window.

## 10. Workspaces, Remotes & Plugins

- **Workspaces (`.dev0.json` v5):** Declarative runtimes, services, routes, watchers, tasks, `overlays` (`local`/`staging`/`prod-tunneled` with `confirmProd` + Safe Mode auto-arming), path-free `.dev0.lock` v2, `.dev0.vault` encrypted secrets, and SHA-256 verified zero-secret **`.dev0.bundle`** team bundles. See [Declarative Workspaces](/guide/workspaces).
- **Remotes (`Devbox` v4):** Canonical `SSHHostID`-linked remote SSH devboxes with `systemd`/`supervisord`/`docker-compose`/`pm2` control, bounded redacted log streaming, and loopback-only tunnel matrices. See [Remote SSH Devboxes](/guide/remotes).
- **Plugins (opt-in, Protocol v4):** Tier A declarative `packs.d/` JSON packs and Tier B out-of-process stdio JSON-RPC plugins (`v4`/`v3`/`v2` negotiation, `ui:tab`, `formatter:sql`, `formatter:redis`, `mcp:tool`). See [Packs & Plugins](/guide/plugins).

## 11. Settings, Global Search v2, Multi-Window Sync, Doctor & Mailpit

- **Settings:** Configure `theme` (`system` / `dark` / `light`), `accentOverride`, `density` (`compact` / `comfortable`), `fontSize`, `wwwRoots`, `tld`, `bindAddress`, `proxy`, `daemon`, `windowSync`, `mcp`, backups, profiles, custom editors, hooks, tray behavior, global hotkey, and updater preferences.
- **Global Search v2 (`Ctrl+K`):** Server-backed `GlobalSearchV2` across sites, services, DB objects, Redis connections, HTTP collections, workspaces, and commands.
- **Multi-Window Sync (`v6.0.0`):** Pop out modules into independent windows synchronized via `dev0d` IPC v5 `WindowSyncHub` (`ListOpenWindows`, `BroadcastWindowSync`).
- **Doctor & Mailpit:** Titlebar diagnostics modal (or `dev0.exe --cli doctor`) and local unread Mailpit inbox viewer.
