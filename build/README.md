# Build Directory

Contains Wails v3 build assets, Taskfiles, Windows metadata, and installer scripts for `dev0`.

## Layout

- `bin/` — Build output directory (gitignored; never commit binaries here).
- `Taskfile.yml` — Shared Wails v3 tasks (`generate:bindings`, `install:frontend:deps`, `build:frontend`, `build:server`, `package`).
- `windows/` — Primary target packaging assets:
  - `Taskfile.yml` — Windows tasks (`generate:syso`, `build`, `build:mcp`, `package`).
  - `icon.ico` — Application icon embedded in `dev0.exe` and `dev0.syso`.
  - `info.json` — Windows PE version/product metadata used by `wails3 generate syso`.
  - `wails.exe.manifest` — Windows application manifest (DPI awareness, Common Controls v6).
  - `installer/dev0.nsi` — **Canonical** per-user NSIS installer compiled by CI (`.github/workflows/release.yml`) and `task windows:package`.
  - `installer/project.nsi` & `installer/wails_tools.nsh` — Wails v3 template reference files (not invoked by CI).
- `darwin/` — Default Wails plist scaffolding (`Info.plist`, `Info.dev.plist`), retained only as template placeholders; macOS builds are not currently targeted.

## Common Commands

```powershell
# Regenerate Wails v3 TypeScript bindings
task generate:bindings

# Build production Windows binary and NSIS installer (via Taskfile)
task package

# Or invoke makensis manually with explicit version defines
Push-Location build/windows/installer
makensis -DAPP_VERSION=1.0.0 -DAPP_FILE_VERSION=1.0.0.0 dev0.nsi
Pop-Location
```

See [RELEASING.md](../RELEASING.md) for the full tag-driven release pipeline.
