# Local MCP Bridge & Hub (`--mcp`)

`dev0` ships an **opt-in, strictly read-first** Model Context Protocol (MCP) server supporting **unified Streamable HTTP `2025-06-18`** (`Mcp-Session-Id`, `POST`/`GET`/`DELETE /mcp`, `Accept` quality-weight negotiation, `event: message` + SSE `id:` + bounded `Last-Event-ID` replay ring, `resources/subscribe`, `Origin`/`Host` loopback defense; legacy `/mcp/events` SSE retired in `v10.0.0`) alongside `2025-03-26` / `2024-11-05` compatibility, implemented in the unified Wails-free `internal/mcpcore/http_handler.go` shared between `cmd/dev0d/mcp_wiring.go` (`23/23` tools, `6/6` resources, `5/5` prompts) and `internal/app/mcp_*.go` (duplicate `mcp_daemon_v3.go` removed; duplicate `mcp_sse.go` and session/notification wrappers pruned in `v12.0.0` in favor of `mcpcore` types directly). In **`v12.0.0`**, `daemon.ownMCP` defaults to `true` on fresh installs, emitting live `notifications/tools/list_changed` and `notifications/resources/updated` while relaying mutating-call approvals to attached GUI windows via IPC and strictly failing closed with `ErrMCPNoGUIApprover` whenever no GUI approver is attached. The MCP listener itself remains **disabled by default** until `mcp.enabled: true`.

## Enabling the Bridge

1. **In Settings:** Open **Settings → AI & MCP Hub** (inline section, no hidden modal) and enable the MCP bridge (`config.json` v11 `"mcp": { "enabled": true, "mode": "read-only", "port": 0, "policy": { "allowNonProdSessionRules": true, "maxSessionRuleTtlMin": 60, "auditExportMaxRows": 1000 } }`).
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
| `topology_get` | *(none)* | Live stack topology graph with worktree nodes and 60s sparklines (`v7.0.0`) |
| `db_explain` | `connId`, `sql`, `database?`, `analyze?`, `confirmProd?` | Normalized query plan (`confirmProd` enforced when `analyze=true` on prod) (`v7.0.0`) |
| `db_diff_schema` | `sourceConnId`, `targetConnId` | Schema diff between two saved connections (`v7.0.0`) |
| `git_worktree_list` | `site?` | Persisted ephemeral worktree stacks and matching Git worktrees (`v7.0.0`) |
| `remote_services_status` | `remoteId?` | Saved devboxes or live services on a SHA-256 trusted remote (`v7.0.0`) |
| `proxy_recent_requests` | `limit?` (max `200`) | Recent secret-redacted captured proxy exchanges (`v7.0.0`) |

### Opt-In Mutating Tools (`interactive-write` + Live Approval Required)

| Tool | Guardrails |
| --- | --- |
| `service_restart` | Requires `interactive-write` + human approval |
| `workspace_up` | Requires `interactive-write` + `trusted_workspaces` SHA-256 + human approval |
| `db_write_query` | Requires `interactive-write` + Safe Mode + `confirmProd` + human approval |
| `redis_write_cmd` | Requires `interactive-write` + Safe Mode + `confirmProd` + human approval |
| `worktree_provision` | Requires `interactive-write` + prod DB clone guard + human approval (`v7.0.0`) |
| `worktree_teardown` | Requires `interactive-write` + prod DB guard + human approval (`v7.0.0`) |
| `http_run_collection` | Requires `interactive-write` + human approval (`v7.0.0`) |
| `plugin:<id>:<tool>` | Federated Plugin Protocol v7–v9 `mcp:tool` calls honoring `ReadOnly`, `interactive-write`, and SQLite audit ring |

## Scoped Non-Prod Session Policies & Audit Query/Export (`v7.0.0` – `v8.0.0`)

- **In-memory session rules (`SetMCPToolSessionRuleWithTTL`):** Allow-once (`once`) or TTL-bounded allow-for-session (`session`, default 30m / capped by `policy.maxSessionRuleTtlMin`) overrides apply strictly to **exact tool names** (no wildcards) on **non-production targets**. Production checks inspect `env`, `overlay`, referenced DB connections, worktree DBs, remote devboxes, and HTTP environments — never bypassing `confirmProd` or `ErrMCPNoGUIApprover`.
- **Audit query & export (`QueryMCPAuditLog`, `ExportMCPAuditLog`):** Filter/paginate or export the redacted `mcp_audit_log` ring (1,000-row cap) as JSON or CSV (with CSV formula-injection neutralization) directly from **Settings → AI & MCP Hub**.

## MCP Resources & Prompts

- **Resources:** `dev0://sites`, `dev0://services`, `dev0://logs/recent`, `dev0://topology`, `dev0://workspace/active`, and redacted `dev0://site/{domain}/env` (all `application/json`, secret-redacted).
- **Prompts:** `diagnose_site` (`domain?`), `inspect_slow_query` (`connId`, `sql`), `diagnose_502` (`domain?`), `review_pr_locally` (`site?`, `branch?`), and `analyze_slow_sql` (`connId`, `sql`).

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
