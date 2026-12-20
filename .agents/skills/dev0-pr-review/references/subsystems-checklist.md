# Subsystem Bug-Pattern Checklist (`dev0`)

Apply the matching section whenever a PR touches files inside `internal/<subsystem>/` or its
corresponding `internal/app/mod_<id>.go`. These patterns reflect real invariants in `dev0`.

## `internal/services/` (daemon lifecycle, watchers, probes)

- **Orphan child processes:** Every spawned daemon must attach to `winproc.JobObject` /
  `ConfigureHiddenProcessGroup` and be torn down cleanly on `Stop`, restart, and app quit (no
  surviving background `mysqld`, `php-cgi`, `nginx`, or `redis-server` processes).
- **Port-conflict & restart races:** Check locking across concurrent `Start`, `Stop`, `Restart`,
  `StartAll`, and `ReloadManifests` calls; ensure failed starts release state/PID tracking and
  reset status accurately instead of sticking on `starting`.
- **Watcher leaks (`watchers.go`):** Per-site watchers must stop promptly when a site is removed,
  a service stops, or `ctx` cancels — never leak polling goroutines or open handles.
- **Health probes & arg templating (`probes.go`):** Validate templated binary paths and arguments
  against shell/flag injection and ensure probe HTTP/TCP dials carry timeouts and close bodies/conns.
- **Windows/other parity:** Keep `syswin_windows.go` and `syswin_other.go` signatures aligned.

## `internal/vhosts/` (hosts sync, Nginx/Apache, TLS, UAC elevation)

- **Hosts file safety (`hosts.go`):** Preserve fenced `# BEGIN DEV0` / `# END DEV0` markers,
  idempotency, `ValidateDomain`, `config.ValidateLoopbackBindAddress`, `maxHostsBytes` read cap,
  `.dev0.bak` backup, and `fsutil.WriteAtomicTemp`. Never clobber user lines outside the fence.
- **Minimal UAC surface (`elevate_windows.go`):** `RunElevatedHelper` must strictly allowlist
  explicit single-purpose flags (`--sync-hosts` only unless intentionally approved), pass
  `windows.EscapeArg(arg)`, close `sei.hProcess` via `defer windows.CloseHandle`, handle
  `WAIT_TIMEOUT`, and never run the main GUI elevated.
- **Nginx/Apache generation (`nginx.go`, `write.go`, `cmd.go`):** Escape/validate domains, paths,
  and ports before interpolating into server blocks; keep atomic writes and backup/rollback on
  invalid config test (`nginx -t` / `httpd -t`).
- **Local CA & leaf TLS (`tls.go`):** Trust must stay per-user (`certutil -user`), never silently
  modify machine root store; check private key file permissions, SAN matching, expiry, and renewal.
- **`.env` & discovery (`env.go`, `discovery.go`):** Never log `.env` secret values; bound directory
  traversal depth and cap file reads (`fsutil.ReadFileCapped`).

## `internal/pty/` & `internal/ssh/` (ConPTY, SSH, SFTP, port forwards)

- **ConPTY lifecycle (`internal/pty/`):** Check pipe closure ordering and buffered reads to avoid
  deadlocks on exit/resize; guarantee child shells terminate when a tab closes or app quits.
- **TOFU & `known_hosts` (`internal/ssh/known_hosts.go`):** Keep `validateKnownHostsLine` strict
  (reject `@` markers, wildcards `*?!`, multi-host lines, CRLF), keep `pendingChallenges` capped
  with TTL and one-shot deletion on trust, and never silently bypass host-key verification.
- **SFTP safety (`internal/ssh/sftp.go`):** Check `path.Clean` usage, symlink/traversal handling on
  downloads/uploads, capped reads (512 KiB limit for inline text editing), and proper `sftp.Client`
  / file handle closure on retry (`withSFTP` / `resetSFTP`).
- **Client, keepalive & tunnels (`client.go`, `tunnel.go`, `pty.go`):** Guard shared maps under
  `m.mu`, ensure evicted/closed clients cancel keepalive goroutines and local listener sockets, and
  check `entry.closed` transitions under `entry.sftpMu` to avoid double-close or stale cache hits.

## `internal/db/` (MySQL, PostgreSQL, SQLite, dump/import, guard)

- **Guard bypasses (`guard.go`):** Any change to `scanAndSplitSQL`, `validateStatement`,
  `readOnlyBlockedVerbs`, `safeModeBlockedVerbs`, `isWritePragma`, `EXPLAIN ANALYZE`, CTE
  inspection, or `InjectPagination` is security-critical. Test edge cases: dollar-quoted strings,
  escaped quotes, nested parens, schema-qualified `PRAGMA main.writable_schema(ON)`, `#` / `--` /
  `/* */` comments, multi-statement `;`, and unclosed literals (must fail closed).
- **SQL injection & identifier quoting:** Parameterize all values; quote table/schema/column names
  per dialect (MySQL backticks, Postgres double quotes, SQLite) with embedded quote escaping.
- **Large dump/import memory safety (`dump.go`, `import.go`, `backup.go`):** Stream rows/files
  instead of buffering entire databases in RAM; write backups atomically and check `rows.Err()`
  plus `defer rows.Close()`.
