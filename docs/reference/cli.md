# CLI, Helper Flags & Data Layout

`dev0.exe` provides headless `--cli` commands that run without opening the GUI or acquiring the single-instance lock.

## Unified v6 JSON Envelope

Every `--cli` command emits a uniform indented JSON envelope on stdout with `CLIVersionV6: 6` (`--legacy-json` retired in `v9.0.0`; interactive TTY commands such as `attach` and `top --watch` omit raw JSON envelopes unless `--json` is passed):

```json
{
  "ok": true,
  "version": 6,
  "command": "doctor",
  "data": {}
}
```

On failure, `ok` is `false`, `error` contains the message, stdout remains valid JSON, and the process exits with code `1`. (`--legacy-json` was removed in `v9.0.0`.)

## `--cli` Commands

```powershell
dev0.exe --cli doctor [--fail-on-err|--strict]        # Run stack, dev0d, proxy, plugin, floor & remote diagnostics
dev0.exe --cli protocol-floor                         # Report active CLI/IPC/Plugin/Schema floor versions (v6)
dev0.exe --cli schema-validate                        # Validate config/workspace JSON against v11 floor
dev0.exe --cli plugin-verify-sig                      # Verify plugin registry Ed25519/Cosign signature
dev0.exe --cli daemon stop                            # Gracefully stop running dev0d daemon
dev0.exe --cli db plan-check                          # CI exit-code gate for SQL EXPLAIN plan drift
dev0.exe --cli mail                                   # Inspect Mailpit / zero-binary SMTP fallback messages
dev0.exe --cli analytics                              # Run read-only local Parquet/CSV/NDJSON SQL analytics
dev0.exe --cli schema export                          # Export v11/v10/v3 JSON schemas
dev0.exe --cli top --table                            # Snapshot of services, watchers, RAM/CPU & dev0d
dev0.exe --cli top --watch                            # Interactive ANSI TUI (1s tick, s/r/l/q controls)
dev0.exe --cli attach <session>                       # Attach terminal to a live dev0d detachable PTY session
dev0.exe --cli config validate                        # Read-only validation (v8/v9/v10->v11 needsMigrate, <v8 rejected)
dev0.exe --cli worktree up <site> <branch> [--clone-db] # Provision isolated <branch>.<site>.test worktree stack
dev0.exe --cli worktree list [site]                   # List active ephemeral branch worktree stacks
dev0.exe --cli worktree down <site> <branch>          # Tear down worktree stack, route, and cloned non-prod DB
dev0.exe --cli http run <collection> --env <env>      # Run a saved HTTP collection sequentially with assertions
dev0.exe --cli remote list                            # List saved remote SSH devboxes
dev0.exe --cli remote status staging-eu               # Verify SHA-256 trust & query remote services
dev0.exe --cli remote tunnels up staging-eu           # Start declared loopback tunnels (--confirm-prod for prod)
dev0.exe --cli db databases <connId>                  # List databases/catalogs on a saved connection
dev0.exe --cli db objects <connId> [database]         # List tables, views, triggers, routines & events
dev0.exe --cli db schema <connId> <table> [database]  # Inspect full table DDL schema (columns/indexes/FKs)
dev0.exe --cli db processes <connId>                  # List active server sessions/queries
dev0.exe --cli db query <connId> <sql> [--format json|csv|table] # Execute query headlessly
dev0.exe --cli db diff <srcId> <tgtId> <table>        # Row-level data diff between two connections
dev0.exe --cli workspace status .                     # Inspect .dev0.json v11, trust, and .dev0.lock v2 drift
dev0.exe --cli workspace up .                         # Start declared services, pools, watchers & tunnels
dev0.exe --cli workspace down .                       # Stop active workspace watchers
dev0.exe --cli workspace switch .                     # Switch active workspace (tearing down prior watchers)
dev0.exe --cli vault seal .                           # Encrypt workspace secrets into .dev0.vault
dev0.exe --cli vault unseal .                         # Decrypt .dev0.vault directly into OS keyring
dev0.exe --cli reviews list                           # List open PRs/MRs across configured accounts
dev0.exe --cli plugins verify                         # Verify Tier B plugin SHA-256 & approvals
```

Run `dev0.exe --cli` with no subcommand to list all registered commands discovered via `ModuleHost`.

