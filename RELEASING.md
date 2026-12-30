# Releasing dev0

`dev0` uses [Semantic Versioning](https://semver.org/) (`vMAJOR.MINOR.PATCH`) and automated tag-driven GitHub Releases across Windows (`amd64`/`arm64`), macOS (`arm64`/`amd64`), and Linux (`amd64`/`arm64`), bundling both `dev0` and `dev0d`. Release tag rules are defined in [`.github/rulesets/release-tags.json`](.github/rulesets/release-tags.json).

## Release Cadence

| Change type | Cadence | Tag / Channel |
| --- | --- | --- |
| **Docs & GitHub Pages** (`docs/**`) | Continuous | Auto-deployed on merge to `main` via `.github/workflows/pages.yml` (no tag) |
| **Security hotfixes** (CVEs, `govulncheck`, advisories) | Immediate (`24–48h`) | Patch `vX.Y.(Z+1)` |
| **Bug fixes** (`v12.0.x`) | Weekly batch (or immediate for regressions/crashes) | Patch `vX.Y.(Z+1)` |
| **New features** (`v12.x.0`) | Every `2–4 weeks` once smoke-tested | Minor `vX.(Y+1).0` (`-beta.1` / `-rc.1` first for schema/daemon/TLS changes) |
| **Breaking changes** (`v12.0.0`+) | Rare, planned | Major `(X+1).0.0` with migration & rollback guide (`docs/migration/`) |

Prerelease tags containing `-` (e.g., `v12.0.0-rc.1`) are automatically marked as GitHub prereleases and skipped by Scoop/WinGet/Homebrew auto-updates.

## Release Checklist

1. **Choose the next version** (e.g., `v12.0.0` or `v12.0.1`).
2. **Bump version strings** before tagging with `node scripts/bump-version.mjs X.Y.Z`:
   - `AppVersion` in `internal/app/app.go`
   - `FALLBACK_APP_VERSION` in `frontend/src/lib/version.ts`
   - `version` in `frontend/package.json`
   - Windows exe metadata in `build/windows/info.json` and `build/windows/wails.exe.manifest`
   - Default `APP_VERSION` / `APP_FILE_VERSION` defines in `build/windows/installer/dev0.nsi`
3. **Update [CHANGELOG.md](CHANGELOG.md):** Move entries from `[Unreleased]` under `## [X.Y.Z] - YYYY-MM-DD`.
4. **Review [README.md](README.md) & visual assets:** Confirm **What's Inside**, **Install**, **Measured Footprint** (`dev0.exe`, `dev0d.exe`, eager `index.js <= 80 kB / <= 26 kB gz`), and links match the release.
5. **Run the full Release Verification Gate:**
   ```powershell
   # Go (Windows + cross-OS vet + daemon + server + race)
   gofmt -s -l .
   go vet ./...
   golangci-lint run --timeout=5m
   go test -race ./...
   go build -tags server -o build/bin/dev0-server-ci.exe .
   go build -trimpath -o build/bin/dev0d.exe ./cmd/dev0d
   $env:GOOS='linux'; go vet -tags purego ./internal/...; Remove-Item Env:GOOS
   $env:GOOS='darwin'; go vet -tags purego ./internal/...; Remove-Item Env:GOOS

   # Frontend (audit, format, lint, CSS, Svelte/TS check, tests, bundle budget <= 80 kB / <= 26 kB gz)
   Push-Location frontend
   npm audit --audit-level=high
   npm run format:check
   npm run lint
   npm run lint:css
   npm run check
   npm test
   npm run build
   Pop-Location

   # Docs build & Playwright matrix
   Push-Location docs; npm audit --audit-level=high; npm run docs:build; Pop-Location
   # Requires dev0-server.exe running on http://127.0.0.1:18080 (see .github/workflows/ci.yml)
   npx --prefix e2e playwright test
   ```
6. **Commit (GPG-signed), tag, and push:**
   ```powershell
   git commit -S -am "chore: release vX.Y.Z"
   git tag -s vX.Y.Z -m "dev0 vX.Y.Z"
   git push origin main vX.Y.Z
   ```

Pushing a `v*` tag triggers [`.github/workflows/release.yml`](.github/workflows/release.yml), which:

1. Runs `go vet`, `go test`, `govulncheck`, `npm audit --audit-level=high` (`0` vulns incl. devDeps), and frontend `check` + `build` (all third-party GitHub Actions pinned to verified 40-char commit SHAs).
2. Builds Windows (`amd64`/`arm64`) `dev0.exe`, `dev0d.exe`, and per-user NSIS `3.13.0` installers (`dev0.nsi` bundling both binaries).
3. Builds macOS (`arm64`/`amd64`) `.app` + `.dmg` + `.tar.gz` and Linux (`amd64`/`arm64`) `.AppImage` + `.deb` + `.tar.gz` bundling both `dev0` and `dev0d`.
4. Generates CycloneDX 1.5 SBOMs for both Go (`sbom.cdx.json`) and frontend npm (`sbom-frontend.cdx.json`), **required Ed25519ph updater `manifest.json`** (`DEV0_UPDATER_PRIVKEY`/`PUBKEY` required on stable `v10.0.0+` tags), and `SHA256SUMS.txt`.
5. Enforces **blocking SLSA build provenance** (`actions/attest-build-provenance`) on stable tags, installs pinned `sigstore/cosign-installer` for conditional keyless Sigstore bundle signing, publishes the GitHub Release, and updates Scoop (`dev0hq/scoop-bucket`), WinGet (`microsoft/winget-pkgs`, opt-in via repo variable `ENABLE_WINGET_PUBLISH=true` plus `WINGET_TOKEN` once the initial package PR is accepted), and Homebrew (`dev0hq/homebrew-tap` when `HOMEBREW_TAP_TOKEN` is set) on stable tags.

## Post-Build Smoke Test Checklist

Before announcing a stable release, verify on a clean Windows 10/11 profile:

- Confirm `Get-FileHash -Algorithm SHA256` matches `SHA256SUMS.txt` and both `sbom.cdx.json` and `sbom-frontend.cdx.json` are attached.
- Run the per-user installer (no admin prompt); confirm both `dev0.exe` and `dev0d.exe` install cleanly and `dev0d.exe -version` reports `ipc v10`.
- Launch `dev0` non-elevated, run **Doctor**, verify `dev0d` reconnects cleanly (`Quit GUI only` vs `Quit & stop stack`), and verify `--in-process` fallback starts cleanly.
- Verify `v7/v8/v9 → v10` upgrade creates `config.v{7,8,9}.*.bak.json` (`0600`), preserving prior choices (direct `< v7` is rejected with upgrade-via-`v10.x` guidance).

## Rollback / Bad Release

- Never force-push or reuse a published `v*` tag.
- If a published release has a critical issue: mark it as a prerelease (or draft) on GitHub Releases, document the rollback drill ([`docs/migration/v10-to-v11.md`](docs/migration/v10-to-v11.md)), fix on `main`, and cut a new patch tag (`vX.Y.(Z+1)`).
