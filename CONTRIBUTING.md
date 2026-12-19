# Contributing to dev0

Thanks for helping improve `dev0`. This guide covers local setup, repository conventions, extension points, and the pull request checklist.

## Prerequisites

- Windows 10/11 with WebView2 Runtime (primary target)
- Go `1.26+`
- Node.js `22+` and npm
- Wails CLI `v2.13.0`:

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0
wails doctor
```

## Local Setup

```powershell
git clone https://github.com/dev0hq/dev0.git
cd dev0
cd frontend
npm install
cd ..
wails dev
```

For fast UI checks without starting the desktop runtime, `frontend/src/lib/backend.ts` falls back to preview stub data when opened via `npm run dev` in `frontend/`.

## Running Checks

Before opening a pull request, run:

```powershell
go vet ./...
go test ./...

cd frontend
npm run check
npm run build
cd ..
```

If you changed Wails-bound method signatures or embedded assets, also run `wails build` to confirm desktop packaging works.

## Architecture & Extension Points

`dev0` favors declarative config and small generic registries over hardcoded switch statements:

1. **Add a local service:** Drop a `ServiceManifest` JSON file in `%AppData%\dev0\services.d\` (or add to `BuiltInServices()` in `internal/config/services.go` for a built-in runtime).
2. **Add a DB driver, Git host, or share provider:** Register against the package's `registry.Registry[T]` (`internal/db`, `internal/githost`, `internal/share`).
3. **Add a UI module:**
   - Add an entry to `MODULE_REGISTRY` in `frontend/src/lib/modules.ts`.
   - Add its ID to `DefaultEnabledModules` in `internal/config/config.go`.
   - Add a view under `frontend/src/views/` and route it in `frontend/src/App.svelte`.
4. **Add a Wails backend method:**
   - Export the method on `*app.App` under `internal/app/`.
   - Mirror JSON types in `frontend/src/lib/types.ts`.
   - Expose the wrapper in `frontend/src/lib/backend.ts` with a browser-preview fallback where reasonable.

## Code Guidelines

- **Go module path:** Always use `github.com/dev0hq/dev0/...`.
- **Platform separation:** Put Windows-only syscalls/APIs in `*_windows.go` with matching stubs in `*_other.go`.
- **Secrets:** Store tokens and passwords via `store.SecretStore` (Windows Credential Manager) — never in `config.json`, SQLite, or logs.
- **Least privilege:** Never elevate the main GUI process. Route privileged one-shot actions through explicit CLI flags in `main.go` (following `--sync-hosts` and `--trust-ca`).
- **UI styling:** Use tokens and shared classes from `frontend/src/styles/tokens.css` and follow [DESIGN.md](DESIGN.md). Check dark, light, and compact modes.
- **Generated files:** Do not commit `frontend/dist/`, `build/bin/`, or `node_modules/`.

## Commit & Pull Request Workflow

1. Branch from `main` with a short descriptive name (e.g., `feat/caddy-manifest`, `fix/hosts-backup`).
2. Keep commits focused — one logical change per commit.
3. Prefer conventional prefixes (`feat:`, `fix:`, `docs:`, `refactor:`, `chore:`).
4. In the PR description, state what changed, how you tested it, and attach screenshots for UI changes (light and dark themes when layout or colors change).
5. Ensure CI checks pass before requesting review.

## Licensing Note

This repository currently has no `LICENSE` file. Do not assume third-party reuse terms until a license is selected by the maintainers.
