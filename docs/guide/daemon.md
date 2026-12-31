# Headless Daemon (`dev0d`)

Starting in **`v4.0.0`** (upgraded to **IPC Protocol v11** in **`v12.0.0`**), `dev0d` (`cmd/dev0d`) is the **default per-user runtime host** speaking **IPC Protocol v11** (with `MinProtocolVersion = 10` negotiation; legacy v9 retired) over a local OS-authenticated stream endpoint. It opens **zero TCP listeners** and never requires Administrator or root privileges.

`dev0d` owns managed local services, PHP-CGI/FPM pools, site watchers, unified cron & DB backup schedules (`ownScheduler`), reverse proxy/DNS ownership (`ownProxy`), SSH port-forward tunnels (`ownTunnels`), persistent detachable PTY tabs (`ownPTY` via `pty_mux` / `pty.stream`, cap `32`, exit-code propagation & auto-reap TTL), unified Wails-free **`mcpcore` Hub** (`ownMCP`, **default `true`** on fresh installs, `23/23` tools, `6/6` resources, `5/5` prompts, fail-closed `ErrMCPNoGUIApprover`), live shared data plane (`ownDataPlane`, **default `true`** on fresh installs, `DBPoolBroker` v3 with real DB/Redis pools & streams), live config ownership reload (`daemon.config.reload`), rotating session log indexing (`25 MiB` cap), multi-window lease-heartbeat sync (`WindowSyncHub` v3), and event fan-out so your stack survives GUI restarts (`<= 300 ms` reconnect).

::: tip Emergency `--in-process` fallback
Pass `dev0.exe --in-process` to bypass `dev0d` cleanly for troubleshooting or isolated sandbox runs. In the tray popover, choose **Quit GUI only** to leave `dev0d` running or **Quit & stop stack** to shut everything down cleanly.
:::

## Architecture & Transport Security

| Platform | Default Endpoint | Access Control |
| --- | --- | --- |
| **Windows** | `\\.\pipe\dev0-<sha256(userSID)[:16 hex]>` | Protected SDDL DACL `D:P(A;;GA;;;<userSID>)` (plus token owner SID if distinct), `FILE_FLAG_FIRST_PIPE_INSTANCE`, `PIPE_REJECT_REMOTE_CLIENTS`; client verifies pipe owner SID via `GetSecurityInfo` on dial |
| **macOS / Linux** | `$XDG_RUNTIME_DIR/dev0/dev0d.sock` *(if owned by UID, non-symlink, no group/other perms, `<= 104` bytes)*; otherwise `<tempdir>/dev0-<uid>/dev0d.sock` | Parent directory forced `0700`, socket forced `0600`, symlink refusal (`os.Lstat`), UID ownership check on both listen and dial; stale sockets removed only after a `100 ms` liveness probe fails |

Source: [`internal/daemon/transport_windows.go`](../../internal/daemon/transport_windows.go), [`internal/daemon/transport_other.go`](../../internal/daemon/transport_other.go), [`internal/daemon/ipc.go`](../../internal/daemon/ipc.go), [`internal/daemon/ipc_v5.go`](../../internal/daemon/ipc_v5.go), [`internal/daemon/ipc_v6.go`](../../internal/daemon/ipc_v6.go), [`internal/daemon/ipc_v7.go`](../../internal/daemon/ipc_v7.go), [`internal/daemon/ipc_v8.go`](../../internal/daemon/ipc_v8.go), [`internal/daemon/ipc_v9.go`](../../internal/daemon/ipc_v9.go), [`internal/daemon/ipc_v10.go`](../../internal/daemon/ipc_v10.go), [`internal/daemon/ipc_v11.go`](../../internal/daemon/ipc_v11.go), [`internal/daemon/db_pool_broker.go`](../../internal/daemon/db_pool_broker.go), [`internal/daemon/db_pool_broker_v2.go`](../../internal/daemon/db_pool_broker_v2.go), [`internal/daemon/db_pool_broker_v3.go`](../../internal/daemon/db_pool_broker_v3.go), [`internal/daemon/db_pool_broker_v3_rpc.go`](../../internal/daemon/db_pool_broker_v3_rpc.go), [`internal/daemon/mcp_hub_v4.go`](../../internal/daemon/mcp_hub_v4.go), [`internal/daemon/window_sync.go`](../../internal/daemon/window_sync.go), [`internal/daemon/window_sync_v2.go`](../../internal/daemon/window_sync_v2.go), and [`internal/daemon/window_sync_v3.go`](../../internal/daemon/window_sync_v3.go).

