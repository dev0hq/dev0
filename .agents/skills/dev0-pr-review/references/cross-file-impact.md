# Cross-file impact methodology (`dev0`)

Goal: for every PR, find files the PR did **not** touch that the change breaks or makes stale.
A normal diff-only pass misses these — that is the core purpose of Phase 3.

## Step 1 — Extract changed contract symbols from the diff

Walk the diff and list every symbol that was renamed, removed, changed signature/type, changed
default/semantics, or added with external consumers:

1. **Wails RPC methods & models** (`internal/app/mod_*.go`, `shell_api.go`, `mod_runtime.go`):
   exported methods on `<Domain>API`, `ShellAPI`, `RuntimeAPI`, parameter order/types, return types,
   and exported Go struct fields/JSON tags.
2. **Compatibility barrel & API wrappers:** functions in `frontend/src/lib/coreApi.ts`,
   `frontend/src/modules/<id>/api.ts`, and `frontend/src/lib/backend.ts`.
3. **Shared TS types & fallback boot:** interfaces, union literals, and field names in
   `frontend/src/lib/types.ts` and `frontend/src/lib/fallbackBoot.ts`.
4. **Wails runtime event names:** string names passed to `deps.EventsEmit("...")` /
   `EventsEmit(...)` (e.g., `pty:data:<id>`, `pty:exit:<id>`, `sshpty:data:<id>`, `sshpty:exit:<id>`,
   `shell:files-dropped`, `ssh:ctx-action`).
5. **Shell bus events, shared data keys & modal IDs:**
   - `ctx.emit('...')` ↔ `ctx.on('...')` (e.g., `services:refresh`, `sites:refresh`, `http:prefill`,
     `shell:refresh`, `shell:popout-title`).
   - `ctx.setData('...')` ↔ `ctx.getData('...')` (e.g., `services`, `watchers`, `mailpitUnread`).
   - `modals: [{ id: '...' }]` ↔ `ctx.openModal('...')` / `ctx.closeModal('...')` (e.g., `mailpit`,
     `doctor`).
6. **Module IDs & extension hooks:** `ModuleManifest.ID` in `internal/app/modules.go` / `mod_*.go`,
   `frontend/src/modules/<id>/`, `ProfileKey()` / `ExportProfileSections()` bundle keys, and
   `CommandEntry.id` / `QuickActionSpec.id` / `StatusItemSpec.id`.
7. **IPC / sentinel error prefixes:** string contracts parsed across Go and TS (e.g.,
   `TOFU_REQUIRED_JSON:`, `ErrModuleDisabled`).
8. **Config & manifest schemas:** `config.Config` fields (`internal/config/`), `ServiceManifest`
   JSON keys (`services.d/*.json` / `BuiltInServices()`), encrypted profile bundle keys.
9. **SQLite schema & migrations:** table names, column names, types, indexes, and constraints
   changed in `store.Migration` / `internal/store/`.
10. **CSS custom properties & shared utility classes:** `--token-name` and global classes in
    `frontend/src/styles/tokens.css` (plus dark/light/compact overrides).
11. **Build-tag pairs:** symbols defined or changed in `*_windows.go` or `*_other.go`.
12. **CLI flags, `--cli` subcommands & installer/version constants:** flags in `main.go`
    (e.g., `--sync-hosts`), `CLICommands()`, `AppVersion`, `FALLBACK_APP_VERSION`,
    `APP_VERSION` / `APP_FILE_VERSION` in `build/windows/installer/dev0.nsi`.
13. **Build / CI contracts:** job names referenced in `.github/rulesets/main-protection.json`
    (`verify`, `hygiene`), artifact names (`frontend-dist`), `Taskfile.yml` targets, `lefthook.yml`.
14. **Docs & `CHANGELOG.md` drift:** new/changed CLI flags, `config.Config` keys,
    `ServiceManifest` fields, module IDs, or notable user-facing behavior missing from
    `docs/configuration.md`, `docs/architecture.md`, or `CHANGELOG.md` under `[Unreleased]`.