- **Schema diff & editor (`diff.go`, `editor.go`):** Confirm row edits require primary-key / unique
  criteria (no accidental multi-row updates) and honor read-only / Safe Mode locks.

## `internal/redisx/`

- **Never use blocking `KEYS *`:** Keep cursor-based `SCAN` with bounded batch counts
  (`maxRedisScanItems`).
- **Read/output caps:** Preserve `maxRedisStringBytes`, `maxRedisPrettyBytes`, and
  `maxRedisOutputBytes` so huge values cannot freeze the WebView.
- **TLS & pool hygiene (`resolveRedisTLS`):** Preserve TLS >= 1.2 for non-loopback non-SSH
  connections; verify pool eviction respects `maxRedisPools` and `redisPoolIdleTTL` without leaking
  clients or bypassing SSH dialing (`DialFunc`).

## `internal/downloader/`

- **SSRF protection (`validateHTTPSURL`, `newSafeHTTPClient`):** Keep HTTPS-only enforcement,
  userinfo rejection, disallowed-IP filtering (loopback, private, link-local, multicast,
  unspecified, CGNAT `100.64.0.0/10`), redirect host allowlisting, and redirect cap (`maxRedirects`).
- **Checksum & zip-bomb limits:** Require valid 64-char hex SHA-256 (`parseSHA256Hex`); preserve
  `maxArchiveBytes`, `maxZipEntries`, `maxZipFileBytes`, `maxZipTotalBytes`, and zip-slip path
  containment checks on extraction.
- **Service ID validation:** Reuse `ValidateServiceID` (`^[a-z0-9][a-z0-9_-]{0,31}$`) before
  building filesystem paths.

## `internal/config/`

- **Encrypted profile bundles (`encrypted.go`):** Preserve `scrypt` parameters (`N=32768, r=8, p=1`),
  AES-256-GCM nonce/salt lengths, `minEncryptPassphraseLen`, `maxEncryptedBlobBytes`, `defer clear(key)`,
  and envelope `version` backward compatibility.
- **Secrets exclusion:** Never add password/token/key fields to `Config` or `ServiceManifest` JSON.
- **Safe clone & loopback:** Keep `Config.Clone()` deep-copying any newly added slices/maps to avoid
  data races; enforce `ValidateLoopbackBindAddress` on local server bind addresses.

## `internal/store/`

- **SecretStore & redaction (`secrets.go`):** Store credentials strictly in Windows Credential
  Manager via `store.SecretStore` and keep opaque `NewSecretRef` IDs in SQLite. If adding a new
  secret format or regex to `Redact`, update `mayContainSecret` too — otherwise the zero-alloc
  pre-filter will silently skip redacting it! Watch Unicode case-folding edge cases (`U+017F`,
  `U+212A`).
- **SQLite migrations & queries (`store.go`, `models.go`):** Keep `module_migrations` versioned
  and additive/forward-safe, check `rows.Err()` and `defer rows.Close()`, and handle busy/locking
  errors cleanly.

## `internal/gitlocal/`

- **Safe Git invocation:** Keep `nonInteractiveGitEnv` (`GIT_TERMINAL_PROMPT=0`,
  `GCM_INTERACTIVE=never`), `safeGitConfigArgs` (`core.fsmonitor=false`, `core.hooksPath=`),
  `core.pager=cat` for read-only commands, `winproc` hidden window, explicit timeouts, and `--`
  separators before branch/path arguments so branch names like `--upload-pack=...` cannot inject flags.
- **Cache invalidation:** Changes affecting HEAD/index/dirty state must respect `gitCache`
  `headStamp`/`indexStamp` invalidation and `gitCacheMu`.

## `internal/httpclient/`

- **Redirect-downgrade protection:** `localInsecureHTTPClient` skips TLS verification **only** for
  local/loopback/`.test` hosts and refuses redirects to non-local hosts — never reuse it for public
  URLs or weaken `isLocalURL`.
- **DoS & memory caps:** Preserve `maxPrettyJSONBytes`, `maxPrettyJSONDepth`, `maxWebhookEvents`,
  and `maxWebhookBodyBytes`, and verify `defer resp.Body.Close()` on every request path.

## `internal/share/`, `mailpit/`, `phpmgr/`, `ports/`, `editors/`, `importer/`, `githost/`

- **`share/`:** Keep tunnel provider registration on `registry.Registry[T]`; terminate tunnel
  subprocesses cleanly and validate local target URLs/ports before exposing externally.
- **`mailpit/`:** Bound fetched message/body sizes; do not render raw untrusted email HTML unsafely.
- **`phpmgr/`:** Write `php.ini` patches atomically via `fsutil.WriteAtomicTemp` with backup and
  validate installed executable paths.
- **`ports/`:** Confirm `KillPortOwner` re-verifies `expectedPid` and `expectedName` (TOCTOU
  mitigation) and keep `syswin_windows.go` / `syswin_other.go` aligned.
- **`editors/`:** Pass folder paths as discrete args (no shell concatenation); keep
  `shell_windows.go` / `shell_other.go` aligned.
- **`importer/`:** Treat scanned external stack configs as untrusted (capped reads, no path
  traversal or auto-executing imported scripts).
- **`githost/`:** Keep provider read-only, fetch tokens from `store.SecretStore`, never log auth
  headers, and keep `registry.Registry[T]` registration clean.