### Endpoint Validation

- **Windows:** path must start with `\\.\pipe\dev0-`, contain no control chars, spaces, traversal (`..`), or forbidden pipe characters, and stay `<= 256` bytes.
- **POSIX:** path must be absolute, contain no control chars or `..` segments, and stay `<= 104` bytes (`sun_path` limit).

## IPC Protocol v11

Every message is a **4-byte big-endian length prefix** followed by a strict JSON object (`DisallowUnknownFields`, no trailing data), hard-capped at **`1 MiB`** (`MaxFrameBytes`) before allocating the read buffer. Clients negotiate between `MinProtocolVersion = 10` and `ProtocolVersion = 11` via `NegotiateProtocolVersion` (`0` selects v11; **v9 and older are retired and cleanly rejected** with an upgrade-via-`v11.x` hint). Per-stream credit flow control is mandatory on all multiplexed streams. POSIX sockets verify peer UID via `SO_PEERCRED` / `LOCAL_PEERCRED`.

```json
{
  "v": 11,
  "type": "request",
  "id": "req-1",
  "method": "hello"
}
```

- **Frame types:** `"request"`, `"response"`, `"event"`, `"stream"`.
- **Reserved RPC methods:** `ping`, `version`, `hello` (capability negotiation & graceful upgrade handoff check), `status`, `subscribe` (multiplexed topic streaming).
- **Runtime Ownership RPCs (`internal/daemon/{ipc_v6..v11,proxy_owner,tunnel_owner,scheduler_owner}.go`):** `ipc.v11.{status,capabilities}`, `proxy.{status,reload}`, `tunnel.{up,down,list}`, and `jobs.{list,trigger,history}` keep proxies, loopback SSH tunnels, and scheduled jobs/backups alive across GUI restarts.
- **Window Sync Hub v3 RPCs (`internal/daemon/window_sync_v3.go`):** lease-heartbeat locks alongside `window.state.{set,get}` and v5 `window.{register,list,broadcast}` synchronizes `activeWorkspace`, `activeOverlay`, `detachedPanes` (max `64`), and `connectionLocks` (max `64`) across open windows.
- **DB Pool Broker v3 RPCs (`internal/daemon/db_pool_broker_v3.go`, `db_pool_broker_v3_rpc.go`):** live warm DB/Redis pools and credit-flow-controlled streams alongside tx-protected eviction (`db.pool.list`, `db.pool.evict`, `db.pool.stats`) — tracks up to `256` LRU shared DB pool entries across windows and CLI without leaking secrets in metadata responses.
- **Detachable PTY RPCs (`internal/daemon/pty_mux.go`):** `pty.create`, `pty.attach`, `pty.detach`, `pty.list`, and `pty.kill` with a bounded `64 KiB/session` scrollback ring, accessible from both GUI Terminal tabs and `dev0.exe --cli attach <session>`.
- **Event fan-out:** `subscribe` accepts `{ "topics": ["service.*", "logs.*", "window.sync", ...] }` (empty subscribes to all topics). Slow subscribers never block the publisher: each subscriber has a bounded queue (`defaultSubscriberBuffer = 64`) and dropped events increment `droppedEvents` in `status`.
- **Error codes:** `INVALID_FRAME`, `FRAME_TOO_LARGE`, `BAD_VERSION`, `METHOD_NOT_FOUND`, `INVALID_PARAMS`, `INTERNAL_ERROR`, `SHUTTING_DOWN`, `SLOW_CLIENT`.
- **Defaults:** `maxClients = 64`, `writeTimeout = 2s`, `DefaultDialTimeout = 300ms`.

## `dev0d` CLI Flags

Source: [`cmd/dev0d/main.go`](../../cmd/dev0d/main.go).

