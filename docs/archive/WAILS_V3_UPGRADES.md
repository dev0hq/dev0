> **Archived snapshot:** This Wails v3.1.0 roadmap is kept for historical context only. Most planned items (release migration, native tray, `Autostart`, `HandleStream`, multi-window pop-outs, updater, notifications, hotkeys, encrypted single-instance IPC, file drop, and Mica backdrop) are now implemented; see [`../../AGENTS.md`](../../AGENTS.md) and [`../architecture.md`](../architecture.md) for current architecture.

# Wails v3.1.0 Upgrade Roadmap for `dev0`

This document catalogs every concrete upgrade `dev0` can make by fully adopting the Wails `v3.1.0` runtime already declared in `go.mod` (`github.com/wailsapp/wails/v3 v3.1.0`) and `frontend/package.json` (`@wailsio/runtime ^3.1.0`).

All Go package names, struct fields, method signatures, and event constants below were verified against the installed `github.com/wailsapp/wails/v3@v3.1.0` module source and `@wailsio/runtime@3.1.0` type definitions.

> **Verification note:** `https://wails.io/whats-new/` returned HTTP 403 during automated fetching, so high-level v3 feature highlights were cross-checked against web search results and verified directly against the installed `v3.1.0` source tree.

---

## 1. Current State Snapshot

`dev0` has already completed the core v3 migration (explicit `application.New`, `application.Service` per module, static TypeScript bindings, `Screen`, `Dialog.OpenFile`, `Browser.OpenURL`, and `Event`). Several areas still carry v2 leftovers, custom Win32 code, or miss v3.1.0 APIs.

| Area | Current Implementation | Wails v3.1.0 Capability | Status |
| :--- | :--- | :--- | :--- |
| App bootstrap & RPC | `application.New` + `wailsApp.RegisterService(svc)` (`main.go:170-204`) | Explicit `App` + `application.Service` | Done |
| Bindings & frontend API | `frontend/bindings/` imported by 11 API files | `wails3 generate bindings -ts -d frontend/bindings` | Done |
| Release build & config | `wails/v2/cmd/wails@v2.13.0` + `wails.json` v2 schema | `wails3` + Taskfile or Wake (`wails.yaml`) | Broken / stale |
| Legacy bindings dir | `frontend/wailsjs/` (deleted in working tree; unstaged) | Commit deletion | Cleanup pending |
| Single-instance guard | `SingleInstance` wired (`main.go:177-185`, `com.dev0hq.dev0`) | Add `EncryptionKey` + arg/URL forwarding | Partial |
| System tray | 402-line Win32 loop (`internal/tray/tray_windows.go`) | `wailsApp.SystemTray.New()` | Custom |
| Launch at startup | 33-line Registry code (`internal/app/startup_windows.go`) | `wailsApp.Autostart` | Custom |
| PTY & SSH output | `Event.Emit` + 16 ms string batching (`mod_terminal.go`, `mod_ssh.go`) | `wailsApp.HandleStream` + `Stream` (`WailsSocket`) | Suboptimal |
| Live log tail | Poll-only `QueryLogs` / `TailLogFile` (`mod_logs.go`) | `HandleStream` / `JSONStream` | Suboptimal |
| Windows | Single `main` window (`main.go:206-220`) | Multi-window + tray-anchored popover | Unused |
| In-app updater | Listed as future work (`RELEASING.md:52`) | `wailsApp.Updater` (`pkg/updater`) | Missing |
| OS notifications | In-app DOM toasts only | `pkg/services/notifications` (Windows Toast) | Missing |
| Hotkeys | Hardcoded DOM `keydown` (`App.svelte:376-384`) | `wailsApp.GlobalShortcut` + `wailsApp.KeyBinding` | Partial |
| Context menus | Custom DOM menu (`SshView.svelte:679`) | `wailsApp.ContextMenu` | Custom |
| Save & confirm dialogs | Only `Dialog.OpenFile()` (`internal/app/app.go:599-640`) | `Dialog.SaveFile()`, `Info`/`Question`/`Warning`/`Error` | Partial |
| Drag-and-drop files | Not enabled | `EnableFileDrop: true` + `WindowFilesDropped` | Missing |
| Titlebar hit-testing | CSS `--wails-draggable: drag` (`TitleBar.svelte:115`) | `NonClientRegionSupport: true` (`app-region: drag`) | Optional polish |
| Clipboard | `navigator.clipboard.writeText` (`frontend/src/lib/ui.ts:9`) | `wailsApp.Clipboard` fallback | Optional polish |
| Error / log hooks | Default Wails logger & panic handling | `Options.Logger`, `ErrorHandler`, `PanicHandler`, `PostShutdown` | Unused |
| Headless server mode | Desktop-only | `go build -tags server` + `Options.Server` | Unused |
| AI/UI test automation | None | `go build -tags mcp` (zero code changes) | Unused |

