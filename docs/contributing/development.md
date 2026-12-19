# Development & Contributing

This guide summarizes local setup, extension points, CI parity checks, and pull request rules. The canonical contributor doc lives in [`CONTRIBUTING.md`](../../CONTRIBUTING.md).

## Prerequisites

- Windows 10/11 (x64) with Microsoft Edge WebView2 Runtime
- Go `1.26+`
- Node.js `22+` and npm
- Wails v3 CLI (`v3.1.0`):

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

Optional local hook tools (mirrored in CI): `lefthook`, `golangci-lint`, and `gitleaks`.

## Local Setup

```powershell
git clone https://github.com/dev0hq/dev0.git
cd dev0
cd frontend
npm ci
cd ..
lefthook install
wails3 run
```

For quick UI checks without Wails, run `npm run dev` inside `frontend/`. The UI falls back to browser-preview stubs from `frontend/src/lib/fallbackBoot.ts`.

To preview this documentation site locally:

```powershell
cd docs
npm ci
npm run docs:dev
```

## CI Parity Checks

Run the same checks executed by [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) before opening a pull request:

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

Whenever exported Go RPC methods change, regenerate Wails v3 TypeScript bindings and verify the production build:

```powershell
wails3 generate bindings -ts -d frontend/bindings
go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .
```

## Extension Points

1. **New local service:** Drop a `ServiceManifest` JSON file into `%AppData%\dev0\services.d\`, or edit `BuiltInServices()` in [`internal/config/services.go`](../../internal/config/services.go).
2. **New DB driver, Git host, or share provider:** Register against `registry.Registry[T]` in `internal/db`, `internal/githost`, or `internal/share`.
3. **New full-stack module (zero shell edits):**
   - **Backend:** Add `internal/app/mod_<id>.go`, register it in `builtinModules()` ([`internal/app/modules.go`](../../internal/app/modules.go)), and run `wails3 generate bindings -ts -d frontend/bindings`.
   - **Frontend:** Add `frontend/src/modules/<id>/{index.ts, api.ts, View.svelte}`. `moduleLoader.ts` auto-discovers it via `import.meta.glob`.
4. **New RPC method on an existing module:** Add the exported method to `<Domain>API` in `internal/app/mod_<id>.go`, regenerate bindings, mirror types in `frontend/src/lib/types.ts`, and expose the wrapper in `frontend/src/modules/<id>/api.ts`.

## Enforced Import Boundaries (`depguard`)

[`.golangci.yml`](../../.golangci.yml) enforces two invariants:

- Subsystems outside `internal/app/` and `main.go` must **not** import `internal/app`.
- Foundation packages (`internal/fsutil`, `internal/registry`, `internal/winproc`) must **not** import other `internal/*` packages.

## Branch, Commit & PR Hygiene

- Branch from `main` as `<type>/<slug>` (`feat`, `fix`, `docs`, `refactor`, `chore`, `test`, `perf`, `ci`).
- Use Conventional Commits for commits and PR titles (`<type>(optional-scope): <summary <= 72 chars>`).
- Sign commits (`git config --global commit.gpgsign true`). Unsigned commits are rejected by `pr-hygiene.yml` and branch protection.
- Never commit `frontend/dist/`, `build/bin/`, or `docs/.vitepress/dist/`.
- `gitleaks` scans staged files locally and PR commit ranges in CI.
