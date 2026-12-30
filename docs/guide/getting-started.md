# Getting Started

`dev0` runs native Windows binaries (Nginx, PHP, MySQL/MariaDB, PostgreSQL, Redis, Mailpit, and custom daemons) inside managed Job Objects — with no Docker daemon or WSL 2 VM required.

## Prerequisites

- **Windows 10 or 11 (`x64` or `arm64`)**
- **Microsoft Edge WebView2 Runtime** (preinstalled on Windows 11; the NSIS installer checks for it on Windows 10 and prompts you to install the Evergreen Runtime if missing)

## Install

### Option 1: Windows Installer (Recommended)

1. Download the latest Windows installer (`dev0-v<version>-windows-amd64-installer.exe`) from [GitHub Releases](https://github.com/dev0hq/dev0/releases/latest). *(On `v11.0.0`, installers include paired signed `dev0 + dev0d` co-updates on IPC v10.)*
2. *(Optional)* Verify the SHA-256 checksum against `SHA256SUMS.txt`:

   ```powershell
   Get-FileHash .\dev0-v11.0.0-windows-amd64-installer.exe -Algorithm SHA256
   ```

3. Run the per-user installer. No Administrator prompt is required; it adds Start Menu, Desktop, and Add/Remove Programs entries under `HKCU`.

::: warning SmartScreen prompt
Releases are currently unsigned. After confirming the SHA-256 hash matches `SHA256SUMS.txt`, click **More info** → **Run anyway**.
:::

### Option 2: Portable Executable

Download `dev0-v11.0.0-windows-amd64.exe`, place it in any folder (for example `C:\Tools\dev0\`), and launch it directly. All state lives under `%AppData%\dev0\`.

### Option 3: Scoop / WinGet

```powershell
scoop bucket add dev0 https://github.com/dev0hq/scoop-bucket
scoop install dev0/dev0
```

WinGet manifest templates live under [`packaging/`](../../packaging/README.md).

### Option 4: Build from Source

Requires Go `1.26+`, Node.js `22+`, and Wails v3 CLI (`v3.1.0`):

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
git clone https://github.com/dev0hq/dev0.git
cd dev0

cd frontend
npm ci
npm run build
cd ..

wails3 generate bindings -ts -d frontend/bindings
go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .
```

The production executable is written to `build\bin\dev0.exe`.

## First 5 Minutes

1. **Launch `dev0`.** Default configuration is created at `%AppData%\dev0\config.json` with `bindAddress: "127.0.0.1"`, `tld: "test"`, `safeModeDefault: true`, and `theme: "system"`.
2. **Run Doctor.** Click **Doctor** in the titlebar (or press `Ctrl+K` → **Run dev0 doctor diagnostics**) to verify runtimes, ports, and paths.
3. **Start your stack.** Open **Services**. Existing runtimes from Laragon, Scoop, Chocolatey, or `PATH` are detected automatically; missing runtimes can be downloaded as SHA-256 verified portable archives.
4. **Confirm project roots.** Open **Settings** and verify `wwwRoots` (defaults to `%UserProfile%\www`). Folders appear under **Sites** as `<folder>.test`.
5. **Sync hosts and TLS when needed.** Use **Sync hosts** in **Sites** for one-shot UAC elevation (`--sync-hosts`) and **Trust CA** to add the local `.test` Root CA to your current user's certificate store.

## Core Keyboard Shortcuts

| Shortcut | Config Key | Action |
| --- | --- | --- |
| `Ctrl+K` | `overrides.keybindings.palette` | Open command palette |
| ``Ctrl+` `` | `overrides.keybindings.logs` | Toggle bottom system log drawer |
| `Ctrl+R` | `overrides.keybindings.refresh` | Refresh active view |

Customize bindings in `%AppData%\dev0\config.json` under `overrides.keybindings`. See [Configuration](/configuration).

## Pop-Out Windows & Tray

- **Tray popover:** Live status indicator, quick start/stop controls, and configurable tray flags (`autoStartTray`, `minimizeToTray`, `startMinimized`).
- **Standalone module windows:** Pop out any of the **9 modules** (**Services**, **Sites**, **Logs**, **SSH**, **Databases**, **Redis**, **HTTP**, **Reviews**, **Terminal**) or **Mailpit** (`/?window=module`) from the titlebar pop-out button, right-clicking a rail icon, or pressing `Ctrl+K`.
- **Single instance:** Launching a second copy hands focus off over encrypted single-instance IPC instead of spawning duplicate daemons.
