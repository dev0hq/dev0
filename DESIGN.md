---
name: dev0
description: "Quiet Graphite Workbench v4 — ultra-minimal, high-density desktop cockpit for local services, sites, workspaces, logs, SSH, remotes, databases, Redis, HTTP, plugins, and PR reviews."
colors:
  primary: "#e5a93b"
  primary-light: "#835714"
  accent-ink: "#16130e"
  accent-ink-light: "#fcfbf8"
  teal: "#57b8a8"
  teal-bg: "#142724"
  teal-light: "#176659"
  teal-bg-light: "#dcece8"
  red: "#eb7672"
  red-bg: "#2c1716"
  red-border: "#6b2d2a"
  red-light: "#a82824"
  red-bg-light: "#f7dfde"
  red-border-light: "#d69b99"
  bg: "#151412"
  bg-deep: "#11100e"
  bg-ctx: "#151412"
  surface: "#1c1a17"
  surface-2: "#23201c"
  surface-hover: "#292520"
  border: "#26231e"
  border-strong: "#433d34"
  text: "#f2ede4"
  text-2: "#c2b9ac"
  muted: "#a2988a"
  bg-light: "#f6f4ef"
  bg-deep-light: "#eae6de"
  bg-ctx-light: "#f6f4ef"
  surface-light: "#fcfbf8"
  surface-2-light: "#edeae3"
  surface-hover-light: "#e5e1d8"
  border-light: "#ded9cf"
  border-strong-light: "#b6afa3"
  text-light: "#1a1815"
  text-2-light: "#464037"
  muted-light: "#5c554b"
  term-bg: "#11100e"
  term-fg: "#e6dfd3"
  term-bg-light: "#f7f4ee"
  term-fg-light: "#1e1b17"
typography:
  display:
    fontFamily: "'Bricolage Grotesque', system-ui, sans-serif"
    fontSize: "16px"
    fontWeight: 600
    lineHeight: 1.25
    letterSpacing: "-0.015em"
  title:
    fontFamily: "'IBM Plex Sans', system-ui, sans-serif"
    fontSize: "15px"
    fontWeight: 600
    lineHeight: 1.2
    letterSpacing: "-0.015em"
  body:
    fontFamily: "'IBM Plex Sans', system-ui, sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.45
  mono:
    fontFamily: "'JetBrains Mono', ui-monospace, Consolas, monospace"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: 1.45
  metric:
    fontFamily: "'JetBrains Mono', ui-monospace, Consolas, monospace"
    fontSize: "20px"
    fontWeight: 600
    lineHeight: 1.2
    letterSpacing: "-0.02em"
  label:
    fontFamily: "'JetBrains Mono', ui-monospace, Consolas, monospace"
    fontSize: "12px"
    fontWeight: 400
    lineHeight: 1.3
rounded:
  xs: "3px"
  sm: "4px"
  md: "4px"
  lg: "8px"
  xl: "8px"
  full: "9999px"
spacing:
  row-pad-y-comfortable: "10px"
  row-pad-y-compact: "6px"
  panel-pad-comfortable: "14px 16px"
  panel-pad-compact: "10px 12px"
  control-gap-comfortable: "10px"
  control-gap-compact: "6px"
  list-row-pad-comfortable: "8px 12px"
  list-row-pad-compact: "5px 10px"
  titlebar-h: "38px"
  statusbar-h: "26px"
  toolbar-h-comfortable: "44px"
  toolbar-h-compact: "38px"
  rail-w-collapsed: "48px"
  rail-w-expanded: "172px"
  btn-h: "34px"
  btn-h-sm: "28px"
  input-h: "32px"
  input-h-sm: "28px"