---

## 2. Phase 0 — Fix v2 Leftovers & Broken Release Pipeline (1–2 hours)

**Priority:** Critical (do this first).

### Problem

- `.github/workflows/release.yml:33` installs `github.com/wailsapp/wails/v2/cmd/wails@v2.13.0` and line `65` runs `wails build -clean -platform windows/amd64 -nsis`.
- `wails.json:2` still declares `"$schema": "https://wails.io/schemas/config.v2.json"`.
- `frontend/wailsjs/` is already deleted in the working tree (unstaged) and has zero references under `frontend/src/` or `.github/` — commit the deletion.
- Documentation still references Wails v2:
  - `README.md:109, 112, 120, 176` (`wails/v2/cmd/wails@v2.13.0`, `wails build`, `Wails v2.13`)
  - `RELEASING.md:12, 34, 43` (`wails.json`, Wails CLI `v2.13.0`, `wails build`)
  - `AGENTS.md` (already notes `v3.1.0`, double-check any stray references after upgrading build files)

### Actions

1. **Migrate release build to `wails3`:**
   - Replace the v2 CLI install in `.github/workflows/release.yml` with `wails3` (pinned to the matching `v3.1.0` tag).
   - Adopt either the inspectable Taskfile pipeline (`build/Taskfile.yml` + `build/windows/Taskfile.yml`) or v3.1.0's experimental **Wake** (`wails.yaml`) configuration to unify app metadata, frontend build, binding generation, Windows binary build, and NSIS packaging.
   - Inject `AppVersion` via `-ldflags "-X github.com/dev0hq/dev0/internal/app.AppVersion=..."` (change `const AppVersion` in `internal/app/app.go:27` to `var AppVersion`) so tagged releases and the future updater always agree on version.
2. **Commit removal of `frontend/wailsjs/`** after confirming no external scripts depend on it.
3. **Retire or replace `wails.json`** once `wails3` Taskfile / `wails.yaml` is verified on CI.
4. **Update `README.md` and `RELEASING.md`** so build instructions use `wails3` and `wails3 generate bindings -ts -d frontend/bindings`.

### Verification

- `git grep -n "wailsjs\|v2\.13\|config\.v2\.json"` returns no stale references.
- A dry-run release build produces `build/bin/dev0.exe` and the NSIS installer using `wails3`.

---

## 3. Phase 1 — Replace Custom Win32 Plumbing & Harden Single Instance (2–4 hours)

**Priority:** High ROI — deletes ~435 lines of custom Win32 code, hardens single-instance IPC, and unlocks cross-platform parity.

### 3.1 Single Instance Hardening (`application.Options.SingleInstance`)

`main.go:177-185` already configures `SingleInstance` (`UniqueID: "com.dev0hq.dev0"`) and calls `appSvc.RestoreWindow()` (`internal/app/app.go:401`). Two v3 capabilities remain unused:

- **`EncryptionKey` (`[32]byte`):** currently unset, so second-instance IPC payloads travel unencrypted. Generate/persist a per-install 32-byte key in `store.SecretStore` if forwarding sensitive args/paths.
- **Arg / working-dir forwarding:** `OnSecondInstanceLaunch` currently ignores `application.SecondInstanceData` (`_ application.SecondInstanceData`). Handle `data.Args` and `data.WorkingDir` (e.g., opening a dropped/passed project folder or `dev0://` deep link in the running instance).

**Note on `--sync-hosts`, `--trust-ca`, and `--cli`:** Keep those early `os.Args` checks in `main.go:68-167` **before** `application.New(...)` (already done correctly) so elevated one-shot helpers and CLI invocations never trigger single-instance locking.

### 3.2 Native System Tray (`wailsApp.SystemTray.New()`)

