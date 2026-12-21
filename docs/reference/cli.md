# CLI, Helper Flags & Data Layout

`dev0.exe` provides headless `--cli` commands that run without opening the GUI or acquiring the single-instance lock.

## Unified v3 JSON Envelope (`--legacy-json` Removed)

Starting in `v3.0.0`, every `--cli` command emits a uniform indented JSON envelope on stdout with `CLIVersion: 3` (`internal/app/cli_v2.go`):

```json
{
  "ok": true,
  "version": 3,
  "command": "doctor",
  "data": {}
}
```

On failure, `ok` is `false`, `error` contains the message, stdout remains valid JSON, and the process exits with code `1`.

::: danger Removed in `v3.0.0`
`--legacy-json` was **removed in `v3.0.0`**. Passing it anywhere after `--cli` fails closed with exit code `1`, writes `--legacy-json was removed in v3.0.0; use the JSON envelope output` to `stderr`, and outputs a `version: 3` JSON error envelope on `stdout`.
:::

## `--cli` Commands

```powershell
dev0.exe --cli doctor                     # Run stack diagnostics
dev0.exe --cli top --table                # Live snapshot of services, watchers, RAM/CPU & dev0d
dev0.exe --cli config validate            # Read-only validation (v2->v3 needsMigrate, v1 rejected)
dev0.exe --cli remote list                # List saved remote SSH devboxes
dev0.exe --cli remote status staging-eu   # Verify SHA-256 trust & query remote services
dev0.exe --cli workspace status .         # Inspect .dev0.json v3, trust, and .dev0.lock drift
dev0.exe --cli workspace up .             # Start declared services & watchers (trust required)
dev0.exe --cli workspace down .           # Stop active workspace watchers
dev0.exe --cli workspace switch .         # Bring up workspace and persist as active
dev0.exe --cli plugins verify             # Verify Tier B plugin SHA-256 & approvals
```

Run `dev0.exe --cli` with no subcommand to list all registered commands discovered via `ModuleHost`.

| Command | Module | Output / Usage |
| --- | --- | --- |
| `services` | `services` (`mod_services.go`) | `services [list\|start\|stop\|restart] [id]` — inspect or control local daemons |
| `sites` | `sites` (`mod_sites.go`) | Array of discovered `.test` sites |
| `vhosts` | `sites` (`mod_sites.go`) | Sync result (`sitesCount`, `validated`, `reloaded`) |
| `logs` | `logs` (`mod_logs.go`) | `logs [source] [limit]` — query recent log entries |
| `ssh` | `ssh` (`mod_ssh.go`) | List saved SSH hosts |
| `db` | `database` (`mod_db.go`) | List configured database connections |
| `backups` | `database` (`mod_db.go`) | `backups [list\|prune] [keep]` — manage DB backups |
| `redis` | `redis` (`mod_redis.go`) | List configured Redis connections |
| `http` | `http` (`mod_http.go`) | Show webhook catcher status |
| `doctor` | `settings` (`mod_settings.go`) | Stack diagnostics (runtimes, ports, paths) |
| `profiles` | `settings` (`mod_settings.go`) | `profiles export` — export secret-free profile JSON |
| `workspace` | `workspaces` (`mod_workspaces.go`) | `workspace <status\|doctor\|lock\|migrate\|trust-status\|up\|down\|switch> [dir]` — declarative `.dev0.json` v3 workflows and live orchestration |
| `remote` | `remotes` (`mod_remotes.go`) | `remote <list\|trust\|revoke\|status\|service\|tunnels> [...]` — manage remote SSH devboxes, SHA-256 trust pinning, `systemd`/`supervisord` control (`--confirm-prod` for prod), and loopback tunnel validation |
| `plugins` | `plugins` (`mod_plugins.go`) | `plugins <list\|packs\|verify [id]>` — inspect packs/plugins *(requires `plugins` module enabled)* |
| `config` | core (`cli_v19.go`) | `config <path\|validate>` — print resolved paths or validate `config.json` read-only (reports `valid`, `path`, `schemaVersion`, `needsMigrate`, `error`) |
| `up` | core (`cli_v19.go`) | Start all auto-start local services |
| `down` | core (`cli_v19.go`) | Stop all running services and watchers |
| `status` | core (`cli_v19.go`) | Compact status of services, PHP pools, watchers, and sites |
| `top` | core (`cli_v19.go`, `cli_top.go`) | `top [--table]` — live snapshot of services, watchers, RAM/CPU, goroutines, and `dev0d` daemon status (`--table` includes aligned text table in `data.table`) |
| `run` | core (`cli_v19.go`) | `run <site> <task>` — execute a discovered project task inside the site directory |
| `diag` | core (`cli_v19.go`) | `diag [outPath]` — emit a secret-redacted `.zip` diagnostics bundle |

