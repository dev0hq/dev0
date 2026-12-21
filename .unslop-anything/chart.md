# dev0 — UI Quality & Brand Chart (`.unslop-anything/chart.md`)

Standing context for static and visual design audits of `github.com/dev0hq/dev0`.

## Platform & Stack

- **Platform:** Desktop application (Windows-first, with Linux & macOS targets).
- **Runtime:** Go `1.26` + Wails `v3.1.0` (WebView2 on Windows, WebKitGTK 6.0 on Linux, WKWebView on macOS).
- **Frontend:** Svelte `5` (runes), TypeScript, `bits-ui` headless portals, CodeMirror 6 (lazy-loaded), `@xterm/xterm` (lazy-loaded), and custom CSS custom properties in `frontend/src/styles/tokens.css` (zero Tailwind CSS).
- **Modes & Densities:** `system` / `dark` / `light` themes, `comfortable` / `compact` densities, optional user `accentOverride`.

## Top Daily-Driver Tasks (Operate Mode)

1. **Local Stack:** Start/stop managed services, PHP-CGI pools, watchers, and scheduled jobs; inspect and open `*.test` sites, `.env`, TLS, and logs.
2. **Data & API:** Browse and query SQLite/MySQL/Postgres tables safely (Safe Mode + `confirmProd`), inspect Redis keys/memory/slowlog, send local HTTP/GraphQL/WS/SSE requests, and inspect captured traffic/webhooks.
3. **Remote & Shell:** Run local ConPTY/PTY shells, manage SSH hosts/SFTP/tunnels, and operate trusted Remote SSH Devboxes (`systemd --user` / `supervisord`).
4. **Workspaces, Code & Config:** Switch declarative `.dev0.json` workspaces, review multi-forge PRs/MRs, manage opt-in Tier A/B plugins, and configure safety/MCP guardrails.

## Brand & Visual Direction — Quiet Graphite Workbench

Evolution of Warm Graphite Workbench (`DESIGN.md`): `Operate` mode, `VARIANCE 2 | MOTION 1 | DENSITY 9`, signature **The Quiet Rack Line**.

- **3 Tonal Surface Layers:**
  - `L0` Frame/Well (`--bg-deep`: `#11100e` dark / `#eae6de` light) for TitleBar, LeftRail, StatusBar, and code/terminal wells.
  - `L1` Canvas (`--bg`: `#151412` dark / `#f6f4ef` light; `--bg-ctx` aliased to `var(--bg)`) for active panes, sidebars, toolbars, and edge-to-edge tables.
  - `L2` Lift/Selection (`--surface` / `--surface-2`) for floating overlays, inputs, hover, and active selection (`--sel-bg`).
- **Structural Hairlines Only:** Softened `--border` (`#26231e` dark / `#ded9cf` light) on structural pane/table/form boundaries; zero resting shadows on flat UI (`--shadow-sm`/`--shadow-lg` exclusively on portaled overlays, dialogs, tooltips, toasts).
- **Borderless Ghost Secondary Controls:** Secondary `.btn` controls inside `.wb-toolbar` (non-primary, non-danger) are transparent at rest and lift to `--surface-2` on hover/focus.
- **Rare Amber Rule:** `#e5a93b` (dark) / `#835714` (light) is reserved strictly for (1) the single primary CTA per view, (2) `:focus-visible` ring + text caret, and (3) `2px` active edge indicator + actionable alert dots. Floating menu highlights (`.ui-floating-item[data-highlighted]`) use `var(--surface-2)`.
- **Text-First Status & `.badge.err` Contract:** Neutral, healthy, stopped, and count metadata render as plain text (`--text-2` / `--muted`); earned tint pills (`.badge.err`, `.badge.red`, `.badge.warn`) are reserved for `PROD`, errors, conflicts, and untrusted/drifted states.
- **Typography:** 2-weight `IBM Plex Sans` (`400` / `600`) owns all UI chrome; `Bricolage Grotesque` is reserved strictly for Brand wordmark, `UiDialog` titles, and `UiEmptyState` titles; `JetBrains Mono` (`tabular-nums`) is strictly for code, logs, metrics, ports, paths, domains, hashes, and `<kbd>`.
- **Radii:** 2 core radii (`4px` via `--radius-sm`/`--radius-md`, `8px` via `--radius-lg`/`--radius-xl`) plus `--radius-full` (`9999px`) and `--radius-xs` (`3px`) for compact keycaps/segments.

## Documented Detector Waivers

| Rule / Check | Location | Rationale |
| --- | --- | --- |
| `clickable-div` | `frontend/src/components/XTermPane.svelte:443` | `.xterm-host` wraps xterm.js's rendered `<canvas>` and internal hidden `<textarea>` helper; clicking the container delegates focus via `term?.focus()`. Carries `role="region"` and descriptive `aria-label`. |
| `placeholder-label` | `frontend/src/components/ui/UiFormField.svelte:21` (and consumers passing `forId`), `frontend/src/views/database/DbInsertRowDialog.svelte:89-92` | `<UiFormField forId="...">` renders an explicit `<label class="form-label" for={forId}>` paired to the slotted input/select/textarea; `DbInsertRowDialog` pairs a dynamic `<label for={...}>`. Static AST scanners miss cross-component label pairing. Any `<UiFormField>` call *missing* `forId` is a real bug and is **not** waived. |
| `color-no-hex` / swatch inline styles | `frontend/src/views/settings/SettingsAppearanceTab.svelte` | Preset accent color picker swatches render user-selectable data hex values (`#e5a93b`, etc.) as swatch previews, not un-tokenized UI chrome. All layout/surface/text chrome remains strictly tokenized via `tokens.css`. |

## Honest Verification Scope

- Automated static checks enforced in CI: Prettier, ESLint (no native `<select>`, module isolation, RPC wrapper boundary), Stylelint (no hex colors or hardcoded `border-radius` px outside `tokens.css`, no `Inter`, no font `< 11px`), `svelte-check`, Node unit tests, Vite build, and headless Playwright smoke (`e2e/smoke.spec.mjs`).
- Live rendered WebView2/Chromium visual regression, 200% zoom/high-DPI overflow checks, computed pixel contrast audits, and live CDP overlay checks remain tracked for full visual QA gates (`v4.0` Phase 5) and must not be claimed as passing from static checks alone.
