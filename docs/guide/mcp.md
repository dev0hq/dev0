# Local MCP Bridge (`--mcp`)

`dev0` ships an **opt-in, strictly read-first** Model Context Protocol (MCP) server (protocol `2024-11-05`) implemented in pure stdlib (`internal/app/mcp_server.go`, `internal/app/mcp_v2.go`). It is **disabled by default** and enforces fail-closed policy and Safe Mode checks on every call.

## Enabling the Bridge

Choose either option for the stdio transport (`dev0.exe --mcp`):

1. **In Settings:** Open **Settings → Safety → Logs & Local MCP Bridge** and toggle **Enable opt-in local read-first MCP bridge** (sets `"mcp": { "enabled": true }` in `config.json` v2).
2. **Per-invocation flag:** Pass `--allow` explicitly when launching:
   ```powershell
   dev0.exe --mcp --allow
   ```

When neither `mcp.enabled: true` nor `--allow` is set, `dev0.exe --mcp` prints setup instructions and exits with code `2`.

## Policy Model (`MCPPolicy`)

In v2, `ServeMCPWithPolicy` and `NewMCPLoopbackHandlerWithPolicy` enforce `MCPPolicy` fail-closed:

- **`read-only` (default — `MCPModeReadOnly`):** Rejects every mutating tool call. `ServeMCP` and `NewMCPLoopbackHandler` always default to `read-only`.
- **`interactive-write` (`MCPModeInteractiveWrite`):** Allows mutating tool calls **only** when a non-nil `ConfirmWrite(tool, args)` callback explicitly returns `true`. Any unknown mode, nil callback, or denied confirmation rejects the call.
- Safe Mode guards remain active on every `db_query` and `redis_cmd` invocation regardless of policy mode or connection flags.

## Available Tools

All responses are automatically redacted through `store.Redact`.

| Tool | Parameters | Guardrails |
| --- | --- | --- |
| `doctor` | *(none)* | Read-only environment diagnostics |
| `services_status` | *(none)* | Managed services, watchers, and PHP pool status |
| `sites_list` | *(none)* | Discovered `.test` sites |
| `logs_tail` | `source?`, `level?`, `limit?` (max `200`) | Secret-redacted ring buffer entries |
| `db_query` | `connId`, `sql`, `limit?` (max `200`) | Strictly read-only + Safe Mode (`ValidateQuery(sql, true, true)`) |
| `redis_cmd` | `connId`, `command` | Strictly read-only allowlist (`ValidateCommand(cmd, true, true)`) |
| `mailpit_list` | *(none)* | Recent local Mailpit message summaries |

## MCP Resources (`resources/list`, `resources/read`)

| URI | MIME Type | Contents |
| --- | --- | --- |
| `dev0://sites` | `application/json` | Discovered local `.test` sites (secret-redacted) |
| `dev0://services` | `application/json` | Live managed service, watcher, and PHP pool status (secret-redacted) |
| `dev0://logs/recent` | `application/json` | Last `100` secret-redacted log ring buffer entries |

## MCP Prompts (`prompts/list`, `prompts/get`)

| Prompt | Arguments | Purpose |
| --- | --- | --- |
| `diagnose_site` | `domain?` | Guided read-only diagnosis referencing `dev0://sites`, `dev0://services`, `dev0://logs/recent`, and `doctor` |
| `inspect_slow_query` | `connId` *(required)*, `sql` *(required)* | Guided read-only Safe Mode analysis (e.g., `EXPLAIN` via `db_query`) |

## Loopback Streamable HTTP Transport & In-GUI MCP Hub

In addition to stdio (`4 MiB` frame buffer), `App.NewMCPLoopbackHandler(token)` / `App.NewMCPLoopbackHandlerWithPolicy(token, policy)` expose an opt-in **loopback-only Streamable HTTP** `http.Handler`:

- **Loopback enforcement:** Rejects any `RemoteAddr` outside `127.0.0.1` / `::1` with `403 Forbidden`.
- **Method & headers:** `POST` only (`405` otherwise); sets `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`.
- **Ephemeral Bearer token:** Requires a non-empty in-memory Bearer token validated via `crypto/subtle.ConstantTimeCompare` (`401` + `WWW-Authenticate: Bearer` otherwise). Tokens are never persisted to disk or logs.
- **Size limit:** Request bodies capped at `1 MiB` (`413 Request Entity Too Large`).
- **Notifications:** JSON-RPC `notifications/*` without `id` return `202 Accepted`.

### In-GUI Opt-In MCP Hub (`internal/app/mcp_hub.go`)

Open **Settings → Safety → MCP Hub** (`SettingsMcpHubModal.svelte`) to manage the loopback Streamable HTTP server interactively:

- **Opt-in & loopback-only:** Binds strictly to `127.0.0.1:0` (ephemeral OS-assigned free port) and refuses to start unless `mcp.enabled: true` (`IsMCPEnabled()`).
- **Mode selector:** Choose `read-only` (default) or `interactive-write` via `UiSelect`.
- **Ephemeral Bearer token:** Generated with `crypto/rand` (32-byte hex), held strictly in memory (never written to disk or logs), returned once to the UI for one-click **Copy**; status reports only `tokenPreview`.
- **Live `interactive-write` approval modal:** Pending write requests appear in **Pending Write Approvals** with **Approve** / **Reject** controls (`ListPendingMCPWrites`, `ResolveMCPWrite(id, approve)`). The approval channel is fail-closed and defaults to deny on timeout (`60s`).
- **Redacted audit log:** Bounded ring buffer of the last `200` calls (`ListMCPAuditLog`: `id`, `time`, `tool`, `mode`, `status`, `summary`), redacted via `store.Redact`.

`ShellAPI` RPC methods: `StartMCPLoopbackServer(mode)`, `StopMCPLoopbackServer()`, `GetMCPHubStatus()`, `ListMCPAuditLog()`, `ListPendingMCPWrites()`, and `ResolveMCPWrite(id, approve)`.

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
