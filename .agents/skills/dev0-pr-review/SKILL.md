---
name: dev0-pr-review
description: >-
  Thoroughly review a GitHub pull request for github.com/dev0hq/dev0 (Go, Wails v3,
  Svelte 5, TypeScript, CSS tokens, VitePress docs). Traces how each change ripples
  into files the PR did not touch (Wails bindings and module api.ts wrappers, JSON
  tags and types.ts, event/bus/data/modal names, SQLite migrations, build-tag pairs,
  CSS tokens), checks repo invariants and hygiene, builds a file+line actionable
  review list, calls out good practices, and posts results back to GitHub as inline
  and summary review comments via GitHub MCP tools. Use for every PR review in dev0,
  when asked to "review this PR", "re-review PR #N", "post review comments", or
  "does this change break anything else".
---

# dev0 PR Review

Reviews every GitHub pull request in `dev0hq/dev0` end-to-end: fetches the diff,
checks PR hygiene and repo invariants, applies stack-specific checklists, traces
cross-file impact into untouched files, and posts findings back to GitHub.

## Stack assumptions

`dev0` is a Windows-first local development workbench:

- **Backend:** Go (`go.mod` — currently `1.26.x`), Wails `v3.1.0`, SQLite (`modernc.org/sqlite`),
  Windows Credential Manager (`store.SecretStore` via `zalando/go-keyring`), MySQL/PostgreSQL/Redis
  clients, SSH/SFTP, Windows ConPTY.
- **Frontend:** Svelte `5` (runes), TypeScript, Vite, `@wailsio/runtime`, `bits-ui`, `@xterm/xterm`,
  CSS custom properties in `frontend/src/styles/tokens.css` (no Tailwind CSS).
- **Docs & packaging:** VitePress under `docs/`, NSIS installer at `build/windows/installer/dev0.nsi`,
  GitHub Actions under `.github/workflows/`.

Check `go.mod` and `frontend/package.json` for exact versions before flagging version-specific APIs.

## Local repo safety

This skill is **strictly read-only** against the user's local working copy — the user may be
actively editing a branch while this review runs.

- Never run `git checkout`, `git switch`, `git stash`, `git reset`, `git branch -f`, `git merge`,
  `git rebase`, `git pull`, or anything else that modifies the current branch, working tree, or index.
- Never create, edit, or delete any file inside the repo. This skill's only outputs are the findings
  shown to the user in chat (Phase 5) and the review/comments posted to GitHub (Phase 6).
- `git fetch` is safe (updates remote-tracking refs only). Reading files at a ref via
  `git show <ref>:<path>` or an isolated detached worktree is also safe.
- **PowerShell 5.1:** Do not use `&&` / `||` (use `;` and check `$LASTEXITCODE`). Never combine
  `$ErrorActionPreference = 'Stop'` with `2>&1` on `git` commands that write progress to stderr.

## Workflow

### Phase 0 — Setup

1. Identify the target: GitHub repo (default `dev0hq/dev0`) and PR number. Accept a PR URL,
   number, or "the PR I just opened" — ask only if genuinely ambiguous. If this PR was already
   reviewed (the user says "re-review" / "check again", or prior `dev0 Reviewer` reviews/comments
   exist), follow **Re-review workflow** below instead of redoing Phases 1–4 from scratch.
2. Inspect available GitHub MCP tools and their input schemas before calling them — look for
   `pull_request_read`, `pull_request_review_write`, `add_comment_to_pending_review`,
   `add_reply_to_pull_request_comment`, `add_issue_comment`, and `update_issue_comment`.
   If no GitHub tool is available, report that and stop rather than guessing tool names.
