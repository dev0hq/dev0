<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { ModuleSpec } from '../../lib/moduleTypes';
  import type { Config } from '../../lib/types';

  interface Props {
    draft: Config;
    modules: ModuleSpec[];
    onToggleModule: (id: string) => void;
    onResetKeybindings: () => void;
    onKeybindingChange: (key: string, val: string) => void;
  }

  let { draft, modules, onToggleModule, onResetKeybindings, onKeybindingChange }: Props = $props();

  const keybindingConflicts = $derived.by(() => {
    const seen = new Map<string, string[]>();
    for (const [k, v] of Object.entries(draft.keybindings ?? {})) {
      const norm = v.trim().toLowerCase();
      if (!norm) continue;
      if (!seen.has(norm)) seen.set(norm, []);
      seen.get(norm)!.push(k);
    }
    const conflicts: string[] = [];
    for (const [combo, keys] of seen.entries()) {
      if (keys.length > 1) {
        conflicts.push(`${combo} (${keys.join(', ')})`);
      }
    }
    return conflicts;
  });

  function isDraftModuleEnabled(id: string, required?: boolean): boolean {
    if (required) return true;
    if (Array.isArray(draft.disabledModules)) {
      return !draft.disabledModules.includes(id);
    }
    return draft.enabledModules.includes(id);
  }
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Visible modules</h2>
  </div>
  <div class="check-list">
    {#each modules as mod (mod.id)}
      <label class={['check-row', { 'row-disabled': Boolean(mod.required) }]}>
        <span class="check-row-meta">
          <span class="check-row-title">{mod.label}</span>
          <span class="check-row-desc">{mod.description}</span>
        </span>
        <input
          type="checkbox"
          checked={isDraftModuleEnabled(mod.id, mod.required)}
          disabled={Boolean(mod.required)}
          onchange={() => onToggleModule(mod.id)}
        />
      </label>
    {/each}
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Keyboard shortcuts</h2>
    <UiButton size="sm" onclick={onResetKeybindings}>Reset defaults</UiButton>
  </div>
  <p class="form-hint section-note">
    Format: modifier(s) + key, e.g. <span class="mono">Ctrl+K</span>, <span class="mono">Ctrl+`</span>,
    <span class="mono">Ctrl+Shift+P</span>, <span class="mono">Alt+1</span>.
  </p>
  {#if keybindingConflicts.length > 0}
    <div class="inline-banner warn" role="alert">
      Shortcut conflict detected: {keybindingConflicts.join('; ')}
    </div>
  {/if}
  <div class="check-list">
    {#each Object.entries(draft.keybindings) as [k, v] (k)}
      <div class="check-row">
        <span class="mono check-row-title">{k}</span>
        <input
          class="ui-input mono shortcut-in"
          type="text"
          aria-label="Shortcut for {k}"
          value={v}
          oninput={(e) => onKeybindingChange(k, (e.currentTarget as HTMLInputElement).value)}
        />
      </div>
    {/each}
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-note {
    margin: 8px 0 0;
  }
  .check-list {
    display: flex;
    flex-direction: column;
  }
  .check-row {
    cursor: pointer;
  }
  .check-row.row-disabled {
    cursor: default;
    opacity: 0.72;
  }
  .check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
  .shortcut-in {
    width: 180px;
    flex: none;
  }
</style>
