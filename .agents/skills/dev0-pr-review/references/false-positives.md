# Intentional Exceptions & False-Positive Guide (`dev0`)

Check this list before filing a finding so reviews stay high-signal and do not flag deliberate
repository design choices.

| Looks like a bug | Why it is intentional in `dev0` | When to *still* flag it |
|---|---|---|
| `svelte/prefer-svelte-reactivity` not enforced on `new Map()` / `new Set()` | `frontend/eslint.config.js` turns it off because internal caches in views and `App.svelte` are intentionally non-reactive. | If the template actually expects UI re-renders when mutating that `Map`/`Set`. |
| `os.WriteFile` in `internal/app/mod_sites.go` or `internal/scaffold/scaffold.go` | Allowlisted in `TestArchNoRawWriteFileOutsideScaffolding` because both create brand-new user project files during scaffolding. | Any `os.WriteFile` anywhere else under `internal/`, or overwriting existing config/state files. |
| Static import of `./modules/logs/api` inside `frontend/src/App.svelte` | Allowlisted in `frontend/eslint.config.js` for the shell log drawer. | Any other static `./modules/<id>` import in `App.svelte`. |
| `localInsecureHTTPClient` with `InsecureSkipVerify: true` in `internal/httpclient/httpclient.go` | Intentionally supports self-signed local `.test` / loopback dev servers, guarded by `CheckRedirect` refusing non-local redirects. | If reused for external/public URLs, or if `isLocalURL` / `CheckRedirect` is weakened. |
| `resolveRedisTLS` returning `nil` for loopback or `conn.SSHHostID != ""` | Local loopback and in-process SSH-tunneled Redis connections do not require nested TLS by default unless configured. | If remote non-tunneled Redis disables TLS silently or skips cert verification when `TLSMode` is `verify-full`. |
| `frontend` and `verify-windows` jobs skipped in CI | `.github/workflows/ci.yml` intentionally skips them when a PR touches only `docs/**`, `*.md`, or `.github/workflows/pages.yml` (`verify` still passes). | If a code/workflow/config PR skips them, or if `verify` itself fails/hangs. |
| `govulncheck` / `npm audit` missing from `ci.yml` | Intentionally run in `.github/workflows/release.yml` only. | When a PR edits `go.mod`, `go.sum`, `frontend/package*.json`, or `docs/package*.json` — request/run them manually during review. |
| `gosec` and `noctx` commented out in `.golangci.yml` | Documented follow-up pending audit of existing `exec.Command` / `http.NewRequest` sites. | Do not nag about the commented config; *do* flag new unguarded `exec.Command` or missing request contexts in the PR diff. |
| Unpinned action tags (`@v7`, `@v8`, `@v9`) or `choco install nsis` TODOs in `.github/workflows/release.yml` | Explicitly tracked `TODO`s pending runner verification; Authenticode signing TODO is also tracked there. | If a PR adds a *new* risky third-party action, removes checksum verification, or removes the NSIS `$env:GITHUB_PATH` step. |
| `frontend/src/lib/invoke.ts` fallback returning empty/default values in browser preview | Browser preview intentionally stubs desktop-only Wails RPCs without crashing (`isDesktop()` gates real calls). | If a fallback returns fake mutating success that hides an error in desktop mode, or breaks `BootstrapPayload` shape. |
| `fallbackBoot.ts` containing sample/placeholder data | Browser-preview mock payload used only when `isDesktop()` is false. | If it contains real secrets/tokens or falls out of sync with `BootstrapPayload` / `types.ts`. |
| `//go:build` files showing unused warnings on one OS | `*_windows.go` and `*_other.go` compile separately by build tag. | If peer file is missing or signatures diverge (`TestArchWindowsOtherPairs`). |
| `max-issues-per-linter: 0` / `max-same-issues: 0` in `.golangci.yml` | Intentionally disables truncation so all lint issues surface. | Only if a PR caps or suppresses linters to hide errors. |
| `as unknown as wconfig.Config` casts in `coreApi.ts` / `api.ts` | Narrow bridge between `frontend/src/lib/types.ts` union types and generated `frontend/bindings/.../models` types. | If the cast hides a real field mismatch, missing field, or renamed type between Go and TS. |
| `docs/.vitepress/` or `frontend/bindings/` large diffs | Generated Wails bindings change whenever Go `<Domain>API` / model structs change. | Do not post line-by-line style nits inside `frontend/bindings/**`; *do* verify they match the Go diff (via `review-preflight.ps1`) and were not hand-edited. |
| `gitleaks` allowlisting `*_test.go` and `*.test.ts` | `.gitleaks.toml` excludes test fixtures from secret regexes. | Real live tokens/keys committed even inside test files are still `critical`. |
