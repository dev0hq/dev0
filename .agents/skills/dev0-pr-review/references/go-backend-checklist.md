# Go, Wails v3, Security & Packaging Checklist

Apply to `*.go`, `go.mod`, `go.sum`, `main.go`, `build/windows/**`, and `.github/workflows/**`.

## Architecture & repo invariants

- **Internal import DAG (`.golangci.yml` `depguard` + `TestArchInternalImportBoundaries`):**
  - Packages outside `internal/app` must never import `internal/app`.
  - Foundation packages (`internal/fsutil`, `internal/registry`, `internal/winproc`) must not
    import any other `internal/*` package.
  - No import cycles between `internal/*` packages.
- **OS build-tag symmetry (`TestArchWindowsOtherPairs`):**
  - Every `*_windows.go` must have a matching `*_other.go` stub (and vice versa) with matching
    exported/package-level signatures so non-Windows builds stay clean.
- **Module contract (`TestArchModuleIDsMatchFrontend`):**
  - Every backend module in `builtinModules()` (`internal/app/modules.go`) must match a directory
    `frontend/src/modules/<id>/` 1:1.
  - Check optional interface implementations in `internal/app/module.go` (`Migrator`, `Starter`,
    `Bootstrapper`, `ProfileSection` / `ProfileBundleContributor`, `CLIProvider`, `RPCBinder`,
    `ConfigAware`) — e.g., background goroutines in `Starter.Start(ctx)` must stop when `ctx` cancels
    and clean up in `Close()`.
  - Guard RPC and cross-module entry points when a module can be disabled (`moduleDisabledError`).
- **Atomic writes & bounded reads (`TestArchNoRawWriteFileOutsideScaffolding`):**
  - Config/state writes must use `fsutil.WriteAtomicTemp` (not `os.WriteFile`; only scaffolding
    files are allowlisted).
  - Prefer `fsutil.ReadFileCapped` / `fsutil.ReadDirCapped` and `winproc.CappedBuffer` when reading
    logs, subprocess output, or user-selected files.
- **Naming (`TestArchFileNaming`):** Lowercase `snake_case` dirs under `internal/`; `snake_case.go` files.

## Security (highest priority)

- **No elevated GUI:** The GUI process never runs elevated. Privileged operations (e.g., hosts file
  writes) must live behind explicit one-shot CLI flags in `main.go` (like `--sync-hosts`).
- **Secrets handling:** Never store tokens, SSH passwords, DB/Redis passwords, or API keys in
  `config.json`, SQLite, CLI args, error strings, or logs. Use `store.SecretStore` (Windows
  Credential Manager). Verify `.gitleaks.toml` rules (`dev0-hardcoded-dsn-password`,
  `dev0-json-secret-value`) are not bypassed.
- **Path traversal & symlink safety:** Any path arriving from Wails RPC, config import, HTTP
  handler, archive extraction, or log tailing must be validated with `internal/app/security.go`
  helpers (`isUNCOrDevicePath`, `canonicalPath`, `isPathWithin`, `rejectSymlink`,
  `validateDirInRoots`, `validateTailLogPath`, `validateRegularFilePath`, `validateSafeDir`).
- **URL & command injection:**
  - External URLs opened or fetched must pass `validateHTTPURL` (only `http`/`https`).
  - `exec.Command` / `exec.CommandContext`: pass args as separate slice elements (never `cmd /c`
    or shell concatenation with user/site/branch input). Check for unvalidated flags (`--`
    separator where appropriate) and prefer `exec.CommandContext`.
  - Use `internal/winproc` helpers (`ConfigureHiddenWindow`, `ConfigureHiddenProcessGroup`,
    `JobObject`) so child processes never flash consoles or leak on exit.
- **Downloads & updates:** Runtime downloads must verify SHA-256 checksums; updater verification
  must stay fail-closed when public key is configured (`UpdaterPublicKeyBase64`).
- **SQL & Redis safety:**
  - Parameterized SQL queries only (never `fmt.Sprintf` with values); quote identifiers strictly per
    dialect when dynamic table/column names are unavoidable.
  - Cross-dialect SQL validators (e.g., `ValidateWhereClause`) must fail closed on backslashes inside single-quoted literals — never treat `\'` as an escape, since SQLite/Postgres treat `\` literally while MySQL escapes `'` (`''` is the portable escape).
  - Respect `internal/db/guard.go` (production guard) and Redis safe-mode / cursor-based `SCAN`
    (never `KEYS *` on user databases).
