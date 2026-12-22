# UI Kit

**Quiet Graphite Workbench (v4)** is the locked design system for `dev0`. Every desktop view, modal, popover, and feature module uses the tokens in [`frontend/src/styles/tokens.css`](../frontend/src/styles/tokens.css) and the headless `bits-ui` primitives in [`frontend/src/components/ui/`](../frontend/src/components/ui/).

Use the live controls below to test **Dark / Light** polarity, **Comfortable / Compact** density, and **accent overrides** with live WCAG contrast ratios.

<UiKitShowcase />

## Signature Element: The Quiet Rack Line

`dev0` avoids floating card grids, nested bordered panels, and decorative chrome. Every view is an edge-to-edge workspace built on **3 tonal layers** and `1px` structural hairlines (`--border`):

- **64px vertical shell frame:** `38px` TitleBar + `26px` unified `ShellStatusBar` (absorbing the collapsed LogDrawer trigger).
- **4-cluster LeftRail (`48px` collapsed / `172px` expanded):** *Local Stack* (`Services`, `Sites`, `Workspaces`), *Data & API* (`Database`, `Redis`, `HTTP`), *Remote & Shell* (`Terminal`, `SSH`, `Remotes`), and *Inspect & Code* (`Logs`, `Reviews`, opt-in `Plugins`), with `Settings` and `Collapse` pinned at the bottom and zero dots on healthy or idle modules.
- **Flat active selection:** tonal step (`--surface-2`) + `2px` `--accent` edge indicator (`.sel-row`) — never bordered amber pills on every row.
- **Single-row toolbar** (`.wb-toolbar`, `44px` comfortable / `38px` compact) with borderless ghost secondary buttons at rest, one primary action, and a `⋯` overflow menu.
- **Text-first status & hairline rows** (`.list-row`, `.check-row`, `<UiMetaRow>`) with hover-revealed icon actions (`.row-hover-actions`).

## Locked Quiet Graphite v4 Rules

1. **Three tonal layers + structural hairlines only.** L0 Frame/Well (`--bg-deep`), L1 Canvas (`--bg`, with `--bg-ctx: var(--bg)`), and L2 Lift/Selection (`--surface` / `--surface-2`). Zero resting shadows on flat UI (`--shadow-sm` / `--shadow-lg` belong exclusively on portaled overlays, dialogs, tooltips, and toasts).
2. **Token-only color, radius, and layer values.** Reference colors, radii, shadows, and z-index layers solely through CSS custom properties from `tokens.css` so dark/light switching and `accentOverride` keep working.
3. **Zero legacy v1 CSS.** Retired v1 classes (`.page-head`, `.page-sub`, `.summary-strip`, `.metric*`, `.table-wrap`, `.panel*`, `.empty-state`) are deleted from `tokens.css`. Use `.workbench`, `<UiToolbar>`, `<UiSplitPane>`, `<UiEmptyState>`, `<UiMetaRow>`, and flat hairline rows.
4. **Borderless ghost toolbar & one primary + one overflow.** Secondary `.btn` controls inside `.wb-toolbar` are transparent at rest and lift to `--surface-2` on hover/focus. Every view header shows at most `1` solid primary button (`--accent`), `1–2` secondary or icon actions, and moves remaining commands into a `⋯` `<UiDropdownMenu>`.
5. **Rare amber.** Reserve solid `--accent` strictly for (1) the single primary CTA per view, (2) `:focus-visible` rings + text caret, and (3) `2px` active edge indicators + actionable alert/unread dots. Highlighted floating items (`.ui-floating-item[data-highlighted]`) use `--surface-2`.
6. **Two-weight chrome typography & tabular measurements.** `IBM Plex Sans` (`400` Regular + `600` Semibold) owns all UI chrome. `Bricolage Grotesque` is reserved strictly for the Brand wordmark, `UiDialog` titles, and `UiEmptyState` titles. `JetBrains Mono` (`tabular-nums`) is strictly for code, ports, PIDs, paths, hosts, versions, SQL, JSON, logs, diffs, metrics, and keycaps.
7. **Text-first status & earned `.badge.err`.** Neutral/stopped/count metadata renders as plain `--text-2` / `--muted` text separated by `<UiMetaRow>` gaps (no ` · ` middle-dot strings). Tinted pills (`.badge.err`, `.badge.red`, `.badge.warn`) are reserved for `PROD`, errors, conflicts, untrusted/drifted specs, and active warnings.
8. **No self-narrating chrome, zero red row walls, layered portals.** Omit feature-list paragraphs and backend jargon (`Wails v3`, `HKCU`, `zip-slip`). Destructive row actions live in hover-revealed `⋯` menus or confirmation dialogs. Portaled `bits-ui` menus render on `--z-floating` (`115`), strictly above dialogs (`85–95`) and alert dialogs (`100`).

