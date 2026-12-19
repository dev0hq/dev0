# Changelog

All notable changes to `dev0` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.0.0] - 2026-12-19

### Added

- Modular `ModuleHost` backend (`internal/app/mod_*.go`) and lazy-loaded frontend modules (`frontend/src/modules/*/`).
- Wails v3.1.0 adoption: native system tray and popover, `HandleStream` binary/JSON endpoints (`pty:local`, `pty:ssh`, `logs:live`), Windows Toast notifications, global hotkey, config-driven keybindings, encrypted single-instance IPC, drag-and-drop targets, optional Windows 11 Mica backdrop, pop-out module windows, and GitHub Releases updater.
- HTTP & Webhook Catcher module (`mod_http.go`, `internal/httpclient`).
- `bits-ui` component primitives under `frontend/src/components/ui/`.
- CI, PR hygiene (`pr-hygiene.yml`), local `lefthook.yml` hooks, `golangci-lint` (`depguard`), `eslint`, `stylelint`, `prettier`, and `gitleaks` scanning.
- Per-user NSIS installer (`build/windows/installer/dev0.nsi`) with WebView2 detection, PE version metadata, and `HKCU` Uninstall registration.
- MIT license, Code of Conduct, configuration reference (`docs/configuration.md`), and architecture overview (`docs/architecture.md`).

### Changed

- Updated `README.md`, `CONTRIBUTING.md`, `SECURITY.md`, `RELEASING.md`, `AGENTS.md`, `DESIGN.md`, `build/README.md`, and `.github/` templates to match Wails v3.1.0 and current module layout.
- Removed unused template scaffolding, leftover Wails v2 files, and superseded snapshot docs.
