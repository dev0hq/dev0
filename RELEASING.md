# Releasing dev0

`dev0` uses [Semantic Versioning](https://semver.org/) (`vMAJOR.MINOR.PATCH`) and automated tag-driven GitHub Releases.

## Release Checklist

1. **Choose the next version** (e.g., `v0.1.0` for initial preview, `v1.0.0` for first stable release, `v1.0.1` for fixes).
   - Use `-alpha.1`, `-beta.1`, or `-rc.1` suffixes for prereleases (the workflow flags them automatically via GitHub's prerelease setting when using `v*-*`).
2. **Bump version strings** before tagging:
   - `AppVersion` in `internal/app/app.go`
   - `FALLBACK_BOOT.version` in `frontend/src/lib/backend.ts`
   - (Optional) Add `"info": { "productVersion": "X.Y.Z", "productName": "dev0", "companyName": "dev0hq" }` to `wails.json` so Windows exe/installer metadata in `build/windows/info.json` and `build/windows/installer/project.nsi` stay in sync.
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
2. Installs Wails CLI `v2.13.0` and NSIS.
3. Builds `build/bin/dev0.exe` and `build/bin/dev0-amd64-installer.exe`.
4. Copies artifacts to versioned names (`dev0-vX.Y.Z-windows-amd64.exe` and `dev0-vX.Y.Z-windows-amd64-installer.exe`).
5. Computes `SHA256SUMS.txt`.
6. Creates a GitHub Release with auto-generated notes and attaches all three files.

## Manual Local Release Build

```powershell
wails build -clean -platform windows/amd64 -nsis
Get-FileHash build\bin\dev0.exe, build\bin\dev0-amd64-installer.exe -Algorithm SHA256
```

## Recommended Future Upgrades

1. **Inject `AppVersion` via `-ldflags`:** Change `const AppVersion` in `internal/app/app.go` to `var AppVersion` so CI can pass `-ldflags "-X github.com/dev0hq/dev0/internal/app.AppVersion=${VERSION}"` directly from the Git tag.
2. **Windows code signing:** Sign both the binary and NSIS installer (e.g., Azure Trusted Signing or an OV/EV certificate via `signtool` hooks in `build/windows/installer/project.nsi`) to prevent SmartScreen warnings.
3. **Distribution channels:** Publish a companion `github.com/dev0hq/scoop-bucket` manifest and/or `winget` PR pointing to the release installer URL + SHA-256 checksum.
4. **In-app update check:** Query `https://api.github.com/repos/dev0hq/dev0/releases/latest` (opt-in or non-blocking) and notify users when a newer tag is published.
