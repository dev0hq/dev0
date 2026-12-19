# Contributing to dev0

Thanks for helping improve `dev0`. This guide covers local setup, git hooks, repository conventions, extension points, CI parity checks, and the pull request workflow.

## Prerequisites

- Windows 10/11 (x64) with Microsoft Edge WebView2 Runtime (primary target)
- Go `1.26+`
- Node.js `22+` and npm
- Wails v3 CLI (`v3.1.0`):

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

- Optional local hook tools (mirrored in CI): `lefthook`, `golangci-lint`, and `gitleaks`.

## Local Setup

```powershell
git clone https://github.com/dev0hq/dev0.git
cd dev0
cd frontend
npm ci
cd ..
lefthook install   # enables commit-msg, pre-commit, and pre-push checks
wails3 run
```

For fast UI checks without starting the desktop runtime, `frontend/src/lib/coreApi.ts` and module `api.ts` wrappers fall back to browser-preview stubs (with `FALLBACK_BOOT` in `frontend/src/lib/fallbackBoot.ts`) when opened via `npm run dev` inside `frontend/`.

## Running Checks (CI Parity)

Before opening a pull request, run the same checks executed by [`.github/workflows/ci.yml`](.github/workflows/ci.yml):

```powershell
# Backend
gofmt -l .
go vet ./...
golangci-lint run --timeout=5m
go test ./...
go build -tags server -o build/bin/dev0-server-ci.exe .

# Frontend
cd frontend
npm run format:check
npm run lint
npm run lint:css
npm run check
npm test
npm run build
cd ..
```

Notes:

- `npm test` runs Node's built-in test runner (`node --experimental-strip-types --test src/lib/lib.test.ts`), not Vitest.
- Whenever you add or modify exported Go RPC methods, regenerate Wails v3 TypeScript bindings and verify the desktop build:

```powershell
wails3 generate bindings -ts -d frontend/bindings
go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .
```

## Architecture & Extension Points

`dev0` uses declarative manifests, generic registries, and auto-discovered full-stack modules. See [docs/architecture.md](docs/architecture.md) for the full diagram.

1. **Add a local service:** Drop a `ServiceManifest` JSON file in `%AppData%\dev0\services.d\` (or edit `BuiltInServices()` in `internal/config/services.go` for a built-in runtime).
2. **Add a DB driver, Git host, or share provider:** Register against the package's `registry.Registry[T]` (`internal/db`, `internal/githost`, `internal/share`).
3. **Add a full-stack module (zero shell edits):**
   - **Backend:** Add `internal/app/mod_<id>.go` implementing `Module` (plus optional `Migrator`, `Starter`, `Bootstrapper`, `ProfileSection` / `ProfileBundleContributor`, `CLIProvider`, `RPCBinder`, `ConfigAware`), register it in `builtinModules()` in `internal/app/modules.go`, and run `wails3 generate bindings -ts -d frontend/bindings`.
   - **Frontend:** Add `frontend/src/modules/<id>/{index.ts, api.ts, View.svelte}`. `frontend/src/lib/moduleLoader.ts` auto-discovers it via `import.meta.glob`. Use `iconComponent` if adding a custom icon so `Icon.svelte` stays untouched.
4. **Add a method on an existing module:**
   - Export the method on that module's `<Domain>API` struct in `internal/app/mod_<id>.go` (or `App` / `RuntimeAPI` for core shell actions).
   - Regenerate bindings with `wails3 generate bindings -ts -d frontend/bindings`.
   - Mirror JSON types in `frontend/src/lib/types.ts` and expose the wrapper in `frontend/src/modules/<id>/api.ts` (or `frontend/src/lib/coreApi.ts`).

### Enforced Import Boundaries (`depguard`)

[`.golangci.yml`](.golangci.yml) enforces two architectural invariants:

- Subsystems outside `internal/app/` and `main.go` must **not** import `internal/app`.
- Foundation packages (`internal/fsutil`, `internal/registry`, `internal/winproc`) must **not** import any other `internal/*` package.

## Code Guidelines

- **Go module path:** Always use `github.com/dev0hq/dev0/...`.
- **Platform separation:** Put Windows-only syscalls/APIs in `*_windows.go` with matching stubs in `*_other.go`.
- **Secrets:** Store tokens, SSH passwords, and DB passwords via `store.SecretStore` (Windows Credential Manager) — never in `config.json`, SQLite, or logs.
- **Least privilege:** Never elevate the main GUI process. Route privileged one-shot actions through explicit CLI flags in `main.go` (following `--sync-hosts`).
- **UI styling & primitives:** Use tokens from `frontend/src/styles/tokens.css`, follow [DESIGN.md](DESIGN.md), and prefer existing `bits-ui` wrappers under `frontend/src/components/ui/` (portals render on `--z-floating`). Check dark, light, and compact modes; `prettier`, `eslint`, and `stylelint` run in both `lefthook.yml` and CI.
- **Generated files:** Never commit `frontend/dist/`, `build/bin/`, or `docs/.vitepress/dist/` (blocked by `.github/workflows/pr-hygiene.yml`).

## Branch, Commit & PR Hygiene

Enforced locally by [`lefthook.yml`](lefthook.yml) and in CI by [`.github/workflows/pr-hygiene.yml`](.github/workflows/pr-hygiene.yml):

1. **Branch naming:** Branch from `main` using `<type>/<slug>` where `<type>` is one of `feat`, `fix`, `docs`, `refactor`, `chore`, `test`, `perf`, or `ci` (e.g., `feat/caddy-manifest`, `fix/hosts-backup`).
2. **Conventional Commits & PR titles:** Both commit subjects and PR titles (squash-merged onto `main`) must match `<type>(optional-scope): <summary <= 72 chars>`.
3. **Signed commits required:** Enable commit signing (`git config --global commit.gpgsign true`). Unsigned commits are blocked by `pr-hygiene.yml` and branch protection.
4. **Secret scanning:** `gitleaks` scans staged files locally and PR commit ranges in CI using [`.gitleaks.toml`](.gitleaks.toml).
5. **PR description:** State what changed, how you tested it, and attach dark/light screenshots for UI changes. Ensure `verify` and hygiene checks pass before requesting review.

## Code of Conduct & License

Participation is governed by [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md). Contributions are licensed under the [MIT License](LICENSE).
