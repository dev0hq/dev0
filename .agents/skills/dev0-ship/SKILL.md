---
name: dev0-ship
description: >-
  End-to-end delivery and release workflow for github.com/dev0hq/dev0. Use when
  implementing a new feature, bug fix, docs update, or preparing and publishing
  a release (branching, verification, signed commits, PR creation, CI handling,
  and tag/release/Scoop checks).
---

# dev0 Delivery & Release Workflow

Follow this five-phase runbook for every change in `dev0hq/dev0`. It mirrors
`.github/workflows/{ci,pr-hygiene,release,pages}.yml`, `lefthook.yml`, and
`.github/rulesets/{main-protection,release-tags}.json`.

## Phase 1 — Branch & Scope

1. Inspect remote state and start from up-to-date `origin/main`:
   ```powershell
   git fetch origin main
   git status --short
   git checkout -b <type>/<slug> origin/main
   ```
   - Valid `<type>` values (enforced by `lefthook.yml`): `feat`, `fix`, `docs`, `refactor`, `chore`, `test`, `perf`, `ci`.
   - Never commit directly on `main` and never push new work onto an already-merged branch.
2. Confirm scope against `AGENTS.md` and `DESIGN.md` (and check open PRs first if touching shared files or workflows).

## Phase 2 — Implement

1. Follow the extension points in `AGENTS.md`:
   - Local service: `ServiceManifest` JSON in `services.d/` or `BuiltInServices()` in `internal/config/services.go`.
   - DB driver / Git host / share provider: register in `registry.Registry[T]`.
   - Full-stack module: `internal/app/mod_<id>.go` + `builtinModules()` + `frontend/src/modules/<id>/`.
   - Existing module RPC method: export on `<Domain>API`, regenerate bindings with `wails3 generate bindings -ts -d frontend/bindings`, mirror types in `frontend/src/lib/types.ts`, wrap in `frontend/src/modules/<id>/api.ts`.
2. Enforce repo invariants:
   - Keep `internal/app` imports out of subsystems; keep `internal/fsutil`, `internal/registry`, and `internal/winproc` pure (`.golangci.yml` `depguard`).
   - Pair OS-specific code as `*_windows.go` / `*_other.go`.
   - Store secrets in `store.SecretStore` (Windows Credential Manager) only — never in JSON, SQLite, or logs.
   - Never elevate the GUI process; isolate privileged operations into one-shot CLI flags in `main.go`.
   - Use CSS tokens from `frontend/src/styles/tokens.css` (dark, light, compact); never add Tailwind or hardcoded hex colors.
3. Update user-facing docs in `docs/` (and `CHANGELOG.md` under `[Unreleased]` for notable changes). Do **not** bump version strings during normal feature PRs.

## Phase 3 — Verify (CI Parity)

Run checks matching every layer touched:

- **Go (`*.go`, `go.mod`, `go.sum`):**
  ```powershell
  gofmt -l .
  go vet ./...
  golangci-lint run --timeout=5m
  go test ./...
  go build -tags server -o build/bin/dev0-server-ci.exe .
  ```
  Keep dependencies pure-Go (`CGO_ENABLED=0` clean across Windows, Linux, and macOS); verify `GOOS=linux` and `GOOS=darwin` `go vet -tags purego ./internal/...` when adding drivers or system packages.
- **Frontend (`frontend/**`):**
  ```powershell
  cd frontend
  npm run format:check
  npm run lint
  npm run lint:css
  npm run check
  npm test
  npm run build
  cd ..
  ```
- **RPC / Wails / desktop changes:** regenerate bindings (`wails3 generate bindings -ts -d frontend/bindings`) and compile `go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .`.
- **Windows `.syso` resource files (cross-platform safety):** Never commit an unconstrained root `dev0.syso` (Go links it as `000000.o` on macOS/Linux). Always scope as `dev0_windows_amd64.syso` and `dev0_windows_arm64.syso`, regenerate both after `bump-version.mjs`, and verify `go list -f '{{.SysoFiles}}' .` returns `[]` for `GOOS=linux`/`darwin` and only the matching file for `windows/amd64` and `windows/arm64`.
- **Workflow `pwsh` blocks:** Validate any edited inline PowerShell blocks in `.github/workflows/*.yml` with `[System.Management.Automation.Language.Parser]::ParseInput(...)` before committing.
- **Docs / GitHub Pages (`docs/**`):**
  ```powershell
  cd docs
  npm audit
  npm run docs:build
  cd ..
  ```
  Visually check UI or docs changes in both dark and light modes (and mobile width for docs) with zero console errors, 404s, or layout shift.
  When verifying in isolated git worktrees without `node_modules`, use temporary directory junctions and remove them (along with `frontend/dist`, `docs/.vitepress/{dist,cache}`, and `build/bin`) before committing.