3. Run the read-only preflight script to create a detached worktree and automate Phase 1 hygiene,
   `TestArch*`, `gofmt`, `CODEOWNERS`, version-bump, dependency, `gitleaks`, and Wails v3 bindings
   drift checks (never switch branches in place):
   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File .agents/skills/dev0-pr-review/scripts/review-preflight.ps1 `
     -PrNumber <pr_number> -PrTitle "<pr_title>" -BranchName "<head_ref>" -TargetBranch "<base_ref>" -KeepWorktree
   ```
   Remove the worktree when Phase 3 finishes:
   ```powershell
   git worktree remove (Join-Path $env:TEMP "dev0-pr-review-pr-<pr_number>")
   ```
   (For a single-file read, `git show <head_sha>:<path>` works without a worktree. If local git
   access is unavailable, fall back to GitHub MCP `search_code` / `get_file_contents` and disclose
   partial coverage in Phase 5 and Phase 6.)

### Phase 1 — Fetch the PR & Hygiene Gate

Fetch via `pull_request_read`:
- `get` — title, body, author, state, `base.ref`/`base.sha`, `head.ref`/`head.sha`.
- `get_files` — full list of changed files (paginate if `perPage=100` is saturated).
- `get_diff` — unified diff (note hunk headers and exact `LEFT`/`RIGHT` line numbers).
- `get_commits` — commit SHAs and messages.
- `get_check_runs` — CI job status (`verify`, `hygiene`, `frontend`, `verify-windows`, Pages).

Check PR hygiene before diving into code (mirrors `lefthook.yml`, `.github/workflows/pr-hygiene.yml`,
`.github/workflows/ci.yml`, and `.github/CODEOWNERS`):

- **Target branch:** PR must target `main` (`ci.yml` and `pr-hygiene.yml` only trigger on `main`).
- **Branch name:** `<type>/<slug>` where `<type>` is `feat|fix|docs|refactor|chore|test|perf|ci`
  and `<slug>` matches `[a-z0-9._-]+` (never `main`, no uppercase, no `build/` or `revert/`
  prefixes since `lefthook.yml` rejects them, slug <= 60 chars, no trailing `.` or `..`).
- **PR title (squash-merge subject on `main`):** Conventional Commits
  `^(feat|fix|docs|refactor|chore|test|perf|build|ci|revert)(\([a-z0-9-]+\))?!?: .{1,72}$`,
  full title preferably <= 72 chars, no trailing period, no double space after colon, no `WIP`/`DRAFT`
  prefix, and `!` matches a `BREAKING CHANGE:` note in the PR body.
- **Commit messages & history:**
  - Every commit matches Conventional Commits (`<= 72` chars total, no trailing period, blank line
    between subject and body, `!` ↔ `BREAKING CHANGE:` footer consistency).
  - Signed commits required (`gpgsig` header on every commit; `hygiene` fails otherwise).
  - No merge commits inside the PR branch (`main-protection.json` enforces linear history).
  - No leftover `fixup!`, `squash!`, `amend!`, `WIP`, or empty commits, and valid `author` header.
- **Diff & file hygiene:** No leftover conflict markers (`critical`), no stray `.env` (except
  `.example`/`.sample`/`.template`), `*.bak`, `*.tmp`, `Thumbs.db`, `.DS_Store`, or `.impeccable/`
  files, no unexplained added files > 1 MiB, and flag trailing-whitespace issues from
  `git diff --check`.
- **Generated artifacts:** Flag any tracked changes under `frontend/dist/`, `build/bin/`,
  `docs/.vitepress/dist/`, `docs/.vitepress/cache/`, or `node_modules/`.
- **Version bumps:** Normal feature/fix PRs must **not** bump version strings; version bumps belong
  only in release PRs touching all 5 files via `scripts/bump-version.mjs` plus `CHANGELOG.md`.
- **Naming conventions (also enforced by `TestArchFileNaming`):**
  - Go package dirs under `internal/`: lowercase `snake_case`; Go files: `snake_case.go`.
  - Svelte components: `PascalCase.svelte`.
  - `frontend/src/lib/*.ts`: `camelCase.ts` (optional `.test.ts` / `.svelte.ts` suffix).
  - `frontend/src/styles/*.css`: `kebab-case.css`.
  - `frontend/src/modules/<id>/`: lowercase `kebab-case` dir with `index.ts`, `api.ts`, `View.svelte`.
