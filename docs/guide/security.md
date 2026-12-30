# Security & Guardrails

`dev0` is built around a trusted local Windows user session with strict boundaries to reduce blast radius from mistakes or untrusted project configs.

## Least-Privilege Execution

The main desktop GUI never runs as Administrator. Privileged hosts writes are isolated into an explicit one-shot helper flag in [`main.go`](../../main.go) launched via UAC only when triggered:

- `--sync-hosts <payload.json>`: Validates the payload is a regular non-symlink file inside `%AppData%\dev0\`, enforces a `1 MiB` size cap, requires loopback bind addresses (`127.0.0.1` or `::1`), and updates only the managed hosts block.

Local Root CA trust (**Trust CA** in **Sites**) runs non-elevated via `certutil.exe -user -addstore Root` (displaying Windows' modal confirmation dialog) so the name-constrained `.test` CA always installs into the active user's Root store.

## Safe Mode & Read-Only Guards

Safe Mode defaults to **ON** (`safeModeDefault: true`):

- **SQL (`internal/db/guard.go`):** Blocks `DROP`, `TRUNCATE`, `ALTER`, write `PRAGMA`, and `EXPLAIN ANALYZE`. Marking a connection **Read-only** additionally blocks write queries such as `UPDATE` and `DELETE`. `EXPLAIN ANALYZE` and worktree DB cloning enforce fail-closed production guards (`prod` connections strictly refuse clone/drop).
- **Redis (`internal/redisx/`):** Blocks `FLUSHDB`, `FLUSHALL`, `CONFIG`, `SHUTDOWN`, `DEBUG`, `SLAVEOF`, `REPLICAOF`, `EVAL`, `EVALSHA`, and `SCRIPT` (always use `SCAN` instead of `KEYS`). Read-only connections enforce a strict allowlist. `MONITOR` requires `confirmProd` even on read-only production connections.
- **MCP Hub (`internal/app/mcp_hub.go`, `mcp_policy_v7.go`):** Session-scoped `allow-once` / `allow-for-session` rules apply strictly in memory to exact non-production tool names and never bypass `confirmProd` or `ErrMCPNoGUIApprover`. Audit exports neutralize CSV formula injection.

## Secrets Storage

API tokens (GitHub/GitLab PATs), SSH passwords, database passwords, and scheduled encrypted backup passphrase references are stored exclusively in **Windows Credential Manager / OS keyring** via `store.SecretStore` (`internal/store/secrets.go`). Secrets and plaintext passphrases are never written to `config.json`, `dev0.db`, `.dev0.bundle`, or log files.

## WebView CSP & Loopback Binding

- **Content Security Policy:** `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'`
- **Additional headers:** `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`.
- **Loopback only:** `config.ValidateLoopbackBindAddress` restricts `bindAddress` strictly to `127.0.0.1` or `::1`.
- **Encrypted single-instance IPC:** A 32-byte `EncryptionKey` secures handoff messages between instances.
- **Daemon & plugin isolation (`dev0d` IPC v10, Plugin Protocol v9):** `dev0d` listens exclusively on a per-user SDDL-protected Windows Named Pipe or `0600` Unix socket (zero TCP listener, POSIX `SO_PEERCRED`/`LOCAL_PEERCRED` peer UID verification). Out-of-process plugins require capability-scoped session tokens (`DEV0_PLUGIN_SESSION_TOKEN`), Linux `PR_SET_NO_NEW_PRIVS` + CPU/RAM caps, mandatory Ed25519/Cosign or TOFU-pinned registries & SHA-256 pinning (unpinned self-signed fallback removed), cross-OS sandbox caps including macOS, and reject `v6` plugins cleanly.
- **Local analytics, SMTP fallback & gRPC v2 safety:** Local file SQL analytics refuses UNC paths, `..` traversal, symlinks, and files `> 64 MiB` and executes strictly read-only (`PRAGMA query_only = ON`). Built-in SMTP fallback binds strictly to loopback (`127.0.0.1`/`::1`) and skips non-loopback links during checks. gRPC v2 keeps `netguard` SSRF enforcement and `h2c` loopback restrictions strict.

## Privacy & Network Activity

`dev0` collects **no telemetry, analytics, usage metrics, or automatic crash reports**, and requires no account or cloud sync. Because `connect-src 'self'` blocks direct WebView calls, outbound traffic occurs only when you trigger or enable a feature:

| Feature | Destination | Default |
| --- | --- | --- |
| Update checks | GitHub Releases API | Off (`autoCheckUpdates: false`) |
| Runtime downloads / scaffolding | Official archive URLs (SHA-256 verified) | Manual |
| Reviews inbox | GitHub / GitLab APIs (read-only PAT) | Manual |
| Remote tools | Your configured SSH/SFTP/DB hosts, `cloudflared`/`ngrok`, URLs sent in HTTP & Webhooks | Manual |

## Reporting Vulnerabilities

Do **not** open public GitHub issues for security vulnerabilities. Report privately via [GitHub Security Advisories](https://github.com/dev0hq/dev0/security/advisories/new). See [`SECURITY.md`](../../SECURITY.md) for the full policy and automated checks (`gitleaks`, `govulncheck`, `npm audit`).
