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

- **Privileged helpers & CA trust:** `--sync-hosts` and `--trust-ca` in `main.go` invoke isolated one-shot helpers (launched via UAC `ShellExecuteExW` in `internal/vhosts/elevate_windows.go`, never elevating the main GUI). Both validate paths with `isWithinDir` (rejecting symlinks and non-regular files); `--sync-hosts` caps payloads at `1 MiB` and enforces loopback bind addresses, and `--trust-ca` accepts only `%AppData%\dev0\certs\dev0-root-ca.crt`. The in-app `SitesAPI.TrustLocalCA()` action (`internal/app/mod_sites.go`) calls `vhosts.TrustLocalCA()` directly without UAC elevation to install the name-constrained local Root CA (default `PermittedDNSDomains: [".test"]`) into the **current user's** Windows Root store (`certutil.exe -user -addstore Root`), which displays Windows' modal confirmation dialog; `--trust-ca` executes that same `vhosts.TrustLocalCA()` function in a separate process.
- **WebView CSP & headers:** `securityHeadersMiddleware` (`main.go`) enforces `Content-Security-Policy` (`default-src 'self'`, `script-src 'self'`, `connect-src 'self'`, `object-src 'none'`, `base-uri 'none'`, `frame-ancestors 'none'`, no `unsafe-eval`), `X-Content-Type-Options: nosniff`, and `Referrer-Policy: no-referrer`.
- **Loopback-only binding:** `config.ValidateLoopbackBindAddress` (`internal/config/config.go`) restricts `bindAddress` strictly to `127.0.0.1` or `::1`. Headless `-tags server` builds also default to `127.0.0.1:8080` and have no built-in auth — never expose them publicly without TLS and authentication.
- **Encrypted single-instance IPC:** `LoadOrCreateInstanceKey()` (`internal/app/single_instance.go`) provides a 32-byte `EncryptionKey` for Wails v3 single-instance handoff payloads.
- **Service manifest sandboxing:** `internal/config/services.go` caps `services.d` manifests at `512 KiB` per file (`200` files max) and blocks protected environment overrides (`PATH`, `COMSPEC`, `PATHEXT`, `SYSTEMROOT`, `WINDIR`, `APPDATA`, `USERPROFILE`, `HOME`, `PHPRC`, `PHP_INI_SCAN_DIR`).
- **Secrets storage:** API tokens, SSH passwords, and DB credentials must stay in Windows Credential Manager (`internal/store/secrets.go`), never in `config.json`, SQLite, or logs.
- **Runtime downloads:** SHA-256 verification and archive extraction in `internal/downloader/`.
- **Updater signature verification:** When `internal/app.UpdaterPublicKeyBase64` is injected at build time (`internal/app/updater.go`), Wails v3 enforces fail-closed signature verification for updates.
- **Production guards & safe mode:** Read-only protections in `internal/db/guard.go` and `internal/redisx/`.
- **Command/shell execution:** Subprocess spawning in `internal/services/`, `internal/editors/`, `internal/pty/`, `internal/ssh/`, and `internal/share/`.
- **Build-tag boundary:** `-tags mcp` enables Wails's local MCP server for development/testing only and must never be used for release builds.

## Automated Security Checks

- `gitleaks` scans staged files locally ([`lefthook.yml`](lefthook.yml)) and PR commit ranges in [`.github/workflows/pr-hygiene.yml`](.github/workflows/pr-hygiene.yml) using [`.gitleaks.toml`](.gitleaks.toml).
- `govulncheck` and `npm audit --audit-level=high` gate releases in [`.github/workflows/release.yml`](.github/workflows/release.yml).
- Dependabot opens weekly grouped updates for Go, npm, and GitHub Actions ([`.github/dependabot.yml`](.github/dependabot.yml)).

## Threat Model & Scope

`dev0` assumes a trusted local Windows user session. Local processes running as the same OS user are outside the desktop privilege boundary, except where Credential Manager, loopback-only binds, and one-shot UAC helpers reduce blast radius.

## Supported Versions

Only the latest release on `main` receives security fixes until `v1.0.0` stabilizes.
