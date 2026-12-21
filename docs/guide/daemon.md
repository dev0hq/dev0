# Headless Daemon (`dev0d`)

`dev0d` (`cmd/dev0d`) is an optional, headless per-user background process that speaks **IPC Protocol v3** over a local OS-authenticated stream endpoint. It opens **zero TCP listeners** and never requires Administrator or root privileges.

## Architecture & Transport Security

| Platform | Default Endpoint | Access Control |
| --- | --- | --- |
| **Windows** | `\\.\pipe\dev0-<sha256(userSID)[:16 hex]>` | Protected SDDL DACL `D:P(A;;GA;;;<userSID>)` (plus token owner SID if distinct), `FILE_FLAG_FIRST_PIPE_INSTANCE`, `PIPE_REJECT_REMOTE_CLIENTS`; client verifies pipe owner SID via `GetSecurityInfo` on dial |
| **macOS / Linux** | `$XDG_RUNTIME_DIR/dev0/dev0d.sock` *(if owned by UID, non-symlink, no group/other perms, `<= 104` bytes)*; otherwise `<tempdir>/dev0-<uid>/dev0d.sock` | Parent directory forced `0700`, socket forced `0600`, symlink refusal (`os.Lstat`), UID ownership check on both listen and dial; stale sockets removed only after a `100 ms` liveness probe fails |

Source: [`internal/daemon/transport_windows.go`](../../internal/daemon/transport_windows.go), [`internal/daemon/transport_other.go`](../../internal/daemon/transport_other.go), and [`internal/daemon/ipc.go`](../../internal/daemon/ipc.go).

### Endpoint Validation

- **Windows:** path must start with `\\.\pipe\dev0-`, contain no control chars, spaces, traversal (`..`), or forbidden pipe characters, and stay `<= 256` bytes.
- **POSIX:** path must be absolute, contain no control chars or `..` segments, and stay `<= 104` bytes (`sun_path` limit).

## IPC Protocol v3

Every message is a **4-byte big-endian length prefix** followed by a strict JSON object (`DisallowUnknownFields`, no trailing data), hard-capped at **`1 MiB`** (`MaxFrameBytes`) before allocating the read buffer.

```json
{
  "v": 3,
  "type": "request",
  "id": "req-1",
  "method": "status"
}
```

- **Frame types:** `"request"`, `"response"`, `"event"`.
- **Reserved RPC methods:** `ping`, `version`, `status`, `subscribe` (custom handlers registered via `Server.Register` cannot override reserved methods).
- **Event fan-out:** `subscribe` accepts `{ "topics": ["service.*", ...] }` (empty subscribes to all topics). Slow subscribers never block the publisher: each subscriber has a bounded queue (`defaultSubscriberBuffer = 64`) and dropped events increment `droppedEvents` in `status`.
- **Error codes:** `INVALID_FRAME`, `FRAME_TOO_LARGE`, `BAD_VERSION`, `METHOD_NOT_FOUND`, `INVALID_PARAMS`, `INTERNAL_ERROR`, `SHUTTING_DOWN`, `SLOW_CLIENT`.
- **Defaults:** `maxClients = 64`, `writeTimeout = 2s`, `DefaultDialTimeout = 300ms`.

## `dev0d` CLI Flags

Source: [`cmd/dev0d/main.go`](../../cmd/dev0d/main.go).

```powershell
dev0d.exe -version              # Print "dev0d <version> (ipc v3)" and exit
dev0d.exe -print-endpoint       # Print resolved per-user IPC endpoint and exit
dev0d.exe -socket <endpoint>    # Override per-user IPC endpoint (validated)
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `-socket` | `string` | *(auto)* | Override the per-user Named Pipe or Unix socket path (still validated by `ValidateEndpoint`) |
| `-version` | `bool` | `false` | Print `dev0d` version and IPC protocol version (`3`), then exit |
| `-print-endpoint` | `bool` | `false` | Print the resolved per-user IPC endpoint path and exit |

`dev0d` listens until `SIGINT` or `SIGTERM`, then closes the listener, cancels active client contexts, and waits for all handler goroutines to drain cleanly.

## Configuration (`config.json`)

The `daemon` section in `%AppData%\dev0\config.json` (`schemaVersion: 3`) defaults to opt-in:

```json
{
  "daemon": {
    "enabled": false,
    "autoStart": false,
    "idleTimeoutSec": 300
  }
}
```

| Key | Type | Default | Bounds | Notes |
| --- | --- | --- | --- | --- |
| `daemon.enabled` | `bool` | `false` | — | Enables daemon integration in the workbench |
| `daemon.autoStart` | `bool` | `false` | — | Automatically start `dev0d` when needed |
| `daemon.idleTimeoutSec` | `int` | `300` | `0–86400` | Idle timeout in seconds (`0` disables idle shutdown) |

## Reattach Model & `--cli top`

Clients (the desktop GUI or `--cli top`) treat `dev0d` as a **non-blocking, reattachable** status/event daemon:

- Probes use `DefaultDialTimeout` (`300 ms`), so CLI and UI operations never hang when `dev0d` is stopped.
- If `dev0d` is unreachable, `--cli top` still succeeds and reports `"reachable": false` along with the local service and watcher snapshot.
- If `dev0d` is running, clients query `status` for `version`, `pid`, `uptimeSeconds`, `clients`, `subscribers`, `droppedEvents`, `memoryAllocMb`, `memorySysMb`, and `goroutines`.

```powershell
dev0.exe --cli top           # JSON snapshot (envelope v3) with daemon + services + watchers
dev0.exe --cli top --table   # Includes an aligned human-readable table in data.table
```

The `--cli top --table` response returns `{ "table": "<aligned text>", "snapshot": { ... } }` inside the standard `v3` JSON envelope.

## Fuzzing & Verification

`FuzzDaemonIPCFrame` ([`internal/daemon/fuzz_test.go`](../../internal/daemon/fuzz_test.go)) fuzzes `DecodeFramePayload` and frame validation invariants. Run package tests locally with:

```powershell
go test ./internal/daemon/... ./cmd/dev0d/...
```