`internal/tray/tray_windows.go` (402 lines) manually registers a Win32 window class, runs a dedicated OS-locked message loop, extracts the icon, and calls `Shell_NotifyIconW`, `CreatePopupMenu`, and `TrackPopupMenu`.

`wailsApp.SystemTray.New()` provides native equivalents out of the box:

- `SetIcon(bytes []byte)` and `SetDarkModeIcon(bytes []byte)` (embed icons with `//go:embed` instead of `ExtractIconW` / relative `..\..\build\windows\icon.ico` path probing).
- `SetTooltip(tooltip string)` (can update live with running service counts, e.g. `dev0 — 4/6 services running`).
- `SetMenu(menu *application.Menu)` with `Add`, `AddSeparator`, `AddCheckbox`, and dynamic state updates (`menu.Update()`).
- `OnClick`, `OnDoubleClick`, `OnRightClick`, `OpenMenu`.
- `AttachWindow(win)` + `WindowOffset(px)` + `WindowDebounce(d)` + `ToggleWindow()` (for the Phase 3 quick-control popover).
- Clean shutdown via `tray.Destroy()`.

**Suggested menu structure:**

- Open `dev0`
- Running summary (disabled status item, updated on service state changes)
- Start all services / Stop all services
- Open config folder
- Quit `dev0`

**Cleanup:** Remove `internal/tray/tray_windows.go` and `internal/tray/tray_other.go` once parity is confirmed. Keep tray setup in a small helper under `internal/app/` (e.g., `tray.go`) that takes `*application.App`, `*application.WebviewWindow`, and callbacks into `ModuleHost`.

### 3.3 Built-in Autostart (`wailsApp.Autostart`)

`internal/app/startup_windows.go` (33 lines) and `startup_other.go` manually edit `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` under value name `"dev0"`.

Replace with Wails v3's cross-platform `AutostartManager` (supports Windows `HKCU\...\Run`, macOS `SMAppService` / LaunchAgent, and Linux XDG `.desktop`, and resolves symlinks automatically via `filepath.EvalSymlinks`):

```go
opts := application.AutostartOptions{
    Identifier: "dev0", // preserves existing HKCU\...\Run\dev0 key name
    // Optional: Arguments: []string{"--minimized"},
}
if enabled {
    err = wailsApp.Autostart.EnableWithOptions(opts)
} else {
    err = wailsApp.Autostart.Disable()
}
```

**Migration note:** Passing `Identifier: "dev0"` keeps parity with the value name already written by `startup_windows.go:13`, preventing duplicate Run entries for existing users. Also note `AutostartManager.IsEnabled()` and `Status()` let `SettingsView` reflect the **actual** OS registration state instead of only trusting `config.json`.

**Caveat:** `Autostart.Disable()` returns `nil` if not registered. On `-tags server` builds it returns `ErrAutostartNotSupported`.

---

## 4. Phase 2 — Binary Streaming for PTY & Live Logs (`HandleStream`) (3–6 hours)

**Priority:** High performance & cleanliness win.

### Current Bottleneck

- **Local ConPTY (`internal/app/mod_terminal.go:184-200`):** coalesces output with a custom `ptyBatchEmitter` (16 ms timer / 32 KiB cap) and calls `deps.EventsEmit("pty:data:"+sessionID, chunk)`.
- **SSH PTY (`internal/app/mod_ssh.go:348-364`):** same pattern via `sshpty:data:` and `sshpty:exit:`.
- **Frontend (`frontend/src/components/XTermPane.svelte:93-99`):** listens via `Events.On(dataEvent, ...)` and `Events.On(exitEvent, ...)`, and writes keystrokes back through separate RPC calls (`onInput`).
- **Logs (`internal/app/mod_logs.go:71-114`):** poll-only (`QueryLogs`, `TailLogFile`).

Every event goes through JSON encoding and `Event.Emit` JS evaluation, with no backpressure if a command prints megabytes quickly (e.g., `composer install`, `tail -f`, `grep -R`).

### Wails v3.1.0 Solution: `app.HandleStream` + `Stream` / `JSONStream`

On Go, `wailsApp.HandleStream(name, handler)` registers a per-connection goroutine receiving `*application.StreamConn` with:

