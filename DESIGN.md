# DESIGN.md

Design system and UX contract for `dev0`, derived from `frontend/src/styles/tokens.css`, `frontend/src/App.svelte`, and the approved **Warm Graphite Workbench** direction.

## Dials

`VARIANCE: 3 | MOTION: 3 | DENSITY: 8` — calm, symmetric data cockpit tuned for multi-hour desktop scanning; minimal motion strictly under `prefers-reduced-motion`; monospace on numbers, metrics, ports, PIDs, paths, and status metadata.

## Signature Element

**Warm-brass active rail tile paired with the clickable live statusbar ratio bar** — the single recurring accent thread anchoring every view (`rail-btn.active` amber tint + full border, plus bottom statusbar `running/total`, site count, and unread Mailpit links that jump straight to each module).

## Product Tone & Audience

Full-stack Windows developers who keep `dev0` open beside an editor and browser for hours. Favor fast scanning, calm contrast, and keyboard-first navigation over decorative flourish.

### Copy Rules

- Use plain, direct developer tool labels: `Services`, `Sites`, `Logs`, `SSH`, `Databases`, `Redis`, `Reviews`, `Terminal`, `Settings`, `hosts`, `.env`.
- Avoid marketing or AI-style labels (no "Command Workbench", "Unified Control Plane", "Intelligent Ops Hub", "Elevate", "Seamless", "Unleash", "Next-Gen").
- Keep empty states, errors, and warnings concrete (name the missing binary, busy port, or failing path) and include a next action where applicable.

### Explicit Bans

- No `Inter`, serif UI text, pure `#000000`, pure-black shadows, neon/purple glows, or saturation above `80%` on brand accents.
- No emojis, clipart, Unicode icon glyphs (`✎`, `▶`, `↑`, `×`) in place of `Icon.svelte`, or mixed icon stroke widths (use `1.75` globally).
- No generic placeholder names (`John Doe`, `Acme`, `Nexus`) or fabricated round metrics.
- No un-tokenized modal backdrops or hardcoded terminal hex values; derive tints from CSS custom properties.
- Desktop workbench waiver: compact desktop hit targets (`34px` / `28px` buttons) are intentional for pointer/keyboard density and documented here in place of `44px` mobile tap targets.

## Window & Shell Layout

- **Minimum window:** `860 × 520` (default launch `1120 × 660`, frameless window via Wails).
- **Vertical grid:** `40px` draggable titlebar / `1fr` shell / `28px` status bar (`height: 100dvh`).
- **Shell grid:** `60px` icon rail (`56px` at `<= 980px`) + fluid `main` canvas + collapsible bottom log drawer (`40px` collapsed, `148px` expanded).
- **Titlebar:** `d0` amber monogram + `dev0` wordmark, quick menu (`Services`, `Sites`, `Settings`, `Doctor`, `Logs`), `Ctrl+K` command-palette trigger, `System / Dark / Light` theme switcher, and tray/window controls.
- **Status bar:** Running service ratio, site count, Mailpit unread count (clickable), port-conflict indicator, active theme mode, and Go runtime version.
- **Keyboard shortcuts:** `Ctrl+K` toggles the command palette (`ArrowUp`/`ArrowDown`/`Enter`/`Escape`); ``Ctrl+` `` toggles the bottom log drawer; `Escape` closes every modal and menu.

## Theme System

Theme modes: **`system` (default)**, **`dark`**, and **`light`**, persisted in `config.json` and mirrored to `localStorage` (`dev0-theme`) to prevent flash before hydration. Users can also set `accentOverride` (`#RRGGBB`) in Settings; `--accent-bg`, `--accent-border`, and `--accent-hover` derive automatically via `color-mix()`, and `--accent-ink` flips for WCAG contrast.

### Color Tokens (`frontend/src/styles/tokens.css`)

