# Distribution Packaging Templates

Templates for publishing `dev0` (`dev0` GUI/CLI + `dev0d` per-user runtime daemon) across Windows and macOS package managers once a `v*` GitHub Release exists.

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
- **Automatic updates:** Configure repository secret `WINGET_TOKEN` for `wingetcreate update` in `release.yml`, or submit manually:
  1. Replace `__VERSION__`, `__INSTALLER_SHA256_UPPER__`, and `__INSTALLER_SHA256_ARM64_UPPER__` (uppercase SHA-256 from `SHA256SUMS.txt`).
  2. Validate locally: `winget validate --manifest packaging\winget`.
  3. Submit to `microsoft/winget-pkgs` under `manifests/d/dev0hq/dev0/<VERSION>/`.

## Homebrew Cask (`dev0hq/homebrew-tap`)

- Template: [`homebrew/dev0.rb.tmpl`](homebrew/dev0.rb.tmpl) — installs both `dev0` and `dev0d` from `dev0-vX.Y.Z-darwin-{arm64,amd64}.tar.gz`.
- Replace `__VERSION__`, `__SHA256_DARWIN_ARM64__`, and `__SHA256_DARWIN_AMD64__` from `SHA256SUMS.txt` and commit as `Casks/dev0.rb` in `dev0hq/homebrew-tap`:

```bash
brew tap dev0hq/tap
brew install --cask dev0
```

## SBOM & Build Provenance

Every `v*` release attaches:
- `sbom.cdx.json` — CycloneDX 1.5 Go-module SBOM generated from `go list -m -json all`.
- `SHA256SUMS.txt` — canonical SHA-256 digests across all OS binaries, installers, archives, and SBOM.
- `manifest.json` — Ed25519ph-signed update manifest (when `DEV0_UPDATER_PRIVKEY`/`PUBKEY` are configured).
- SLSA build provenance attestations (`actions/attest-build-provenance`).