- `Send(data []byte) error` (blocks under backpressure)
- `TrySend(data []byte) error` (non-blocking)
- `Receive() ([]byte, error)`
- `SendJSON(v any) error` / `ReceiveJSON(v any) error`
- `Context() context.Context` (cancelled on close/reload/shutdown)

On TypeScript, `@wailsio/runtime` exports:

- `Stream(name: string): WailsSocket | WebSocket` (binary default `binaryType = "arraybuffer"`; **automatically uses a real WebSocket in `-tags server` builds**)
- `JSONStream(name: string): JSONSocket` (typed object framing paired with `SendJSON` / `ReceiveJSON`)

### Recommended Stream Endpoints

| Stream Name | Framing | Direction | Replaces |
| :--- | :--- | :--- | :--- |
| `pty:local` | Binary output (`ArrayBuffer`) + small JSON/control prefix or RPC `ResizeLocalPTY` | Bidirectional (`term.onData` → `ws.send`, ConPTY → `conn.Send`) | `pty:data:<id>`, `WriteLocalPTY`, `ptyBatchEmitter` |
| `pty:ssh` | Binary output (`ArrayBuffer`) + bidirectional stdin | Bidirectional | `sshpty:data:<id>`, `WriteSSHPTY`, `ptyBatchEmitter` |
| `logs:live` | `JSONStream` (`logs.Entry` batches) | Server → client (client sends `{ source, level, search }`) | Repeated `QueryLogs` polling |

### Minimal Go Pattern

```go
wailsApp.HandleStream("pty:local", func(conn *application.StreamConn) {
    // 1. Read initial open frame { sessionId, workDir, cols, rows }.
    // 2. Start ConPTY; forward raw []byte chunks via conn.Send(chunk).
    // 3. Loop conn.Receive(): write stdin bytes (or handle resize/close).
    // 4. Close PTY when conn.Context() is done or Receive returns error.
})
```

### Minimal Svelte Pattern (`XTermPane.svelte`)

```ts
import { Stream } from '@wailsio/runtime';

const ws = Stream(streamName); // e.g. 'pty:local'
ws.binaryType = 'arraybuffer';
ws.onmessage = (ev) => {
  if (ev.data instanceof ArrayBuffer) {
    term?.write(new Uint8Array(ev.data));
  }
};
dataDisposable = term.onData((data) => {
  if (ws.readyState === ws.OPEN) ws.send(data);
});
```

### Notes & Edge Cases

- Keep `isDesktop()` guard in `XTermPane.svelte:58-90` so Vite browser preview still degrades cleanly.
- Keep `pty:exit` / `sshpty:exit` signaled via a clean close code/reason or a final control frame so `XTermPane` still renders exit status accurately without racing buffered stdout.
- Keep `stripControlSeqs(...)` (`XTermPane.svelte:36-43`) when displaying error strings in UI chrome.
- Remember to validate `sessionID` ownership and `workDir` roots on stream open just like the existing RPC methods do.
- You can remove `ptyBatchEmitter` once both local and SSH PTYs use `StreamConn` (or keep a small coalescer only if profiling shows excessive tiny-frame overhead).

---

## 5. Phase 3 — Multi-Window Workbench & Tray Popover (4–8 hours)

**Priority:** High UX impact for power users.

Currently `main.go:206-220` spawns a single `WebviewWindow` named `"main"`. Wails v3 allows creating, naming, focusing, and closing independent windows at runtime via `wailsApp.Window.NewWithOptions(...)` and `wailsApp.Window.GetByName(name)`.

### 5.1 Tray-Anchored Quick Popover

Create a compact, frameless, taskbar-hidden popover attached directly to the tray icon:

```go
popover := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
    Name:             "tray-popover",
    URL:              "/?window=popover",
    Width:            340,
    Height:           420,
    Frameless:        true,
    Hidden:           true,
    AlwaysOnTop:      true,
    BackgroundColour: application.NewRGB(20, 19, 17),
    Windows: application.WindowsWindow{
        HiddenOnTaskbar: true,
        Theme:           application.SystemDefault,
    },
})
tray.AttachWindow(popover).WindowOffset(8)
```

- Left-clicking the tray icon toggles the popover right above the taskbar notification area.
- Popover shows live service status toggles (Nginx, PHP, MySQL, Postgres, Redis, Mailpit), active `.test` site links, and a button to open the full workbench.
- Hide on blur (`events.Common.WindowLostFocus`) while keeping `main` hidden.

