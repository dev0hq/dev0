# Architecture Overview

`dev0` pairs a native Go backend (`github.com/dev0hq/dev0`) with a Svelte 5 + TypeScript frontend over Wails `v3.1.0`. The GUI process never runs elevated.

```mermaid
flowchart TD
    Main["main.go (bootstrap, --cli v3, --mcp, --sync-hosts)"]
    Daemon["cmd/dev0d (headless per-user daemon, IPC v3)"]
    Shell["internal/app (App, ShellAPI, RuntimeAPI, ModuleHost, EventBus, capability interfaces)"]
    Mods["Backend Modules (services, sites, logs, ssh, db, redis, http, reviews, terminal, settings, workspaces, plugins, remotes)"]
    Core["Core & Foundation (config v3, store, registry, fsutil, winproc)"]
    Sub["Subsystems (daemon, remote, proxy, services, vhosts, workspace, plugins, db, redisx, ssh, httpclient, githost, share, pty, ...)"]
    FE["frontend/src (App.svelte shell + auto-discovered modules/* + decomposed views/*)"]
    Bind["frontend/bindings (wails3 generated TS RPC) + HandleStream"]

    Main --> Shell
    Daemon --> Sub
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
   - Enforced by `TestArchInternalImportBoundaries` in [`internal/app/arch_test.go`](../internal/app/arch_test.go).
2. **Modular file size cap:**
   - `TestArchMaxGoFileLOC` ensures no new non-test Go source file exceeds `1,000 LOC`.
3. **Least-privilege separation:**
   - `--sync-hosts` executes as an isolated one-shot process launched via UAC only when requested (`main.go`, `internal/vhosts/elevate_windows.go`). Local CA trust runs non-elevated per-user via `certutil -user`.
4. **OS isolation & POSIX Beta:**
   - Platform-specific code lives in `*_windows.go` / `*_other.go` pairs (enforced by `TestArchWindowsOtherPairs`).
   - macOS/Linux compile cleanly under `GOOS=linux go vet -tags purego ./internal/...` (**POSIX Beta** — Windows 10/11 remains the primary supported desktop platform).
5. **Module discovery:**
   - Backend modules register once in `builtinModules()` ([`internal/app/modules.go`](../internal/app/modules.go)).
   - Frontend modules under `frontend/src/modules/<id>/index.ts` are auto-discovered via `import.meta.glob` in `frontend/src/lib/moduleLoader.ts`.
6. **Streaming & RPC:**
   - Typed RPC uses Wails v3 generated bindings under `frontend/bindings/`.
   - High-throughput live feeds use `HandleStream`: `pty:local`, `pty:ssh`, `logs:live`, `redis:pubsub`, `http:ws`, and `http:sse`.
7. **Build modes:**
   - Default desktop app (`-tags production -ldflags "-H windowsgui"`).
   - Headless HTTP/WebSocket server (`-tags server`, defaults to `127.0.0.1:18080`, no auth).
   - Local test automation MCP server (`-tags mcp`, dev/testing only).

See [AGENTS.md](../AGENTS.md) for the complete directory map.

## What Changed in `v3.0.0`

- **Headless per-user daemon (`cmd/dev0d`, `internal/daemon`):** optional background process speaking IPC Protocol v3 (4-byte length-prefixed JSON, `1 MiB` frame cap, `DisallowUnknownFields`) over a Windows Named Pipe with protected current-user SDDL DACL or a `0600` Unix domain socket inside a `0700` dir — zero TCP listener. Supports `ping`, `version`, `status`, and bounded non-blocking `subscribe` event fan-out. See [Headless Daemon (`dev0d`)](./guide/daemon.md).
- **Remote SSH Devboxes (`internal/remote`, `internal/app/mod_remotes.go`, `frontend/src/modules/remotes/`):** `RemotesModule` (`RemotesAPI`, `--cli remote`) stores metadata-only `remote_devboxes` rows, enforces fail-closed SHA-256 `trusted_remotes` pinning, `systemd --user` / `supervisord` control with `confirmProd` guard, bounded redacted logs (`2000` lines / `256 KiB`), and loopback-only tunnel validation. See [Remote SSH Devboxes](./guide/remotes.md).
- **Native Go Proxy & FastCGI (`internal/proxy`):** opt-in 4th selectable engine (`"native"` alongside `nginx`/`caddy`/`apache`; default stays `"nginx"`) featuring strict loopback binding, `atomic.Pointer` zero-downtime `RouteTable` hot-swap, dynamic SNI TLS 1.2+ with HTTP/2 ALPN (`SNIStore`, bounded LRU cache), WebSocket/SSE passthrough, pure-Go FastCGI v1 client with document-root confinement, and optional `256 KiB` traffic capture tap. See [Native Go Proxy & FastCGI](./guide/native-proxy.md).
- **Schema v3 & CLI v3 (`internal/config/{schema_v3,workspace_v3}.go`, `internal/app/cli_v2.go`, `internal/app/cli_top.go`):** `config.json` `schemaVersion: 3` (`daemon`, `remotes`, `proxy`) with lossless v2 auto-migration and `config.v2.*.bak.json` backup; `.dev0.json` v3 (`remote`, `proxy`); dropped v1 config/manifest readers and `--legacy-json`; `CLIVersion: 3`; added `--cli top [--table]`.
- **12 Fuzz Targets:** `FuzzMCPFrame`, `FuzzServiceManifestValidate`, `FuzzVaultEnvelope`, `FuzzDaemonIPCFrame`, `FuzzValidateQuery`, `FuzzImportParsers`, `FuzzLogParsers`, `FuzzPluginJSONRPC`, `FuzzProxyRouter`, `FuzzFastCGIRecord`, `FuzzDNSHandleQuery`, and `FuzzWorkspaceManifest`.

## What Changed in `v2.0.0` (Waves 1–4)

### Wave 1 — Config v2, CLI v2, Lazy Editor & Backend Splits

- **`config.json` `schemaVersion: 2` (`internal/config/schema_v2.go`):** sectioned canonical layout with lossless v1 auto-migration, timestamped `config.v1.*.bak.json` (`0600`) backup, and read-only `ValidateFile`.
- **`--cli` v2 JSON envelope (`internal/app/cli_v2.go`):** uniform `{ ok, version: 2, command, data, error }` contract with `--legacy-json` escape hatch and read-only `config path` / `config validate`.
- **Backend monolith splits:** decomposed `internal/db/driver.go` into `driver.go`, `sqlite.go`, `mysql.go`, `postgres.go`, `schema.go`, `query.go`; decomposed `internal/services/manager.go` into `manager.go`, `env.go`, `status.go`, `supervisor.go`, `lifecycle.go` (every file `<= 500 LOC`).
- **Lazy CodeMirror & shim retirement:** extracted `codeEditorEngine.ts` with dynamic `@codemirror/lang-sql` and `@codemirror/lang-json` imports (`UiCodeEditor.svelte` `153 LOC`, zero static CodeMirror imports); retired `frontend/src/lib/backend.ts` and `frontend/src/lib/modules.ts`.

### Wave 2 — `EventBus`, Capability Interfaces & Frontend Decomposition

- **Typed in-process `EventBus` (`internal/app/event_bus.go`):** copy-on-write, lock-free dispatch (`Subscribe[T]`, `Publish[T]`) with topic isolation.
- **Capability interfaces (`internal/app/module.go`):** narrow `ConfigStore`, `SiteReader`, `ServiceController`, `DBResolver`, and `RuntimeProvider` interfaces satisfied by `*app.Deps`, plus optional `Deps.Bus *EventBus`.
- **End-to-end v1 → v2 migration test (`internal/app/migration_v2_test.go`)** and `TestArchMaxGoFileLOC`.
- **Full Svelte decomposition:** decomposed `DatabaseView`, `ReviewsView`, `RedisView`, `HttpView`, `SettingsView`, `SitesView`, `LogsView`, `SshView`, `TerminalView`, and `App.svelte` into cohesive sub-components (`<= 550 LOC` each) under `views/<area>/` and `components/shell/`.
- **Vendor chunking (`frontend/vite.config.ts`):** split `bits-ui` / `@floating-ui` / `runed` into `vendor-bits-ui`, cutting eager `index-*.js` from `796.7 KB` → `74.6 kB` (`24.9 kB` gzip).

### Wave 3 — Workspaces, Plugins & MCP v2

- **Declarative Workspaces (`internal/workspace`, `internal/config/workspace_v2.go`, `internal/app/mod_workspaces.go`):** `.dev0.json` v2 manifest, `.dev0.lock` drift detection, fail-closed `trusted_workspaces` SHA-256 approval, public JSON Schemas under `docs/public/schemas/`, and `workspace` CLI subcommands.
- **Packs & Plugins (`internal/plugins`, `internal/app/mod_plugins.go`):** Tier A declarative `packs.d/*.json` (zero executable code) and Tier B out-of-process stdio JSON-RPC `plugins.d/<id>/` with SHA-256 verification, capability allowlist, `plugin_approvals` opt-in (`DefaultEnabled: false`), and redacted stderr logging. MongoDB stays out-of-core as an optional preset/plugin.
- **MCP v2 (`internal/app/mcp_v2.go`):** `resources` (`dev0://sites`, `dev0://services`, `dev0://logs/recent`), `prompts` (`diagnose_site`, `inspect_slow_query`), fail-closed `MCPPolicy` (`read-only` default vs `interactive-write`), and loopback-only Streamable HTTP handler with ephemeral constant-time Bearer auth.

### Wave 4 — DB, Redis & Fuzzing Hardening

- **Databases (`internal/db/ddl.go`, `internal/app/mod_db_v2.go`):** SQLite `saved_queries` migration v2 (`ListSavedQueries`, `SaveQuery`, `DeleteSavedQuery`) and `GetDBTableDDL` inspector.
- **Redis (`internal/redisx/stats.go`, `internal/app/mod_redis_v2.go`):** bounded `SCAN` + `MEMORY USAGE` sampler (`RedisMemoryStats`) and read-only `SLOWLOG` viewer (`RedisSlowlog`, capped at `128`).
- **Fuzz targets:** added fuzz coverage across `mcp_fuzz_test.go`, `workspace/fuzz_test.go`, `plugins/fuzz_test.go`, and `httpclient/import_fuzz_test.go` alongside v1.9's SQL, DNS, log parser, and service manifest fuzzers.

## Earlier Additions Through `v1.9.0`

- **Services, Telemetry & Scheduling:** `internal/winproc/telemetry_{windows,other}.go`, `internal/services/php_pools.go`, `internal/services/scheduler.go`, and `internal/presetsinspect/`.
- **HTTP & Real-Time Streams:** `internal/httpclient/{realtime,graphql,import,rules}.go` and `internal/app/streams_http.go` (`http:ws`, `http:sse`).
- **SSH, Sites & CLI/MCP:** `internal/ssh/{sftp_edit,keygen}.go`, `internal/vhosts/tasks.go`, `internal/app/cli_v19.go`, and `internal/app/mcp_server.go`.
- **Runtimes, Vhosts & Tunnels:** `internal/nodemgr/`, `internal/phpmgr/dlls.go`, `internal/vhosts/{dns,caddy,apache}.go`, `internal/share/` (`cloudflared`, `ngrok`, `zrok`, `localtunnel`), `internal/githost/` (`ReviewWriter` across 6 forges), and `internal/app/updater.go` (`ed25519ph`).