- **Sensitive paths (`CODEOWNERS`):** Give extra security scrutiny to changes under `main.go`,
  `go.mod`, `go.sum`, `build/Taskfile.yml`, `build/windows/Taskfile.yml`,
  `build/windows/installer/`, `.github/`, `.gitleaks.toml`, `internal/app/security.go`,
  `internal/config/`, `internal/vhosts/`, `internal/store/`, `internal/downloader/`,
  `internal/db/guard.go`, `frontend/src/lib/invoke.ts`, and `SECURITY.md`.
- **CI awareness:** Note failing or skipped check runs (`docs/*`, `*.md`, `.github/workflows/pages.yml`
  legitimately skip `frontend` and `verify-windows` while still running `verify`).
- **Dependency vulnerability trigger:** `ci.yml` does **not** run `govulncheck` or `npm audit`
  (they only run in `release.yml`). Whenever `go.mod`, `go.sum`, `frontend/package.json`,
  `frontend/package-lock.json`, `docs/package.json`, or `docs/package-lock.json` changes, run
  `govulncheck ./...` / `npm audit --audit-level=high` inside the detached worktree (if installed)
  or explicitly flag that they must be checked before release.
- **Release PRs vs. normal PRs:** If any of the 5 version files change (`scripts/bump-version.mjs`
  targets: `internal/app/app.go`, `frontend/src/lib/version.ts`, `build/windows/info.json`,
  `build/windows/wails.exe.manifest`, `build/windows/installer/dev0.nsi`), confirm all 5 match the
  same version and `CHANGELOG.md` moved `[Unreleased]` cleanly. For prereleases (`-alpha`/`-beta`/
  `-rc`), confirm Scoop auto-update skip logic in `release.yml` stays intact.
- **PR template:** Check whether `## Verification` / screenshots (for UI changes in dark, light, and
  compact modes) are missing where relevant (`nit`).

Flag hygiene defects as `nit` or `warning` (`critical` for secrets or compromised build/release steps).

### Phase 2 — Per-file technology review

#### Large-PR triage & parallel passes
- Skip line-by-line review of lockfiles (`package-lock.json`, `go.sum`) and verified
  `frontend/bindings/**` (rely on the preflight drift check instead — never spam style nits there).
- Check [references/false-positives.md](./references/false-positives.md) before flagging intentional
  `dev0` patterns (`Map`/`Set` reactivity, allowlisted `os.WriteFile`, `App.svelte` importing
  `logs/api`, docs-only CI skips, local TLS-skip client, etc.).
- When a PR exceeds **~400 changed lines** (or spans Go + frontend + workflows), split the review
  across parallel read-only subagents (1: Go & subsystems, 2: Frontend/CSS/docs, 3: Cross-file
  impact & `CODEOWNERS` security) inside the shared detached worktree, then deduplicate and
  verify every cited line before Phase 5.

Apply every matching checklist (a file can hit more than one):

| Changed path / pattern | Checklist |
|---|---|
| `*.go`, `go.mod`, `go.sum`, `main.go`, `build/windows/installer/*`, `.github/workflows/*` | [references/go-backend-checklist.md](./references/go-backend-checklist.md) |
| `internal/{services,vhosts,pty,ssh,db,redisx,downloader,config,store,gitlocal,httpclient,share,mailpit,phpmgr,ports,editors,importer,githost}/**` or paired `internal/app/mod_*.go` | [references/subsystems-checklist.md](./references/subsystems-checklist.md) |
| `frontend/**` (`*.svelte`, `*.ts`, `*.js`, `*.css`, `eslint.config.js`, `.stylelintrc.json`), `docs/**` | [references/frontend-checklist.md](./references/frontend-checklist.md) |
| `frontend/bindings/**` | Verify drift check passed and files were not hand-edited |
| Anything that looks suspicious | [references/false-positives.md](./references/false-positives.md) |