See [Declarative Workspaces](../guide/workspaces.md), [Remote SSH Devboxes](../guide/remotes.md), [Headless Daemon (`dev0d`)](../guide/daemon.md), and [Packs & Plugins](../guide/plugins.md) for detailed behavior and guardrails.

## Headless Daemon (`dev0d`)

`dev0d` (`cmd/dev0d`) is an optional per-user daemon over Named Pipe (Windows) or `0600` Unix socket (macOS/Linux) with zero TCP listener:

```powershell
dev0d.exe -version              # Print "dev0d <version> (ipc v3)" and exit
dev0d.exe -print-endpoint       # Print resolved per-user IPC endpoint and exit
dev0d.exe -socket <endpoint>    # Override per-user IPC endpoint (validated)
```

See [Headless Daemon (`dev0d`)](../guide/daemon.md).

## Opt-In MCP Bridge (`--mcp`)

`dev0.exe --mcp` starts a pure-stdlib JSON-RPC 2.0 MCP server over stdio exposing 7 read-only, Safe-Mode-enforced tools, 3 resources (`dev0://sites`, `dev0://services`, `dev0://logs/recent`), and 2 prompts (`diagnose_site`, `inspect_slow_query`). It is disabled by default — set `"mcp": { "enabled": true }` in **Settings → Safety** or pass `dev0.exe --mcp --allow`. In-GUI management of the loopback-only Streamable HTTP Hub (`127.0.0.1:0`, ephemeral Bearer token, live `interactive-write` approval modal, redacted audit log) is available under **Settings → Safety → MCP Hub**. See [Local MCP Bridge](../guide/mcp.md).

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
| `config.json` | Global workbench config (`schemaVersion: 3`, sectioned layout) |
| `config.v2.*.bak.json` | Automatic timestamped backup (`0600`) created when migrating from v2 |
| `dev0.db` | Local SQLite store (`sites`, `ssh_hosts`, `db_connections`, `snippets`, `git_accounts`, `query_history`, `saved_queries`, `trusted_workspaces`, `trusted_remotes`, `remote_devboxes`, `plugin_approvals`, `kv_state`, `schema_migrations`, `module_migrations`) |
| `services.d/` | Custom or overridden `ServiceManifest` JSON files |
| `packs.d/` | Tier A declarative JSON extension packs (zero executable code) |
| `plugins.d/` | Tier B out-of-process stdio JSON-RPC plugins (`plugin.json` + SHA-256 verified binary) |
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
| `GOOS=linux go vet -tags purego ./internal/...` | POSIX Beta check | Non-Windows compilation/vet verification |

## Release Helper (`scripts/sign-update`)

Pure-stdlib Go helper used by `.github/workflows/release.yml` to generate and verify Wails v3.1.0 `ed25519ph` updater manifests (`manifest.json`) for portable executables (reading `DEV0_UPDATER_PRIVKEY` and `DEV0_UPDATER_PUBKEY` from environment variables).
