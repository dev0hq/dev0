# UI Kit

**Warm Graphite Workbench** is the living design system for `dev0`. Every desktop view, modal, popover, and feature module uses the tokens in [`frontend/src/styles/tokens.css`](../frontend/src/styles/tokens.css) and the headless `bits-ui` primitives in [`frontend/src/components/ui/`](../frontend/src/components/ui/).

Use the live controls below to test **Dark / Light** polarity, **Comfortable / Compact** density, and **accent overrides** with live WCAG contrast ratios.

<UiKitShowcase />

## Signature Element: The Rack Line Workbench

`dev0` avoids floating card grids and nested bordered panels. Every view is an edge-to-edge workspace split by crisp `1px` hairlines (`--border`):

- **Geometric `d0` mark** anchored in the titlebar and collapsible rail (`56px` / `176px`), with a live status LED (`ok`, `warn`, `err`, `off`).
- **Flat active selection** using a tonal step (`--surface-2`) and a `2px` `--accent` edge indicator (`.sel-row`) — never bordered amber pills on every row.
- **Single-height toolbar** (`.wb-toolbar`, `44px` comfortable / `38px` compact) holding the view title, optional tabular count metadata, one primary action, and a `⋯` overflow menu.
- **Live hairline rows** (`.list-row` and `.check-row`) with hover-revealed icon actions (`.row-hover-actions`).

## The Six Hard Rules

1. **Token-only color, radius, and layer values.** Reference colors, radii, shadows, and z-index layers solely through CSS custom properties from `tokens.css` so dark/light switching and `accentOverride` keep working.
2. **Zero box-in-box layouts.** Separate split panes with single `border-right` or `border-bottom` hairlines. Do not wrap bordered cards inside padded `.panel` containers.
3. **One primary + one overflow per header.** Show at most 1 solid primary button (`--accent`), 1–2 secondary or icon actions, and move remaining commands into a `⋯` `<UiDropdownMenu>`.
4. **No self-narrating chrome.** Omit feature-list `page-sub` paragraphs, right-side architecture tags (`ETag cached`, `Live preview`, `Guardrails`), and internal implementation names (`Wails v3`, `HKCU`, `zip-slip`) from user copy.
5. **Rare amber.** Reserve solid `--accent` for the single primary action per view, focus rings, and unread/attention indicators. Use `--surface-2` + `2px` edge indicator for selected navigation and list rows.
6. **Tabular monospace for measurements only.** Keep `--font-mono` for code, ports, PIDs, paths, hosts, versions, SQL, JSON, logs, diffs, metrics, and keycaps — never on view headers, theme toggles, section headings, or statusbar chrome.

> Also enforced visually: **Zero Red Row Wall** (destructive row actions belong in hover-revealed `⋯` menus, trash icon buttons, or edit dialogs — never repeated red `.btn-danger` pills down every row) and **Layered Portals** (floating `bits-ui` menus render on `--z-floating: 115`, strictly above dialogs `85–95` and alert dialogs `100`).

## Token Reference

### Colors

| Token | Dark (`Warm Graphite`) | Light (`Warm Stone`) | Role |
| --- | --- | --- | --- |
| `--bg` | `#141311` | `#f3f0ea` | App canvas |
| `--bg-deep` | `#0f0e0c` | `#e8e4dc` | Inputs, segmented tracks, code wells |
| `--bg-ctx` | `#181613` | `#ece9e2` | Toolbars, sidebars, rail |
| `--surface` | `#1c1a17` | `#fcfbf8` | Elevated dialogs, popovers, default buttons |
| `--surface-2` | `#24211d` | `#edeae3` | Selected row tonal step, neutral badges |
| `--surface-hover` | `#292520` | `#e5e1d8` | Row and control hover |
| `--border` | `#2f2b25` | `#d4cfc5` | `1px` pane and row hairlines |
| `--border-strong` | `#433d34` | `#b6afa3` | Control and dialog borders |
| `--text` | `#f2ede4` | `#1a1815` | Primary ink |
| `--text-2` | `#c2b9ac` | `#464037` | Secondary ink |
| `--muted` | `#a2988a` | `#5c554b` | Metadata, hints, inactive tabs |
| `--accent` | `#e5a93b` | `#835714` | Primary action, focus ring, `2px` indicator |
| `--accent-ink` | `#16130e` | `#fcfbf8` | Foreground ink on solid `--accent` |
| `--teal` | `#57b8a8` | `#176659` | Running / healthy status |
| `--teal-bg` | `#142724` | `#dcece8` | Healthy status badge / banner background |
| `--red` | `#eb7672` | `#a82824` | Error / destructive status |
| `--red-bg` | `#2c1716` | `#f7dfde` | Error / danger background |
| `--red-border` | `#6b2d2a` | `#d69b99` | Error / danger border |
| `--term-bg` | `#11100e` | `#f7f4ee` | Terminal & log surface |
| `--term-fg` | `#e6dfd3` | `#1e1b17` | Terminal & log text |

