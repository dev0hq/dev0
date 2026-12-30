# Modules Overview

`dev0` ships with **13 backend modules** (`services`, `sites`, `logs`, `ssh`, `database`, `redis`, `http`, `reviews`, `terminal`, `settings`, `workspaces`, `remotes`, and opt-in `plugins`) registered through `ModuleHost` — plus the **Doctor** diagnostics modal, **Global Search v2** (`Ctrl+K`), unified **Request-to-Data Timeline v2** (HTTP ↔ SQL ↔ Redis ↔ Logs ↔ Mailpit + OTLP/Chrome-Trace export), **Streaming Parquet/NDJSON File SQL Analytics**, **Pure-Go Local CDC**, **gRPC v2** (`.proto` schema JSON mapping + live server-streaming), **Multi-Window Sync v3**, and **Mailpit** inbox viewer with built-in zero-binary loopback **SMTP fallback** (attachments, tags, HTML audit, offline MIME/SPF/DKIM diagnostics). Toggle visible modules using `enabledModules` in [`config.json`](/configuration).

## 1. Services & Stack Topology

Manage Nginx, PHP-CGI/FPM, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, and any custom `services.d/*.json` daemon (`ServiceManifest` v3), plus the pure-Go **native** reverse proxy (default on fresh installs).

![dev0 Services view in dark theme](../assets/services-dark.png)

- Runs daemons inside Windows Job Objects so child processes terminate cleanly on exit.
- **Stack Topology (`v7.0.0`):** layered SVG dependency graph (`Sites → Proxy → PHP Pools/Services → DB/Redis/Tunnels`) via `GetStackTopology` / `StackTopologyPane.svelte`, extended with **60s pure-SVG latency/error sparklines** (`GetStackTopologySparklines`) and **ephemeral worktree stack nodes**.
- Displays port conflicts with owning PIDs and supports TCP (`tcp:<port>`) and HTTP (`http:<url>`) health probes.
- Shows a rail badge when a port conflicts or Mailpit has unread messages.

## 2. Sites

Auto-discovers local projects under `wwwRoots` and maps them to `<folder>.<tld>` (default `.test`).

![dev0 Sites view in dark theme](../assets/sites-dark.png)

- Git branch and dirty badges powered by hardened local Git inspection.
- Per-site PHP version switching, `.env` editor, and `.dev0.json` manifest editing.
- Background process watchers (for example `npm run dev` or `php artisan queue:work`).
- **Ephemeral Branch Worktree Stacks (`v7.0.0`):** 1-click `<branch>.<site>.test` provisioning with leaf TLS, optional isolated non-prod DB clone (fail-closed refusal on `prod`), atomic `.env` rewrite (`0600` backup), worktree filter/badges, and `dev0.exe --cli worktree up|list|down`.

## 3. Logs

Unified live tail across managed daemon logs and app events, backed by the `logs:live` stream.

