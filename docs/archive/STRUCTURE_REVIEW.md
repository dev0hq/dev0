> **Archived snapshot:** This pre-refactor review is kept for historical context only. Steps 1–7 were completed; see [`../../AGENTS.md`](../../AGENTS.md) and [`../architecture.md`](../architecture.md) for current structure.

# dev0 Project Structure Review

> Snapshot review of `github.com/dev0hq/dev0` (`d:\Go\dev-deck`) covering Go backend packages, Wails bindings, Svelte 5 frontend, build/CI, and repository documentation.

## Executive Verdict

**The package-level architecture is solid, but file-level organization and cross-layer contracts are lagging behind feature growth.**

- **Codebase size:** 65 Go production files (17,184 raw lines), 26 Go test files (3,332 raw lines), 25 frontend source files under `frontend/src/` (7,739 raw lines, excluding `wailsjs/`).
- **Strength:** Clean acyclic DAG across 23 `internal/` packages, consistent `*_windows.go` / `*_other.go` build isolation, and a reusable generic `registry.Registry[T]`.
- **Main weakness:** Grab-bag facade files (`internal/app/app_extras*.go`), duplicated OS/file/buffer helpers across 2–5 packages, an unused generated `frontend/wailsjs/` contract alongside hand-mirrored TypeScript types, and zero frontend tests.

---

## Current Architecture Map

```mermaid
flowchart TD
    Main["main.go<br/>(GUI bootstrap + --sync-hosts + --trust-ca + --cli)"]
    App["internal/app<br/>(151 exported methods, 1,901 prod lines, 0 tests)"]

    subgraph Core["Shared Infrastructure"]
        Config["internal/config"]
        Registry["internal/registry (0 tests)"]
        Store["internal/store"]
    end

    subgraph Subsystems["Feature Packages (20)"]
        Services["services (1,085L)"]
        Vhosts["vhosts (1,458L)"]
        DB["db (1,723L)"]
        SSH["ssh (1,022L)"]
        Others["downloader, phpmgr, scaffold, githost,<br/>share, logs, pty, redisx, tray, editors,<br/>httpclient, ports, doctor, importer, mailpit"]
    end

    subgraph UI["Frontend (Svelte 5 + TS)"]
        AppSvelte["App.svelte (659L)"]
        Views["10 views (max: SshView 951L)"]
        BackendTS["lib/backend.ts (144 untyped call() wrappers)"]
        TypesTS["lib/types.ts (56 hand-mirrored types)"]
        WailsJS["frontend/wailsjs/ (148 fn, 55 classes — 0 imports)"]
    end

    Main --> App
    Main --> Vhosts
    App --> Core
    App --> Subsystems
    DB --> Registry
    DB --> Store
    Services --> Config
    Vhosts --> Config
    SSH --> Store
    AppSvelte --> Views
    AppSvelte --> BackendTS
    Views --> BackendTS
    BackendTS --> TypesTS
    BackendTS -.->|"window.go.app.App[name]"| App
    WailsJS -.->|"unused"| BackendTS
```

---

## What Is Already Working Well