### Typography

Bundled locally as `.woff2` — zero external CDNs, zero `Inter`:

| Variable | Family | Usage |
| --- | --- | --- |
| `--font-display` | `'Bricolage Grotesque', system-ui, sans-serif` | View titles, section headings, dialog titles |
| `--font-ui` | `'IBM Plex Sans', system-ui, sans-serif` | Body copy, navigation, labels, controls (`14px` default, `12–18px` user setting) |
| `--font-mono` | `'JetBrains Mono', ui-monospace, Consolas, monospace` | Ports, PIDs, paths, hosts, versions, SQL, JSON, logs, diffs, keycaps |

Minimum allowed font size is `11px`. Use `font-variant-numeric: tabular-nums` (enabled globally on `html, body`) so numbers align vertically.

### Spacing & Density

| Variable | Comfortable | Compact |
| --- | --- | --- |
| `--row-pad-y` | `10px` | `6px` |
| `--panel-pad` | `14px 16px` | `10px 12px` |
| `--control-gap` | `10px` | `6px` |
| `--list-row-pad` | `8px 12px` | `5px 10px` |
| `--toolbar-h` | `44px` | `38px` |
| `--rail-w` / `--rail-w-expanded` | `56px` / `176px` | `56px` / `176px` |
| `--sidebar-w` | `240px` | `240px` |
| `--btn-h` / `--btn-h-sm` | `34px` / `28px` | `34px` / `28px` |
| `--input-h` / `--input-h-sm` | `32px` / `28px` | `32px` / `28px` |
| `--indicator-w` | `2px` | `2px` |

### Border Radii

| Variable | Value | Typical Use |
| --- | --- | --- |
| `--radius-xs` | `3px` | Segmented active pill, keycaps |
| `--radius-sm` | `4px` | Small buttons, icon buttons, badges, tooltips, menu items |
| `--radius-md` | `5px` | Default buttons, inputs, selects, segmented tracks |
| `--radius-lg` | `6px` | Panels, floating menus, tables |
| `--radius-xl` | `8px` | Dialogs and alert dialogs |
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

All 14 UI primitives live under `frontend/src/components/ui/` and are re-exported from `frontend/src/components/ui/index.ts`, alongside `Icon.svelte` and `BrandMark.svelte`.

