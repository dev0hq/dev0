# Architecture Overview

`dev0` pairs a native Go backend (`github.com/dev0hq/dev0`) with a Svelte 5 + TypeScript frontend over Wails `v3.1.0`. The GUI process never runs elevated.

```mermaid
flowchart TD
    Main["main.go (bootstrap, --cli, --sync-hosts)"]
    Shell["internal/app (App, ShellAPI, RuntimeAPI, ModuleHost, tray, hotkeys, updater, streams)"]
    Mods["Backend Modules (mod_services, mod_sites, mod_logs, mod_ssh, mod_db, mod_redis, mod_http, mod_reviews, mod_terminal, mod_settings)"]
    Core["Core & Foundation (config, store, registry, fsutil, winproc)"]
    Sub["Subsystems (services, vhosts, gitlocal, db, redisx, ssh, httpclient, githost, share, pty, downloader, nodemgr, phpmgr, mailpit, doctor, ports, editors, importer, logs, scaffold)"]
    FE["frontend/src (App.svelte shell + auto-discovered modules/*)"]
    Bind["frontend/bindings (wails3 generated TS RPC) + HandleStream"]

    Main --> Shell
    Shell --> Mods
    Mods --> Sub
    Mods --> Core
    Sub --> Core
    FE --> Bind
    Bind --> Shell
    Bind --> Mods
```

## Key Boundaries

1. **Acyclic DAG (`depguard` in [`.golangci.yml`](../.golangci.yml)):**
   - Packages outside `internal/app/` and `main.go` must not import `internal/app`.
   - Foundation packages (`internal/fsutil`, `internal/registry`, `internal/winproc`) must not import other `internal/*` packages.
2. **Least-privilege separation:**
   - `--sync-hosts` executes as an isolated one-shot process launched via UAC only when requested (`main.go`, `internal/vhosts/elevate_windows.go`). Local CA trust runs non-elevated per-user via `certutil -user`.
3. **OS isolation:**
   - Platform-specific code lives in `*_windows.go` / `*_other.go` pairs so non-Windows compilation stays clean.
4. **Module discovery:**
   - Backend modules register once in `builtinModules()` ([`internal/app/modules.go`](../internal/app/modules.go)).
   - Frontend modules under `frontend/src/modules/<id>/index.ts` are auto-discovered via `import.meta.glob` in `frontend/src/lib/moduleLoader.ts`.
5. **Streaming & RPC:**
   - Typed RPC uses Wails v3 generated bindings under `frontend/bindings/`.
   - High-throughput bidirectional/live feeds use `HandleStream`: `pty:local`, `pty:ssh`, `logs:live`, and `redis:pubsub` ([`internal/app/streams.go`](../internal/app/streams.go)).
6. **Runtime, vhost & tunnel subsystems (`v1.3`–`v1.6`):**
   - `internal/nodemgr/` discovers Node.js installs (`nvm-windows`, `fnm`, `volta`, managed, `PATH`), reads `.nvmrc`/`.node-version`, and installs SHA-256 verified Composer PHARs.
   - `internal/phpmgr/dlls.go` parses `php -i` ABI metadata (`TS`/`NTS`, arch, compiler) and installs zip-slip/overflow-safe, ABI-checked `php_*.dll` extensions.
   - `internal/vhosts/` supports site `Aliases` (hosts + leaf TLS SANs), a non-elevated RFC 1035 UDP loopback DNS responder (`127.0.0.1:5353`), and selectable `nginx` / `caddy` / `apache` vhost generators.
   - `internal/share/` supports `cloudflared`, `ngrok`, `zrok`, and `localtunnel` with auth tokens loaded from `store.SecretStore` and passed strictly via environment variables (never CLI argv).
   - `internal/githost/` exposes `ReviewWriter` (`Approve`, `RequestChanges`, `PostComment`, `MergePR`, `GetCILogs`) with ETag cache eviction across `github`, `gitlab`, `bitbucket`, `gitea`, `forgejo`, and `azuredevops`.
   - `internal/app/updater.go` uses Wails v3 `endpoint.Provider` + `ed25519ph` `manifest.json` verification when signed (`scripts/sign-update`), failing closed on invalid keys.
6. **Build modes:**
   - Default desktop app (`-tags production -ldflags "-H windowsgui"`).
   - Headless HTTP/WebSocket server (`-tags server`, defaults to `127.0.0.1:18080`, no auth).
   - Local test automation MCP server (`-tags mcp`, dev/testing only).
7. **Headless `--cli` commands:**
   - Registered through `ModuleHost` (`CLIProvider`): `services`, `sites`, `vhosts`, `logs`, `ssh`, `db`, `backups`, `redis`, `http`, `doctor`, and `profiles`. See [CLI & Helper Flags](/reference/cli).

See [AGENTS.md](../AGENTS.md) for the complete directory map.

## Additions Through `v1.9.0`

- **Services, Telemetry & Scheduling:** `internal/winproc/telemetry_{windows,other}.go` (native Job Object CPU/RAM metrics, zero PowerShell), `internal/services/php_pools.go` (concurrent per-version PHP-CGI pools), `internal/services/scheduler.go` (Job Object supervised cron runner), and `internal/presetsinspect/` (pure-stdlib loopback-only MinIO/S3 SigV4 & Meilisearch inspectors).
- **HTTP & Real-Time Streams:** `internal/httpclient/{realtime,graphql,import,rules}.go` (WebSocket via `coder/websocket`, SSE, GraphQL introspection, OpenAPI 3.x / Postman v2.1 / cURL import, extractors/assertions, local-only webhook auto-forward) and Wails `HandleStream` endpoints `http:ws` / `http:sse` (`internal/app/streams_http.go`).
- **SSH, Sites & CLI/MCP:** `internal/ssh/{sftp_edit,keygen}.go` (atomic inline SFTP editor with mtime conflict check, exclusive `0600` Ed25519 keygen, bounded multi-host snippet runner), `internal/vhosts/tasks.go` (bounded project task discovery), and `internal/app/{cli_v19,mcp_server}.go` (`up`/`down`/`status`/`run`/`diag` + opt-in read-first stdio MCP bridge).