| Command | Module | Output / Usage |
| --- | --- | --- |
| `services` | `services` (`mod_services.go`) | `services [list\|start\|stop\|restart\|start-all\|stop-all\|pools\|jobs] [id]` — inspect or control local daemons, PHP pools, and scheduled jobs |
| `sites` | `sites` (`mod_sites.go`) | Array of discovered `.test` sites |
| `worktree` | `sites` (`mod_sites_worktree.go`) | `worktree <up\|list\|down> <site> [branch] [--clone-db]` — manage ephemeral `<branch>.<site>.test` stacks, leaf TLS, `.env` rewrite, and isolated non-prod DB clones |
| `vhosts` | `sites` (`mod_sites.go`) | Sync result (`sitesCount`, `validated`, `reloaded`) |
| `logs` | `logs` (`mod_logs.go`) | `logs [source] [limit]` — query session log index (`QueryLogsV2`, supports `since:15m` and structured predicates) |
| `ssh` | `ssh` (`mod_ssh.go`) | List saved SSH hosts |
| `db` | `database` (`mod_db.go`, `mod_db_objects.go`, `mod_db_admin.go`, `mod_db_v6.go`) | `db [list\|databases <connId>\|objects <connId> [database]\|schema <connId> <table> [database]\|processes <connId>\|query <connId> <sql> [--format json\|csv\|table]\|diff <srcId> <tgtId> <table>]` — inspect connections, catalogs, objects, full table schema, processes, run queries, and diff table data |
| `backups` | `database` (`mod_db.go`) | `backups [list\|prune] [keep]` — manage DB backups |
| `redis` | `redis` (`mod_redis.go`) | List configured Redis connections (`redis_connections`) |
| `http` | `http` (`mod_http.go`) | `http [webhooks\|run <collection> --env <env>]` — inspect webhook catcher or execute an HTTP collection |
| `reviews` | `reviews` (`mod_reviews.go`) | `reviews <list\|checks\|diff>` — inspect PR/MR inbox, CI checks, and unified diffs |
| `doctor` | `settings` (`mod_settings.go`) | Stack diagnostics (runtimes, ports, CA trust, `dev0d`, native proxy, plugin & remote drift) |
| `profiles` | `settings` (`mod_settings.go`) | `profiles export` — export secret-free profile JSON |
| `vault` | `settings` (`mod_settings.go`) | `vault <seal\|unseal> [dir]` — encrypt or import `.dev0.vault` secrets without plaintext on disk |
| `workspace` | `workspaces` (`mod_workspaces.go`, `mod_workspaces_overlay.go`) | `workspace <status\|doctor\|lock\|migrate\|trust-status\|up\|down\|switch> [dir]` — declarative `.dev0.json` v10, overlays, per-workspace `activeOverlay`, `.dev0.lock` v2 (`LockfileVersionV1` retired) & `.dev0.bundle` workflows |
| `remote` | `remotes` (`mod_remotes.go`) | `remote <list\|trust\|revoke\|status\|service\|tunnels [up\|down]> [...]` — manage canonical `Devbox` v5 specs (trust hash includes `env`), SHA-256 trust pinning, `systemd`/`supervisord`/`docker-compose`/`pm2` control, and loopback tunnels |
| `plugins` | `plugins` (`mod_plugins.go`) | `plugins <list\|packs\|verify\|start\|stop\|approve --sha256\|revoke\|uninstall> [id]` — manage packs & Tier B plugins (Protocol v9, `v6` retired) *(requires `plugins` module enabled)* |
| `daemon` | core (`cli_*.go`) | `daemon <status\|proxy\|tunnels\|jobs\|mcp\|pools\|windows\|pty\|reload\|stop>` — inspect, reload, or stop `dev0d` |
| `mail` | `services` (`mod_services_mailpit.go`) | `mail [...]` — inspect Mailpit / zero-binary SMTP fallback inbox headlessly |
| `analytics` | `database` (`mod_db_analytics.go`) | `analytics [...]` — run read-only streaming SQL queries over local Parquet/CSV/NDJSON files |
| `schema` | core (`cli_*.go`) | `schema export` — export canonical `config.v11`, `dev0.v11`, `plugin.v10`, and `service.v3` JSON schemas |
| `config` | core (`cli_v19.go`) | `config <path\|validate>` — print resolved paths or validate `config.json` v11 read-only |
| `attach` | core (`cli_attach.go`) | `attach <session>` — attach to a running `dev0d` detachable PTY session |
| `up` / `down` | core (`cli_v19.go`) | Start all auto-start services or stop all running services and watchers |
| `status` | core (`cli_v19.go`) | Compact status of services, PHP pools, watchers, proxy, and sites |
| `top` | core (`cli_top.go`) | `top [--table\|--watch]` — live snapshot or interactive ANSI TUI of services, watchers, RAM/CPU, and `dev0d` |
| `run` | core (`cli_v19.go`) | `run <site> <task>` — execute a discovered project task inside the site directory |
| `diag` | core (`cli_v19.go`) | `diag [outPath]` — emit a secret-redacted `.zip` diagnostics bundle |

## Headless Daemon (`dev0d`) & `--in-process` Fallback

In `v12.0.0`, `dev0d` (`cmd/dev0d`) is the default per-user runtime host speaking **IPC Protocol v11** (negotiating back to v10 via `MinProtocolVersion = 10`; legacy **v9 retired**) over a Windows Named Pipe or `0600` Unix socket (zero TCP listener):

```powershell
dev0d.exe -version              # Print "dev0d <version> (ipc v11)" and exit
dev0d.exe -print-endpoint       # Print resolved per-user IPC endpoint and exit
dev0d.exe -socket <endpoint>    # Override per-user IPC endpoint (validated)
dev0.exe --in-process           # Emergency fallback: run GUI in-process without dev0d
```