- Level filtering, regex search, JSON pretty-printing, stack-trace folding, and **saved structured log filter presets** (`v7.0.0`, `LogsPresetsBar.svelte` / `log_filter_presets`).
- Available both as a full view and as a collapsible bottom drawer (``Ctrl+` ``).

## 4. SSH & SFTP

Multi-tab SSH client with bastion host support, TOFU `known_hosts` verification, SFTP file browsing, local port-forward tunnels, and reusable deploy snippets.

- Passwords and passphrases live in Windows Credential Manager.
- Interactive terminals stream over `pty:ssh`.

## 5. Databases (HeidiSQL Workbench & DB Pro)

Explore **MySQL / MariaDB**, **PostgreSQL**, **Microsoft SQL Server (MSSQL)**, and **SQLite** databases directly or tunneled over SSH (`internal/db/`, `frontend/src/views/database/`).

![dev0 Databases view in dark theme](../assets/database-dark.png)

- **HeidiSQL-style split:** Connections & Server → Databases tree on the left; 8-tab right workspace (`Database | Table | Data | Query | ER | Diff | Backups | Server`) with collapsible SQL Activity Log.
- **Folder grouping, inline SSH & pre-save test:** Nested `/`-delimited folders (`Folder | Env | Flat`), inline **SSH Tunnel** tab with TOFU approval, and draft connection testing (`testDBConnectionDraft`).
- **Database Pro v1 + v2 (`v6.0.0` – `v7.0.0`):** MariaDB (`3306`) & MSSQL (`1433`) drivers, row-level **Data Diff & Sync**, **AES-256-GCM `.sql.gz.enc` backups**, **`Ctrl+P` Quick Jump**, grid selection stats, **inline FK lookup autocomplete & `Ctrl+Click` jump**, **visual multi-engine `EXPLAIN` viewer** (`confirmProd` on `ANALYZE`), **`.dev0/queries/*.sql` repo SQL**, **scheduled encrypted backups**, **parameterized query prompts**, **pinned result tabs**, and **`formatter:sql` plugin** action.
- **Safe Mode** is enabled by default and blocks destructive DDL; marking a connection **Read-only** blocks writes, and **Production** targets enforce `confirmProd`.

## 6. Redis (Redis Studio v3 & Plugin Formatters)

Cursor-based `SCAN` namespace browser, key/TTL editor, and safe-mode console backed by dedicated `redis_connections` (`standalone`, `sentinel`, `cluster`, opt-in RESP3).

- **Redis v2 (`v6.0.0` – `v7.0.0`):** Folder grouping, pre-save draft connection testing (`RedisTestConnectionDraft`), **Lua script & Pipeline batch runner**, `:` prefix memory tree (`RedisAnalyzePrefixMemory`), bounded live **`MONITOR`** streaming (`confirmProd` required on prod, 200-line client cap, 5-min auto-stop), and **`formatter:redis` plugin** action.
- Uses `SCAN` instead of blocking `KEYS`; Safe Mode blocks `FLUSHDB`, `FLUSHALL`, `CONFIG`, `SHUTDOWN`, `DEBUG`, `SLAVEOF`, `REPLICAOF`, `EVAL`, `EVALSHA`, and `SCRIPT`.

## 7. HTTP & Webhooks (HTTP Studio v4 & Request Trace)

Local API request tester, GraphQL/WS/SSE realtime client, opt-in loopback traffic inspector, webhook catcher/replayer, and local Request Trace correlation drawer.

![dev0 HTTP and Webhooks view in dark theme](../assets/http-dark.png)

- **HTTP Studio v2 + v3 (`v6.0.0` – `v7.0.0`):** **OpenAPI 3 / Postman v2.1 / Insomnia v4** import & export, declarative variable **extractors** (`jsonpath`/`header`/`regex`), pinned baseline **response diffing**, 1-click **GraphQL schema introspection**, **saved WS/SSE message templates**, **Proxy Tap replay**, **webhook forwarding to local `.test` routes**, and the lazy-loaded **`RequestTraceDrawer`** correlating HTTP windows with SQL, logs, and Mailpit messages.
- Collection Runner (`dev0.exe --cli http run`), OS keyring `SecretRef` auth secrets, and live `.test` webhook replay.

## 8. Reviews

Read-only GitHub Pull Request and GitLab Merge Request inbox, plus multi-forge support (Bitbucket, Gitea, Azure DevOps).

- Personal Access Tokens are read exclusively from Windows Credential Manager.
- Zero write mutations against remote repositories; **1-click Launch Worktree Stack & Teardown** (`v7.0.0`) spins up an isolated `<branch>.<site>.test` + optional non-prod cloned DB locally.

## 9. Terminal

Local Windows ConPTY tabs rooted at any project directory, streamed over `pty:local`. Supports popping out into an independent window.

## 10. Workspaces, Remotes & Plugins

- **Workspaces (`.dev0.json` v10):** Declarative runtimes, services, routes, watchers, tasks, `overlays` (`local`/`staging`/`prod-tunneled` with `confirmProd` + Safe Mode auto-arming), per-workspace `activeOverlay`, `queriesDir` (`.dev0/queries/*.sql`), `worktree` stack templates, path-free `.dev0.lock` v2, `.dev0.vault` encrypted secrets, and SHA-256 verified zero-secret **`.dev0.bundle`** team bundles. See [Declarative Workspaces](/guide/workspaces).
- **Remotes (`Devbox` v5):** Canonical `SSHHostID`-linked remote SSH devboxes with `systemd`/`supervisord`/`docker-compose`/`pm2` control, bounded redacted log streaming, and loopback-only tunnel matrices. See [Remote SSH Devboxes](/guide/remotes).
- **Plugins (opt-in, Protocol v9):** Tier A declarative `packs.d/` JSON packs and Tier B out-of-process stdio JSON-RPC plugins (`v9`/`v8`/`v7` negotiation, legacy `v6` retired, capability-scoped session tokens, Linux `PR_SET_NO_NEW_PRIVS`, mandatory Ed25519/Cosign or TOFU registries, macOS sandbox; live `ui:tab`, `formatter:sql`, `formatter:redis`, `mcp:tool`, `log:parser`, and `db:driver:stream` with cancel/credits). See [Packs & Plugins](/guide/plugins).

## 11. Settings, Global Search v2, Multi-Window Sync v3, Doctor & Mailpit

- **Settings:** Configure `theme` (`system` / `dark` / `light`), `accentOverride`, `density` (`compact` / `comfortable`), `fontSize`, `wwwRoots`, `tld`, `bindAddress`, `proxy`, `daemon` (`ownProxy`/`ownTunnels`/`ownScheduler`/`ownPTY`, `ownMCP` & `ownDataPlane` default `true`), `worktrees`, `windowSync`, `mcp` (incl. session-scoped non-prod approval rules & redacted audit export), backups, profiles, custom editors, hooks, tray behavior, global hotkey, and updater preferences.
- **Global Search v2 (`Ctrl+K`):** Server-backed `GlobalSearchV2` across sites, services, DB objects, Redis connections, HTTP collections, workspaces, and commands.
- **Multi-Window Sync v3 (`v10.0.0`+):** Pop out modules into independent windows synchronized via `dev0d` IPC v10 `WindowSyncHub` v3 (`window.state.{set,get,push}`, lease-heartbeat locks, active workspace/overlay, detached panes, and connection lock presence).
- **Doctor & Mailpit:** Titlebar diagnostics modal (or `dev0.exe --cli doctor`) and local unread Mailpit quick-jump inbox viewer in `ShellStatusBar`.