## Token Reference

### Colors

| Token | Dark (`Quiet Graphite`) | Light (`Warm Stone`) | Layer / Role |
| --- | --- | --- | --- |
| `--bg-deep` | `#11100e` | `#eae6de` | **L0 Frame / Well** — TitleBar, LeftRail, StatusBar, inputs, code & terminal wells |
| `--bg` | `#151412` | `#f6f4ef` | **L1 Canvas** — panes, sidebars, toolbars (`--bg-ctx: var(--bg)`), edge-to-edge tables |
| `--surface` | `#1c1a17` | `#fcfbf8` | **L2 Lift** — elevated dialogs, popovers, default buttons |
| `--surface-2` | `#23201c` | `#edeae3` | **L2 Selection** — selected rows, highlighted menu items, neutral badges |
| `--surface-hover` | `#292520` | `#e5e1d8` | Row and control hover |
| `--border` | `#26231e` | `#ded9cf` | Softened `1px` structural pane, table, and form hairlines |
| `--border-strong` | `#433d34` | `#b6afa3` | Control, input, and dialog borders |
| `--text` | `#f2ede4` | `#1a1815` | Primary ink |
| `--text-2` | `#c2b9ac` | `#464037` | Secondary ink |
| `--muted` | `#a2988a` | `#5c554b` | Metadata, hints, inactive tabs |
| `--accent` | `#e5a93b` | `#835714` | Primary action, `:focus-visible` ring, caret, `2px` active indicator |
| `--accent-ink` | `#16130e` | `#fcfbf8` | Foreground ink on solid `--accent` |
| `--teal` | `#57b8a8` | `#176659` | Running / healthy status |
| `--teal-bg` | `#142724` | `#dcece8` | Healthy status badge / banner background |
| `--red` | `#eb7672` | `#a82824` | Error / destructive status (`.badge.err`, `.badge.red`) |
| `--red-bg` | `#2c1716` | `#f7dfde` | Error / danger background |
| `--red-border` | `#6b2d2a` | `#d69b99` | Error / danger border |
| `--term-bg` | `#11100e` | `#f7f4ee` | Terminal & log surface |
| `--term-fg` | `#e6dfd3` | `#1e1b17` | Terminal & log text |

### Typography

Bundled locally as `.woff2` — zero external CDNs, zero `Inter`:

| Variable | Family | Weights | Usage |
| --- | --- | --- | --- |
| `--font-ui` | `'IBM Plex Sans', system-ui, sans-serif` | `400`, `600` | All UI chrome: toolbars, headings, tabs, buttons, labels, body (`14px` default, `12–18px` user setting) |
| `--font-display` | `'Bricolage Grotesque', system-ui, sans-serif` | `500–700` | Strictly Brand wordmark, `UiDialog` titles, and `UiEmptyState` titles |
| `--font-mono` | `'JetBrains Mono', ui-monospace, Consolas, monospace` | `400`, `600` | Ports, PIDs, paths, hosts, versions, SQL, JSON, logs, diffs, metrics, `<kbd>` |

