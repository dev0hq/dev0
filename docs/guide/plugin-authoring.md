# Plugin Authoring Guide

Build out-of-process **Tier B plugins** for `dev0` using **Plugin Protocol v10** (newline-delimited **JSON-RPC 2.0 over stdio** with `MinPluginProtocolVersion = 8`; legacy **`v7` retired in `v12.0.0`**), capability-scoped session tokens (`DEV0_PLUGIN_SESSION_TOKEN`), Linux `PR_SET_NO_NEW_PRIVS` + CPU/RAM sandbox caps, mandatory Ed25519/Cosign or TOFU registry verification + SHA-256 pinning, cancellable flow-controlled `db.query.stream` frames (`db.query.stream.cancel`), and strict schema-driven UI panels (`/schemas/plugin.v10.schema.json`).

---

## 1. Transport & Protocol (stdio JSON-RPC 2.0)

`dev0` launches each approved plugin as an isolated child process inside a hidden OS process group / Windows Job Object (`internal/plugins/supervisor.go`):

- **Framing:** One UTF-8 JSON object per line (`\n`-terminated) on `stdin` (requests) and `stdout` (responses).
- **Frame cap:** `1 MiB` (`1048576` bytes) per frame. Larger frames close the transport.
- **No extraneous stdout:** Never write logs, banners, or ANSI codes to `stdout`. Write diagnostics to `stderr` (captured up to `64 KiB`, redacted via `store.Redact`, forwarded to **Logs** under `plugin:<id>`).
- **Environment:** Minimal sanitized env (`SystemRoot`, `WINDIR`, `PATH`, `TEMP`, `TMP`, `HOME`, `DEV0_PLUGIN=1`).
- **Timeout:** Default RPC timeout is `10s`; graceful stop timeout is `3s` before termination.
- **Strict parsing:** Unknown JSON-RPC fields and trailing bytes are rejected.

### Request Frame

```json
{"jsonrpc":"2.0","id":1,"method":"db.query","params":{"query":"{\"find\":\"users\"}"}}
```

### Success Response Frame

```json
{"jsonrpc":"2.0","id":1,"result":{"rows":[{"_id":"1","email":"dev@example.test"}]}}
```

### Error Response Frame

```json
{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"connection refused"}}
```

Every response must include **exactly one** of `result` or `error` and echo the matching numeric `id`.

---

## 2. Manifest (`plugin.json`) & Capability Grants

Place each plugin inside `%AppData%\dev0\plugins.d\<plugin-id>\plugin.json`:

```json
{
  "id": "dev0-plugin-mongodb",
  "name": "MongoDB Helper",
  "version": "1.0.0",
  "entry": "dev0-plugin-mongodb.exe",
  "sha256": "<64-char-lowercase-hex-sha256>",
  "capabilities": ["db:driver", "ui:panel", "http:loopback"],
  "description": "Out-of-core MongoDB inspection driver and status panel"
}
```

### Validation & Pinning

- `id`: `^[a-z0-9][a-z0-9_-]{0,63}$`.
- `protocolVersion`: optional (`8`, `9`, or `10`); `MinPluginProtocolVersion = 8` (`v7` retired in `v12.0.0`).
- `entry`: relative path inside the plugin directory (no `..`, no absolute paths, no UNC, no symlinks).
- `sha256`: constant-time verified against the binary before every start and capability bridge call.
- **Approval snapshot:** Users explicitly approve `(id, sha256, capabilities)` in SQLite `plugin_approvals`. Updating the binary or adding a capability invalidates approval until re-approved.

### Capability Allowlist

| Capability | Host Bridge / Enforcement |
| --- | --- |
| `read:sites` | Read-only discovered site metadata |
| `read:services` | Read-only managed service statuses |
| `read:logs` | Read-only redacted log streams |
| `http:loopback` | `ProxyPluginLoopbackHTTP` — strictly `localhost`, `127.0.0.1`, or `::1` only (`netguard.IsLoopbackHost`); rejects non-loopback targets, credentials in URL, and external redirects; `1 MiB` body cap; strips `Set-Cookie` and `Authorization` response headers |
| `db:driver` | `QueryPluginDB` — routes `db.query` through Safe Mode guards when `safeModeDefault` is `true` |
| `ui:panel` | `RenderPluginPanel` — invokes `ui.panel` and renders the validated schema with **zero raw HTML** |
| `ui:tab` | Declares a custom UI tab (`PluginTabSpec`, `ui.tab.update`) with safe ID/title/route validation (`/` prefix, no `..`) |
| `formatter:sql` | `FormatSQLViaPlugin` — invokes `formatter.sql` (`512 KiB` input cap, `1 MiB` output cap) |
| `formatter:redis` | `FormatRedisViaPlugin` — invokes `formatter.redis` (`512 KiB` input cap, `1 MiB` output cap) |
| `mcp:tool` | `ListMCPToolsViaPlugin` (`mcp.tools.list`, max `64` tools) and `CallMCPToolViaPlugin` (`mcp.tools.call`) |
| `log:parser` | `ParseLogsViaPlugin` (`log.parse`, max `1000` lines / `16 KiB` per line) — Protocol `v7–v9` (introduced in retired `v5`) |
| `db:driver:stream` | Incremental streaming notifications (`db.query.stream.{chunk,end,cancel,credit}`, bounded per-frame + total row/timeout caps, Safe Mode enforced) — Protocol `v7–v9` |