1. **Zero circular dependencies.** All 23 `internal/` packages form a strict DAG; only `internal/app` fans out (21 internal imports).
2. **Clean extensibility pattern.** `internal/registry` is cleanly reused by `db`, `githost`, `logs`, and `share`.
3. **Consistent OS build isolation.** Platform-specific code lives in `*_windows.go` / `*_other.go` pairs across `app`, `doctor`, `editors`, `ports`, `pty`, `services`, `share`, `tray`, and `vhosts`.
4. **Least-privilege design.** The GUI never runs elevated; `--sync-hosts` and `--trust-ca` stay isolated as one-shot commands in [main.go](file:///d:/Go/dev-deck/main.go).
5. **Single frontend bridge import path.** Every view and modal imports `frontend/src/lib/backend.ts` rather than touching `window.go` directly (13 files, 0 direct `window.go` calls outside `backend.ts`).
6. **Automated baseline CI.** [ci.yml](file:///d:/Go/dev-deck/.github/workflows/ci.yml) runs `go vet ./...`, `go test ./...`, `npm run check`, and `npm run build` on `windows-latest`.

---

## Inventory & Metrics

### Go Packages (`internal/`)

| Package | Prod files | Test files | Prod lines* | Test lines* | Exported fn | Exported types | Risk note |
|---|---:|---:|---:|---:|---:|---:|---|
| `app` | 8 | 0 | 1,901 | 0 | 169 | 6 | Grab-bag `app_extras*.go`, zero tests |
| `db` | 7 | 4 | 1,723 | 203 | 58 | 13 | Low test ratio (`driver.go` 731L, `guard.go` 576L) |
| `vhosts` | 7 | 2 | 1,458 | 341 | 54 | 8 | Mixes discovery, TLS, hosts, Nginx, `.env`, Git |
| `services` | 5 | 1 | 1,085 | 115 | 40 | 8 | `manager.go` 1,057L; low test ratio |
| `ssh` | 2 | 1 | 1,022 | 147 | 38 | 11 | `manager.go` 875L; 4 domains in one file |
| `downloader` | 2 | 2 | 791 | 317 | 26 | 3 | Healthy tests; `downloader.go` 663L |
| `config` | 3 | 2 | 744 | 284 | 17 | 10 | Missing `Config.Clone()` method |
| `store` | 3 | 1 | 660 | 133 | 30 | 9 | Well-sized |
| `scaffold` | 1 | 1 | 645 | 177 | 21 | 3 | Single-file, approaching split size |
| `phpmgr` | 1 | 1 | 610 | 180 | 20 | 5 | Single-file, duplicates fs/backup helpers |
| `githost` | 1 | 1 | 510 | 168 | 24 | 7 | Duplicates URL/loopback checks |
| `share` | 3 | 1 | 495 | 218 | 23 | 6 | Duplicates Job Object from `services` |
| `logs` | 1 | 1 | 432 | 109 | 16 | 3 | Duplicates `jsonDepthWithin` |
| `pty` | 3 | 1 | 427 | 31 | 27 | 6 | Very thin test coverage |
| `redisx` | 1 | 1 | 404 | 56 | 10 | 5 | Thin test coverage |
| `editors` | 3 | 1 | 401 | 80 | 13 | 2 | Duplicates `RenderArgs` pattern |
| `tray` | 2 | 0 | 379 | 0 | 12 | 8 | Untested (Windows GUI shell) |
| `httpclient` | 1 | 1 | 351 | 137 | 13 | 4 | Omitted from `AGENTS.md` |
| `ports` | 5 | 1 | 326 | 72 | 15 | 2 | Well-sized |
| `doctor` | 3 | 1 | 304 | 39 | 13 | 3 | Thin test coverage |
| `importer` | 1 | 1 | 209 | 45 | 6 | 1 | Well-sized |
| `mailpit` | 1 | 1 | 188 | 62 | 5 | 3 | Overlap with `services.MailpitUnreadCount` |
| `registry` | 1 | 0 | 44 | 0 | 4 | 1 | Shared by 4 packages, zero unit tests |

*\*Per-package table counts non-blank lines via PowerShell `Measure-Object -Line`; raw line totals cited in headings/text include blank lines.*

### Largest Source Files (raw lines)

| File | Raw lines | Primary responsibility issue |
|---|---:|---|
| [internal/services/manager.go](file:///d:/Go/dev-deck/internal/services/manager.go) | 1,057 | Mixes daemon lifecycle, watchers, health probes, Mailpit HTTP, arg templating |
| [internal/vhosts/vhosts.go](file:///d:/Go/dev-deck/internal/vhosts/vhosts.go) | 1,023 | Mixes fs/cmd utilities, site discovery, Git status, `.env`, hosts, Nginx, TLS CA |
| [frontend/src/views/SshView.svelte](file:///d:/Go/dev-deck/frontend/src/views/SshView.svelte) | 951 | 476 script lines, 25 `$state`, 20 backend calls (hosts, PTY, tunnels, SFTP, snippets) |
| [internal/ssh/manager.go](file:///d:/Go/dev-deck/internal/ssh/manager.go) | 875 | Mixes known_hosts challenge flow, client/keepalive, tunnels, SFTP |
| [internal/db/driver.go](file:///d:/Go/dev-deck/internal/db/driver.go) | 731 | Driver registry + connection pooling + query runner |
| [frontend/src/views/ServicesView.svelte](file:///d:/Go/dev-deck/frontend/src/views/ServicesView.svelte) | 700 | 17 `$state`, 21 backend calls (runtime scan, PHP, ports, Apache, downloads) |
| [internal/scaffold/scaffold.go](file:///d:/Go/dev-deck/internal/scaffold/scaffold.go) | 687 | Templates + execution + atomic writes |
| [frontend/src/views/SettingsView.svelte](file:///d:/Go/dev-deck/frontend/src/views/SettingsView.svelte) | 671 | 16 `$state`, 23 backend calls (theme, modules, stack import, profiles, backup) |
| [internal/downloader/downloader.go](file:///d:/Go/dev-deck/internal/downloader/downloader.go) | 663 | Scanner + HTTP download + extraction + SHA-256 verification |
| [frontend/src/App.svelte](file:///d:/Go/dev-deck/frontend/src/App.svelte) | 659 | Shell, titlebar, state store, palette builder, hotkeys, router, log drawer |
| [internal/phpmgr/phpmgr.go](file:///d:/Go/dev-deck/internal/phpmgr/phpmgr.go) | 653 | Version discovery + INI parsing + atomic patching + backup pruning |
| [internal/app/app.go](file:///d:/Go/dev-deck/internal/app/app.go) | 633 | Lifecycle, tray, dialogs, services, sites, logs, shell, share, `cloneConfig` |
| [frontend/src/views/SitesView.svelte](file:///d:/Go/dev-deck/frontend/src/views/SitesView.svelte) | 615 | 23 `$state`, 27 backend calls (sites, Git, `.env`, TLS, hosts, scaffold, watchers) |
| [internal/db/guard.go](file:///d:/Go/dev-deck/internal/db/guard.go) | 576 | Production guard checks + SQL classification |
| [frontend/src/views/DatabaseView.svelte](file:///d:/Go/dev-deck/frontend/src/views/DatabaseView.svelte) | 566 | 22 `$state`, 20 backend calls (connections, queries, import, backups, diff, ER) |

---

## Detailed Findings (Prioritized)

### P0 — High Payoff / Real Drift Risk

#### 1. Unused generated `frontend/wailsjs/` vs hand-mirrored TypeScript bridge
- **Evidence:**
  - `frontend/wailsjs/go/app/App.d.ts` exports **148** functions (every exported `*App` method except Wails lifecycle hooks `Startup`, `BeforeClose`, `Shutdown`).
  - `frontend/wailsjs/go/models.ts` generates **55** classes (1,516 lines).
  - **0 files** under `frontend/src/` import from `wailsjs/`.
  - [backend.ts](file:///d:/Go/dev-deck/frontend/src/lib/backend.ts) (320 raw lines) wraps **144** methods using untyped `window.go.app.App[method](...args)` calls, alongside [types.ts](file:///d:/Go/dev-deck/frontend/src/lib/types.ts) (510 raw lines, **56** hand-mirrored interfaces/types).
  - `tsconfig.json` does **not** set `"strict": true` (`allowJs: true`, `checkJs: true` only).
- **Risk:** Parameter order, return types, and JSON field renames between Go and TypeScript fail silently at runtime instead of failing `npm run check`.
- **Recommendation:** Wrap the generated `wailsjs/go/app/App` functions inside `backend.ts` (preserving browser-preview fallback behind `isDesktop()`), re-export or alias `wailsjs/go/models` types, and enable `"strict": true` in [tsconfig.json](file:///d:/Go/dev-deck/frontend/tsconfig.json). Also mark `wailsjs/` and `frontend/package.json.md5` handling explicitly in `.gitignore` / CI.

#### 2. Grab-bag files and mixed domains in `internal/app/`
- **Evidence:** 151 exported `*App` methods are split by *when features were added* rather than by domain:
  - [app.go](file:///d:/Go/dev-deck/internal/app/app.go) (633L): lifecycle, window controls, tray, config, dialogs, services, watchers, sites, logs, shell, share.
  - [app_extras.go](file:///d:/Go/dev-deck/internal/app/app_extras.go) (274 non-blank L): PHP, Nginx preview, ports, editors, quick scaffold, SQL import, external stack importer, Apache preset.
  - [app_extras2.go](file:///d:/Go/dev-deck/internal/app/app_extras2.go) (407L): local/SSH PTY streaming, downloader, backup scheduler, Mailpit, Doctor, stack profiles.
  - [app_extras3.go](file:///d:/Go/dev-deck/internal/app/app_extras3.go) (183 non-blank L): vhost sync, Git actions, DB ER/row CRUD, HTTP client, webhook catcher, encrypted profile import/export.
  - [app_githost.go](file:///d:/Go/dev-deck/internal/app/app_githost.go) (200L): PR/MR reviews, **`CheckoutBranch`**, and unrelated **`ExportProfile()`**.
  - [app_ssh_db.go](file:///d:/Go/dev-deck/internal/app/app_ssh_db.go) (258 non-blank L): SSH, SFTP, snippets, SQL DB, backups, **and** Redis.
- **Extra issues surfaced by this layout:**
  - `cloneConfig` ([app.go](file:///d:/Go/dev-deck/internal/app/app.go#L76-L115)) lives in `app` instead of as `(c Config) Clone() Config` in [config.go](file:///d:/Go/dev-deck/internal/config/config.go), risking stale shallow copies when fields are added.
  - `WindowShow` ([app.go](file:///d:/Go/dev-deck/internal/app/app.go#L307-L308)) is exported as a Wails RPC even though only the Go tray callback calls it (0 frontend references).
  - 3 other exported RPCs have 0 frontend references: `GetConfig`, `ListQueryHistory`, `RegisteredGitProviders`.
- **Recommendation:** Regroup into domain files: `app.go` (lifecycle/window/config/bootstrap), `app_services.go`, `app_sites.go`, `app_runtime.go` (PHP/downloader/importer/editors/ports), `app_pty.go`, `app_db.go`, `app_redis.go`, `app_ssh.go`, `app_http.go`, `app_githost.go`, `app_profiles.go` (plain + encrypted export/import). Move `cloneConfig` to `config.Config.Clone()` and unexport `WindowShow`.

---

### P1 — Duplication & Inconsistency

#### 3. Widespread helper duplication across `internal/`
| Helper / Pattern | Duplicated in | Consolidation target |
|---|---|---|
| `configureHiddenWindow` | `doctor`, `ports`, `services`, `share`, `vhosts` (10 files incl. `*_other.go`) | `internal/winproc` |
| Windows Job Object (`CreateJobObject`/`Assign`/`Close`) | [services/job_windows.go](file:///d:/Go/dev-deck/internal/services/job_windows.go) and [share/proc_windows.go](file:///d:/Go/dev-deck/internal/share/proc_windows.go) | `internal/winproc` |
| `readFileCapped` | `config`, `doctor`, `phpmgr`, `scaffold`, `vhosts` (5 pkgs) | `internal/fsutil` |
| `writeAtomicTemp` | `phpmgr`, `scaffold`, `vhosts` (3 pkgs) | `internal/fsutil` |
| `PruneBackups` / `uniqueBackupPath` | `db/backup.go`, `phpmgr`, `vhosts` (3 pkgs) | `internal/fsutil` |
| `readDirCapped` | `importer`, `vhosts` (2 pkgs) | `internal/fsutil` |
| Bounded output buffer (`cappedBuffer`, `limitedBuffer`, `boundedOut`) | `vhosts/vhosts.go`, `ssh/manager.go`, `app/app_githost.go` (3 pkgs) | `internal/winproc` or `internal/ioutilx` |
| `clampPTYDimensions` | `pty/stream_windows.go`, `ssh/pty.go` | Shared helper or keep tiny comment cross-ref |
| `isLoopbackHost` / `ValidateBaseURL` | `githost`, `redisx`, `mailpit` | `internal/netutil` (small package) |
| `jsonDepthWithin` | `httpclient`, `logs` | Small shared helper or `internal/jsonutil` |

#### 4. Duplicate Git execution with inconsistent hardening
- **Evidence:**
  - [vhosts/git_actions.go](file:///d:/Go/dev-deck/internal/vhosts/git_actions.go#L98-L110) implements `GitCheckout` using `-C`, `cleanBranch`, and trailing `--`.
  - [app/app_githost.go](file:///d:/Go/dev-deck/internal/app/app_githost.go#L151-L176) re-implements `runGitBounded` and `CheckoutBranch` **without** `--`, without leading-dash validation on `branch`, and without `configureHiddenWindow`.
  - Meanwhile [vhosts/vhosts.go](file:///d:/Go/dev-deck/internal/vhosts/vhosts.go#L550-L640) owns `InspectGit`.
- **Recommendation:** Extract local Git operations (`InspectGit`, `GitDiff`, `GitCheckout`, `GitListBranches`, `GitPull`, `GitStash`, `GitCreateWorktree`, bounded runner) into `internal/gitlocal` and route `App.CheckoutBranch` through it.

#### 5. Duplicate Mailpit HTTP logic
- `services.MailpitUnreadCount(port)` ([services/manager.go](file:///d:/Go/dev-deck/internal/services/manager.go#L986)) sits inside the service supervisor even though [internal/mailpit](file:///d:/Go/dev-deck/internal/mailpit/mailpit.go) owns the Mailpit HTTP client. Move it into `internal/mailpit`.

---

### P2 — Oversized Files & Frontend Architecture

#### 6. Split monolithic Go managers along existing function seams
- [internal/services/manager.go](file:///d:/Go/dev-deck/internal/services/manager.go) (1,057L) →
  - `manager.go` (struct, overrides, start/stop/restart)
  - `watchers.go` (`StartWatcher`, `StopWatcher`, `pruneStoppedWatchersLocked`, `ListWatchers`, lines 699–933)
  - `probes.go` (`ProbeHealth`, `IsPortOpen`, `RenderArgs`, lines 934–1040)
- [internal/vhosts/vhosts.go](file:///d:/Go/dev-deck/internal/vhosts/vhosts.go) (1,023L) →
  - `discovery.go` (`DiscoverSites`, `detectProjectRuntime`, `resolveSafeDocRoot`, `ValidateDomain`, lines 348–549)
  - `env.go` (`ReadEnv`, `WriteEnv`, lines 641–682)
  - `hosts.go` (`MergeHostsBlock`, `DefaultWindowsHostsPath`, `SyncHostsFile`, lines 683–805)
  - `nginx.go` (`RenderNginxVhost`, lines 806–860)
  - `tls.go` (`EnsureLocalCA`, `GenerateSiteCert`, `writePEM`, lines 861–1023)
  - Move `InspectGit` (lines 550–640) to `internal/gitlocal`.
- [internal/ssh/manager.go](file:///d:/Go/dev-deck/internal/ssh/manager.go) (875L) →
  - `known_hosts.go` (lines 194–359)
  - `client.go` (lines 360–563)
  - `tunnel.go` (lines 616–714)
  - `sftp.go` (lines 715–826)

#### 7. Split bloated Svelte views & shrink `App.svelte`
- Five views exceed 550 lines and carry 16–25 `$state` variables and 17–27 `backend.*` calls each:
  - `SshView.svelte` (951L) → `views/ssh/` (`HostList`, `TerminalTabs`, `SftpPane`, `TunnelPane`, `SnippetsPane`).
  - `ServicesView.svelte` (700L) → `views/services/` (`ServiceTable`, `PhpPanel`, `PortsPanel`, `WatcherPanel`).
  - `SettingsView.svelte` (671L) → `views/settings/` (`AppearanceSection`, `ModulesSection`, `ProfilesSection`, `ImportSection`, `PathsSection`).
  - `SitesView.svelte` (615L) → `views/sites/` (`SiteList`, `SiteDetail`, `EnvEditor`, `GitActions`).
  - `DatabaseView.svelte` (566L) → `views/database/` (`ConnectionSidebar`, `QueryEditor`, `SchemaDiff`, `BackupsPane`, `ErDiagram`).
- [App.svelte](file:///d:/Go/dev-deck/frontend/src/App.svelte) (659L) mixes shell chrome, global store, keyboard shortcuts, command palette entry builder, view routing (`{#if activeView === '...'}` chain + `sshVisited`/`terminalVisited` flags), and log drawer.
  - Extract `lib/appStore.svelte.ts` (shared state + toast helper + config persistence), `components/TitleBar.svelte`, `components/LogDrawer.svelte`, and map `MODULE_REGISTRY` IDs to component constructors + optional `keepAlive: true` flag.
- **Minor CSS token leaks (clean overall):** Only a handful of hardcoded hex values remain:
  - [App.svelte](file:///d:/Go/dev-deck/frontend/src/App.svelte#L112) and [App.svelte](file:///d:/Go/dev-deck/frontend/src/App.svelte#L621) (`#16130e`, `#fcfbf8`)
  - [XTermPane.svelte](file:///d:/Go/dev-deck/frontend/src/components/XTermPane.svelte#L36-L38) (fallback hex strings for `--term-bg`, `--term-fg`, `--accent`)
  - [MailpitModal.svelte](file:///d:/Go/dev-deck/frontend/src/components/MailpitModal.svelte#L167) (`#fcfbf8`)

---

### P3 — Testing, Build Hygiene & Documentation Drift

#### 8. Test gaps
- **Frontend:** 0 unit/component tests. [frontend/package.json](file:///d:/Go/dev-deck/frontend/package.json) has only `dev`, `build`, `preview`, `check`. Adding `vitest` for `lib/` utilities (`ui.ts`, `modules.ts`, `backend.ts` fallback behavior, contrast calculation extracted from `App.svelte`) takes ~20 min.
- **Go packages with zero tests:** `app` (1,901L — needs thin integration/smoke tests for `Bootstrap`, `SaveConfig`, `cloneConfig`/validation, profile export/import), `registry` (44L — quick unit test for concurrency/overwrite/listing), `tray` (379L — Windows shell, hard to unit test; isolate menu logic if desired).
- **Thin Go test coverage (<20% test-to-prod LOC ratio):** `pty` (31/427), `db` (203/1,723), `services` (115/1,085), `doctor` (39/304), `redisx` (56/404), `ssh` (147/1,022).

#### 9. Root, build, and `.gitignore` hygiene
- **Unused template asset:** `frontend/src/assets/images/logo-universal.png` (139,695 bytes) has 0 references in `frontend/src/` or `frontend/index.html` and differs in SHA-256 from `build/appicon.png` (264,473 bytes). Remove if unneeded.
- **Duplicate installer script:** `build/windows/installer/dev0.nsi` (709 bytes) sits beside Wails's template `build/windows/installer/project.nsi` (5,095 bytes). Document which is canonical or remove the unused one.
- **`.gitignore` gaps:** [.gitignore](file:///d:/Go/dev-deck/.gitignore) only lists `build/bin`, `node_modules`, and `frontend/dist`. Add `.impeccable/` (local cache file `hook.cache.json` currently on disk) and decide explicitly whether `frontend/package.json.md5` and `frontend/wailsjs/` are tracked or generated.
- **Install command mismatch:** [wails.json](file:///d:/Go/dev-deck/wails.json) uses `"frontend:install": "npm install"`, whereas [ci.yml](file:///d:/Go/dev-deck/.github/workflows/ci.yml) uses `npm ci`. Align to `npm ci` (if lockfile is authoritative) so local/Wails builds are reproducible.
- **Version metadata:** `AppVersion = "1.0.0"` is hardcoded in [app.go](file:///d:/Go/dev-deck/internal/app/app.go#L32) and duplicated in `FALLBACK_BOOT.version` ([backend.ts](file:///d:/Go/dev-deck/frontend/src/lib/backend.ts#L62)). Acceptable for now, but note `build/windows/info.json` and `project.nsi` rely on Wails template injection.
- **Release workflow TODOs:** [release.yml](file:///d:/Go/dev-deck/.github/workflows/release.yml) leaves GitHub Action SHA pinning and `choco install nsis` version pinning as `# TODO` comments.
- **`main.go` CLI branch:** [main.go](file:///d:/Go/dev-deck/main.go) now handles `--sync-hosts`, `--trust-ca`, **and** `--cli [sites|doctor|vhosts]`. Still clean at ~120 lines; extract `internal/cli` once more subcommands are added.
- **Repo git state:** `git status --short` shows every top-level file/directory as untracked (`??`) — there is no initial commit in the workspace yet.

#### 10. Documentation drift in [AGENTS.md](file:///d:/Go/dev-deck/AGENTS.md)
Update `AGENTS.md` to match the current tree:
- `internal/app/` lists `app_extras.go`, `app_extras2.go`, `app_githost.go`, `app_ssh_db.go` — omits `app_extras3.go`.
- Directory map omits `internal/httpclient`, `internal/config/encrypted.go`, `internal/db/editor.go`, `internal/vhosts/git_actions.go`, `internal/vhosts/write.go`.
- `main.go` description omits the `--cli [sites|doctor|vhosts]` mode.
- Extension point #3 omits updating `Icon.svelte` union type, `FALLBACK_BOOT.config.enabledModules`, and `App.svelte` (until routed from `MODULE_REGISTRY`).

---

## Recommended Refactor Roadmap

Do these sequentially, keeping each PR small and verifying `go vet ./... && go test ./...` + `cd frontend && npm run check && npm run build`:

| Step | Change | Effort | Payoff |
|---|---|---:|---|
| 1 | Extract `internal/winproc` (`configureHiddenWindow`, `JobObject`, bounded buffer) + `internal/fsutil` (`readFileCapped`, `writeAtomicTemp`, `PruneBackups`, `readDirCapped`, `uniqueBackupPath`) | 45–60 min | Kills duplication across 7 packages |
| 2 | Extract `internal/gitlocal` from `vhosts/git_actions.go`, `vhosts.InspectGit`, and `app/app_githost.go`'s `CheckoutBranch`; move `MailpitUnreadCount` to `internal/mailpit` | 30–40 min | Fixes `CheckoutBranch` hardening drift |
| 3 | Regroup `internal/app/` by domain (drop `app_extras*`), move `cloneConfig` → `config.Config.Clone()`, unexport `WindowShow` | 20–30 min | Clear navigation across 151 RPCs |
| 4 | Wire `frontend/src/lib/backend.ts` to `frontend/wailsjs/`, drop duplicate `types.ts` models, enable `"strict": true` in `tsconfig.json` | 45–60 min | Compile-time Go↔TS contract safety |
| 5 | Split `services/manager.go`, `vhosts/vhosts.go`, `ssh/manager.go` along existing function seams | 45–60 min | Cuts 3 files from 875–1,057L to <400L each |
| 6 | Split top Svelte views (`SshView`, `ServicesView`, `SettingsView`, `SitesView`, `DatabaseView`) + extract `TitleBar`, `LogDrawer`, and `appStore.svelte.ts` from `App.svelte` | 2–3 hr | Dramatically lowers UI change blast radius |
| 7 | Add tests for `registry`, `app` (config/profile/bootstrap), and Vitest for `frontend/src/lib/`; clean `.gitignore`, `logo-universal.png`, `dev0.nsi`, and `AGENTS.md` | 1–1.5 hr | Closes blind spots and doc drift |

---

## Verification Checklist After Each Refactor Step

```powershell
# Backend
go vet ./...
go test ./...

# Frontend
cd frontend
npm run check
npm run build
cd ..

# Full desktop binary (confirms Wails binding generation + embed)
wails build
```

For Step 4 specifically, confirm `wailsjs/` regenerates cleanly via `wails generate module` (or `wails build`) and that `Select-String -Path frontend/src/lib/backend.ts -Pattern "window\.go"` returns 0 matches.

---

## Resolution Status

- **Completed:** Steps 1–7 executed across backend (`internal/winproc`, `internal/fsutil`, `internal/gitlocal`, `internal/mailpit.UnreadCount`, domain-split `internal/app/`, split `internal/services/`, `internal/vhosts/`, `internal/ssh/`, `config.Config.Clone()`, `WindowShow` removed), frontend (`frontend/wailsjs/` wired into `backend.ts`, `tsconfig.json` `"strict": true`, `TitleBar`/`LogDrawer` extracted, `MODULE_REGISTRY.keepAlive`, 5 large views split into sub-components, hardcoded hex replaced with CSS tokens), tests (`registry_test.go`, `config_clone_test.go`, `winproc_test.go`, `fsutil_test.go`, `gitlocal_test.go`, `frontend/src/lib/lib.test.ts`), hygiene (`.gitignore`, `wails.json`, `ci.yml`), and `AGENTS.md`.
- **Pending user confirmation (destructive untracked files):** `frontend/src/assets/images/logo-universal.png` and `build/windows/installer/dev0.nsi` were left untouched because no git history exists yet to restore them.