Minimum allowed font size is `11px`. `font-variant-numeric: tabular-nums` is enabled globally on `html, body` so numbers align vertically.

### Spacing, Frame & Density

| Variable | Comfortable | Compact |
| --- | --- | --- |
| `--titlebar-h` / `--statusbar-h` | `38px` / `26px` | `38px` / `26px` |
| `--toolbar-h` | `44px` | `38px` |
| `--rail-w` / `--rail-w-expanded` | `48px` / `172px` | `48px` / `172px` |
| `--rail-item-h` | `38px` | `36px` |
| `--row-pad-y` | `10px` | `6px` |
| `--panel-pad` | `14px 16px` | `10px 12px` |
| `--control-gap` | `10px` | `6px` |
| `--list-row-pad` | `8px 12px` | `5px 10px` |
| `--sidebar-w` | `240px` | `240px` |
| `--btn-h` / `--btn-h-sm` | `34px` / `28px` | `34px` / `28px` |
| `--input-h` / `--input-h-sm` | `32px` / `28px` | `32px` / `28px` |
| `--indicator-w` | `2px` | `2px` |

### Border Radii (2 Steps + Full)

| Variable | Value | Typical Use |
| --- | --- | --- |
| `--radius-xs` | `3px` | Segmented active pill, keycaps |
| `--radius-sm` / `--radius-md` | `4px` | Buttons, inputs, selects, badges, tooltips, menu items, segmented tracks |
| `--radius-lg` / `--radius-xl` | `8px` | Floating menus, dialogs, and alert dialogs |
| `--radius-full` | `9999px` | Status dots, spinners, scrollbar thumbs |

### Z-Index Layers

| Variable | Value | Layer |
| --- | --- | --- |
| `--z-base` | `1` | Normal workbench panes |
| `--z-sticky` | `5` | Sticky headers and split handles |
| `--z-popover` | `25` | Inline anchored popovers |
| `--z-palette` | `50` | Command palette |
| `--z-menu` | `60` | Non-portaled menus |
| `--z-modal` | `85` | Secondary modals (`level="modal"`) |
| `--z-dialog` | `90` | Standard dialogs (`level="dialog"`) |
| `--z-dialog-top` | `95` | Stacked dialogs (`level="top"`) |
| `--z-alert` | `100` | Confirmation `UiAlertDialog` |
| `--z-floating` | `115` | Portaled `UiDropdownMenu`, `UiContextMenu`, `UiSelect`, `UiPopover` |
| `--z-tooltip` | `120` | Portaled `UiTooltip` |
| `--z-toast` | `130` | Toast notifications |

## Component API Matrix

All 17 UI primitives live under `frontend/src/components/ui/` and are re-exported from `frontend/src/components/ui/index.ts`, alongside `Icon.svelte` and `BrandMark.svelte`.