### 5.2 Pop-Out Module Windows

Add a small window manager helper (e.g., `internal/app/windows.go`) exposed via `App` RPCs (`OpenModuleWindow(moduleID, targetID)`):

| Candidate | Window Name Pattern | Cardinality | Benefit |
| :--- | :--- | :--- | :--- |
| Live Logs | `logs` | Singleton (focus if open) | Keep logs on a second monitor while coding |
| Mailpit Inbox | `mailpit` | Singleton | Replaces modal `MailpitModal.svelte` |
| Local Terminal | `terminal:<id>` | Multi-instance | Independent shell windows per project |
| SSH Session | `ssh:<hostID>` | Multi-instance | Side-by-side prod/staging SSH windows |
| Database Editor | `db:<connID>` | Multi-instance | Compare tables/queries or ER diagram beside code |

### Implementation Guidelines

- Route via URL query string (`/?window=module&id=logs&target=...`) in `frontend/src/main.ts` or `App.svelte` so the same embedded `frontend/dist` bundle powers every window with minimal chrome (no redundant rail/sidebar in pop-outs).
- Always clamp initial bounds via `wailsApp.Screen` (reuse the existing sizing logic from `app.go:313-337`) for mixed-DPI multi-monitor setups.
- Emit `events` or share updates across windows so theme changes (`data-resolved-theme`) and service state changes stay synchronized across all open windows.
- Guard `BeforeClose()` (`app.go:372-380`) so `MinimizeToTray` **only** intercepts the `main` window; pop-out windows should close and destroy normally to free WebView2 memory.
- Keep `DisableQuitOnLastWindowClosed: true` (`main.go:192`) when tray is active.

---

## 6. Phase 4 — Built-in v3.1.0 Desktop Features (4–6 hours total)

### 6.1 In-App Self-Updater (`wailsApp.Updater`)

`RELEASING.md:52` currently lists "In-app update check" as future work. Wails v3.1.0 includes `github.com/wailsapp/wails/v3/pkg/updater` with a pluggable provider interface (`providers/github`, `providers/keygen`, `providers/appcast`, `providers/endpoint`), streaming progress events, cryptographic signature verification, and atomic binary swap helpers.

```go
import (
    "github.com/wailsapp/wails/v3/pkg/updater"
    "github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

ghProvider, err := github.New(github.Config{
    Repository:    "dev0hq/dev0",
    ChecksumAsset: "SHA256SUMS.txt", // matches RELEASING.md artifact name
    // Optional custom AssetMatcher if release asset names don't match default heuristics.
})
if err != nil {
    return err
}
err = wailsApp.Updater.Init(updater.Config{
    CurrentVersion: strings.TrimPrefix(app.AppVersion, "v"),
    Providers:      []updater.Provider{ghProvider},
    // Strongly recommended: pin a public key so signature verification is mandatory (fail-closed).
    // PublicKey:   embeddedReleasePubKey,
    CheckInterval:  24 * time.Hour,
    Window:         updater.WindowNone, // or &updater.BuiltinWindow{CSS: ...}
})
```

- **Events emitted:** `wails:updater:check-started`, `update-available`, `no-update`, `download-started`, `download-progress`, `download-complete`, `verifying`, `installing`, `update-ready`, `error`, `meta`.
- **Important v3.1.0 detail:** `pkg/updater/config.go` has a stale comment saying `Config.Window` is "not yet wired", while `pkg/updater/window.go` and `window_lifecycle.go` define `BuiltinWindow`, `WindowNone`, and user-action events (`wails:updater:user:install`, `skip`, `remind`, `cancel`, `restart`). Test both `WindowNone` (native `dev0` Svelte banner inside Settings/TitleBar) and `&updater.BuiltinWindow{}` when wiring this up so you don't hit an incomplete code path.
- **Security note:** Once `Config.PublicKey` is set, the updater fails closed — unsigned or digest-only releases are rejected. Wire signing into `.github/workflows/release.yml` before pinning `PublicKey`.
- **No PAT in binary:** `dev0hq/dev0` should rely on anonymous public GitHub API checks (60 req/hr per IP); never embed a GitHub token in the client executable.

### 6.2 Native Windows Toast Notifications (`pkg/services/notifications`)