---

## 3. `db:driver` Contract

Requires `db:driver` in both `plugin.json` and the approved SQLite snapshot.

- **RPC method:** `db.query`
- **Request params:** `{"query": "<string, max 64 KiB, no null bytes>"}`
- **Response result:** Arbitrary JSON payload (`json.RawMessage`, max `1 MiB` frame)
- **Safe Mode enforcement** (enabled whenever `config.json` `safety.safeModeDefault` is `true`, and fails closed to `true` if config is unavailable):
  - **SQL guard:** Reuses `internal/db.ValidateQuery` — blocks `DROP`, `TRUNCATE`, `ALTER`, `GRANT`, `REVOKE`, `CALL`, `EXEC`, `COPY`, `LOAD`, `VACUUM`, `ATTACH`, `DETACH`, `REINDEX`, write `PRAGMA`s, `EXPLAIN ANALYZE`, `DELETE`/`UPDATE` without `WHERE`, and unterminated quotes/comments.
  - **NoSQL / JSON guard:** Recursively blocks destructive JSON command keys `drop`, `dropDatabase`, `dropIndexes`, `dropCollection`, `deleteMany`, `renameCollection`, `eval`, `shutdown`, `$out`, and `$merge`.

---

## 4. `ui:panel` Schema (Zero Raw HTML)

Requires `ui:panel` in both `plugin.json` and the approved snapshot.

- **RPC method:** `ui.panel`
- **Request params:** `{}`
- **Response result:** Strict `PluginPanelSchema` (unknown fields such as `html`, `rawHtml`, or `script` are **rejected**):

```json
{
  "title": "MongoDB Status",
  "cards": [
    {"id": "conn", "label": "Connections", "value": "12", "tone": "ok", "hint": "127.0.0.1:27017"},
    {"id": "ver", "label": "Version", "value": "7.0", "tone": "muted"}
  ],
  "tables": [
    {
      "id": "dbs",
      "title": "Databases",
      "columns": ["Name", "Size"],
      "rows": [["app", "4.2 MB"], ["admin", "128 KB"]]
    }
  ],
  "actions": [
    {"id": "refresh", "label": "Refresh Stats", "method": "ui.panel", "tone": "primary"}
  ]
}
```

### Schema Limits

- Max cards: `24` (`tone`: `""`, `"ok"`, `"warn"`, `"err"`, `"muted"`)
- Max tables: `12` (`1..16` columns, max `200` rows, every row length must equal `len(columns)`)
- Max actions: `12` (`tone`: `""`, `"primary"`, `"danger"`)
- Max string length: `256` bytes per text field; no control characters; IDs match `^[a-z0-9][a-z0-9_-]{0,63}$`.
- The UI renders all values as escaped text nodes — never `{@html}`.

---

## 5. Read-Only Registry Index (`index.json`)

The **Registry** tab loads a read-only JSON index (`max 1 MiB`) from HTTPS, loopback HTTP (`127.0.0.1`/`localhost`/`::1`), or a local `file://` path. Plain HTTP to non-loopback hosts and URL credentials are rejected.

```json
{
  "schemaVersion": 1,
  "name": "Example dev0 Registry",
  "entries": [
    {
      "id": "dev0-plugin-mongodb",
      "name": "MongoDB Helper",
      "kind": "plugin",
      "version": "1.0.0",
      "description": "Out-of-core MongoDB driver plugin",
      "capabilities": ["db:driver", "ui:panel"],
      "downloadUrl": "https://downloads.example.com/dev0-plugin-mongodb-1.0.0-win-amd64.zip",
      "sha256": "<64-char-hex-sha256-of-artifact>",
      "homepage": "https://github.com/example/dev0-plugin-mongodb"
    }
  ]
}
```

Install behavior:
- Downloads are verified in **constant time** against `sha256` before writing anything to disk.
- Packs (`kind: "pack"`) must declare zero capabilities and install into `packs.d/<id>.json`.
- Plugins (`kind: "plugin"`) accept a `.zip` archive (zip-slip safe, must match `id` and `capabilities`) or raw single binary and install into `plugins.d/<id>/`.
- **Never auto-enabled or auto-approved:** Users must review and approve installed plugins in **Plugins**.

---

## 6. Starter Templates

### Go Starter (`main.go`)

```go
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func reply(id int64, result any, errMsg string) {
	resp := map[string]any{"jsonrpc": "2.0", "id": id}
	if errMsg != "" {
		resp["error"] = map[string]any{"code": -32000, "message": errMsg}
	} else {
		resp["result"] = result
	}
	b, _ := json.Marshal(resp)
	fmt.Println(string(b))
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		var req rpcRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		switch req.Method {
		case "ping":
			reply(req.ID, map[string]any{"ok": true}, "")
		case "ui.panel":
			reply(req.ID, map[string]any{
				"title": "Starter Panel",
				"cards": []map[string]any{{"id": "status", "label": "Status", "value": "Running", "tone": "ok"}},
			}, "")
		default:
			reply(req.ID, nil, "unknown method: "+req.Method)
		}
	}
}
```