| Token | Dark (`data-resolved-theme='dark'`) | Light (`data-resolved-theme='light'`) | Usage |
| --- | --- | --- | --- |
| `--bg` | `#141311` | `#f3f0ea` | Main canvas ground |
| `--bg-deep` | `#0f0e0c` | `#e8e4dc` | Titlebar, rail, log drawer, status bar |
| `--bg-ctx` | `#181613` | `#ece9e2` | Panel headers, table headers, log bar |
| `--surface` | `#1c1a17` | `#fcfbf8` | Cards, tables, inputs, default buttons |
| `--surface-2` | `#24211d` | `#edeae3` | Active toggles, neutral badges, keycaps |
| `--surface-hover` | `#292520` | `#e5e1d8` | Hover fill |
| `--border` | `#2f2b25` | `#d4cfc5` | Default 1px structural dividers |
| `--border-strong` | `#433d34` | `#b6afa3` | Button outlines, keycaps, emphasized edges |
| `--text` | `#f2ede4` | `#1a1815` | Primary ink |
| `--text-2` | `#c2b9ac` | `#464037` | Secondary text, menu links |
| `--muted` | `#a2988a` | `#5c554b` | Metadata, table headers, timestamps |
| `--accent` | `#e5a93b` (76.6% sat) | `#835714` (73.5% sat) | Primary action, active rail mark, warnings |
| `--accent-bg` | `color-mix` 16% on `--bg` | `color-mix` 14% on `--surface` | Active rail fill, warn badge fill |
| `--accent-border` | `color-mix` 38% on `--border` | `color-mix` 40% on `--border` | Active rail border |
| `--accent-ink` | `#16130e` | `#fcfbf8` | Text on `--accent` |
| `--accent-hover` | `color-mix` 88% w/ `#f2ede4` | `color-mix` 84% w/ `#1a1815` | Primary button hover |
| `--teal` / `--teal-bg` | `#57b8a8` / `#142724` | `#176659` / `#dcece8` | Healthy, running, connected, `ok` logs |
| `--red` / `--red-bg` | `#f0736f` / `#2c1716` | `#a82824` / `#f7dfde` | Errors, destructive actions, production guards |
| `--term-bg` / `--term-fg` | `#11100e` / `#e6dfd3` | `#f7f4ee` / `#1e1b17` | ConPTY / SSH PTY surfaces and active tabs |
| `--shadow-sm` / `--shadow-lg` | Warm charcoal alpha | Warm stone alpha | Popovers, toasts, modals |

Use CSS variables exclusively for colors, typography, and spacing so custom themes and `accentOverride` keep working.

## Typography & Density

Self-hosted variable WOFF2 files live in `frontend/src/assets/fonts/` (no external font CDN dependency).

- **Display (`--font-display`):** `'Bricolage Grotesque', system-ui, sans-serif` — page titles (`26px`, `700`, `-0.025em`), wordmark.
- **UI / Body (`--font-ui`):** `'IBM Plex Sans', system-ui, sans-serif` — default `--ui-font-size: 14px`, line height `1.45`, `font-variant-numeric: tabular-nums`.
- **Mono (`--font-mono`):** `'JetBrains Mono', ui-monospace, Consolas, monospace` — metric values (`20px`, `700`), ports, PIDs, paths, logs, badges, keycaps, status bar, terminal text.
- **Floor:** Keep labels and metadata at `>= 11px` (`12px` for standard badges and metadata).
- **Density (`data-density`):**
  - `comfortable` (default): `--row-pad-y: 10px`
  - `compact`: `--row-pad-y: 6px`

## Component Primitives

Defined globally in `frontend/src/styles/tokens.css`:

- **Buttons:** `.btn` (`34px` height, `5px` radius, `1px solid var(--border-strong)`, tactile `:active` scale `0.98`), `.btn-primary` (accent fill), `.btn-sm` (`28px` height).
- **Badges:** `.badge` (`4px` radius, mono `12px`) with semantic modifiers `.ok`, `.warn`, `.off`, `.red`.
- **Focus & Motion:** Global `:focus-visible` outline (`2px solid var(--accent)`, `2px` offset). Transitions only animate `transform`/`opacity` (and subtle surface color feedback) under `@media (prefers-reduced-motion: no-preference)`.
- **Loaders:** Layout-shaped skeletons (`.skel`) instead of plain text or spinners.
- **Page header:** `.page-head` (`h1` + `.page-sub` + `.actions`) separated by `1px solid var(--border)`.
- **Summary strip:** `.summary-strip` (4-column bordered metric strip; collapses to 2 columns at `<= 980px`).
- **Tables & Panels:** `.table-wrap` and `.panel` (`6px` radius, `--surface` body, `--bg-ctx` header).

## Safety & Guardrail Patterns

- Surface **production / read-only** state unmistakably in database and Redis views using `--banner-prod-fg`, `--banner-prod-border`, and `--red-bg`.
- Confirm destructive actions via `ConfirmModal.svelte` before deleting data or killing processes.
- Keep dangerous operations gated behind Safe Mode defaults (`safeModeDefault: true`).
- Show non-blocking action results in `ToastStack.svelte` (auto-dismiss after `3.2s`, max 4 visible) and mirror `ok` / `warn` / `err` events to the system log buffer.

## Adding or Editing Views

1. Register modules in `frontend/src/lib/modules.ts` (single source of truth for rail, Settings toggles, and `Ctrl+K`).
2. Reuse `.page-head`, `.summary-strip`, `.table-wrap`, `.panel`, `.btn`, `.badge`, and `Icon.svelte` before inventing one-off styles.
3. Verify every changed screen in both **dark** and **light** themes and in **compact** density.