Register `notifications.New()` as a service inside `appSvc.Services()` (`internal/app/app.go:290-296`). On Windows it uses Windows Toast notifications via `wintoast` (supporting actions, reply fields, sounds, `ThreadID` grouping, `InterruptionLevel`, and in-process scheduled timers).

High-value triggers for `dev0`:

- **Service crash / unexpected exit** (action buttons: `Restart`, `View logs`)
- **Share tunnel opened/stopped** (action: `Copy URL`, `Open in browser`)
- **Mailpit new email received** when window is hidden (grouped by `ThreadID: "mailpit"`)
- **Database backup / import complete or failed**
- **Update available** (if using `updater.WindowNone`)

Keep notifications opt-in per category in `config.Config` and suppress noise when `mainWin` is already focused.

### 6.3 Global Shortcuts & Config-Driven Keybindings

Currently `frontend/src/App.svelte:376-384` hardcodes `Ctrl+K` and `Ctrl+\`` in a DOM `keydown` listener, ignoring `cfg.keybindings` (`internal/config/config.go:183-187`: `"palette"`, `"logs"`, `"refresh"`).

- **Global hotkey (`wailsApp.GlobalShortcut`):** System-wide shortcut that works even when `dev0` is hidden to tray or another editor has focus (e.g., `Ctrl+Shift+Space` or user-chosen binding):
  ```go
  err := wailsApp.GlobalShortcut.Register("Ctrl+Shift+Space", func() {
      mainWin.Show()
      mainWin.UnMinimise()
      mainWin.Focus()
      wailsApp.Event.Emit("shell:open-palette")
  })
  ```
  Handle registration errors gracefully (another app may already own the shortcut). Always unregister old bindings when `cfg.Keybindings` changes and rely on `UnregisterAll()` during shutdown.
- **In-app bindings (`wailsApp.KeyBinding`):** Bind `cfg.Keybindings["palette"]`, `"logs"`, and `"refresh"` via `wailsApp.KeyBinding.Add(accel, func(win application.Window) { ... })` so shortcuts work uniformly across all pop-out windows, not just whichever DOM listener is mounted.

### 6.4 Native Menus, Dialogs, File Drop & Clipboard

- **Native Context Menus (`wailsApp.ContextMenu`):**
  - Replace custom DOM right-click menu in `frontend/src/views/SshView.svelte:679` (`SshSessionSidebar.svelte:66`) with a native OS popup menu (Connect, Copy SSH command, Edit host, Delete).
  - Add native context menus for site rows (Open `.test`, Open in Editor, Open Stack Shell, Reveal in Explorer) and service rows (Start/Stop/Restart, Open Config).
- **Native Save & Confirmation Dialogs (`wailsApp.Dialog`):**
  - Add `SaveFileWithOptions` / `SaveFile()` RPC in `internal/app/app.go` for `DBAPI.ExportQuery` (`mod_db.go:313`) and `ProfilesAPI.ExportProfile` / `ExportEncryptedProfile` (`mod_settings.go:144, 168`) instead of passing raw text back to the browser.
  - Optional: use `Dialog.Question()` / `Dialog.Warning()` for critical tray-initiated actions where no window is visible (e.g., confirming destructive reset). Keep in-app `ConfirmModal.svelte` for normal UI flows so styling stays consistent with `DESIGN.md`.
- **OS File Drag-and-Drop (`EnableFileDrop: true`):**
  - Enable `EnableFileDrop: true` on `mainWin` (`main.go:206`).
  - Mark drop zones in Svelte with the `data-file-drop-target` attribute (verified in `webview_window_options.go:188`).
  - Listen for `events.Common.WindowFilesDropped` in Go and read `e.Context().DroppedFiles()` (verified in `context_window_event.go`).
  - Great targets: drop `.sql` files onto Database view to invoke `ImportSQLDump` (`mod_db.go:392`), drop a folder onto Sites view to register/inspect a site, or drop an SSH private key into `HostEditorModal`.
  - **Security:** Validate every dropped path against symlink checks, file type/size caps, and allowed extensions before reading or storing.
- **Clipboard Fallback (`wailsApp.Clipboard`):**
  - Add a Go RPC fallback (`SetClipboardText` / `GetClipboardText` wrapping `wailsApp.Clipboard`) for `copyText()` in `frontend/src/lib/ui.ts:7-14` when `navigator.clipboard.writeText` rejects (e.g., after a tray/global-shortcut action before focus settles).