Also check test coverage: behavior changes and bug fixes should add or update targeted Go tests
(`*_test.go`) or frontend tests (`frontend/src/lib/lib.test.ts` or module unit tests). For every
touched `CODEOWNERS` path, include an explicit exploit/failure-scenario check in your notes (even
if clean: "checked — no issue found").

### Phase 3 — Cross-file impact (the highest-value phase)

Read [references/cross-file-impact.md](./references/cross-file-impact.md) before starting.
Extract every changed **contract symbol** from the diff (exported Go `<Domain>API` methods, JSON
struct tags, `ModuleManifest` / module IDs, `EventsEmit` / `ctx.emit` / `ctx.setData` / modal IDs,
SQLite schema/migrations, `config.Config` / `ServiceManifest` fields, CSS `--token` names,
`_windows.go`/`_other.go` peers, CLI flags, version strings), search the **entire** detached
worktree with `rg`, subtract files already modified in this PR, and file every remaining stale
reference against its **usage site**, not the changed file.

Never skip Phase 3 just because the diff looks self-contained.

### Phase 4 — Compile findings

Build two separate lists:

1. **Issues** — each with: `path:line` (or range), severity, category, a 1–3 sentence description
   of what is wrong and why it matters, and a concrete fix.
   - `nit` — style, naming, PR template/docs polish, minor consistency. **Cap at 5 nits per PR**
     (group additional ones into one bullet if needed) so real bugs stay visible.
   - `suggestion` — better pattern or simplification, not a bug.
   - `warning` — likely bug, race, resource leak, perf issue, missing edge case, CI/hygiene failure,
     or stale cross-file reference causing degraded behavior.
   - `critical` — security flaw (command injection, path traversal, leaked secret, elevated GUI,
     missing TLS/checksum verification), data loss/corruption, broken build/release, or broken
     feature across files.
   Cross-file impact findings are almost never `nit`.
2. **Evidence & anti-hallucination rule:** Every `warning` and `critical` finding must cite an
   exact verified `path:line`, a concrete failure scenario, and the caller/definition you actually
   checked. Move unverified hunches into a separate **Questions to confirm** section instead of
   filing them as blocking comments.
3. **Good practices observed** — kept strictly separate (never inline comments; summary body only).

### Phase 5 — Confirm before posting

Present the full findings list (issues + good practices + proposed review event: `APPROVE`,
`REQUEST_CHANGES`, or `COMMENT`) to the user first. Default to **not** auto-posting — wait for
explicit confirmation ("post these", "looks good, post it") before calling any GitHub write tool.
If the user explicitly asked to post automatically in the current prompt/session, skip the pause.

Recommended review event (when posting):
- Any unresolved `critical` → `REQUEST_CHANGES` (or `COMMENT` when reviewing your own PR, since
  GitHub forbids self-approval and self-`REQUEST_CHANGES`).
- Only `warning` / `suggestion` / `nit` → `COMMENT` (or `REQUEST_CHANGES` if the user asks).
- Zero `critical` and zero `warning` (and required CI checks green) → `APPROVE` (if not the PR author).

### Phase 6 — Post to GitHub

Read [references/github-posting.md](./references/github-posting.md) before posting. Key rules:

- Never mention AI tools, models, "AI", "LLM", "bot", "assistant", or internal instruction files
  (such as `AGENTS.md` or `SKILL.md`) anywhere posted to GitHub. Refer to standards naturally as
  "project guidelines" or "repo conventions".
- Sign standalone summary/cross-file bodies with **dev0 Reviewer** (skip on short inline comments,
  and skip even on standalone bodies if posting under a dedicated reviewer account).
- Inline review comments are for **issues only** (`nit`–`critical`) whose line falls inside a diff
  hunk. Good practices go **only** in the summary body.
