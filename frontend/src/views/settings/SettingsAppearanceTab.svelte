<script lang="ts">
  import { UiButton, UiFormField, UiSelect } from '../../components/ui';
  import { accentInkFor, contrastRatio } from '../../lib/ui';
  import type { Config, Density, ThemeMode } from '../../lib/types';
  import {
    DARK_CANVAS,
    DEFAULT_DARK_ACCENT,
    DEFAULT_LIGHT_ACCENT,
    DENSITY_ITEMS,
    LIGHT_CANVAS,
    THEME_ITEMS,
  } from './settingsHelpers';

  interface Props {
    draft: Config;
    fontSizeDraft: string;
    fontSizeError: string;
    accentError: string;
    onDraftChange: (next: Config) => void;
    onFontSizeInput: (val: string) => void;
    onScheduleAppearanceApply: () => void;
  }

  let {
    draft,
    fontSizeDraft,
    fontSizeError,
    accentError,
    onDraftChange,
    onFontSizeInput,
    onScheduleAppearanceApply,
  }: Props = $props();

  const accentRaw = $derived((draft.accentOverride ?? '').trim());
  const accentValidHex = $derived(/^#[0-9a-fA-F]{6}$/.test(accentRaw));
  const resolvedLight = $derived(
    draft.theme === 'light' ||
      (draft.theme === 'system' &&
        typeof window !== 'undefined' &&
        (document.documentElement.dataset.resolvedTheme === 'light' ||
          (document.documentElement.dataset.resolvedTheme !== 'dark' &&
            Boolean(window.matchMedia?.('(prefers-color-scheme: light)').matches)))),
  );
  const effectiveAccentHex = $derived(
    accentValidHex ? accentRaw : resolvedLight ? DEFAULT_LIGHT_ACCENT : DEFAULT_DARK_ACCENT,
  );
  const accentContrast = $derived.by(() => {
    const hex = effectiveAccentHex;
    const darkRatio = contrastRatio(accentValidHex ? hex : DEFAULT_DARK_ACCENT, DARK_CANVAS);
    const lightRatio = contrastRatio(accentValidHex ? hex : DEFAULT_LIGHT_ACCENT, LIGHT_CANVAS);
    const ink = accentInkFor(hex);
    const inkRatio = contrastRatio(hex, ink);
    const activeRatio = resolvedLight ? lightRatio : darkRatio;
    const wcagFail = Boolean(accentRaw) && (activeRatio < 4.5 || inkRatio < 4.5);
    return { hex, darkRatio, lightRatio, ink, inkRatio, activeRatio, wcagFail };
  });

  function patchDraft<K extends keyof Config>(key: K, value: Config[K]) {
    onDraftChange({ ...draft, [key]: value });
  }

  function handleAccentPicker(val: string) {
    patchDraft('accentOverride', val.toUpperCase());
    onScheduleAppearanceApply();
  }

  function resetAccent() {
    patchDraft('accentOverride', '');
    onScheduleAppearanceApply();
  }
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Appearance</h2>
  </div>
  <div class="section-body form-stack">
    <div class="form-grid-2">
      <UiFormField label="Theme mode" forId="settings-theme">
        <UiSelect
          id="settings-theme"
          items={THEME_ITEMS}
          value={draft.theme}
          fullWidth
          onValueChange={(v) => {
            patchDraft('theme', v as ThemeMode);
            onScheduleAppearanceApply();
          }}
        />
      </UiFormField>
      <UiFormField label="Density" forId="settings-density">
        <UiSelect
          id="settings-density"
          items={DENSITY_ITEMS}
          value={draft.density}
          fullWidth
          onValueChange={(v) => {
            patchDraft('density', v as Density);
            onScheduleAppearanceApply();
          }}
        />
      </UiFormField>
    </div>
    <UiFormField label="Base font size (12–18 px)" forId="settings-font-size" error={fontSizeError || undefined}>
      <input
        id="settings-font-size"
        class="ui-input mono font-size-in"
        type="text"
        inputmode="numeric"
        aria-invalid={Boolean(fontSizeError)}
        value={fontSizeDraft}
        oninput={(e) => onFontSizeInput((e.currentTarget as HTMLInputElement).value)}
      />
    </UiFormField>
    <UiFormField
      label="Custom accent color"
      forId="accent-override-hex"
      hint="Optional 6-digit hex color, e.g. #E5A93B."
      error={accentError || undefined}
    >
      <div class="accent-row">
        <input
          class="accent-picker"
          type="color"
          aria-label="Pick custom accent color"
          value={effectiveAccentHex}
          oninput={(e) => handleAccentPicker((e.currentTarget as HTMLInputElement).value)}
        />
        <input
          id="accent-override-hex"
          class="ui-input mono"
          type="text"
          spellcheck="false"
          placeholder="Theme default"
          aria-invalid={Boolean(accentError)}
          value={draft.accentOverride}
          oninput={(e) => {
            patchDraft('accentOverride', (e.currentTarget as HTMLInputElement).value);
            onScheduleAppearanceApply();
          }}
        />
        <UiButton size="sm" disabled={!accentRaw} onclick={resetAccent}>Reset to default</UiButton>
      </div>
      {#if !accentError}
        <div class="contrast-readout" aria-live="polite">
          <span class="badge {accentContrast.darkRatio >= 4.5 ? 'ok' : accentContrast.darkRatio >= 3 ? 'warn' : 'err'}">
            Dark bg {accentContrast.darkRatio.toFixed(1)}:1
          </span>
          <span
            class="badge {accentContrast.lightRatio >= 4.5 ? 'ok' : accentContrast.lightRatio >= 3 ? 'warn' : 'err'}"
          >
            Light bg {accentContrast.lightRatio.toFixed(1)}:1
          </span>
          <span class="badge {accentContrast.inkRatio >= 4.5 ? 'ok' : 'warn'}">
            Button ink ({accentContrast.ink}) {accentContrast.inkRatio.toFixed(1)}:1
          </span>
        </div>
        {#if accentContrast.wcagFail}
          <div class="inline-banner warn wcag-warn" role="alert">
            <span>
              WCAG AA contrast warning: custom accent {accentContrast.hex} is below 4.5:1 ({accentContrast.activeRatio.toFixed(
                1,
              )}:1 on {resolvedLight ? 'light' : 'dark'} canvas, {accentContrast.inkRatio.toFixed(1)}:1 button ink).
              Pick a higher-contrast color or reset to default.
            </span>
          </div>
        {/if}
      {/if}
    </UiFormField>
  </div>
  <div class="check-list section-check-tail">
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Translucent window backdrop</span>
        <span class="check-row-desc">Subtle translucency on Windows 11 (requires restart).</span>
      </span>
      <input
        type="checkbox"
        checked={draft.translucentBackdrop}
        onchange={(e) => patchDraft('translucentBackdrop', (e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .section-check-tail {
    margin-top: 8px;
  }
  .check-list {
    display: flex;
    flex-direction: column;
  }
  .check-row {
    cursor: pointer;
  }
  .check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .font-size-in {
    max-width: 180px;
  }
  .accent-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .accent-picker {
    width: 38px;
    height: var(--input-h);
    padding: 2px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    cursor: pointer;
    flex: none;
  }
  .accent-row input[type='text'] {
    flex: 1;
    min-width: 140px;
  }
  .contrast-readout {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 4px;
  }
  .wcag-warn {
    margin-top: 8px;
  }
</style>
