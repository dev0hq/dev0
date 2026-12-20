---
name: dev0
description: "Warm Graphite Workbench — high-density Windows desktop cockpit for local services, sites, logs, SSH, databases, and Redis."
colors:
  primary: "#e5a93b"
  primary-light: "#835714"
  accent-ink: "#16130e"
  accent-ink-light: "#fcfbf8"
  teal: "#57b8a8"
  teal-bg: "#142724"
  teal-light: "#176659"
  teal-bg-light: "#dcece8"
  red: "#f0736f"
  red-bg: "#2c1716"
  red-border: "#6b2d2a"
  red-light: "#a82824"
  red-bg-light: "#f7dfde"
  red-border-light: "#d69b99"
  bg: "#141311"
  bg-deep: "#0f0e0c"
  bg-ctx: "#181613"
  surface: "#1c1a17"
  surface-2: "#24211d"
  surface-hover: "#292520"
  border: "#2f2b25"
  border-strong: "#433d34"
  text: "#f2ede4"
  text-2: "#c2b9ac"
  muted: "#a2988a"
  bg-light: "#f3f0ea"
  bg-deep-light: "#e8e4dc"
  bg-ctx-light: "#ece9e2"
  surface-light: "#fcfbf8"
  surface-2-light: "#edeae3"
  surface-hover-light: "#e5e1d8"
  border-light: "#d4cfc5"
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
    fontSize: "26px"
    fontWeight: 700
    lineHeight: 1.15
    letterSpacing: "-0.025em"
  title:
    fontFamily: "'Bricolage Grotesque', system-ui, sans-serif"
    fontSize: "18px"
    fontWeight: 700
    lineHeight: 1.25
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
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "-0.02em"
  label:
    fontFamily: "'JetBrains Mono', ui-monospace, Consolas, monospace"
    fontSize: "12px"
    fontWeight: 500
    lineHeight: 1.3
rounded:
  xs: "3px"
  sm: "4px"
  md: "5px"
  lg: "6px"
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
  panel:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.lg}"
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
Colors: primary: primary #e5a93b; tertiary: teal #57b8a8; neutral: bg #141311; primary: primary-light #835714; tertiary: teal-light #176659; tertiary: red #f0736f; tertiary: red-light #a82824
Fonts: Bricolage Grotesque (display, title); IBM Plex Sans (body); JetBrains Mono (mono, metric, label)
Spacing: row-pad-y-comfortable 10px, row-pad-y-compact 6px, panel-pad-comfortable 14px 16px, panel-pad-compact 10px 12px, control-gap-comfortable 10px, control-gap-compact 6px (+6 more in the frontmatter)
Radius: xs 3px, sm 4px, md 5px, lg 6px, xl 8px, full 9999px
North Star: "Warm Graphite Workbench"
Dials: VARIANCE 3 | MOTION 2 | DENSITY 9
Signature Element: "The Rack Line Workbench" — edge-to-edge 1px hairline-divided panes anchored by the geometric d0 rack monogram, a crisp 2px edge indicator + tonal step (--surface-2) for active selection, and live teal/amber/red status dots tied to daemon/session state. Sustained in titlebar mark, left rail, settings tabs, active list/table rows, inspector tabs, and tray popover.
Rules:
- The Token-Only Color Rule. Reference colors, radii, shadows, and layers exclusively via CSS custom properties from `frontend/src/styles/tokens.css` so dark/light switching and `accentOverride` remain intact.
- The Zero Box-in-Box Rule. Split panes use single `border-right` / `border-bottom` hairlines, never outer padded `.panel` cards around inner bordered cards.
- The One Primary + One Overflow Rule. Every view or pane header shows at most 1 primary button, 1–2 secondary/icon actions, and places remaining actions inside a `⋯` `<UiDropdownMenu>`.
- The No Self-Narrating Chrome Rule. No feature-list `page-sub` paragraphs, no right-side architecture tags (`ETag cached`, `Live preview`, `Guardrails`, `Stops with dev0`), and no backend implementation names (`Wails v3`, `zip-slip`, `HKCU`) in user copy.
- The Rare Amber Rule. Solid `--accent` is reserved for the single primary action per view, focus rings, and unread/attention dots. Selected nav, list, and palette rows use `--surface-2` + a crisp `2px` edge indicator — not `--accent-bg` + `1px` `--accent-border` pills everywhere.
- The Tabular Measurement Rule. Keep monospace (`--font-mono`) strictly for code, data, ports, PIDs, paths, hosts, versions, SQL, JSON, logs, diff text, metrics, and keycaps — never on view headers, theme toggles, section headings, or statusbar chrome.
- The Zero Red Row Wall Rule. Destructive row actions live inside hover-revealed `⋯` menus or edit dialogs, never as permanent red `.btn-danger` pills repeated down a list.
- The Layered Portal Rule. Portaled `bits-ui` menus, context menus, selects, and popovers always render on `--z-floating` (`115`), strictly above dialogs (`85–95`) and alert dialogs (`100`).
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
- Use `bits-ui` wrappers under `frontend/src/components/ui/` (`UiButton`, `UiDialog`, `UiAlertDialog`, `UiDropdownMenu`, `UiContextMenu`, `UiSelect`, `UiTabs`, `UiPopover`, `UiTooltip`, `UiSplitPane`, `UiFormField`, `UiStatusDot`, `UiEmptyState`, `UiToolbar`) for all workbench chrome, forms, and overlays.
- Keep secondary window routes (`/?window=popover`, `/?window=module`) minimal — omit redundant navigation rails and sidebar chrome.
