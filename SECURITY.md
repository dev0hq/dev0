# Security Policy

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues.

Use GitHub's private reporting flow instead:
`https://github.com/dev0hq/dev0/security/advisories/new`

Include:
1. Affected version or commit hash.
2. Reproduction steps or proof of concept.
3. Impact (for example: local privilege escalation, secret exposure, arbitrary command execution, or production DB bypass).

You should receive an acknowledgment within **72 hours**. Once a fix is verified, a patch release and advisory will be published.

## Security Boundaries in `dev0`

Reports targeting these areas are highest priority:

- **Privileged helpers & CA trust:** `--sync-hosts` and `--trust-ca` in `main.go` invoke isolated one-shot helpers (launched via UAC `ShellExecuteExW` in `internal/vhosts/elevate_windows.go`, never elevating the main GUI). The in-app `App.TrustLocalCA()` action calls `vhosts.TrustLocalCA()` directly without UAC elevation to install the name-constrained local Root CA (default `PermittedDNSDomains: [".test"]`) into the **current user's** Windows Root store (`certutil.exe -user -addstore Root`), which displays Windows' modal confirmation dialog; `--trust-ca` executes that same `vhosts.TrustLocalCA()` function in a separate process.
- **Secrets storage:** API tokens, SSH passwords, and DB credentials must stay in Windows Credential Manager (`internal/store/secrets.go`), never in `config.json`, SQLite, or logs.
- **Runtime downloads:** SHA-256 verification and archive extraction in `internal/downloader/`.
- **Production guards & safe mode:** Read-only protections in `internal/db/guard.go` and `internal/redisx/`.
- **Command/shell execution:** Subprocess spawning in `internal/services/`, `internal/editors/`, `internal/pty/`, `internal/ssh/`, and `internal/share/`.

## Supported Versions

Only the latest release on `main` receives security fixes until `v1.0.0` stabilizes.
