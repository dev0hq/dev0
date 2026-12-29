<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { LogFilterPreset } from '../../lib/types';

  interface Props {
    presets: LogFilterPreset[];
    selectedPresetId: string;
    savingPreset: boolean;
    source: string;
    level: string;
    minLevelMode: boolean;
    search: string;
    onApply: (id: string) => void;
    onSave: (name: string) => void;
    onDelete: (id: string) => void;
  }

  let {
    presets,
    selectedPresetId,
    savingPreset,
    source,
    level,
    minLevelMode,
    search,
    onApply,
    onSave,
    onDelete,
  }: Props = $props();

  let adding = $state(false);
  let draftName = $state('');

  const suggestedName = $derived.by(() => {
    const lvl = minLevelMode && level !== 'all' ? `${level}+` : level;
    const parts = [source !== 'all' ? source : 'all', lvl !== 'all' ? lvl : 'all'];
    if (search.trim()) parts.push(search.trim().slice(0, 18));
    return parts.join(' / ');
  });

  function openSave() {
    draftName = suggestedName;
    adding = true;
  }

  function submitSave(e: SubmitEvent) {
    e.preventDefault();
    const name = draftName.trim() || suggestedName;
    onSave(name);
    adding = false;
    draftName = '';
  }

  function presetSummary(p: LogFilterPreset): string {
    const parts: string[] = [];
    if (p.source && p.source !== 'all') parts.push(`source:${p.source}`);
    if (p.minLevel) parts.push(`level:>=${p.minLevel}`);
    else if (p.level && p.level !== 'all') parts.push(`level:${p.level}`);
    if (p.search) parts.push(`"${p.search}"`);
    return parts.length > 0 ? parts.join(' ') : 'All logs';
  }
</script>

<div class="presets-bar" role="region" aria-label="Saved log filter presets">
  <span class="presets-label">Presets</span>
  <div class="presets-chips">
    {#if presets.length === 0 && !adding}
      <span class="presets-empty muted">No saved presets</span>
    {:else}
      {#each presets as p (p.id)}
        <div class={['preset-chip', { active: Boolean(selectedPresetId === p.id) }]} title={presetSummary(p)}>
          <button
            type="button"
            class="preset-chip-btn"
            aria-pressed={selectedPresetId === p.id}
            onclick={() => onApply(p.id)}
          >
            {p.name}
          </button>
          <button
            type="button"
            class="preset-chip-del"
            aria-label={`Delete preset ${p.name}`}
            title={`Delete preset ${p.name}`}
            onclick={() => onDelete(p.id)}
          >
            <Icon name="close" size={10} />
          </button>
        </div>
      {/each}
    {/if}
  </div>

  {#if adding}
    <form class="preset-form" onsubmit={submitSave}>
      <input
        class="ui-input preset-input"
        type="text"
        aria-label="Preset name"
        placeholder={suggestedName}
        bind:value={draftName}
        maxlength="64"
      />
      <button class="btn btn-sm btn-primary" type="submit" disabled={savingPreset}>Save</button>
      <button class="btn btn-sm btn-ghost" type="button" onclick={() => (adding = false)}>Cancel</button>
    </form>
  {:else}
    <button
      type="button"
      class="btn btn-sm preset-add-btn"
      disabled={savingPreset}
      onclick={openSave}
      title={`Save current filters (${suggestedName})`}
    >
      <Icon name="plus" size={12} />
      <span>Save view</span>
    </button>
  {/if}
</div>

<style>
  .presets-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 8px;
    padding: 5px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
    min-width: 0;
  }
  .presets-label {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    flex: none;
  }
  .presets-chips {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
    flex: 1;
    min-width: 0;
  }
  .presets-empty {
    font-size: 0.7857rem;
  }
  .preset-chip {
    display: inline-flex;
    align-items: center;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-2);
    max-width: 220px;
  }
  .preset-chip:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .preset-chip.active {
    background: var(--accent-bg);
    border-color: var(--accent-border);
    color: var(--text);
  }
  .preset-chip-btn {
    padding: 2px 6px 2px 8px;
    font-size: 0.7857rem;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .preset-chip-del {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 18px;
    height: 20px;
    color: var(--muted);
    border-left: 1px solid var(--border);
    flex: none;
  }
  .preset-chip-del:hover {
    color: var(--red);
    background: var(--red-bg);
  }
  .preset-form {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex: none;
  }
  .preset-input {
    height: 24px;
    width: 168px;
    padding: 0 7px;
    font-size: 0.7857rem;
  }
  .preset-add-btn {
    height: 24px;
    padding: 0 8px;
    font-size: 0.7857rem;
    gap: 4px;
    flex: none;
  }
</style>