```powershell
dev0d.exe -version              # Print "dev0d <version> (ipc v11)" and exit
dev0d.exe -print-endpoint       # Print resolved per-user IPC endpoint and exit
dev0d.exe -socket <endpoint>    # Override per-user IPC endpoint (validated)
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `-socket` | `string` | *(auto)* | Override the per-user Named Pipe or Unix socket path (still validated by `ValidateEndpoint`) |
| `-version` | `bool` | `false` | Print `dev0d` version and IPC protocol version (`11`), then exit |
| `-print-endpoint` | `bool` | `false` | Print the resolved per-user IPC endpoint path and exit |

`dev0d` listens until `SIGINT` or `SIGTERM`, then closes the listener, cancels active client contexts, cleans up Job Objects / process groups, and waits for all handler goroutines to drain cleanly.

## Configuration (`config.json` v11)

In `%AppData%\dev0\config.json` (`schemaVersion: 11`), fresh installs enable `dev0d`, `ownDataPlane`, `ownMCP`, and multi-window sync by default:

```json
{
  "daemon": {
    "enabled": true,
    "autoStart": true,
    "idleTimeoutSec": 300,
    "ownProxy": false,
    "ownTunnels": false,
    "ownScheduler": false,
    "ownPTY": false,
    "ownMCP": true,
    "ownDataPlane": true
  },
  "windowSync": {
    "enabled": true,
    "syncActiveWorkspace": true
  }
}
```

| Key | Type | Fresh Default | Bounds | Notes |
| --- | --- | --- | --- | --- |
| `daemon.enabled` | `bool` | `true` | — | Enables `dev0d` per-user runtime host (override with `--in-process`) |
| `daemon.autoStart` | `bool` | `true` | — | Automatically start `dev0d` when launching GUI or CLI |
| `daemon.idleTimeoutSec` | `int` | `300` | `0–86400` | Idle timeout in seconds (`0` disables idle shutdown) |
| `daemon.ownProxy` | `bool` | `false` | — | Transfer reverse proxy ownership to `dev0d` (`proxy.{status,reload}`) |
| `daemon.ownTunnels` | `bool` | `false` | — | Keep SSH port-forward tunnels alive across GUI restarts (`tunnel.{up,down,list}`) |
| `daemon.ownScheduler` | `bool` | `false` | — | Run cron and scheduled encrypted backups inside `dev0d` (`jobs.{list,trigger,history}`) |
| `daemon.ownPTY` | `bool` | `false` | — | Host persistent interactive PTY tabs inside `dev0d` `pty_mux` (`pty.stream`, cap `32`) across GUI restarts |
| `daemon.ownMCP` | `bool` | `true` | — | Host unified Wails-free `mcpcore` Hub inside `dev0d` (mutating calls fail closed with `ErrMCPNoGUIApprover` when no GUI is attached) |
| `daemon.ownDataPlane` | `bool` | `true` | — | Host live DB/Redis pools and credit-flow-controlled streams inside `dev0d` (`DBPoolBroker` v3) |
| `windowSync.enabled` | `bool` | `true` | — | Enables live multi-window state sync via `WindowSyncHub` v3 |
| `windowSync.syncActiveWorkspace` | `bool` | `true` | — | Syncs active workspace selection across open `dev0` windows |

## Reattach, `--cli top --watch` & `--cli attach`

- Probes use `DefaultDialTimeout` (`300 ms`), so GUI reconnects and CLI commands never hang when `dev0d` is stopped.
- `--cli top --watch` launches an interactive 1s-tick ANSI TUI with CPU/RAM telemetry and `s` (start/stop), `r` (restart), `l` (tail logs), and `q` (quit) controls; one-shot JSON (`--cli top`) and table (`--cli top --table`) remain supported.
- `--cli attach <session>` attaches your terminal directly to a live `dev0d` PTY session and replays the `64 KiB` scrollback ring.

## Fuzzing & Verification

`FuzzDaemonIPCFrame`, `FuzzDaemonIPCv5`, `FuzzDaemonIPCv6`, `FuzzDaemonIPCv8`, and `FuzzPTYMuxFrame` (`internal/daemon/fuzz*.go`) fuzz frame decoding, versioned handlers, and PTY mux frames. Run package tests locally with:

```powershell
go test ./internal/daemon/... ./cmd/dev0d/...
```
