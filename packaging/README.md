# Distribution Packaging Templates

Templates for publishing `dev0` (`dev0` GUI/CLI + `dev0d` per-user runtime daemon) across Windows, macOS, and Linux package managers once a `v*` GitHub Release exists.

## Scoop (`dev0hq/scoop-bucket`)

- Repository: <https://github.com/dev0hq/scoop-bucket>
- Template: [`scoop/dev0.json.tmpl`](scoop/dev0.json.tmpl) — bundles both `dev0.exe` and `dev0d.exe` for Windows `amd64` and `arm64`.
- **Automatic updates:** Add repository secret `SCOOP_BUCKET_TOKEN` in `dev0hq/dev0` with **Contents: Read and write** scoped to `dev0hq/scoop-bucket`. On every non-prerelease `v*` tag, [`.github/workflows/release.yml`](../.github/workflows/release.yml) renders `scoop/dev0.json.tmpl` with all four checksums from `SHA256SUMS.txt` (`__SHA256__`, `__SHA256_ARM64__`, `__DAEMON_SHA256__`, `__DAEMON_SHA256_ARM64__`) and updates `bucket/dev0.json`.

```powershell
scoop bucket add dev0 https://github.com/dev0hq/scoop-bucket
scoop install dev0/dev0
```

## WinGet (`microsoft/winget-pkgs`)

- Templates: [`winget/`](winget/) — targets the per-user NSIS installers (`dev0-vX.Y.Z-windows-{amd64,arm64}-installer.exe`, which install both `dev0.exe` and `dev0d.exe` with `InstallerType: nullsoft`, `Scope: user`, `/S`).
- **Automatic updates:** Gated behind repository variable `ENABLE_WINGET_PUBLISH=true` and repository secret `WINGET_TOKEN` for `wingetcreate update` in `release.yml`, or submit manually:
  1. Replace `__VERSION__`, `__INSTALLER_SHA256_UPPER__`, and `__INSTALLER_SHA256_ARM64_UPPER__` (uppercase SHA-256 from `SHA256SUMS.txt`).
  2. Validate locally: `winget validate --manifest packaging\winget`.
  3. Submit to `microsoft/winget-pkgs` under `manifests/d/dev0hq/dev0/<VERSION>/`.

## Homebrew Cask (`dev0hq/homebrew-tap`)

- Template: [`homebrew/dev0.rb.tmpl`](homebrew/dev0.rb.tmpl) — installs the ad-hoc signed `dev0.app` bundle (with `dev0` and `dev0d` linked on `PATH`) from `dev0-vX.Y.Z-darwin-{arm64,amd64}.dmg`.
- **Automatic updates:** Add repository secret `HOMEBREW_TAP_TOKEN` in `dev0hq/dev0` with **Contents: Read and write** scoped to `dev0hq/homebrew-tap`. On every non-prerelease `v*` tag, [`.github/workflows/release.yml`](../.github/workflows/release.yml) renders `homebrew/dev0.rb.tmpl` with `__VERSION__`, `__SHA256_DARWIN_ARM64__`, and `__SHA256_DARWIN_AMD64__` from `SHA256SUMS.txt` and commits `Casks/dev0.rb`.

```bash
brew tap dev0hq/tap
brew install --cask dev0
```

## Linux Packages (`.deb`, `.AppImage`, `.tar.gz`)

- Scripts: [`linux/package-deb.sh`](linux/package-deb.sh), [`linux/package-appimage.sh`](linux/package-appimage.sh), and [`linux/dev0.desktop`](linux/dev0.desktop).
- Every `v*` release builds `dev0-vX.Y.Z-linux-{amd64,arm64}.{deb,AppImage,tar.gz}` and `dev0d-vX.Y.Z-linux-{amd64,arm64}.tar.gz` bundling both `dev0` and `dev0d`.
- `appimagetool` (`1.9.1`) is SHA-256 verified during CI builds before packaging.

## SBOM & Build Provenance

Every `v*` release attaches:
- `sbom.cdx.json` — CycloneDX 1.5 Go-module SBOM generated from `go list -m -json all`.
- `sbom-frontend.cdx.json` — CycloneDX frontend npm SBOM generated from `npm --prefix frontend sbom --sbom-format cyclonedx --package-lock-only`.
- `SHA256SUMS.txt` — canonical SHA-256 digests across all OS binaries, installers, archives, and SBOMs.
- `manifest.json` — Ed25519ph-signed update manifest (when `DEV0_UPDATER_PRIVKEY`/`PUBKEY` are configured).
- SLSA build provenance attestations (`actions/attest-build-provenance`, enforced on stable tags and `continue-on-error` on prereleases).