| Component | Key Props | Purpose |
| --- | --- | --- |
| `UiAlertDialog` | `open`, `title`, `description`, `dismissible`, `initialFocus`, `width`, `onClose`, `body`, `actions` | Destructive / confirmation dialog rendered on `--z-alert` (`100`). |
| `UiButton` | `variant` (`default` \| `primary` \| `ghost` \| `danger` \| `icon`), `size` (`md` \| `sm`), `type`, `icon`, `iconRight`, `active`, `disabled`, `loading`, `title`, `ariaLabel`, `ariaPressed`, `className`, `onclick` | Standard, primary, ghost, danger, and square icon buttons with built-in spinner. |
| `UiContextMenu` | `items` (`UiMenuItem[]`), `disabled`, `children`, `trigger` | Right-click menu portaled onto `--z-floating` (`115`). |
| `UiDialog` | `open`, `onClose`, `title`, `description`, `ariaLabel`, `ariaBusy`, `level` (`palette` \| `modal` \| `dialog` \| `top`), `align` (`center` \| `top`), `width`, `height`, `padding`, `overflow`, `dismissible`, `initialFocus` | Focus-trapped modal container with hairline header and Escape handling. |
| `UiDropdownMenu` | `label`, `items` (`UiMenuAction` \| `UiMenuSeparator`), `align`, `side`, `sideOffset`, `triggerClass`, `triggerIcon`, `triggerIconSize`, `showChevron`, `ariaLabel`, `title`, `trigger` | Overflow `⋯` and header dropdown menus with icon, shortcut, and danger rows. |
| `UiEmptyState` | `icon`, `title`, `description`, `centered`, `action` | Flat empty state with optional icon badge and single recovery action. |
| `UiFormField` | `label`, `forId`, `hint`, `error`, `required`, `className`, `headerRight`, `children` | Label above input, optional right slot, helper hint or inline error below. |
| `UiPopover` | `open`, `onOpenChange`, `side`, `align`, `sideOffset`, `ariaLabel`, `contentClass`, `trigger`, `children` | Anchored floating surface on `--z-floating` (`115`). |
| `UiSelect` | `items` (`UiSelectItem[]`), `value`, `onValueChange`, `id`, `ariaLabel`, `placeholder`, `disabled`, `compact`, `fullWidth`, `mono`, `align`, `maxWidth`, `className` | Headless `bits-ui` replacement for native `<select>`. |
| `UiSplitPane` | `direction` (`horizontal` \| `vertical`), `storageKey`, `defaultSize`, `minFirst`, `maxFirst`, `minSecond`, `ariaLabel`, `className`, `first`, `second` | Resizable hairline-divided split layout with keyboard support and persistence. |
| `UiStatusDot` | `tone` (`ok` \| `warn` \| `err` \| `off` \| `idle`), `label`, `title`, `mono`, `pulse` | `7px` daemon/session status dot with optional text label and pulse animation. |
| `UiTabs` | `items` (`UiTabItem[]`), `value`, `onValueChange`, `variant` (`underline` \| `segmented`), `size` (`md` \| `sm`), `ariaLabel`, `className` | Underline tabs (`2px` bottom indicator) or compact segmented switches. |
| `UiToolbar` | `title`, `titleTag` (`h1` \| `h2` \| `span`), `className`, `meta`, `center`, `actions` | Edge-to-edge top toolbar anchored to `--toolbar-h`. |
| `UiTooltip` | `content`, `side`, `align`, `sideOffset`, `disabled`, `child` | Keyboard-accessible mono tooltip portaled onto `--z-tooltip` (`120`). |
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
| `Database and Redis safety` | `Database and Redis safety` + `Guardrails` right-side tag |

## Automated Enforcement

Design invariants are checked automatically on every lint pass and pull request:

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
- **CI Gates**:
  - Run inside `frontend/`: `npm run format:check && npm run lint && npm run lint:css && npm run check && npm test && npm run build`.

## New Module & PR Checklist

Before opening a pull request that adds or updates UI:

- [ ] Root container uses `.workbench` + `<UiToolbar title="...">` with no `page-sub` paragraph.
- [ ] Header has at most **1** solid primary button, **1–2** secondary/icon actions, and puts the rest inside `<UiDropdownMenu>`.
- [ ] Split panes use `<UiSplitPane>` or single `1px` hairlines — no outer `.panel` wrapping bordered cards.
- [ ] Selected navigation, tab, and list rows use flat `.sel-row` (`--surface-2` + `2px` `--accent` edge bar).
- [ ] Zero native `<select>` elements; every dropdown uses `<UiSelect>`.
- [ ] Zero hardcoded hex colors, pure black, `Inter`, `font-size < 11px`, or `border-radius: Npx`.
- [ ] Destructive row actions live in hover-revealed `⋯` menus, `.btn-icon.danger`, or confirmation dialogs.
- [ ] User-facing copy contains zero internal implementation jargon (`Wails v3`, `HKCU`, `zip-slip`, `SHA256SUMS`).
- [ ] Both **Dark** and **Light** themes and **Comfortable** and **Compact** densities render legibly with visible focus rings.
- [ ] `npm run lint`, `npm run lint:css`, `npm run check`, and `npm run build` pass inside `frontend/`.