- Files outside the diff (most Phase 3 findings) and lines outside every hunk's context go into the
  batched `Cross-file impact (not shown in this diff)` section of the review summary body, clearly
  labeled with `path:line`.
- Batch all inline comments into **one** pending review via `pull_request_review_write` (`create`
  without `event`) → `add_comment_to_pending_review` → `pull_request_review_write` (`submit_pending`)
  so the author gets one cohesive notification instead of dozens of emails.

## Re-review workflow (PR updated after a prior review)

When asked to re-review a PR that already has a prior `dev0 Reviewer` review:

1. **Find prior state.** Call `pull_request_read` with `get_reviews`, `get_review_comments`, and
   `get_comments`. Match prior summary/cross-file text containing `dev0 Reviewer` and inline
   threads authored by the same reviewer / matching prior findings. Record each thread's GraphQL
   node ID (`PRRT_...`) and top comment numeric ID.
2. **Scope Phase 2 to new commits.** Compare the `commit_id` of the last `dev0 Reviewer` review
   against the current `head.sha` (via `git diff <last_sha>..<head_sha>` in the detached worktree,
   or `get_commits` + `get_diff` fallback if force-pushed/rebased).
   - **Exception:** Always re-run **Phase 3 (cross-file impact)** against the **full current PR diff**
     (`base.sha...head.sha`), because earlier symbols can collide with newly pushed callers or vice versa.
3. **Reconcile old threads instead of duplicating them:**
   - **Fixed** → reply via `add_reply_to_pull_request_comment` confirming the fix (numeric
     `commentId`), then resolve via `pull_request_review_write` (`method: "resolve_thread"`,
     GraphQL `threadId`). Note: `main-protection.json` enforces `required_review_thread_resolution`.
   - **Still open** → leave the existing thread untouched; do not repost it.
   - **Moot** (code refactored away) → reply explaining why and resolve the thread.
4. **Update cross-file / summary cleanly.** Recompute the cross-file impact list, mark newly fixed
   items as resolved, and add only genuinely new items. Update an existing conversation comment via
   `update_issue_comment` when appropriate, or post a concise re-review summary noting only status
   changes, new findings, and updated counts (never repeat the full old review).
5. Always fetch the latest `head.sha` before submitting inline comments; never reuse SHAs from a
   prior review. Phase 5's confirm-before-posting pause still applies.

## Good practices — always call these out

Explicitly name good patterns observed (with `path:line`) in the summary body only:

- Path/URL/input validation reusing `internal/app/security.go` helpers (`isPathWithin`,
  `rejectSymlink`, `validateDirInRoots`, `validateHTTPURL`, `validateSafeDir`).
- Secrets stored strictly via `store.SecretStore` (Windows Credential Manager) and redacted from logs.
- Atomic state/config writes via `fsutil.WriteAtomicTemp` and bounded reads via `fsutil.ReadFileCapped`.
- Windows subprocess isolation via `internal/winproc` (`ConfigureHiddenWindow`, `JobObject`, `CappedBuffer`).
- Clean module boundaries (`depguard` / ESLint module isolation, `App.svelte` free of feature imports,
  `iconComponent` avoiding `Icon.svelte` edits).
- Svelte 5 runes used cleanly, listeners/timers torn down on unmount, browser-preview fallback preserved.
- CSS using `tokens.css` variables consistently across `dark`, `light`, and `compact` modes with
  `prefers-reduced-motion` respected.
- Focused Go or frontend tests covering the changed behavior and edge cases.

## Output format for Phase 5 (chat preview)

```text
**[severity] category — path/to/file.go:42**
Issue: <what is wrong and why it matters>
Fix: <concrete suggestion>
```

Keep each item to 1–3 sentences — scannable and actionable, not an essay. Reformat per
[references/github-posting.md](./references/github-posting.md) before posting to GitHub.