components:
  button-default:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    rounded: "{rounded.md}"
    height: "{spacing.btn-h}"
    padding: "0 14px"
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.accent-ink}"
    rounded: "{rounded.md}"
    height: "{spacing.btn-h}"
    padding: "0 14px"
  button-primary-hover:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.accent-ink}"
  button-danger:
    backgroundColor: "{colors.red-bg}"
    textColor: "{colors.red}"
    rounded: "{rounded.md}"
    height: "{spacing.btn-h}"
    padding: "0 14px"
  button-ghost:
    textColor: "{colors.text-2}"
    rounded: "{rounded.md}"
    height: "{spacing.btn-h}"
    padding: "0 14px"
  button-sm:
    rounded: "{rounded.sm}"
    height: "{spacing.btn-h-sm}"
    padding: "0 10px"
  input:
    backgroundColor: "{colors.bg-deep}"
    textColor: "{colors.text}"
    rounded: "{rounded.md}"
    height: "{spacing.input-h}"
    padding: "0 10px"
  badge-ok:
    backgroundColor: "{colors.teal-bg}"
    textColor: "{colors.teal}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "2px 8px"
  badge-red:
    backgroundColor: "{colors.red-bg}"
    textColor: "{colors.red}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "2px 8px"
  badge-err:
    backgroundColor: "{colors.red-bg}"
    textColor: "{colors.red}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "2px 8px"
  wb-pane:
    backgroundColor: "{colors.bg}"
    padding: "{spacing.panel-pad-comfortable}"
  tooltip:
    backgroundColor: "{colors.surface-2}"
    textColor: "{colors.text}"
    rounded: "{rounded.sm}"
    padding: "4px 8px"
---

# Design System: dev0

