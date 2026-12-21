# Remote SSH Devboxes

The **Remotes** module (`internal/remote`, `internal/app/mod_remotes.go`, `frontend/src/modules/remotes/`) lets you inspect and control declarative remote SSH devboxes over existing saved SSH connections while keeping credentials strictly in the OS keyring / Windows Credential Manager.

## Core Design & Guardrails

- **No stored credentials:** `remote_devboxes` rows store only metadata (`id`, `name`, `host`, `port`, `username`, `env`, `supervisor`, `ssh_host_id`, `services_json`, `tunnels_json`, `updated_at`). Authentication reuses the saved host entry in the **SSH** module (`sshHostId`).
- **Fail-closed SHA-256 trust pinning (`trusted_remotes`):** before any remote SSH execution (`CheckRemoteStatus`, `ControlRemoteService`, `GetRemoteLogs`), `dev0` computes the SHA-256 of the devbox's canonical spec:
  `host:port:user:supervisor:services:tunnels`
  (services and tunnels are normalized and sorted). Execution is blocked unless a matching record exists in `trusted_remotes` (constant-time compare via `subtle.ConstantTimeCompare`). Editing any canonical field invalidates trust automatically until you explicitly re-trust the devbox.
- **Production confirmation guard (`confirmProd`):** devboxes with `env` set to `"prod"` or `"production"` block service control actions and tunnel validation/activation unless you explicitly pass `confirmProd = true` (or `--confirm-prod` on CLI).
- **Declared-service allowlist:** when a devbox declares a non-empty `services` list, `ControlRemoteService` and `GetRemoteLogs` reject any unit not present in that list.
- **Strict command & unit validation:** unit names must match `^[a-zA-Z0-9][a-zA-Z0-9._:@-]{0,127}$` (no `..`, spaces, or shell metacharacters) and are POSIX single-quoted via `ShellQuote`. Only `status`, `start`, `stop`, and `restart` actions are allowed.
- **TOFU SSH verification:** SSH errors pass through `wrapTOFU`, surfacing host-key mismatches clearly.

## Supported Supervisors

| Supervisor | List Command | Control Command | Log Command |
| --- | --- | --- | --- |
| `systemd` | `systemctl --user list-units --type=service --all --no-pager --no-legend --plain` | `systemctl --user <status\|start\|stop\|restart> [--no-pager] -- '<unit>'` | `journalctl --user -u '<unit>' -n <lines> --no-pager --output=short-iso` |
| `supervisord` | `supervisorctl status` | `supervisorctl <status\|start\|stop\|restart> '<unit>'` | `supervisorctl tail -<bytes> '<unit>'` |

Source: [`internal/remote/services.go`](../../internal/remote/services.go) and [`internal/remote/logs.go`](../../internal/remote/logs.go).

`systemd` uses **`systemctl --user`** and **`journalctl --user`**, so remote devboxes never need passwordless `sudo`.

## Bounded, Redacted Logs

`GetRemoteLogs` enforces hard caps and sanitization before returning output to the UI:

| Limit | Value | Constant |
| --- | --- | --- |
| Default lines | `200` | `DefaultLogLines` |
| Maximum lines | `2000` | `MaxLogLines` |
| Maximum raw bytes | `256 KiB` | `MaxLogBytes` |
| Maximum single line length | `8192` bytes | `MaxLogLineBytes` |

Unsafe ASCII control characters (except `\t`) are stripped, and every line is scrubbed through `store.Redact`. When any cap triggers, `truncated` is `true` in the response.

## Loopback-Only Tunnel Matrix

Each devbox can declare a list of local-to-remote port forwards (`tunnels`):

```json
{
  "name": "postgres",
  "bindAddr": "127.0.0.1",
  "localPort": 15432,
  "remoteHost": "127.0.0.1",
  "remotePort": 5432
}
```

Validation rules ([`internal/remote/tunnels.go`](../../internal/remote/tunnels.go)):

- **Loopback binds only:** `bindAddr` defaults to `"127.0.0.1"` and accepts only `127.0.0.1`, `::1`, or `localhost`. Wildcard binds (`0.0.0.0`, `::`), LAN IPs, and non-localhost hostnames are rejected.
- **Conflict detection:** duplicate canonical `(bindAddr, localPort)` bindings within a devbox are reported in `conflicts` (`localhost` normalizes to `127.0.0.1` for collision checks).
- **Port bounds:** both `localPort` and `remotePort` must be in `1–65535`.
- **Production guard:** when `env` is `prod` or `production`, `ValidateTunnels` sets `requiresProdConfirm: true` and `valid: false` unless `confirmProd` is `true`.

## Configuration (`config.json` & `.dev0.json`)

Global defaults in `%AppData%\dev0\config.json` (`schemaVersion: 3`):

```json
{
  "remotes": {
    "defaultTimeoutSec": 30,
    "allowAutoTunnel": false
  }
}
```

- `remotes.defaultTimeoutSec`: `0–3600` (default `30`).
- `remotes.allowAutoTunnel`: `false` by default (never auto-opens tunnels without opt-in).

Optional workspace binding inside `<project>\.dev0.json` (`schemaVersion: 3`):

```json
{
  "remote": {
    "devbox": "staging-eu",
    "host": "devbox.internal",
    "workDir": "/srv/app",
    "autoUse": false
  }
}
```

`validateWorkspaceRemote` rejects control characters, invalid host characters/spaces/`..`, network paths (`\\`, `//`), and `..` traversal segments in `workDir`.

## CLI Commands (`--cli remote`)

All commands return the standard `v3` JSON envelope:

```powershell
dev0.exe --cli remote list
dev0.exe --cli remote trust staging-eu
dev0.exe --cli remote revoke staging-eu
dev0.exe --cli remote status staging-eu
dev0.exe --cli remote service staging-eu php-fpm.service restart
dev0.exe --cli remote service prod-eu nginx.service restart --confirm-prod
dev0.exe --cli remote tunnels staging-eu
dev0.exe --cli remote tunnels prod-eu --confirm-prod
```

| Subcommand | Usage | Notes |
| --- | --- | --- |
| `list` | `remote list` | List all saved devboxes (no credentials) |
| `trust` | `remote trust <id>` | Pin approval to the current canonical spec SHA-256 |
| `revoke` | `remote revoke <id>` | Delete pinned trust record |
| `status` | `remote status <id>` | Verify trust (fail-closed) and list remote services over SSH |
| `service` | `remote service <id> <service> <status\|start\|stop\|restart> [--confirm-prod]` | Control a declared unit (trust + `confirmProd` for prod) |
| `tunnels` | `remote tunnels <id> [--confirm-prod]` | Validate loopback-only tunnel matrix (`confirmProd` for prod) |

Note: `GetRemoteLogs` is exposed via the **Remotes** Wails RPC (`RemotesAPI`) and GUI view.
