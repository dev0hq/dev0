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
Colors: primary: primary #e5a93b; tertiary: teal #57b8a8; neutral: bg #141311; primary: primary-light #835714; tertiary: teal-light #176659; tertiary: red #f0736f; tertiary: red-light #a82824 (+3 more in the sidecar)
Fonts: Bricolage Grotesque (display, title); IBM Plex Sans (body); JetBrains Mono (mono, metric, label)
Spacing: row-pad-y-comfortable 10px, row-pad-y-compact 6px, panel-pad-comfortable 14px 16px, panel-pad-compact 10px 12px, control-gap-comfortable 10px, control-gap-compact 6px (+6 more in the frontmatter)
Radius: xs 3px, sm 4px, md 5px, lg 6px, xl 8px, full 9999px
North Star: "Warm Graphite Workbench"
Rules:
- The Token-Only Color Rule. Reference colors, radii, shadows, and layers exclusively via CSS custom properties from `frontend/src/styles/tokens.css` so dark/light switching and `accentOverride` remain intact.
- The Tabular Measurement Rule. Keep monospace reserved for code, data, ports, PIDs, metrics, paths, and keycaps — never as decoration on prose.
- The Layered Portal Rule. Portaled `bits-ui` menus, selects, and popovers always render on `--z-floating` (`115`), strictly above dialogs (`85–95`) and alert dialogs (`100`).
Elevation:
- Subtle lift (--shadow-sm): Dark 0 8px 24px rgba(10, 9, 7, 0.42), light 0 8px 24px rgba(26, 24, 21, 0.14) — popovers, tooltips, and toast notifications.
- Z-index scale: --z-base: 1
- (+1 more)
Don't:
- Don't use `Inter`, serif UI text, pure `#000000`, pure-black shadows, neon/purple glows, or brand accent saturation above `80%`.
- Don't use emojis, clipart, or Unicode glyphs in place of `Icon.svelte` (keep `stroke-width="1.75"` globally).
- Don't introduce Tailwind CSS or Flowbite styling layers that bypass `tokens.css`.
- Don't add un-tokenized modal backdrops, hardcoded hex colors outside `tokens.css`, or fonts smaller than `11px`.
- Don't use one-sided inset accent bars on rounded rows or cards; use a full border (`--accent-border`) or tint (`--accent-bg`).
- Don't use placeholder names (`John Doe`, `Acme`, `Nexus`) or marketing copy ("Command Workbench", "Elevate", "Seamless", "Next-Gen").
Map: frontend/src/styles/tokens.css
Map: frontend/src/components/ui/
Map: frontend/.stylelintrc.json
Map: frontend/src/lib/moduleTypes.ts
Map: frontend/src/lib/moduleRegistry.ts
Map: frontend/src/lib/moduleLoader.ts
Map: frontend/src/modules/
Accessibility:
- Keep visible focus rings on keyboard-focusable controls and ensure Escape closes dialogs/popovers.
- Preserve readable foreground contrast when `accentOverride` is customized (avoid low-contrast light-on-light or dark-on-dark pairs).
- Respect `prefers-reduced-motion` for transitions and spinners.
Windows & Primitives:
- Use `bits-ui` wrappers under `frontend/src/components/ui/` for menus, selects, dialogs, and popovers instead of ad-hoc DOM overlays.
- Keep secondary window routes (`/?window=popover`, `/?window=module`) minimal — omit redundant navigation rails and sidebar chrome.
Full: .impeccable/design-full.md (local-only sidecar, gitignored via `.gitignore`; optional reference)
