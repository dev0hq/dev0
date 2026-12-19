# Troubleshooting & FAQ

## Common Issues

### Port `80`, `443`, or `3306` already in use

Open **Services** to see which PID owns the conflicting port, stop the existing process (for example IIS, Laragon, XAMPP, or a Windows service), or change the port in your service configuration. You can also run:

```powershell
dev0.exe --cli doctor
```

### Blank window or missing WebView2 on Windows 10

Windows 11 includes Microsoft Edge WebView2 by default. On Windows 10, install the **Microsoft Edge WebView2 Evergreen Runtime** and relaunch `dev0.exe`. The NSIS installer also checks for WebView2 automatically.

### Windows SmartScreen warning

Release binaries are currently unsigned. Verify the file checksum against `SHA256SUMS.txt` first:

```powershell
Get-FileHash .\dev0-vX.Y.Z-windows-amd64-installer.exe -Algorithm SHA256
```

Once verified, click **More info** → **Run anyway**.

### HTTPS warning on `.test` sites

Trigger **Trust CA** from **Sites** (or press `Ctrl+K` → **Trust Root CA (UAC)**) and approve the Windows Root certificate confirmation dialog. The generated CA is name-constrained to `.test` domains and installed into the current user's Root store.

### Full reset or uninstall

1. Stop all managed services.
2. Quit `dev0` from the system tray icon.
3. Uninstall `dev0` from Add/Remove Programs (or delete the portable `.exe`).
4. Delete `%AppData%\dev0\`.
5. Remove saved `dev0` entries in **Windows Credential Manager**.

## FAQ

### Does upgrading wipe my sites, config, or databases?

No. All user data lives under `%AppData%\dev0\`, and secrets live in Windows Credential Manager — separate from the executable or installer directory.

### Can I keep using my existing Laragon or XAMPP binaries?

Yes. `dev0` detects existing installations automatically and runs side-by-side. Just avoid binding two web or database servers to the same port at the same time. See [Migrating from Laragon or XAMPP](/guide/migration).

### How do I update `dev0`?

Use the built-in updater check (or enable `autoCheckUpdates` in **Settings**), download the latest release from [GitHub Releases](https://github.com/dev0hq/dev0/releases), or run `scoop update dev0` once Scoop publishing is active.

### Is `dev0` available on macOS or Linux?

Windows 10/11 (x64) is the primary supported platform. `*_other.go` files exist only as compile stubs so packages stay clean on non-Windows hosts.
