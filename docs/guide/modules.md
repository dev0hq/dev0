# Modules Overview

`dev0` ships with 10 built-in modules registered through `ModuleHost`, plus the **Doctor** diagnostics modal and **Mailpit** inbox viewer. You can toggle visible modules using `enabledModules` in [`config.json`](/configuration).

## 1. Services

Manage Nginx, PHP-CGI/FPM, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, and any custom `services.d/*.json` daemon.

![dev0 Services view in dark theme](../assets/services-dark.png)

- Runs daemons inside Windows Job Objects so child processes terminate cleanly on exit.
- Displays port conflicts with owning PIDs.
- Supports TCP (`tcp:<port>`) and HTTP (`http:<url>`) health probes.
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

## 5. Databases

Explore MySQL, PostgreSQL, and SQLite databases directly or tunneled over SSH.

![dev0 Databases view in dark theme](../assets/database-dark.png)

- Row/ER editing, SQL dumps, imports, scheduled backups, and schema diff.
- **Safe Mode** is enabled by default and blocks destructive DDL (`DROP`, `TRUNCATE`, `ALTER`, write `PRAGMA`, `EXPLAIN ANALYZE`).
- Marking a connection **Read-only** additionally blocks writes (`UPDATE`, `DELETE`, etc.).

## 6. Redis

Cursor-based `SCAN` namespace browser, key/TTL editor, and safe-mode console.

- Uses `SCAN` instead of blocking `KEYS`.
- Safe Mode blocks `FLUSHDB`, `FLUSHALL`, `CONFIG`, `SHUTDOWN`, `DEBUG`, `SLAVEOF`, `REPLICAOF`, `EVAL`, `EVALSHA`, and `SCRIPT`.

## 7. HTTP & Webhooks

Local API request tester combined with a webhook catcher and replayer.

![dev0 HTTP and Webhooks view in dark theme](../assets/http-dark.png)

- Send requests against local services without switching to an external REST client.
- Capture incoming webhooks, inspect headers/payloads, and replay requests to any local `.test` route.

## 8. Reviews

Read-only GitHub Pull Request and GitLab Merge Request inbox.

- Personal Access Tokens are read exclusively from Windows Credential Manager.
- Zero write mutations against remote repositories.

## 9. Terminal

Local Windows ConPTY tabs rooted at any project directory, streamed over `pty:local`. Supports popping out into an independent window.

## 10. Settings, Doctor & Mailpit

- **Settings:** Configure `theme` (`system` / `dark` / `light`), `accentOverride`, `density` (`compact` / `comfortable`), `fontSize`, `wwwRoots`, `tld`, `bindAddress`, `backupSchedule`, profiles, custom editors, hooks, tray behavior, global hotkey, and updater preferences.
- **Doctor:** Titlebar modal (or `dev0.exe --cli doctor`) checking runtimes, ports, and paths.
- **Mailpit:** Local inbox viewer accessible from the status/titlebar whenever Mailpit is running.