Compute SHA-256 on Windows PowerShell:

```powershell
(Get-FileHash .\my-plugin.exe -Algorithm SHA256).Hash.ToLower()
```

### Node.js Starter (`index.mjs`)

```js
import readline from 'node:readline';

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });

function send(id, result, errorMessage) {
  const frame = errorMessage
    ? { jsonrpc: '2.0', id, error: { code: -32000, message: errorMessage } }
    : { jsonrpc: '2.0', id, result };
  process.stdout.write(`${JSON.stringify(frame)}\n`);
}

rl.on('line', (line) => {
  let req;
  try {
    req = JSON.parse(line);
  } catch {
    return;
  }
  if (req.method === 'ping') {
    send(req.id, { ok: true });
  } else if (req.method === 'ui.panel') {
    send(req.id, {
      title: 'Node Starter',
      cards: [{ id: 'runtime', label: 'Runtime', value: process.version, tone: 'ok' }],
    });
  } else {
    send(req.id, null, `unknown method: ${req.method}`);
  }
});
```

---

## 7. Out-of-Core `dev0-plugin-mongodb` Contract

`dev0` keeps MongoDB out of core to avoid bundling heavy drivers for users who do not need them. Companion plugin `dev0-plugin-mongodb` implements:

| Field / Method | Contract |
| --- | --- |
| `id` | `dev0-plugin-mongodb` |
| `capabilities` | `["db:driver", "ui:panel", "http:loopback"]` (add `read:services` only if inspecting service state) |
| `ping` | Returns `{"ok": true, "serverVersion": "7.x"}` |
| `db.query` | Accepts JSON command string (`{"find": "...", "filter": {...}}`, `{"listCollections": 1}`, `{"aggregate": "...", "pipeline": [...]}`); Safe Mode blocks `drop`, `dropDatabase`, `deleteMany`, `$out`, `$merge`, etc. |
| `ui.panel` | Returns `PluginPanelSchema` with connection count, storage size cards, and databases/collections table (zero raw HTML) |
| Credentials | Store connection URIs/passwords outside `plugin.json`; accept only explicit loopback targets (`127.0.0.1:27017` / `localhost:27017`) by default |
| Distribution | Publish `.zip` containing `plugin.json` + binary and expose its SHA-256 digest in a read-only HTTPS registry `index.json` |

---

## 8. Tier B `db:driver` DuckDB / Analytics Reference Template

Keep `dev0` core **`CGO_ENABLED=0`** by running embedded analytical engines such as **DuckDB** or **ClickHouse** in an isolated out-of-process Tier B plugin speaking Plugin Protocol v10 (`db:driver`, `db:driver:stream`, and optional `ui:tab`). For local Parquet, CSV, JSONL/NDJSON, and Redis snapshot joins without installing plugins, use built-in pure-Go **Streaming File SQL Analytics** (`modernc.org/sqlite`).

### Manifest (`plugin.json`)

```json
{
  "id": "dev0-plugin-duckdb",
  "name": "DuckDB Analytics",
  "version": "1.0.0",
  "protocolVersion": 9,
  "entry": "dev0-plugin-duckdb.exe",
  "sha256": "<64-char-lowercase-hex-sha256>",
  "capabilities": ["db:driver", "db:driver:stream", "ui:tab"],
  "description": "Out-of-core DuckDB / Parquet analytics driver (keeps dev0 core CGO_ENABLED=0)"
}
```

### Handler Skeleton (`main.go`)

```go
case "plugin.hello":
    reply(req.ID, map[string]any{
        "protocolVersion": 9,
        "features": []string{"db.query", "db.query.stream", "ui.tab"},
    }, "")
case "db.query":
    // Parse {"query": "..."}, enforce read-only SQLite/DuckDB mode when Safe Mode is active,
    // and return {"columns": [...], "rows": [...]} within the 1 MiB JSON-RPC frame cap.
case "db.query.stream":
    // Parse {"sql": "...", "batchSize": 500, "maxRows": 50000}.
    // Emit bounded chunks matching {"columns": [...], "rows": [...], "seq": 0, "done": true}.
case "ui.tab":
    // Return a validated PluginTabSpec (route starts with "/", zero raw HTML).
```

- **Build isolation:** Compile the plugin binary separately with `CGO_ENABLED=1` (or wrap the `duckdb` CLI / Python SDK), compute its SHA-256, and place it under `%AppData%\dev0\plugins.d\dev0-plugin-duckdb\`.
- **Core invariant:** `dev0.exe` and `dev0d.exe` remain strictly `CGO_ENABLED=0` pure Go with zero DuckDB symbols linked into core.
- **Safe Mode:** `dev0` validates `db.query` and `db.query.stream` statements before forwarding them; reject write/DDL statements and file-export pragmas whenever Safe Mode is enabled.
