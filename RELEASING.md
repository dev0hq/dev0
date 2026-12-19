# Releasing dev0

`dev0` uses [Semantic Versioning](https://semver.org/) (`vMAJOR.MINOR.PATCH`) and automated tag-driven GitHub Releases.

## Release Checklist

1. **Choose the next version** (e.g., `v0.1.0` for initial preview, `v1.0.0` for first stable release, `v1.0.1` for fixes).
   - Use `-alpha.1`, `-beta.1`, or `-rc.1` suffixes for prereleases (the workflow flags them automatically via GitHub's prerelease setting when using `v*-*`).
2. **Bump version strings** before tagging (CI also injects `internal/app.AppVersion` via `-ldflags -X`):
   - `AppVersion` in `internal/app/app.go`
   - `FALLBACK_BOOT.version` in `frontend/src/lib/coreApi.ts`
   - Windows exe/installer metadata in `build/windows/info.json` and `build/windows/installer/dev0.nsi`
3. **Run local verification:**
   ```powershell
   go vet ./...
   go test ./...
   cd frontend
   npm ci
   npm run check
   npm run build
   cd ..
   ```
4. **Update release notes** (commit a short summary or edit the generated GitHub Release notes after upload).
5. **Commit, tag, and push:**
   ```powershell
   git commit -am "chore: release vX.Y.Z"
   git tag -a vX.Y.Z -m "dev0 vX.Y.Z"
   git push origin main --tags
   ```

Pushing a `v*` tag triggers [`.github/workflows/release.yml`](.github/workflows/release.yml), which:

1. Runs `go vet ./...`, `go test ./...`, and frontend `check` + `build` on `windows-latest`.
2. Installs Wails v3 CLI `v3.1.0` and NSIS.
3. Generates Wails v3 bindings (`wails3 generate bindings -ts -d frontend/bindings`), builds `build/bin/dev0.exe` (`-tags production -ldflags -X`), and compiles `build/windows/installer/dev0.nsi`.
4. Copies artifacts to versioned names (`dev0-vX.Y.Z-windows-amd64.exe` and `dev0-vX.Y.Z-windows-amd64-installer.exe`).
5. Computes `SHA256SUMS.txt`.
6. Creates a GitHub Release with auto-generated notes and attaches all three files.

## Manual Local Release Build

```powershell
wails3 generate bindings -ts -d frontend/bindings
cd frontend; npm run build; cd ..
go build -tags production -ldflags "-H windowsgui -s -w -X github.com/dev0hq/dev0/internal/app.AppVersion=1.0.0" -o build/bin/dev0.exe .
Push-Location build/windows/installer; makensis dev0.nsi; Pop-Location
Get-FileHash build\bin\dev0.exe, build\bin\dev0-amd64-installer.exe -Algorithm SHA256
```

## Recommended Future Upgrades

1. **Windows code signing & updater public key:** Sign both the binary and NSIS installer (e.g., Azure Trusted Signing or an OV/EV certificate via `signtool`), and pass `DEV0_UPDATER_PUBKEY` (base64 Ed25519/ECDSA/RSA public key) to `-ldflags -X github.com/dev0hq/dev0/internal/app.UpdaterPublicKeyBase64=...` so the built-in Wails v3 updater enforces signatures (fail-closed).
2. **Distribution channels:** Publish a companion `github.com/dev0hq/scoop-bucket` manifest and/or `winget` PR pointing to the release installer URL + SHA-256 checksum.