- **SSH safety:** Preserve TOFU `known_hosts` verification (`encodeTOFUError` /
  `ssh.ErrHostKeyUnknown`), never disable host key checking silently.
- **Sensitive paths (`CODEOWNERS`):** Give extra scrutiny to `main.go`, `go.mod`, `go.sum`,
  `build/Taskfile.yml`, `build/windows/Taskfile.yml`, `build/windows/installer/`, `.github/`,
  `.gitleaks.toml`, `internal/app/security.go`, `internal/config/`, `internal/vhosts/`,
  `internal/store/`, `internal/downloader/`, and `internal/db/guard.go`.

## Correctness, resources & linters

- **Static checks mirrored from `.golangci.yml`:**
  - `bodyclose` — always `defer resp.Body.Close()` after checking `err == nil`.
  - `rowserrcheck` — check `rows.Err()` after every `rows.Next()` loop (especially `internal/db`
    and `internal/store`).
  - `sqlclosecheck` — close `*sql.Rows` and `*sql.Stmt` with `defer`.
  - `errorlint` — use `%w`, `errors.Is`, and `errors.As` instead of `==` or bare type assertions.
  - `copyloopvar` — no stale loop-variable capture bugs.
- **Concurrency & lifecycle:** Check mutex coverage on shared maps/slices (especially across Wails
  RPC goroutines, watchers, PTY readers, and tray handlers), context cancellation propagation, and
  goroutine/handle/file descriptor leaks on error paths or `Close()`.
- **Wails v3 bindings:** New or modified exported methods on `<Domain>API` / `ShellAPI` /
  `RuntimeAPI` (or their parameter/return structs) require regenerated bindings under
  `frontend/bindings/` (`wails3 generate bindings -ts -d frontend/bindings`).
- **SQLite migrations:** Versioned DDL via `store.Migration` / `ApplyModuleMigrations` must be
  forward-safe on existing user DBs (defaults for `NOT NULL` columns, indexes on new lookup/FK
  columns, no destructive rewrites without backup).
- **Profile export/import:** Check `ProfileSection` / `ProfileBundleContributor` backward
  compatibility with existing plain and encrypted profile bundles (`internal/config/encrypted.go`).
- **Error hygiene:** Return clear, contextual errors (never swallow silently with `_ = err` unless
  explicitly justified on cleanup). Do not leak secrets or raw stack traces in UI-bound errors.
- **Dependencies (`go.mod` / `go.sum`):** Question new dependencies, check license/maintenance,
  and flag known vulnerable versions (`govulncheck` runs only in `release.yml`, not `ci.yml`).

## Packaging & CI workflows

- **`build/windows/installer/dev0.nsi`:** Must remain per-user (`HKCU`, no admin prompt), clean up
  binaries/shortcuts/uninstall entry, and keep `APP_VERSION` / `APP_FILE_VERSION` overrides intact.
- **`.github/workflows/release.yml`:** Never remove the Chocolatey step that adds NSIS to
  `$env:GITHUB_PATH`; keep `DEV0_UPDATER_PUBKEY` injection fail-closed, `SCOOP_BUCKET_TOKEN`
  passed via `env:` (never interpolated in scripts), prerelease detection (`contains(github.ref_name, '-')`)
  skipping Scoop updates, and `SHA256SUMS.txt` lowercase hex format.
- **`.github/workflows/*.yml`:** Check minimal `permissions:`, `persist-credentials: false`,
  checksum verification for downloaded tools, and no secret interpolation directly in `run:` scripts
  (pass via `env:`). For inline `pwsh` blocks, flag backtick-continued `.Method(...)` calls and
  verify syntax with `[System.Management.Automation.Language.Parser]::ParseInput(...)`.
- **Windows `.syso` files:** Flag any root `*.syso` file missing `_windows_<arch>` build-constraint
  suffixes (causes cross-OS link failures on Linux `arm64` and macOS).
- **Release vs. feature PRs:** Do not bump version strings outside release PRs; release PRs must
  update all 5 version locations (`internal/app/app.go`, `frontend/src/lib/version.ts`,
  `build/windows/info.json`, `build/windows/wails.exe.manifest`, `build/windows/installer/dev0.nsi`)
  plus `CHANGELOG.md`.
- **Deep subsystem rules:** Whenever touching `internal/<subsystem>/`, also apply
  [subsystems-checklist.md](./subsystems-checklist.md).
