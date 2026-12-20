# Local MCP Bridge (`--mcp`)

`dev0` ships an **opt-in, strictly read-first** Model Context Protocol (MCP) server over stdio (`dev0.exe --mcp`). It is **disabled by default** and exposes zero write, shell-execution, or elevation capabilities.

## Enabling the Bridge

Choose either option:

1. **In Settings:** Open **Settings → Safety → Logs & Local MCP Bridge** and toggle **Enable opt-in local read-first MCP bridge** (sets `"mcpEnabled": true` in `%AppData%\dev0\config.json`).
2. **Per-invocation flag:** Pass `--allow` explicitly when launching:
   ```powershell
   dev0.exe --mcp --allow
   ```

When neither `mcpEnabled: true` nor `--allow` is set, `dev0.exe --mcp` prints setup instructions and exits with code `2`.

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

## Example Client Configuration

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
