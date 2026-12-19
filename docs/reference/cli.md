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
| `doctor` | `settings` (`mod_settings.go`) | JSON stack diagnostics (runtimes, ports, paths) |
| `sites` | `sites` (`mod_sites.go`) | JSON array of discovered `.test` sites |
| `vhosts` | `sites` (`mod_sites.go`) | JSON sync result (`sitesCount`, `validated`, `reloaded`) |

## Privileged One-Shot Helper Flags

The GUI never runs elevated. When triggered from the UI, these flags execute in an isolated process launched via UAC:

| Flag | Purpose | Guardrails |
| --- | --- | --- |
| `--sync-hosts <payload.json>` | Updates the managed Windows `hosts` block | Regular non-symlink file inside `%AppData%\dev0\`, `<= 1 MiB`, loopback bind addresses only (`127.0.0.1` / `::1`) |
| `--trust-ca <path>` | Installs the `.test`-constrained local Root CA into the current user's Root store | Path must resolve strictly to `%AppData%\dev0\certs\dev0-root-ca.crt` |

::: warning Do not run manually unless debugging
The UI triggers both helpers automatically when you click **Sync hosts** or **Trust CA** in **Sites**.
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
| `go build -tags server -o build/bin/dev0-server.exe .` | Headless server | Binds `127.0.0.1:8080` with **no authentication** — keep loopback-only |
| `go build -tags mcp -o build/bin/dev0-mcp.exe .` | Local AI/UI test server | Dev/testing only (`WAILS_MCP_HOST`, default `127.0.0.1`); never use for release builds |