| Component | Key Props | Purpose |
| --- | --- | --- |
| `UiAlertDialog` | `open`, `title`, `description`, `dismissible`, `initialFocus`, `width`, `onClose`, `body`, `actions` | Destructive / confirmation dialog rendered on `--z-alert` (`100`). |
| `UiButton` | `variant` (`default` \| `primary` \| `ghost` \| `danger` \| `icon`), `size` (`md` \| `sm`), `type`, `icon`, `iconRight`, `active`, `disabled`, `loading`, `title`, `ariaLabel`, `ariaPressed`, `className`, `onclick` | Standard, primary, ghost, danger, and square icon buttons with built-in spinner. |
| `UiCodeEditor` | `value`, `lang`, `readonly`, `placeholder`, `minHeight`, `onchange` | Lazy-loaded CodeMirror 6 editor (SQL, JSON, YAML, INI, Nginx, shell, diff). |
| `UiContextMenu` | `items` (`UiMenuItem[]`), `disabled`, `children`, `trigger` | Right-click menu portaled onto `--z-floating` (`115`). |
| `UiDialog` | `open`, `onClose`, `title`, `description`, `ariaLabel`, `ariaBusy`, `level` (`palette` \| `modal` \| `dialog` \| `top`), `align` (`center` \| `top`), `width`, `height`, `padding`, `overflow`, `dismissible`, `initialFocus` | Focus-trapped modal container with hairline header and Escape handling. |
| `UiDropdownMenu` | `label`, `items` (`UiMenuAction` \| `UiMenuSeparator`), `align`, `side`, `sideOffset`, `triggerClass`, `triggerIcon`, `triggerIconSize`, `showChevron`, `ariaLabel`, `title`, `trigger` | Overflow `⋯` and header dropdown menus with icon, shortcut, and danger rows. |
| `UiEmptyState` | `icon`, `title`, `description`, `centered`, `action` | Flat empty state with `Bricolage Grotesque` title and single recovery action. |
| `UiFormField` | `label`, `forId`, `hint`, `error`, `required`, `className`, `headerRight`, `children` | Label above input (`forId` required for accessibility), helper hint or inline error below. |
| `UiMetaRow` | `items` (`UiMetaItem[]`), `className` | Flex-gap metadata strip replacing ` · ` middle-dot chains. |
| `UiPopover` | `open`, `onOpenChange`, `side`, `align`, `sideOffset`, `ariaLabel`, `contentClass`, `trigger`, `children` | Anchored floating surface on `--z-floating` (`115`). |
| `UiSafeModeBadge` | `active`, `onclick`, `title` | Focusable Safe Mode status badge with accessible tooltip/trigger. |
| `UiSelect` | `items` (`UiSelectItem[]`), `value`, `onValueChange`, `id`, `ariaLabel`, `placeholder`, `disabled`, `compact`, `fullWidth`, `mono`, `align`, `maxWidth`, `className` | Headless `bits-ui` replacement for native `<select>`. |
| `UiSplitPane` | `direction` (`horizontal` \| `vertical`), `storageKey`, `defaultSize`, `minFirst`, `maxFirst`, `minSecond`, `ariaLabel`, `className`, `first`, `second` | Resizable hairline-divided split layout with keyboard support and persistence. |
| `UiStatusDot` | `tone` (`ok` \| `warn` \| `err` \| `off` \| `idle`), `label`, `title`, `mono`, `pulse` | `7px` daemon/session status dot with optional text label. |
| `UiTabs` | `items` (`UiTabItem[]`), `value`, `onValueChange`, `variant` (`underline` \| `segmented`), `size` (`md` \| `sm`), `ariaLabel`, `className` | Underline tabs (`2px` bottom indicator) or compact segmented switches. |
| `UiToolbar` | `title`, `titleTag` (`h1` \| `h2` \| `span`), `className`, `meta`, `center`, `actions` | Edge-to-edge top toolbar anchored to `--toolbar-h`. |
| `UiTooltip` | `content`, `side`, `align`, `sideOffset`, `disabled`, `child` | Keyboard-accessible tooltip portaled onto `--z-tooltip` (`120`). |
| `Icon` | `name`, `size` (default `18`) | Shared `1.75px` stroke monochrome SVG icon set (`frontend/src/components/Icon.svelte`). |
| `BrandMark` | `size` (default `20`), `status` (`ok` \| `warn` \| `err` \| `off`), `className` | Geometric `d0` rack monogram with live status LED (`frontend/src/components/BrandMark.svelte`). |

## UX Copy: Do / Don't

Write plain, developer-focused copy that explains what happens without narrating architecture.

