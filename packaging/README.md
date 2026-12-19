# Distribution Packaging Templates

Templates for publishing `dev0` to Scoop and WinGet once a real `v*` GitHub Release exists.

## Scoop (`dev0hq/scoop-bucket`)

- Repository: <https://github.com/dev0hq/scoop-bucket>
- Template: [`scoop/dev0.json.tmpl`](scoop/dev0.json.tmpl) (targets the portable `dev0-vX.Y.Z-windows-amd64.exe` binary and renames it to `dev0.exe`).
- **Automatic updates:** Add a fine-grained repository secret named `SCOOP_BUCKET_TOKEN` in `dev0hq/dev0` with **Contents: Read and write** scoped to `dev0hq/scoop-bucket`. On every non-prerelease `v*` tag, [`.github/workflows/release.yml`](../.github/workflows/release.yml) updates `bucket/dev0.json` using the real SHA-256 from `SHA256SUMS.txt`.
- **Manual fallback:** Replace `__VERSION__` and `__SHA256__` (lowercase) in `scoop/dev0.json.tmpl` and commit it as `bucket/dev0.json` in `dev0hq/scoop-bucket`.

Once published, users install with:

```powershell
scoop bucket add dev0 https://github.com/dev0hq/scoop-bucket
scoop install dev0/dev0
```

## WinGet (`microsoft/winget-pkgs`)

- Templates: [`winget/`](winget/) (targets the per-user NSIS installer `dev0-vX.Y.Z-windows-amd64-installer.exe` with `InstallerType: nullsoft`, `Scope: user`, `/S` silent switch).
- **Publish after your first stable release:**
  1. Replace `__VERSION__` and `__INSTALLER_SHA256_UPPER__` (uppercase SHA-256 from `SHA256SUMS.txt`), OR run `wingetcreate new https://github.com/dev0hq/dev0/releases/download/vX.Y.Z/dev0-vX.Y.Z-windows-amd64-installer.exe`.
  2. Validate locally: `winget validate --manifest packaging\winget`.
  3. Test install/uninstall: `winget install --manifest packaging\winget`.
  4. Submit a PR to `microsoft/winget-pkgs` under `manifests/d/dev0hq/dev0/<VERSION>/` (or automate future updates with `wingetcreate update` and a `WINGET_TOKEN` secret).

> **Note:** WinGet validates live HTTPS URLs and checks binaries for reputation/malware; Authenticode signing (`RELEASING.md`) is recommended before submitting to `microsoft/winget-pkgs`.