<!-- impeccable:design-map -->
Name: dev0
Colors: primary: primary #e5a93b; tertiary: teal #57b8a8; neutral: bg #151412; primary: primary-light #835714; tertiary: teal-light #176659; tertiary: red #eb7672; tertiary: red-light #a82824
Fonts: IBM Plex Sans (chrome 400/600, title, body); Bricolage Grotesque (brand wordmark, dialog titles, empty-state titles); JetBrains Mono (mono, metric, label)
Spacing: row-pad-y-comfortable 10px, row-pad-y-compact 6px, panel-pad-comfortable 14px 16px, panel-pad-compact 10px 12px, control-gap-comfortable 10px, control-gap-compact 6px (+6 more in the frontmatter)
Radius: xs 3px, sm 4px, md 4px, lg 8px, xl 8px, full 9999px
North Star: "Quiet Graphite Workbench (v4 Locked)"
Dials: VARIANCE 2 | MOTION 1 | DENSITY 9
Frame Budget: 64px vertical shell frame (38px TitleBar + 26px unified ShellStatusBar absorbing collapsed LogDrawer); 4-cluster LeftRail (48px collapsed / 172px expanded: Local Stack, Data & API, Remote & Shell, Inspect & Code; bottom-pinned Settings + Collapse; zero dots on healthy/idle modules).
Signature Element: "The Quiet Rack Line" — 3 disciplined tonal layers (`--bg-deep`, `--bg`, `--surface`/`--surface-2`) separated by whisper-fine 1px structural hairlines, anchored by the geometric d0 rack monogram, a crisp 2px active edge indicator + `--surface-2` tonal selection, borderless ghost secondary toolbar actions, text-first status, and live teal/amber/red status dots tied to daemon/session state. Sustained in titlebar mark, left rail, settings tabs, active list/table rows, inspector tabs, and tray popover.
Rules:
- The 3-Layer Surface & Structural Hairline Rule. Use strictly 3 tonal layers — L0 Frame/Well (`--bg-deep`), L1 Canvas (`--bg`, with `--bg-ctx: var(--bg)`), and L2 Lift/Selection (`--surface`/`--surface-2`). Apply softened `--border` strictly to structural pane, table, and form boundaries; zero resting shadows on flat UI (`--shadow-sm`/`--shadow-lg` exclusively on portaled overlays, dialogs, tooltips, and toasts).
- The Zero Legacy v1 CSS Rule (v4 Locked). Retired v1 classes (`.page-head`, `.page-sub`, `.summary-strip`, `.metric`, `.metric-*`, `.table-wrap`, `.panel`, `.panel-head`, `.panel-body`, `.empty-state`) are permanently deleted from `tokens.css`. Every view uses `.workbench`, `<UiToolbar>`, `<UiSplitPane>`, `<UiEmptyState>`, `<UiMetaRow>`, and flat hairline rows.
- The Borderless Ghost Toolbar Rule. Secondary `.btn` controls inside `.wb-toolbar` (non-primary, non-danger) are borderless and transparent at rest, lifting to `--surface-2` on hover or keyboard focus so toolbars recede until needed.
- The Token-Only Color Rule. Reference colors, radii, shadows, and layers exclusively via CSS custom properties from `frontend/src/styles/tokens.css` so dark/light switching and `accentOverride` remain intact.
- The Zero Box-in-Box Rule. Split panes use single `border-right` / `border-bottom` hairlines, never outer padded cards around inner bordered cards.
- The Database Workbench Split Rule (v5.0–v6.0). The **Databases** view follows a HeidiSQL-style split: the left sidebar holds strictly the **Connections & expandable Server → Databases tree** (no nested table lists), while the right pane hosts the 8-tab workspace (`Database | Table | Data | Query | ER | Diff [Schema | Data] | Backups | Server`) over a collapsible `SQL Log` activity strip and `Ctrl+P` Quick Jump dialog.
- The Stack Topology & Global Search v2 Rule (v6.0). **Services** offers a segmented `Table | Topology` toggle rendering a 4-column layered SVG dependency graph using CSS-token strokes only (`--border-strong`/`--accent`/`--teal`/`--red`, zero hardcoded hex). **`Ctrl+K`** blends static actions with debounced `GlobalSearchV2` categorized hits. Multi-window sync status shows subtly in `ShellStatusBar` only when `windowCount > 1`.
- The One Primary + One Overflow Rule. Every view or pane header shows at most 1 primary button, 1–2 secondary/icon actions, and places remaining actions inside a `⋯` `<UiDropdownMenu>` (max 1 toolbar row per view).
- The No Self-Narrating Chrome Rule. No feature-list subtitle paragraphs, no right-side architecture tags (`ETag cached`, `Live preview`, `Guardrails`, `Stops with dev0`), and no backend implementation names (`Wails v3`, `zip-slip`, `HKCU`) in user copy.
- The Rare Amber Rule. Solid `--accent` is reserved strictly for (1) the single primary action per view, (2) `:focus-visible` rings + text caret, and (3) `2px` active edge indicators + actionable alert/unread dots. Selected nav, list, palette, and floating menu rows (`.ui-floating-item[data-highlighted]`) use `var(--surface-2)` — not `--accent-bg`.
- The Text-First Status & `.badge.err` Contract. Render neutral, stopped, and count metadata as plain `--text-2`/`--muted` text (use `<UiMetaRow>` flex gaps instead of ` · ` middle-dot strings). Reserve earned tint pills (`.badge.err`, `.badge.red`, `.badge.warn`) strictly for `PROD`, errors, conflicts, untrusted/drifted specs, and active warnings. Both `.badge.err` and `.badge.red` map to `--red-bg` / `--red`.
- The Two-Weight Chrome Typography Rule. `IBM Plex Sans` (`400` Regular + `600` Semibold) owns all UI chrome (toolbars, headings, tabs, buttons, labels, body, statusbar). Reserve `Bricolage Grotesque` strictly for the Brand wordmark, `UiDialog` titles, and `UiEmptyState` titles.
- The Tabular Measurement Rule. Keep monospace (`--font-mono`, `tabular-nums`) strictly for code, data, ports, PIDs, paths, hosts, versions, SQL, JSON, logs, diff text, metrics, and keycaps — never on view headers, theme toggles, section headings, or statusbar chrome.
- The Zero Red Row Wall Rule. Destructive row actions live inside hover-revealed `⋯` menus or edit dialogs, never as permanent red `.btn-danger` pills repeated down a list.
- The Layered Portal Rule. Portaled `bits-ui` menus, context menus, selects, and popovers always render on `--z-floating` (`115`), strictly above dialogs (`85–95`) and alert dialogs (`100`).
- The Component Size & Bundle Discipline Rule (v4 Locked). Every `.svelte` component stays `<= 450 LOC` (`TestArchMaxSvelteFileLOC`), eager `index.js` stays `<= 80 kB` raw / `<= 26 kB` gzip, and Playwright verifies dark/light, compact/comfortable, `768×640`/`1280×720`, and `200%` zoom zero horizontal overflow.
Elevation:
- Subtle lift (--shadow-sm): Dark 0 8px 24px rgba(10, 9, 7, 0.42), light 0 8px 24px rgba(26, 24, 21, 0.14) — popovers, tooltips, and toast notifications.
- Z-index scale: --z-base: 1, --z-sticky: 5, --z-popover: 25, --z-palette: 50, --z-menu: 60, --z-modal: 85, --z-dialog: 90, --z-dialog-top: 95, --z-alert: 100, --z-floating: 115, --z-tooltip: 120, --z-toast: 130.
Don't:
- Don't use `Inter`, serif UI text, pure `#000000`, pure-black shadows, neon/purple glows, or brand accent saturation above `80%`.
- Don't use emojis, clipart, or Unicode glyphs in place of `Icon.svelte` (keep `stroke-width="1.75"` globally).
- Don't use native `<select>` elements; use `<UiSelect>` (enforced by ESLint).
- Don't hardcode `border-radius: Npx` outside `tokens.css` (enforced by Stylelint); use `--radius-*`.
- Don't introduce Tailwind CSS or Flowbite styling layers that bypass `tokens.css`.
- Don't add un-tokenized modal backdrops, hardcoded hex colors outside `tokens.css`, or fonts smaller than `11px`.
- Don't put one-sided inset accent bars on rounded bordered cards; the `2px` edge indicator belongs exclusively on flat, unboxed rail items, underline tabs, and hairline list rows.
- Don't use placeholder names (`John Doe`, `Acme`, `Nexus`) or marketing copy ("Command Workbench", "Elevate", "Seamless", "Next-Gen").
Map: PRODUCT.md
Map: .unslop-anything/chart.md
Map: docs/ui-kit.md
Map: frontend/src/styles/tokens.css
Map: frontend/src/components/ui/
Map: frontend/src/components/Icon.svelte
Map: frontend/src/components/BrandMark.svelte
Map: frontend/.stylelintrc.json
Map: frontend/eslint.config.js
Map: frontend/src/lib/moduleTypes.ts
Map: frontend/src/lib/moduleRegistry.ts
Map: frontend/src/lib/moduleLoader.ts
Map: frontend/src/modules/
Accessibility:
- Keep visible focus rings on keyboard-focusable controls and ensure Escape closes dialogs/popovers.
- Preserve readable foreground contrast when `accentOverride` is customized (avoid low-contrast light-on-light or dark-on-dark pairs).
- Respect `prefers-reduced-motion` for transitions and spinners.
Windows & Primitives:
- Use `bits-ui` wrappers and shared primitives under `frontend/src/components/ui/` (`UiButton`, `UiDialog`, `UiAlertDialog`, `UiDropdownMenu`, `UiContextMenu`, `UiSelect`, `UiTabs`, `UiPopover`, `UiTooltip`, `UiSplitPane`, `UiFormField`, `UiStatusDot`, `UiSafeModeBadge`, `UiMetaRow`, `UiEmptyState`, `UiToolbar`) for all workbench chrome, forms, and overlays.
- Keep secondary window routes (`/?window=popover`, `/?window=module`) minimal — omit redundant navigation rails and sidebar chrome.
