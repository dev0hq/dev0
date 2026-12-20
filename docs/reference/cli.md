# CLI, Helper Flags & Data Layout

`dev0.exe` provides JSON-output `--cli` commands that run without opening the GUI or acquiring the single-instance lock.

## `--cli` Commands

```powershell
dev0.exe --cli doctor   # Run stack diagnostics and print JSON findings
dev0.exe --cli sites    # List discovered local sites as JSON
dev0.exe --cli vhosts   # Regenerate Nginx vhost configs and reload
```

Run `dev0.exe --cli` with no subcommand to print the list of registered commands discovered via `ModuleHost`.

| Command | Module | Output |
| --- | --- | --- |
| `services` | `services` (`mod_services.go`) | `services [list\|start\|stop\|restart] [id]` — inspect or control local daemons |
| `sites` | `sites` (`mod_sites.go`) | JSON array of discovered `.test` sites |
| `vhosts` | `sites` (`mod_sites.go`) | JSON sync result (`sitesCount`, `validated`, `reloaded`) |
| `logs` | `logs` (`mod_logs.go`) | `logs [source] [limit]` — query recent log entries |
| `ssh` | `ssh` (`mod_ssh.go`) | List saved SSH hosts |
| `db` | `database` (`mod_db.go`) | List configured database connections |
| `backups` | `database` (`mod_db.go`) | `backups [list\|prune] [keep]` — manage DB backups |
| `redis` | `redis` (`mod_redis.go`) | List configured Redis connections |
| `http` | `http` (`mod_http.go`) | Show webhook catcher status |
| `doctor` | `settings` (`mod_settings.go`) | JSON stack diagnostics (runtimes, ports, paths) |
| `profiles` | `settings` (`mod_settings.go`) | `profiles export` — export secret-free profile JSON |
| `up` | core (`cli_v19.go`) | Start all auto-start local services |
| `down` | core (`cli_v19.go`) | Stop all running services and watchers |
| `status` | core (`cli_v19.go`) | Compact JSON status of services, PHP pools, watchers, and sites |
| `run` | core (`cli_v19.go`) | `run <site> <task>` — execute a discovered project task inside the site directory |
| `diag` | core (`cli_v19.go`) | `diag [outPath]` — emit a secret-redacted `.zip` diagnostics bundle |

## Opt-In MCP Bridge (`--mcp`)

`dev0.exe --mcp` starts a pure-stdlib JSON-RPC 2.0 MCP server over stdio exposing 7 strictly read-only, Safe-Mode-enforced tools (`doctor`, `services_status`, `sites_list`, `logs_tail`, `db_query`, `redis_cmd`, `mailpit_list`). It is disabled by default — enable `"mcpEnabled": true` in **Settings → Safety** or pass `dev0.exe --mcp --allow`. See [Local MCP Bridge](../guide/mcp.md).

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
| `config.json` | Global workbench config (theme, density, `wwwRoots`, TLD, loopback `bindAddress`, modules, keybindings, hooks, profiles, tray/update flags) |
| `dev0.db` | Local SQLite store (`sites`, `ssh_hosts`, `db_connections`, `snippets`, `git_accounts`, `query_history`, `kv_state`, `schema_migrations`, `module_migrations`) |
| `services.d/` | Custom or overridden `ServiceManifest` JSON files |
| `runtimes/` | Downloaded portable runtime binaries (SHA-256 verified) |
| `logs/` | Managed daemon logs |
| `backups/` | Scheduled and manual database backups |
| `certs/` | Local CA and `.test` leaf TLS certificates |

## Build Tags

| Command | Mode | Notes |
| --- | --- | --- |
| `go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .` | Desktop app | Production build, no console window |
| `go build -tags server -o build/bin/dev0-server.exe .` | Headless server | Binds `127.0.0.1:18080` with **no authentication** — keep loopback-only |
| `go build -tags mcp -o build/bin/dev0-mcp.exe .` | Local AI/UI test server | Dev/testing only (`WAILS_MCP_HOST`, default `127.0.0.1`); never use for release builds |

## Release Helper (`scripts/sign-update`)

Pure-stdlib Go helper used by `.github/workflows/release.yml` to generate and verify Wails v3.1.0 `ed25519ph` updater manifests (`manifest.json`) for portable Windows `amd64` and `arm64` executables (reading `DEV0_UPDATER_PRIVKEY` and `DEV0_UPDATER_PUBKEY` from environment variables).