### 6.5 Windows 11 Visual Polish

- **Titlebar hit-testing (`NonClientRegionSupport: true`):**
  - `frontend/src/components/TitleBar.svelte:115` currently uses `--wails-draggable: drag` (handled by `@wailsio/runtime`'s `drag.js`).
  - Setting `Windows.NonClientRegionSupport: true` on `WebviewWindowOptions` enables WebView2's native non-client hit testing for `app-region: drag`, giving smoother Aero Snap, resize borders, and Windows 11 Snap Layouts support (verify behavior across WebView2 versions and keep a fallback for older runtimes).
- **Optional Translucent Backdrop:**
  - `BackgroundType: application.BackgroundTypeTranslucent` with `Windows.BackdropType: application.Mica` (or `Acrylic` / `Tabbed`, requires Windows 11 build 22621+) and `Windows.CustomTheme`. Only enable if it preserves contrast across both `dark` and `light` themes in `frontend/src/styles/tokens.css`.

---

## 7. Phase 5 — Observability, Server Mode & Dev Tooling (Optional)

### 7.1 Structured Lifecycle Hooks (`application.Options`)

Wire these fields in `main.go:170-194`:

- `Logger *slog.Logger` + `LogLevel`: bridge Wails system logs into `dev0`'s `logs.RingBuffer` (`internal/logs`) so framework warnings appear in the unified Logs view.
- `WarningHandler` / `ErrorHandler`: surface startup/WebView2 errors cleanly instead of silent stderr output under `-H windowsgui`.
- `PanicHandler func(*application.PanicDetails)`: log stack trace to disk under `%AppData%\dev0\logs\` before exit (critical when there is no attached console window).
- `PostShutdown`: final cleanup check after Wails releases OS resources.
- `ShouldQuit`: hook for vetoing quit if a database dump/import or runtime install is mid-flight.

### 7.2 Headless Server Mode (`go build -tags server`)

Wails v3.1.0 builds the same Go services and frontend as a standalone HTTP + WebSocket server when compiled with `-tags server` (no native window or WebView2 needed):

```go
// main.go inside application.Options{...}
Server: application.ServerOptions{
    Host: "127.0.0.1", // keep loopback default!
    Port: 8080,
    // WebSocketOriginPatterns: []string{"http://127.0.0.1:*"},
},
```

- **Why this pairs well with Phase 2:** `Stream()` (`WailsSocket`) automatically runs over a real WebSocket in server builds, so Terminal, SSH, and Live Logs keep working without rewriting frontend code.
- **Use cases:** Managing a headless Windows dev VM/build box or running smoke checks on `dev0` UI in a browser without launching WebView2.
- **Security rule:** Default `Host` to `127.0.0.1`. Do **not** bind `0.0.0.0` or set `WebSocketAllowAllOrigins: true` without TLS (`TLSOptions`) and an authentication layer (currently `dev0` assumes a local trusted desktop user).

### 7.3 Built-in MCP Server (`go build -tags mcp`)

`v3.1.0` includes an opt-in Model Context Protocol server (`pkg/application/mcp_enabled.go`) requiring **zero code changes**:

- Build with `-tags mcp` in dev/CI only (never in release builds).
- Configure via environment variables (`WAILS_MCP_HOST`, default `127.0.0.1`).
- Lets automated tests or AI coding agents inspect window state, evaluate UI checks, and verify multi-window flows against the real WebView2 app.

### 7.4 Official Utility Services Assessment

| Package | Recommendation | Reason |
| :--- | :--- | :--- |
| `pkg/services/notifications` | **Adopt** | Native Windows Toast with actions & grouping |
| `pkg/services/log` | **Optional** | Only useful if you want frontend code logging directly through Go `slog`; `dev0` already has `LogsAPI` + ring buffer |
| `pkg/services/kvstore` | **Skip** | `internal/store` SQLite (`dev0.db`) already provides durable KV (`GetKV` / `SetKV`) with migrations |
| `pkg/services/fileserver` | **Skip** | `internal/app/app.go` already handles scoped file access; do not expose arbitrary local dirs over HTTP |
| `pkg/services/sqlite` | **Skip** | `dev0` already uses `modernc.org/sqlite` with namespaced `module_migrations` |
| `pkg/services/dock` | **Skip (for now)** | macOS-only; revisit only if shipping macOS builds |

---

## 8. Features to Skip or Defer

1. **`purego` CGO-free builds (`WAILS_PUREGO=1`):** Targets macOS and Linux cross-compilation without a C compiler. `dev0` is Windows-first and already compiles cleanly without CGO on Windows.
2. **Experimental GPU-rendered UI toolkit (late 2026):** Early testing only; incompatible with `dev0`'s Svelte 5 frontend and `xterm.js` terminal panes.
3. **Experimental mobile builds (iOS / Android):** Out of scope for a local Windows web-stack workbench managing Nginx, PHP-CGI, MySQL, Postgres, and ConPTY.
4. **Custom IPC `Options.Transport`:** Default Wails v3 HTTP/IPC transport + `HandleStream` covers `dev0`'s needs without custom transport maintenance.
5. **Rewriting `internal/app/module_host.go`:** `dev0`'s `ModuleHost` + `RPCBinder` pattern already aligns cleanly with Wails v3's `application.NewService` model; extend it with narrow hooks rather than replacing it.

---

## 9. Security Checklist for These Upgrades

- **Never weaken process isolation:** Keep `--sync-hosts` and `--trust-ca` checks before `application.New(...)` (`main.go:68-135`). The GUI process must never run elevated.
- **Encrypt single-instance IPC (optional hardening):** Generate a per-install 32-byte key stored in Windows Credential Manager (`store.SecretStore`) for `SingleInstanceOptions.EncryptionKey`.
- **Fail-closed updater:** Pin `updater.Config.PublicKey` once release signing is configured in CI; never embed a GitHub PAT in the client.
- **Validate dropped files:** Check `DroppedFiles()` paths via `os.Lstat`, reject symlinks/non-regular files (or enforce directory roots for site drops), and cap read sizes before passing to `ImportSQLDump` or host-key loaders.
- **Keep `-tags server` loopback-only by default:** Never expose `Options.Server` beyond `127.0.0.1` without TLS and explicit authentication.
- **Exclude `-tags mcp` from release builds:** Gate it strictly to local dev/test builds.
- **Preserve `securityHeadersMiddleware` (`main.go:27-35`):** Ensure any new pop-out window or custom updater HTML still respects `appCSP` (do not add `unsafe-eval` or broad `connect-src`).

---

## 10. Suggested Order & Effort Summary

| Phase | Scope | Est. Effort | Primary Files |
| :--- | :--- | :--- | :--- |
| **Phase 0** | Fix `wails3` release CI, commit `frontend/wailsjs/` deletion, update docs | 1–2 h | `.github/workflows/release.yml`, `wails.json`, `README.md`, `RELEASING.md` |
| **Phase 1** | Harden `SingleInstance`, replace `SystemTray` & `Autostart` | 2–4 h | `main.go`, `internal/app/app.go`, `internal/tray/*`, `internal/app/startup_*` |
| **Phase 2** | `HandleStream` for local PTY, SSH PTY, and live logs | 3–6 h | `internal/app/mod_terminal.go`, `mod_ssh.go`, `mod_logs.go`, `XTermPane.svelte` |
| **Phase 3** | Tray popover + pop-out module windows | 4–8 h | `main.go`, `internal/app/windows.go`, `frontend/src/App.svelte` |
| **Phase 4** | Updater, Toast notifications, global shortcuts, native menus/dialogs/drop, titlebar polish | 4–6 h | `internal/app/app.go`, `mod_db.go`, `mod_settings.go`, `TitleBar.svelte`, `SshView.svelte` |
| **Phase 5** | `Logger`/`PanicHandler`, `-tags server`, `-tags mcp` | 2–4 h | `main.go`, CI workflow |

**Total (Phases 0–4):** ~14–26 hours of focused engineering, shippable incrementally one PR per phase.

### Verification Commands (Run After Each Phase)

```powershell
# Go vet & tests
go vet ./...
go test ./...

# Regenerate bindings when Go API structs/methods change
wails3 generate bindings -ts -d frontend/bindings

# Frontend check, tests & production build
cd frontend
npm run check
npm test
npm run build
cd ..

# Production desktop binary (no console window)
go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .

# Optional Phase 5 server-mode compile check
go build -tags server -o build/bin/dev0-server.exe .
```