- **Secret scan (if installed locally):** `gitleaks protect --staged --redact --no-banner --config=.gitleaks.toml`.

## Phase 4 — Commit, Push & PR

1. Confirm no generated artifacts are staged (`frontend/dist`, `build/bin`, `docs/.vitepress/dist`, `docs/.vitepress/cache`, `node_modules`).
2. Create atomic **signed** Conventional Commits (`<type>(optional-scope): <summary <= 72 chars>`):
   ```powershell
   git commit -S -m "feat(sites): describe change concisely"
   ```
   Verify signature if needed with `git log -1 --show-signature --oneline`.
   If GPG pinentry cache expires during long multi-wave runs, never push unsigned commits to `main`; unlock GPG (`echo ok | gpg --clearsign`), re-sign with `git rebase --exec "git commit --amend --no-edit -S" <last-signed-sha>`, and verify `100%` `G` via `git log --format="%h %G? %s" origin/main..HEAD` before pushing.
3. Push safely in PowerShell 5.1 (never combine `$ErrorActionPreference = 'Stop'` with `2>&1` on `git push` or `git tag -v`; check `$LASTEXITCODE`):
   ```powershell
   git push -u origin <type>/<slug>
   ```
4. Open a PR targeting `main` (squash-merge title must match Conventional Commits). If using an agent without interactive PR creation forms, generate a properly URL-encoded compare URL using single-quoted PowerShell here-string (`@' ... '@ | node`) with `encodeURIComponent`.
5. Note CI behavior:
   - PRs touching only `docs/*`, `*.md`, or `.github/workflows/pages.yml` skip `frontend` and `verify-windows` while still passing the required `verify` check.
   - Code or workflow PRs run the full pipeline (`frontend`, `verify-windows`, `verify`, and `hygiene`).

## Phase 5 — Review, Merge & Release

1. Review every PR (and re-review after updates) with [`.agents/skills/dev0-pr-review/SKILL.md`](../dev0-pr-review/SKILL.md), then address CI or review findings with atomic signed commits on the same PR branch and re-verify affected layers before pushing.
2. Once merged, sync local `main`:
   ```powershell
   git checkout main
   git fetch origin main
   git merge --ff-only origin/main
   ```
3. Cut releases **only** at release boundaries defined in `RELEASING.md` (`## Release Cadence`):
   - **Multi-wave delivery:** When building toward a single target release (e.g., `v5.0.0` or `v6.0.0`), stack verified waves locally under `CHANGELOG.md` `[Unreleased]` without pushing or cutting intermediate `v*` tags; tag and push only the final target version once every gate passes.
   - **Docs/website:** deployed automatically by `.github/workflows/pages.yml` on merge to `main` — no tag required.
   - **Software releases:** follow the full checklist in `RELEASING.md` (bump all 5 version files + `CHANGELOG.md` + review/update `README.md` via PR, sweep all active docs — `docs/guide/*.md`, `docs/configuration.md`, `docs/reference/{cli,benchmarks}.md`, `docs/.vitepress/theme/components/WorkbenchHome.vue`, and `AGENTS.md` — for stale `schemaVersion`, protocol versions, fuzz counts, and footprint numbers while leaving historical `docs/migration/v*-to-v*.md` untouched, run `govulncheck` + `npm audit --omit=dev --audit-level=high` for shipped deps when unfixable linter dev-deps are tracked by `security-audit.yml`, merge, create signed annotated tag `vX.Y.Z`, push tag).
   - **Post-tag verification:** confirm all 6 OS/arch jobs (`windows`/`macos`/`linux` × `amd64`/`arm64`) pass, the GitHub Release includes `dev0` + `dev0d` archives/installers, 6-platform Ed25519ph `manifest.json`, `sbom.cdx.json`, and `SHA256SUMS.txt`, and `dev0hq/scoop-bucket` `bucket/dev0.json` matches both `dev0.exe` and `dev0d.exe` SHA-256 hashes (for non-prerelease tags).
   - **Note on `release.yml`:** Windows Chocolatey steps must keep adding NSIS to `$env:GITHUB_PATH`; never remove that step.

## Hard Guardrails

- Never force-push `main`, and never delete or rewrite a published `v*` tag (cut a new patch tag instead).
- Never commit an unconstrained root `*.syso` file without `_<goos>_<goarch>` suffix.
- Never echo, store, or pass pasted tokens/secrets into commands or files.
- Never commit `frontend/dist/`, `build/bin/`, or `docs/.vitepress/dist/`.
- Ask for confirmation before destructive actions (deleting remote tags/branches, resetting history, uninstall/data removal).
- Stop after three failed fix attempts on the same error and name the doubtful assumption.
