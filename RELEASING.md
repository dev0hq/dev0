# Releasing dev0

`dev0` uses [Semantic Versioning](https://semver.org/) (`vMAJOR.MINOR.PATCH`) and automated tag-driven GitHub Releases. Release tag rules are defined in [`.github/rulesets/release-tags.json`](.github/rulesets/release-tags.json).

## Release Cadence

Because binaries are currently unsigned (each new `.exe` triggers a fresh Windows SmartScreen prompt), prefer intentional batches over tagging every commit:

| Change type | Cadence | Tag / Channel |
| --- | --- | --- |
| **Docs & GitHub Pages** (`docs/**`) | Continuous | Auto-deployed on merge to `main` via `.github/workflows/pages.yml` (no tag) |
| **Security hotfixes** (CVEs, `govulncheck`, advisories) | Immediate (`24–48h`) | Patch `vX.Y.(Z+1)` |
| **Bug fixes** (`v1.0.x`) | Weekly batch (or immediate for regressions/crashes) | Patch `vX.Y.(Z+1)` |
| **New features** (`v1.x.0`) | Every `2–4 weeks` once Windows smoke-tested | Minor `vX.(Y+1).0` (`-beta.1` / `-rc.1` first for schema/Wails/TLS changes) |
| **Breaking changes** (`v2.0.0`) | Rare, planned | Major `(X+1).0.0` with migration notes |

Prerelease tags containing `-` (e.g., `v1.1.0-rc.1`) are automatically marked as GitHub prereleases and skipped by Scoop auto-updates.

## Release Checklist

1. **Choose the next version** (e.g., `v0.1.0` for initial preview, `v1.0.0` for first stable release, `v1.0.1` for fixes).
   - Use `-alpha.1`, `-beta.1`, or `-rc.1` suffixes for prereleases (the workflow automatically marks any `v*-*` tag as a GitHub prerelease).
2. **Bump version strings** before tagging with `node scripts/bump-version.mjs X.Y.Z` (CI also injects `internal/app.AppVersion` via `-ldflags -X` and passes `APP_VERSION` / `APP_FILE_VERSION` into `dev0.nsi`):
   - `AppVersion` in `internal/app/app.go`
   - `FALLBACK_APP_VERSION` in `frontend/src/lib/version.ts` (shared by `coreApi.ts` and `fallbackBoot.ts`)
   - Windows exe metadata in `build/windows/info.json` and `build/windows/wails.exe.manifest`
   - Default `APP_VERSION` / `APP_FILE_VERSION` defines in `build/windows/installer/dev0.nsi` (for manual local `makensis` runs without `-D` overrides)
3. **Update [CHANGELOG.md](CHANGELOG.md):** Move entries from `Unreleased` under the new `## [X.Y.Z] - YYYY-MM-DD` section.
4. **Review and update [README.md](README.md) & visual assets:** Check that **What's Inside**, **Install** (versioned filenames & architectures), **Measured Footprint** binary sizes, **Desktop Shell**, **Privacy & Network Activity**, **Scope & Known Limitations**, and **Tech Stack** match the release — no stale version numbers, outdated "read-only" / single-arch claims, or missing integrations. Whenever UI views change noticeably, also recapture the 5 `1240×760` screenshots in `docs/assets/*.png` and rebuild `docs/assets/demo.gif` (`960×588`, 5 frames, `2200 ms`, `loop=0`).
5. **Run local verification:**
   ```powershell
   gofmt -l .
   go vet ./...
   golangci-lint run --timeout=5m
   go test ./...
   cd frontend
   npm ci
   npm run format:check
   npm run lint
   npm run lint:css
   npm run check
   npm test
   npm run build
   cd ..
   ```
6. **Commit (signed), tag, and push:**
   ```powershell
   git commit -S -am "chore: release vX.Y.Z"
   git tag -a vX.Y.Z -m "dev0 vX.Y.Z"
   git push origin main --tags
   ```

Pushing a `v*` tag triggers [`.github/workflows/release.yml`](.github/workflows/release.yml), which:

1. Runs `go vet ./...`, `go test ./...`, `govulncheck`, `npm audit --audit-level=high`, and frontend `check` + `build` on `windows-latest`.
2. Installs Wails v3 CLI `v3.1.0` and NSIS.
3. Generates Wails v3 bindings (`wails3 generate bindings -ts -d frontend/bindings`), builds `build/bin/dev0.exe` (`-trimpath -tags production -ldflags -X`), and compiles `build/windows/installer/dev0.nsi` with `-DAPP_VERSION` and `-DAPP_FILE_VERSION`.
4. Copies artifacts to versioned names (`dev0-vX.Y.Z-windows-amd64.exe` and `dev0-vX.Y.Z-windows-amd64-installer.exe`).
5. Computes `SHA256SUMS.txt`.
6. Creates a GitHub Release with auto-generated notes and attaches all three files.

> **Release gate note:** `govulncheck` and `npm audit --audit-level=high` run only in `release.yml` (not `ci.yml`), so a newly disclosed vulnerability can block a tag build even when `main` CI is green.

## Post-Build Smoke Test Checklist

Before announcing a stable release, verify on a clean Windows 10/11 profile:

- Download both artifacts and confirm `Get-FileHash -Algorithm SHA256` matches `SHA256SUMS.txt`.
- Run the installer (user-level, no admin prompt); verify Start Menu, Desktop, and Add/Remove Programs entries appear.
- Launch `dev0` non-elevated, run **Doctor**, start/stop a service, and verify quitting from the tray cleans up managed child processes.
- Test `--sync-hosts` / **Trust CA** flows and confirm uninstaller removes binaries, shortcuts, and the `HKCU` Uninstall key cleanly.

## Manual Local Release Build

```powershell
wails3 generate bindings -ts -d frontend/bindings
cd frontend; npm run build; cd ..
go build -trimpath -tags production -ldflags "-H windowsgui -s -w -X github.com/dev0hq/dev0/internal/app.AppVersion=1.0.0" -o build/bin/dev0.exe .
Push-Location build/windows/installer; makensis -DAPP_VERSION=1.0.0 -DAPP_FILE_VERSION=1.0.0.0 dev0.nsi; Pop-Location
Get-FileHash build\bin\dev0.exe, build\bin\dev0-amd64-installer.exe -Algorithm SHA256
```

## Rollback / Bad Release

- Never force-push or reuse a published `v*` tag.
- If a published release has a critical issue: mark it as a prerelease (or draft) on GitHub Releases, note the regression in its body, fix the issue on `main`, and cut a new patch tag (`vX.Y.(Z+1)`).

## Installer Script Convention

`build/windows/installer/dev0.nsi` is the **canonical** per-user installer compiled by both `release.yml` and `build/windows/Taskfile.yml`. It checks for the WebView2 Evergreen Runtime on Windows 10+, writes `VIProductVersion` / `VIAddVersionKey` metadata, and registers an `HKCU` Uninstall entry without requiring admin rights.

## Recommended Future Upgrades

1. **Windows code signing & updater public key:** Sign both the binary and NSIS installer (e.g., Azure Trusted Signing or an OV/EV certificate via `signtool`). Configure repository secret `DEV0_UPDATER_PUBKEY` (base64-encoded Ed25519/ECDSA/RSA public key), which [`.github/workflows/release.yml`](.github/workflows/release.yml) maps into `-ldflags -X github.com/dev0hq/dev0/internal/app.UpdaterPublicKeyBase64=...` so the built-in Wails v3 updater enforces signatures (fail-closed).
2. **Distribution channels:** [`dev0hq/scoop-bucket`](https://github.com/dev0hq/scoop-bucket) and templates under [`packaging/`](packaging/README.md) are ready. Set repository secret `SCOOP_BUCKET_TOKEN` (fine-grained PAT with **Contents: Read and write** on `dev0hq/scoop-bucket`) to auto-publish `bucket/dev0.json` on each stable `v*` tag, and submit [`packaging/winget/`](packaging/winget/) to `microsoft/winget-pkgs` after the first release.
