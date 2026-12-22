# Headless Daemon (`dev0d`)

Starting in **`v4.0.0`**, `dev0d` (`cmd/dev0d`) is the **default per-user runtime host** speaking **IPC Protocol v4** over a local OS-authenticated stream endpoint. It opens **zero TCP listeners** and never requires Administrator or root privileges.

`dev0d` owns managed local services, PHP-CGI pools, site watchers, cron schedules, native reverse proxy/DNS, detachable PTY sessions (`64 KiB/session` scrollback ring), rotating session log indexing (`25 MiB` cap), and event fan-out so your stack survives GUI restarts (`<= 300 ms` reconnect).

::: tip Emergency `--in-process` fallback
Pass `dev0.exe --in-process` to bypass `dev0d` cleanly for troubleshooting or isolated sandbox runs (retained through `v4.0.x`). In the tray popover, choose **Quit GUI only** to leave `dev0d` running or **Quit & stop stack** to shut everything down cleanly.
:::

## Architecture & Transport Security

| Platform | Default Endpoint | Access Control |
| --- | --- | --- |
| **Windows** | `\\.\pipe\dev0-<sha256(userSID)[:16 hex]>` | Protected SDDL DACL `D:P(A;;GA;;;<userSID>)` (plus token owner SID if distinct), `FILE_FLAG_FIRST_PIPE_INSTANCE`, `PIPE_REJECT_REMOTE_CLIENTS`; client verifies pipe owner SID via `GetSecurityInfo` on dial |
| **macOS / Linux** | `$XDG_RUNTIME_DIR/dev0/dev0d.sock` *(if owned by UID, non-symlink, no group/other perms, `<= 104` bytes)*; otherwise `<tempdir>/dev0-<uid>/dev0d.sock` | Parent directory forced `0700`, socket forced `0600`, symlink refusal (`os.Lstat`), UID ownership check on both listen and dial; stale sockets removed only after a `100 ms` liveness probe fails |

Source: [`internal/daemon/transport_windows.go`](../../internal/daemon/transport_windows.go), [`internal/daemon/transport_other.go`](../../internal/daemon/transport_other.go), and [`internal/daemon/ipc.go`](../../internal/daemon/ipc.go).

### Endpoint Validation

- **Windows:** path must start with `\\.\pipe\dev0-`, contain no control chars, spaces, traversal (`..`), or forbidden pipe characters, and stay `<= 256` bytes.
- **POSIX:** path must be absolute, contain no control chars or `..` segments, and stay `<= 104` bytes (`sun_path` limit).

## IPC Protocol v4

Every message is a **4-byte big-endian length prefix** followed by a strict JSON object (`DisallowUnknownFields`, no trailing data), hard-capped at **`1 MiB`** (`MaxFrameBytes`) before allocating the read buffer.

```json
{
  "v": 4,
  "type": "request",
  "id": "req-1",
  "method": "hello"
}
```

- **Frame types:** `"request"`, `"response"`, `"event"`.
- **Reserved RPC methods:** `ping`, `version`, `hello` (capability negotiation & graceful upgrade handoff check), `status`, `subscribe` (multiplexed topic streaming).
- **Detachable PTY RPCs (`internal/daemon/pty_mux.go`):** `pty.create`, `pty.attach`, `pty.detach`, `pty.list`, and `pty.kill` with a bounded `64 KiB/session` scrollback ring, accessible from both GUI Terminal tabs and `dev0.exe --cli attach <session>`.
- **Event fan-out:** `subscribe` accepts `{ "topics": ["service.*", "logs.*", ...] }` (empty subscribes to all topics). Slow subscribers never block the publisher: each subscriber has a bounded queue (`defaultSubscriberBuffer = 64`) and dropped events increment `droppedEvents` in `status`.
- **Error codes:** `INVALID_FRAME`, `FRAME_TOO_LARGE`, `BAD_VERSION`, `METHOD_NOT_FOUND`, `INVALID_PARAMS`, `INTERNAL_ERROR`, `SHUTTING_DOWN`, `SLOW_CLIENT`.
- **Defaults:** `maxClients = 64`, `writeTimeout = 2s`, `DefaultDialTimeout = 300ms`.

## `dev0d` CLI Flags

Source: [`cmd/dev0d/main.go`](../../cmd/dev0d/main.go).

```powershell
dev0d.exe -version              # Print "dev0d <version> (ipc v4)" and exit
dev0d.exe -print-endpoint       # Print resolved per-user IPC endpoint and exit
dev0d.exe -socket <endpoint>    # Override per-user IPC endpoint (validated)
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `-socket` | `string` | *(auto)* | Override the per-user Named Pipe or Unix socket path (still validated by `ValidateEndpoint`) |
| `-version` | `bool` | `false` | Print `dev0d` version and IPC protocol version (`4`), then exit |
| `-print-endpoint` | `bool` | `false` | Print the resolved per-user IPC endpoint path and exit |

`dev0d` listens until `SIGINT` or `SIGTERM`, then closes the listener, cancels active client contexts, cleans up Job Objects / process groups, and waits for all handler goroutines to drain cleanly.

## Configuration (`config.json` v4)

In `%AppData%\dev0\config.json` (`schemaVersion: 4`), fresh installs enable `dev0d` by default:

```json
{
  "daemon": {
    "enabled": true,
    "autoStart": true,
    "idleTimeoutSec": 300
  }
}
```

| Key | Type | Fresh Default | Bounds | Notes |
| --- | --- | --- | --- | --- |
| `daemon.enabled` | `bool` | `true` | — | Enables `dev0d` per-user runtime host (override with `--in-process`) |
| `daemon.autoStart` | `bool` | `true` | — | Automatically start `dev0d` when launching GUI or CLI |
| `daemon.idleTimeoutSec` | `int` | `300` | `0–86400` | Idle timeout in seconds (`0` disables idle shutdown) |

## Reattach, `--cli top --watch` & `--cli attach`

- Probes use `DefaultDialTimeout` (`300 ms`), so GUI reconnects and CLI commands never hang when `dev0d` is stopped.
- `--cli top --watch` launches an interactive 1s-tick ANSI TUI with CPU/RAM telemetry and `s` (start/stop), `r` (restart), `l` (tail logs), and `q` (quit) controls; one-shot JSON (`--cli top`) and table (`--cli top --table`) remain supported.
- `--cli attach <session>` attaches your terminal directly to a live `dev0d` PTY session and replays the `64 KiB` scrollback ring.

## Fuzzing & Verification

`FuzzDaemonIPCFrame` ([`internal/daemon/fuzz_test.go`](../../internal/daemon/fuzz_test.go)) fuzzes `DecodeFramePayload` and frame validation invariants. Run package tests locally with:

```powershell
go test ./internal/daemon/... ./cmd/dev0d/...
```
