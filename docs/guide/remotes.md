# Remote SSH Devboxes

The **Remotes** module (`internal/remote`, `internal/app/mod_remotes*.go`, `frontend/src/modules/remotes/`) lets you inspect, control, stream logs from, and tunnel into declarative remote SSH devboxes while keeping all credentials strictly in the OS keyring / Windows Credential Manager.

## Canonical `Devbox` v5 & Guardrails

- **Canonical `SSHHost` identity:** `Devbox` v5 references a canonical `SSHHostID` from the **SSH** module instead of duplicating inline host/port/user fields (existing devboxes auto-migrate by linking/resolving their `SSHHost`). SSH hosts also support FIDO2 hardware keys (`sk-ssh-ed25519@openssh.com`, `sk-ecdsa-sha2-nistp256@openssh.com`), opt-in `forwardAgent` (default `false`), and SHA-pinned / allowlisted `ProxyCommand` templates (`aws ssm start-session`, `cloudflared access ssh`, `ssh -W`) wrapped in Windows `JobObject` cleanup.
- **Fail-closed SHA-256 trust pinning (`trusted_remotes`):** before any remote SSH execution (`CheckRemoteStatus`, `ControlRemoteService`, `GetRemoteLogs`, `StreamRemoteLogs`, `StartRemoteTunnels`), `dev0` computes the SHA-256 of the canonical **Devbox v5** spec — including **`env`** and **`sshHostFingerprint`** so environment or SSH host-key changes invalidate trust automatically until you explicitly re-trust the devbox. Legacy `TrustSSHHostKey` is retired in `v9.0.0` (challenge-only TOFU), and `-R` tunnel `localAddr` is loopback-only by default.
- **Production confirmation guard (`confirmProd`):** devboxes with `env` set to `"prod"` or `"production"` block service control and tunnel activation unless you explicitly confirm (`confirmProd = true` or `--confirm-prod`). `config.remotes.allowAutoTunnel` **strictly never** auto-tunnels `production` devboxes.
- **Declared-service allowlist & POSIX single-quoting:** unit names must match `^[a-zA-Z0-9][a-zA-Z0-9._:@-]{0,127}$` and are quoted via `ShellQuote`. Only `status`, `start`, `stop`, and `restart` actions are allowed.

## Supported Supervisors

| Supervisor | List Command | Control Command | Logs / Live Stream |
| --- | --- | --- | --- |
| `systemd` | `systemctl --user list-units --type=service --all --no-pager --no-legend --plain` | `systemctl --user <status\|start\|stop\|restart> [--no-pager] -- '<unit>'` | `journalctl --user -u '<unit>'` (snapshot & `-f` live stream) |
| `supervisord` | `supervisorctl status` | `supervisorctl <status\|start\|stop\|restart> '<unit>'` | `supervisorctl tail` (snapshot & `-f` live stream) |
| `docker-compose` | `docker compose ps --format json` | `docker compose <ps\|start\|stop\|restart> '<service>'` | `docker compose logs --no-color` |
| `pm2` | `pm2 jlist` | `pm2 <describe\|start\|stop\|restart> '<app>'` | `pm2 logs --nostream` |

Source: [`internal/remote/services.go`](../../internal/remote/services.go) and [`internal/remote/logs.go`](../../internal/remote/logs.go). `FuzzRemoteSupervisors` fuzzes all 4 supervisor parsers and command builders.

## Bounded, Redacted Logs & Live Streaming

`GetRemoteLogs` (snapshot) and `StreamRemoteLogs` / `StopRemoteLogStream` (live `-f` multiplexed onto `logs:live` under source `remote:<id>:<unit>`, max `4` concurrent streams, `250 ms` batching) enforce hard caps and `store.Redact` scrubbing before returning output to the UI:

| Limit | Value | Constant |
| --- | --- | --- |
| Default lines | `200` | `DefaultLogLines` |
| Maximum lines | `2000` | `MaxLogLines` |
| Maximum raw bytes | `256 KiB` | `MaxLogBytes` |
| Maximum single line length | `8192` bytes | `MaxLogLineBytes` |

## Loopback-Only Tunnel Matrix & Auto-Tunneling

Each devbox can declare local-to-remote port forwards (`tunnels`):

```json
{
  "name": "postgres",
  "bindAddr": "127.0.0.1",
  "localPort": 15432,
  "remoteHost": "127.0.0.1",
  "remotePort": 5432
}
```

- **Loopback binds only:** `bindAddr` accepts only `127.0.0.1`, `::1`, or `localhost`.
- **Conflict detection & port bounds:** detects duplicate `(bindAddr, localPort)` bindings and enforces `1–65535`.
- **Opt-in `allowAutoTunnel`:** when `remotes.allowAutoTunnel: true` in `config.json`, trusted non-production devbox tunnels start on attach and surface active tunneled DB/Redis endpoints directly in **Databases** and **Redis**. Production devboxes always require interactive confirmation.

## Configuration (`config.json` v10 & `.dev0.json` v10)

Global defaults in `%AppData%\dev0\config.json` (`schemaVersion: 10`):

```json
{
  "remotes": {
    "defaultTimeoutSec": 30,
    "allowAutoTunnel": false
  }
}
```

Workspace binding inside `<project>\.dev0.json` (`schemaVersion: 10`) lands untrusted on sync until SHA-256 approved:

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

## CLI Commands (`--cli remote`)

```powershell
dev0.exe --cli remote list
dev0.exe --cli remote trust staging-eu
dev0.exe --cli remote revoke staging-eu
dev0.exe --cli remote status staging-eu
dev0.exe --cli remote service staging-eu php-fpm.service restart
dev0.exe --cli remote service prod-eu nginx.service restart --confirm-prod
dev0.exe --cli remote tunnels up staging-eu
dev0.exe --cli remote tunnels down staging-eu
dev0.exe --cli remote tunnels up prod-eu --confirm-prod
```
