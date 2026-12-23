# Local MCP Bridge & Hub (`--mcp`)

`dev0` ships an **opt-in, strictly read-first** Model Context Protocol (MCP) server (protocol `2024-11-05`) implemented in pure stdlib (`internal/app/mcp_server.go`, `internal/app/mcp_v2.go`, `internal/app/mcp_db_v5.go`, `internal/app/mcp_hub.go`). It is **disabled by default** and enforces fail-closed policy, Safe Mode, `confirmProd`, and interactive write approval on every call.

## Enabling the Bridge

1. **In Settings:** Open **Settings → AI & MCP Hub** (inline section, no hidden modal) and enable the MCP bridge (`config.json` v5 `"mcp": { "enabled": true, "mode": "read-only", "port": 0 }`).
2. **Per-invocation stdio flag:** Pass `--allow` explicitly when launching:
   ```powershell
   dev0.exe --mcp --allow
   ```

When neither `mcp.enabled: true` nor `--allow` is set, `dev0.exe --mcp` prints setup instructions and exits with code `2`.

## Policy Model & Fail-Closed Headless Guard

- **`read-only` (default — `MCPModeReadOnly`):** Rejects every mutating tool call.
- **`interactive-write` (`MCPModeInteractiveWrite`):** Allows mutating tools **only** when a live GUI approver approves the global `<UiAlertDialog>` (`mcp:write-pending` EventBus event + OS notification) within `60s`.
- **Fail-closed headless guard:** If `interactive-write` receives a mutating call when **no GUI approver is connected**, it returns an explicit error immediately instead of waiting for timeout.
- Safe Mode and `confirmProd` guards remain active regardless of policy mode.

## Available Tools

All responses and audit entries are automatically scrubbed through `store.Redact`.

### Read-Only Tools (Always Available When Enabled)

| Tool | Parameters | Guardrails |
| --- | --- | --- |
| `doctor` | *(none)* | Read-only environment diagnostics |
| `services_status` | *(none)* | Managed services, watchers, and PHP pool status |
| `sites_list` | *(none)* | Discovered `.test` sites |
| `logs_tail` | `source?`, `level?`, `limit?` (max `200`) | Secret-redacted session log entries |
| `db_query` | `connId`, `sql`, `limit?` (max `200`) | Strictly read-only + Safe Mode (`ValidateQuery(sql, true, true)`) |
| `db_list_databases` | `connId` | Read-only list of databases/catalogs visible on a saved connection |
| `db_list_objects` | `connId`, `database?`, `schema?` | Read-only list of tables, views, triggers, routines & events (capped at **`500`** objects with `truncated` flag) |
| `db_table_schema` | `connId`, `table`, `database?` | Read-only full table structure: columns, indexes, foreign keys, `CREATE` SQL & triggers (triggers capped at **`200`**) |
| `redis_cmd` | `connId`, `command` | Strictly read-only allowlist (`ValidateCommand(cmd, true, true)`) |
| `mailpit_list` | *(none)* | Recent local Mailpit message summaries |

### Opt-In Mutating Tools (`interactive-write` + Live Approval Required)

| Tool | Guardrails |
| --- | --- |
| `service_restart` | Requires `interactive-write` + human approval |
| `workspace_up` | Requires `interactive-write` + `trusted_workspaces` SHA-256 + human approval |
| `db_write_query` | Requires `interactive-write` + Safe Mode + `confirmProd` + human approval |
| `redis_write_cmd` | Requires `interactive-write` + Safe Mode + `confirmProd` + human approval |

## MCP Resources & Prompts

- **Resources:** `dev0://sites`, `dev0://services`, `dev0://logs/recent` (all `application/json`, secret-redacted).
- **Prompts:** `diagnose_site` (`domain?`), `inspect_slow_query` (`connId`, `sql`).

## Loopback Streamable HTTP Hub & SQLite Audit Log

Open **Settings → AI & MCP Hub** to control the loopback-only Streamable HTTP server:

- **Loopback-only binding:** Binds strictly to `127.0.0.1:0` (ephemeral free port) or an optional pinned loopback port `127.0.0.1:<port>` (`mcp.port`), rejecting any non-loopback `RemoteAddr` with `403 Forbidden`.
- **Ephemeral Bearer token:** Generated with `crypto/rand` (32-byte hex), kept strictly in memory (never written to disk or logs), verified with `crypto/subtle.ConstantTimeCompare`, with one-click **Copy client JSON** for Claude, Cursor, and VS Code.
- **Persistent redacted SQLite audit log:** Every call is redacted via `store.Redact` before insertion into SQLite table `mcp_audit_log` (capped 1,000-row ring hydrated across restarts).
- **Zero polling:** Pending write approvals push instantly via `mcp:write-pending` on `EventBus`, raising a global Shell approval dialog from any tab.

## Example Client Configuration (stdio)

```json
{
  "mcpServers": {
    "dev0": {
      "command": "C:\\Tools\\dev0\\dev0.exe",
      "args": ["--mcp", "--allow"]
    }
  }
}
```