Skip symbols whose *implementation* changed while name, signature, JSON/event contract, and
documented semantics stayed identical (Phase 2 covers those).

## Step 2 — Search the full codebase in the detached worktree

Use `rg` inside the Phase 0 detached worktree (never in the user's dirty checkout):

```powershell
# Example searches — adjust symbol and globs per contract type
rg --line-number --fixed-strings 'OldMethodName' $wt --glob '!frontend/dist/**' --glob '!build/bin/**'
rg --line-number --fixed-strings 'old_json_tag' $wt --glob '*.go' --glob '*.ts' --glob '*.svelte' --glob '*.md'
rg --line-number --fixed-strings 'event:name' $wt --glob '*.go' --glob '*.ts' --glob '*.svelte'
rg --line-number --fixed-strings '--old-token' $wt --glob 'frontend/src/**'
```

Targeted search matrix:

| Changed symbol | Search for |
|---|---|
| Go `<Domain>API.Foo` renamed / params reordered | `Foo` in `frontend/bindings/`, `frontend/src/modules/*/api.ts`, `frontend/src/lib/coreApi.ts`, `frontend/src/lib/backend.ts`, `frontend/src/`, `internal/` tests |
| Go struct field / `json:"bar"` tag | `"bar"`, `.bar`, `bar:` in `frontend/src/lib/types.ts`, `fallbackBoot.ts`, `*.svelte`, `docs/` |
| `EventsEmit("a:b")` / `ctx.emit('a:b')` | `'a:b'` and `"a:b"` (and prefix `'a:'` for dynamic IDs) across `internal/` and `frontend/src/` |
| `ctx.setData('k')` / `openModal('m')` | `getData('k'`, `setData('k'`, `openModal('m'`, `closeModal('m'`, `id: 'm'` across `frontend/src/` |
| Module ID renamed/added/removed | `<id>` in `internal/app/modules.go`, `frontend/src/modules/`, `frontend/src/lib/backend.ts`, `frontend/src/lib/fallbackBoot.ts`, `internal/config/`, `docs/` |
| SQLite table / column | table/column name in `internal/store/`, `internal/app/`, `internal/db/`, profile export/import, `*_test.go` |
| `config.Config` or `ServiceManifest` key | Go field name + JSON tag across `internal/`, `frontend/src/`, `docs/configuration.md` |
| CSS `--token` or global class | `--token` / `.class` across `frontend/src/**/*.svelte` and `frontend/src/**/*.css` (check dark, light, compact blocks) |
| `*_windows.go` symbol | same symbol in sibling `*_other.go` and all call sites |
| CLI flag / `--cli` subcommand | flag/name across `main.go`, `internal/vhosts/elevate_*`, `build/windows/installer/`, `docs/` |
| Version string (release PRs only) | `internal/app/app.go`, `frontend/src/lib/version.ts`, `build/windows/info.json`, `build/windows/wails.exe.manifest`, `build/windows/installer/dev0.nsi`, `CHANGELOG.md` |

If you had to fall back to GitHub API search (no local worktree), explicitly state which paths were
searched and note any partial coverage (for example, skipped generated bindings or docs).

## Step 3 — Subtract files already in the PR

Remove every search hit whose path appears in `pull_request_read` `get_files`. Files already in the
PR are covered by Phase 2; what remains is the true cross-file impact list.

Also check **stale generated artifacts** if a Go API changed while `frontend/bindings/**` was NOT
in `get_files` — that is a high-signal cross-file finding even when no hand-written caller changed yet.

## Step 4 — File findings at the usage site

Always point to the **untouched caller/consumer**, not the changed definition:

> `frontend/src/modules/services/index.ts:146` — listens for `ctx.on('services:refresh', ...)`,
> but this PR changed the emitter in `frontend/src/modules/sites/View.svelte` to emit
> `services:reload`. Clicking refresh in Sites will silently stop updating Services.

Cross-file findings are usually `warning` or `critical` (silent runtime breakage, broken bindings,
compile error on non-Windows, stale docs/config, or missing dark/light token override), rarely `nit`.