| Do | Don't |
| --- | --- |
| `Starts automatically when you sign in.` | `Managed via Wails v3 Autostart (HKCU\...\Run\dev0)` |
| `Subtle translucency on Windows 11 (requires restart).` | `Uses Wails v3 BackgroundTypeTranslucent + Mica on Windows 11 22621+.` |
| `Downloads and verifies a Windows archive using its SHA-256 checksum.` | `Downloads an HTTPS Windows .zip archive with zip-slip protection and SHA256SUMS verification.` |
| `Checks GitHub Releases and verifies downloads with a SHA-256 checksum.` | `Uses Wails v3 built-in updater with SHA256SUMS verification.` |
| `Settings` (clean toolbar title) | `Settings` + `App behavior, system tray, theme, paths, safety, and modules persisted to config.json.` |
| `Appearance` (clean section title) | `Appearance` + `Live preview` right-side tag |
| `OS keyring` | `Windows Credential Manager` (in cross-platform views) |

## Automated Enforcement

Design and architecture invariants are checked automatically on every lint pass, test run, and pull request:

- **Stylelint** ([`frontend/.stylelintrc.json`](../frontend/.stylelintrc.json)):
  - Disallows hardcoded hex colors (`color-no-hex`) and named colors (`color-named`) outside `src/styles/tokens.css`.
  - Disallows `border-radius` in `px` outside `tokens.css` (must use `--radius-*`).
  - Disallows `Inter`, `font-size < 11px`, `#000` / `#000000`, and `rgb(0,0,0)` / `rgba(0,0,0,...)`.
  - Disallows duplicate selectors (`no-duplicate-selectors`).
- **ESLint** ([`frontend/eslint.config.js`](../frontend/eslint.config.js)):
  - Bans native `<select>` elements across `src/**/*.{ts,js,svelte}` — use `<UiSelect>`.
  - Blocks direct `window.go` / `globalThis.go` access (must use `invoke()` from `src/lib/invoke.ts`).
  - Enforces cross-module isolation so feature modules share types only through `src/lib/` or shell events.
  - Bans `@html` tags (`svelte/no-at-html-tags`), `eval`, and unused variables.
- **Go Architectural Tests** ([`internal/app/arch_test.go`](../internal/app/arch_test.go)):
  - `TestArchMaxSvelteFileLOC` enforces `<= 450 LOC` across every `frontend/src/**/*.svelte` component.
  - `TestArchMaxGoFileLOC` enforces `<= 800 LOC` across every non-test Go file.
- **Playwright Matrix** ([`e2e/smoke.spec.mjs`](../e2e/smoke.spec.mjs)):
  - Verifies Dark + Light themes, Compact + Comfortable densities, `768×640` & `1280×720` viewports, `200%` zoom horizontal-overflow guard, zero `console.error` / `pageerror`, and accessible navigation across all 4 LeftRail clusters.
- **CI Gates**:
  - Run inside `frontend/`: `npm run format:check && npm run lint && npm run lint:css && npm run check && npm test && npm run build` (eager `index.js <= 80 kB` raw / `<= 26 kB` gzip).

## New Module & PR Checklist

Before opening a pull request that adds or updates UI:

- [ ] Root container uses `.workbench` + `<UiToolbar title="...">` with zero legacy v1 classes.
- [ ] Header has at most **1** solid primary button, **1–2** borderless ghost secondary/icon actions, and puts the rest inside `<UiDropdownMenu>`.
- [ ] Split panes use `<UiSplitPane>` or single `1px` hairlines — zero box-in-box nesting.
- [ ] Selected navigation, tab, and list rows use flat `.sel-row` (`--surface-2` + `2px` `--accent` edge bar).
- [ ] Zero native `<select>` elements; every dropdown uses `<UiSelect>`.
- [ ] Zero hardcoded hex colors, pure black, `Inter`, `font-size < 11px`, or `border-radius: Npx`.
- [ ] Every `<UiFormField>` includes `forId` matching its control; metadata chains use `<UiMetaRow>`.
- [ ] Every `.svelte` component is `<= 450 LOC`.
- [ ] Both **Dark** and **Light** themes and **Comfortable** and **Compact** densities render legibly at `768×640`, `1280×720`, and `200%` zoom with zero horizontal overflow.
- [ ] `npm run lint`, `npm run lint:css`, `npm run check`, `npm test`, and `npm run build` pass inside `frontend/`.
