<script lang="ts">
  import { UiButton, UiSelect } from '../../components/ui';
  import type { BundleConflictPolicy, BundleDiffItem, BundleDiffPreview } from './api';

  const conflictPolicyItems = [
    { value: 'overwrite', label: 'Overwrite conflicts' },
    { value: 'skip', label: 'Skip conflicts' },
    { value: 'keep_both', label: 'Keep both' },
  ];

  interface Props {
    preview: BundleDiffPreview;
    conflictPolicy?: BundleConflictPolicy;
    selectedIds?: string[];
    disabled?: boolean;
  }

  let {
    preview,
    conflictPolicy = $bindable<BundleConflictPolicy>('overwrite'),
    selectedIds = $bindable<string[]>([]),
    disabled = false,
  }: Props = $props();

  let activeSection = $state('all');

  function isImportable(item: BundleDiffItem): boolean {
    return item.section !== 'workspace' && item.section !== 'workspace-query';
  }

  const sections = $derived.by(() => {
    const present = new Set<string>();
    for (const item of preview.items) present.add(item.section);
    return ['all', ...Array.from(present)];
  });

  const visibleItems = $derived(
    activeSection === 'all' ? preview.items : preview.items.filter((it) => it.section === activeSection),
  );

  const importableIds = $derived(preview.items.filter(isImportable).map((it) => it.id));
  const selectedSet = $derived(new Set(selectedIds));
  const allSelected = $derived(importableIds.length > 0 && importableIds.every((id) => selectedSet.has(id)));

  function toggleItem(id: string) {
    if (selectedSet.has(id)) {
      selectedIds = selectedIds.filter((x) => x !== id);
    } else {
      selectedIds = [...selectedIds, id];
    }
  }

  function toggleAll() {
    selectedIds = allSelected ? [] : [...importableIds];
  }

  function badgeClass(action: string): string {
    if (action === 'create') return 'badge ok';
    if (action === 'update' || action === 'drift') return 'badge warn';
    return 'badge off';
  }
</script>

<div class="bdl-box" role="status">
  <div class="row-between bdl-head">
    <strong>Dry-run diff ({preview.name || 'bundle'})</strong>
    <span class="mono muted bdl-counts">
      +{preview.created} create · ~{preview.updated} update · ={preview.unchanged} unchanged
    </span>
  </div>

  <div class="bdl-controls">
    <div class="bdl-policy">
      <span class="muted">Conflicts:</span>
      <UiSelect
        items={conflictPolicyItems}
        value={conflictPolicy}
        compact={true}
        {disabled}
        ariaLabel="Bundle conflict policy"
        onValueChange={(next) => (conflictPolicy = next as BundleConflictPolicy)}
      />
    </div>
    {#if importableIds.length > 0}
      <div class="bdl-sel-meta">
        <span class="mono muted">{selectedIds.length}/{importableIds.length} selected</span>
        <UiButton size="sm" variant="ghost" {disabled} onclick={toggleAll}>
          {allSelected ? 'None' : 'All'}
        </UiButton>
      </div>
    {/if}
  </div>

  {#if sections.length > 2}
    <div class="bdl-filters" role="group" aria-label="Filter diff by section">
      {#each sections as sec (sec)}
        <button
          type="button"
          class={['bdl-pill', { active: activeSection === sec }]}
          onclick={() => (activeSection = sec)}
        >
          {sec === 'all' ? 'All' : sec}
        </button>
      {/each}
    </div>
  {/if}

  {#if visibleItems.length > 0}
    <div class="bdl-list mono">
      {#each visibleItems as item (item.id)}
        {const importable = $derived(isImportable(item))}
        <div class="bdl-row">
          {#if importable}
            <input
              type="checkbox"
              class="bdl-check"
              aria-label="Include {item.section} {item.label}"
              checked={selectedSet.has(item.id)}
              {disabled}
              onchange={() => toggleItem(item.id)}
            />
          {:else}
            <span class="bdl-check-spacer" title="Read-only preview metadata"></span>
          {/if}
          <span class={badgeClass(item.action)}>{item.action}</span>
          <span class="muted bdl-sec">{item.section}</span>
          <div class="bdl-main">
            <span class="truncate" title={item.label}>{item.label}</span>
            {#if item.changes?.length}
              <div class="bdl-chips">
                {#each item.changes as field (field)}
                  <span class="badge mono bdl-chip">{field}</span>
                {/each}
              </div>
            {/if}
          </div>
        </div>
      {/each}
    </div>
  {:else}
    <div class="muted bdl-empty">No items match this filter.</div>
  {/if}
</div>

<style>
  .bdl-box {
    display: flex;
    flex-direction: column;
    gap: 8px;
    font-size: 0.8571rem;
    color: var(--text-2);
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
  }
  .bdl-head {
    gap: 8px;
    flex-wrap: wrap;
  }
  .bdl-counts {
    font-size: 0.7857rem;
  }
  .bdl-controls {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .bdl-policy {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.7857rem;
  }
  .bdl-sel-meta {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.7857rem;
  }
  .bdl-filters {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .bdl-pill {
    padding: 2px 8px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--text-2);
    font-size: 0.75rem;
    cursor: pointer;
  }
  .bdl-pill.active {
    border-color: var(--accent);
    color: var(--accent);
    background: var(--bg);
  }
  .bdl-list {
    display: flex;
    flex-direction: column;
    gap: 5px;
    font-size: 0.7857rem;
    max-height: 220px;
    overflow-y: auto;
  }
  .bdl-row {
    display: grid;
    grid-template-columns: 16px auto auto minmax(0, 1fr);
    gap: 6px;
    align-items: start;
    padding: 3px 0;
    border-bottom: 1px solid var(--border);
  }
  .bdl-row:last-child {
    border-bottom: none;
  }
  .bdl-check {
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .bdl-check-spacer {
    width: 14px;
  }
  .bdl-sec {
    font-size: 0.75rem;
  }
  .bdl-main {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }
  .bdl-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 3px;
  }
  .bdl-chip {
    font-size: 0.7143rem;
  }
  .bdl-empty {
    font-size: 0.7857rem;
  }
</style>