See [Headless Daemon (`dev0d`)](../guide/daemon.md) and [Upgrading v11 → v12](../migration/v11-to-v12.md).

## Opt-In MCP Bridge (`--mcp`)

`dev0.exe --mcp` starts a pure-stdlib JSON-RPC 2.0 MCP server over stdio exposing read-only tools (incl. `db_list_databases`, `db_list_objects`, `db_table_schema`, `topology_get`, `db_explain`, `db_diff_schema`, `git_worktree_list`, `remote_services_status`, `proxy_recent_requests`), opt-in mutating tools (`service_restart`, `workspace_up`, `db_write_query`, `redis_write_cmd`, `worktree_provision`, `worktree_teardown`, `http_run_collection`, plus federated `plugin:<id>:<tool>` — blocked in default `read-only` mode), 6 resources (`dev0://sites`, `dev0://services`, `dev0://logs/recent`, `dev0://topology`, `dev0://workspace/active`, redacted `dev0://site/{domain}/env`), and 5 prompts (`diagnose_site`, `inspect_slow_query`, `diagnose_502`, `review_pr_locally`, `analyze_slow_sql`). It is disabled by default — enable in **Settings → AI & MCP Hub** or pass `dev0.exe --mcp --allow`. See [Local MCP Bridge](../guide/mcp.md).

## Privileged One-Shot Helper Flags

The GUI never runs elevated. When triggered from the UI, these flags execute in an isolated process launched via UAC:

| Flag | Purpose | Guardrails |
| --- | --- | --- |
| `--sync-hosts <payload.json>` | Updates the managed Windows `hosts` block | Regular non-symlink file inside `%AppData%\dev0\`, `<= 1 MiB`, loopback bind addresses only (`127.0.0.1` / `::1`) |

::: warning Do not run manually unless debugging
The UI triggers `--sync-hosts` automatically when you click **Sync hosts** in **Sites**. **Trust CA** runs non-elevated via `certutil.exe -user -addstore Root` so the `.test`-constrained CA installs into the active user's Root store.
:::

## Data Layout (`%AppData%\dev0\`)

All user state stays under `%AppData%\dev0\`, separate from the executable or installer directory.

| Path | Contents |
| --- | --- |
| `config.json` | Global workbench config (`schemaVersion: 11`, sectioned layout with `daemon.own*` (`ownDataPlane`/`ownMCP` default `true`), `worktrees`, `mcp.policy`, `windowSync` & `activeOverlay`) |
| `config.v{8,9,10}.*.bak.json` | Automatic timestamped backup (`0600`) created when migrating from v8/v9/v10 (`< v8` rejected) |
| `dev0.db` | Local SQLite store (`sites`, `ssh_hosts`, `db_connections`, `redis_connections`, `snippets`, `git_accounts`, `query_history`, `saved_queries`, `db_backup_schedules`, `worktree_stacks`, `http_realtime_templates`, `log_filter_presets`, `trusted_workspaces`, `trusted_remotes`, `remote_devboxes`, `plugin_approvals`, `mcp_audit_log`, `reviews_inbox_cache`, `kv_state`, `schema_migrations`, `module_migrations`) |
| `dev0.v3.*.bak.db` | Pre-migration SQLite snapshot created before v4 breaking table migrations |
| `services.d/` | Custom or overridden `ServiceManifest` v3 JSON files (`/schemas/service.v3.schema.json`) |
| `packs.d/` | Tier A declarative JSON extension packs (zero executable code) |
| `plugins.d/` | Tier B out-of-process stdio JSON-RPC v10 plugins (`plugin.json` + SHA-256 verified binary; v9/v8 fallback, v7 retired) |
| `runtimes/` | Downloaded portable runtime binaries (SHA-256 verified) |
| `logs/` | Managed daemon logs |
| `backups/` | Scheduled and manual database backups |
| `certs/` | Local CA and `.test` leaf TLS certificates (auto-renewed within 30 days of expiry) |

## Build Tags

| Command | Mode | Notes |
| --- | --- | --- |
| `go build -trimpath -tags production -ldflags "-H windowsgui -s -w" -o build/bin/dev0.exe .` | Desktop app | Production build, no console window |
| `go build -trimpath -ldflags "-s -w" -o build/bin/dev0d.exe ./cmd/dev0d` | Per-user daemon | Default runtime host (`IPC v11`) |
| `go build -tags server -o build/bin/dev0-server.exe .` | Headless server | Binds `127.0.0.1:18080` with **no authentication** — keep loopback-only |
| `go build -tags mcp -o build/bin/dev0-mcp.exe .` | Local AI/UI test server | Dev/testing only (`WAILS_MCP_HOST`, default `127.0.0.1`); never use for release builds |
| `GOOS=linux go vet -tags purego ./internal/...` | Cross-OS check | Non-Windows compilation/vet verification |
