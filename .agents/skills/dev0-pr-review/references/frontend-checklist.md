# Svelte 5, TypeScript, CSS Tokens & Docs Checklist

Apply to `frontend/**` (`*.svelte`, `*.ts`, `*.js`, `*.css`, config files) and `docs/**`.

## Wails v3 RPC & module boundaries

- **RPC calls via `invoke()` only (`eslint.config.js`):** All Wails bindings must go through
  `invoke()` from `frontend/src/lib/invoke.ts` — never access `window.go` or `globalThis.go`
  directly.
- **Browser-preview fallback:** Confirm new/updated API wrappers supply a safe fallback (or fail
  cleanly with `requires desktop runtime` when desktop-only) and `fallbackBoot.ts` still satisfies
  `BootstrapPayload` if bootstrap fields changed.
- **Bindings integrity:** Do not hand-edit `frontend/bindings/**`. Flag diffs that edit
  `api.ts` / `coreApi.ts` / `types.ts` against stale bindings, or regenerate bindings when Go
  `<Domain>API` signatures change.
- **Module isolation (`eslint.config.js`):**
  - `frontend/src/modules/<id>/` must never import directly from another feature module; share
    types/helpers via `src/lib/` or shell events (`ctx.emit` / `ctx.on`).
  - `frontend/src/App.svelte` must stay free of static feature module imports (only `./modules/logs/api`
    is allowlisted for the shell log drawer). Modules load via `moduleLoader.ts`.
  - New module directories must include `index.ts`, `api.ts`, and `View.svelte` (`TestArchFileNaming`)
    and match `builtinModules()` 1:1. Prefer `iconComponent` so `Icon.svelte` stays untouched.
- **TypeScript alignment:** Mirror Go JSON tags and string-union enums strictly in
  `frontend/src/lib/types.ts` (watch `omitempty` / optional fields and `null` vs `[]` slices from Go).
  Avoid unjustified `as unknown as` casts beyond generated binding model bridging.

## Svelte 5 reactivity & lifecycle

- **Runes hygiene:** Use `$state`, `$derived`, and `$props` consistently with surrounding files;
  prefer `$derived` over `$effect` that writes derived state (`svelte/prefer-writable-derived`).
  Avoid accidental mutations inside `$derived`.
- **Effect & listener cleanup:** Every `Events.On(...)`, `ctx.on(...)`, `setInterval`, `setTimeout`,
  `ResizeObserver`, `addEventListener`, or xterm/PTY subscription created in a view/component must
  return/call its teardown function in `onMount` cleanup or `$effect` teardown so view switches and
  `keepAlive` toggling do not leak duplicate listeners or ghost updates.
- **Async race safety:** Guard out-of-order RPC responses (e.g., switching selected site, DB table,
  SSH host, or Redis key while a request is in flight) and use `ctx.runDeduped` for shared actions
  where appropriate.
- **Security (XSS / sinks):**
  - `svelte/no-at-html-tags` is an error — never render untrusted content with `{@html}`.
  - No `eval` / `new Function` / unsafe DOM `innerHTML`.
  - External links routed through `coreApi.openURL` (enforces `http:`/`https:` allowlist) rather than
    raw `window.open`.
- **Accessibility & keyboard:** Interactive non-button elements must use `<button>` (or proper role,
  tabindex, and key handlers); icon-only buttons need `aria-label` / tooltip; dialogs/menus should
  reuse `bits-ui` primitives and shared `.ui-overlay` / `.ui-dialog` / `.ui-floating` classes.

## Styling, CSS tokens & `DESIGN.md`

- **No Tailwind CSS:** Do not introduce Tailwind classes or dependencies.
- **Token-only colors (`.stylelintrc.json`):** No hardcoded hex colors or named colors outside
  `frontend/src/styles/tokens.css`. Use CSS custom properties (`var(--bg)`, `var(--surface)`,
  `var(--text)`, `var(--border)`, `var(--accent)`, `var(--teal)`, `var(--red)`, etc.).
- **Banned tells (`.stylelintrc.json` + `DESIGN.md`):**
  - No `Inter` font (use `--font-display`, `--font-ui`, `--font-mono`).
  - No `font-size` below `11px`.
  - No pure black (`#000`, `#000000`, `rgb(0,0,0)` / `rgba(0,0,0,...)`).
- **Theme & density coverage:** Every UI change must stay legible and aligned across **dark**,
  **light**, and **compact** modes (`:root[data-resolved-theme='light']`, `:root[data-density='compact']`).
  If adding a new CSS token in `tokens.css`, verify both dark and light values are defined (and
  compact spacing where relevant).
- **Motion, stacking & titlebar:**
  - Wrap transitions/animations in `@media (prefers-reduced-motion: no-preference)`.
  - Use the `--z-*` token scale (`--z-base` through `--z-toast`) instead of magic z-index values.
  - Keep interactive controls inside `header.titlebar` marked `app-region: no-drag`.
- **Copy & UI states:** Keep labels plain and developer-focused. Verify loading, empty, and error
  states are handled (not blank panels or swallowed errors).
- **WebView2 & Windows desktop quirks:**
  - Any new interactive button/input placed inside `header.titlebar` must have `app-region: no-drag`
    (otherwise WebView2 treats clicks as window dragging).
  - Modals and full-height drawers should use `dvh` caps (e.g., `.modal-scroll` `max-height: calc(100dvh - 32px)`)
    so they never clip at small window sizes or high Windows DPI scaling.
  - Keep `tabular-nums` for changing counts/ports/metrics so rows do not jitter during polling.
  - Verify `isDesktop()` browser-preview parity (no uncaught rejections when desktop bridge is absent).
  - Confirm UI PRs include dark, light, and compact verification screenshots (or note missing coverage).
- **Tables, selection & Playwright quirks:**
  - Never use `::before { content: '' }` on `<tr>` (inserts an anonymous table-cell box shifting columns right); suppress with `tr.sel-row::before { content: none }` and draw the active bar via `box-shadow: inset var(--indicator-w) 0 0 var(--accent)` on `tr.sel-row > td:first-child`.
  - Never apply `display: flex` directly to `<td>` (breaks cell border/height alignment); wrap cell contents in an inner flex `<div>`.
  - Match frontend `confirmProd` prompts strictly to backend guards, including load-bearing or destructive actions on read-only production connections (e.g., DB `OPTIMIZE`, Redis `MONITOR`).
  - In Playwright tests against keep-alive views (`.view-keep.hidden`), assert `main.locator(':scope > :not(.hidden)').first()` rather than `:scope > *`.

## Frontend tests & dependencies

- Update `frontend/src/lib/lib.test.ts` (or adjacent unit tests) when changing pure helpers in
  `src/lib/`.
- Question new `npm` dependencies and note `npm audit --audit-level=high` runs only in `release.yml`,
  not `ci.yml`.
- Flag leftover `console.log` / debug stubs and unused imports/vars (`_` prefix rule in ESLint).

## Docs / VitePress (`docs/**`)

- Check broken internal links, missing images/assets, and sidebar/nav updates in `docs/.vitepress/`.
- Confirm user-facing docs match actual Go flags, `config.json` keys, and UI labels (and check
  `CHANGELOG.md` `[Unreleased]` for notable user-visible changes).
- Note that PRs touching only `docs/**`, `*.md`, or `.github/workflows/pages.yml` skip `frontend`
  and `verify-windows` in CI — verify no code files snuck into a docs-only PR unintentionally.
