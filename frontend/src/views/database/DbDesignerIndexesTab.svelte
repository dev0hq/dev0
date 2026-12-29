<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import { newIndexDraft, type DesignerIndexDraft } from './tableDesignerState.svelte';

  interface Props {
    tableName: string;
    availableColumns: string[];
    indexes: DesignerIndexDraft[];
    readOnly?: boolean;
  }

  let { tableName, availableColumns, indexes = $bindable(), readOnly = false }: Props = $props();

  let draftName = $state('');
  let draftUnique = $state(false);
  let draftCols = $state<string[]>([]);

  const toggleChip = (list: string[], col: string) =>
    list.includes(col) ? list.filter((c) => c !== col) : [...list, col];

  function toggleExistingCol(idx: DesignerIndexDraft, col: string) {
    if (!readOnly && !idx.primary) idx.columns = toggleChip(idx.columns, col);
  }

  function addIndex() {
    if (readOnly || draftCols.length === 0) return;
    const base = newIndexDraft(tableName, draftCols);
    base.name = draftName.trim() || base.name;
    base.unique = draftUnique;
    indexes = [...indexes, base];
    draftName = '';
    draftUnique = false;
    draftCols = [];
  }

  const removeIndex = (key: string) => {
    if (!readOnly) indexes = indexes.filter((i) => i.key !== key);
  };
</script>

<div class="idx-tab">
  <div class="idx-head row-between">
    <div class="row-gap-sm">
      <span class="section-title">Indexes</span>
      <span class="badge off">{indexes.length}</span>
    </div>
  </div>

  <div class="idx-body">
    {#if !readOnly}
      <form
        class="idx-card add-card"
        onsubmit={(e) => {
          e.preventDefault();
          addIndex();
        }}
      >
        <div class="idx-row">
          <input
            class="ui-input mono flex-1"
            type="text"
            aria-label="New index name"
            placeholder={`idx_${tableName.trim() || 'table'}_${draftCols[0] || 'col'}`}
            bind:value={draftName}
          />
          <label class="flag-label">
            <input class="flag-check" type="checkbox" bind:checked={draftUnique} />
            <span>Unique</span>
          </label>
          <UiButton type="submit" size="sm" variant="primary" icon="plus" disabled={draftCols.length === 0}>
            Add index
          </UiButton>
        </div>
        <div class="chips-wrap" role="group" aria-label="Select columns for new index">
          {#if availableColumns.length === 0}
            <span class="muted hint-text">Add columns first to build an index.</span>
          {:else}
            {#each availableColumns as col (col)}
              {const selected = $derived(draftCols.includes(col))}
              <button
                type="button"
                class={['col-chip mono', { active: Boolean(selected) }]}
                aria-pressed={selected}
                onclick={() => (draftCols = toggleChip(draftCols, col))}
              >
                {col}
              </button>
            {/each}
          {/if}
        </div>
      </form>
    {/if}

    {#if indexes.length === 0}
      <UiEmptyState
        icon="hash"
        title="No indexes defined"
        description="Select columns above to create a regular or unique index."
        centered
      />
    {:else}
      <div class="stack-sm">
        {#each indexes as idx (idx.key)}
          <div class={['idx-card', { 'is-new': Boolean(!idx.origName) }]}>
            <div class="idx-row">
              <div class="row-gap-sm flex-1 min-w-0">
                {#if idx.primary}
                  <span class="mono idx-name truncate">{idx.name}</span>
                  <span class="badge warn">Primary</span>
                {:else}
                  <input
                    class="ui-input mono name-input"
                    type="text"
                    aria-label={`Index ${idx.name} name`}
                    disabled={readOnly}
                    bind:value={idx.name}
                  />
                {/if}
              </div>
              <div class="row-gap">
                <label class="flag-label">
                  <input
                    class="flag-check"
                    type="checkbox"
                    aria-label={`Index ${idx.name} unique`}
                    disabled={readOnly || idx.primary}
                    bind:checked={idx.unique}
                  />
                  <span>Unique</span>
                </label>
                {#if !idx.primary}
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="trash"
                    className="danger"
                    ariaLabel={`Drop index ${idx.name}`}
                    title="Remove index"
                    disabled={readOnly}
                    onclick={() => removeIndex(idx.key)}
                  />
                {/if}
              </div>
            </div>
            <div class="chips-wrap" role="group" aria-label={`Columns for index ${idx.name}`}>
              {#each availableColumns as col (col)}
                {const selected = $derived(idx.columns.includes(col))}
                <button
                  type="button"
                  class={['col-chip mono', { active: Boolean(selected) }]}
                  aria-pressed={selected}
                  disabled={readOnly || idx.primary}
                  onclick={() => toggleExistingCol(idx, col)}
                >
                  {col}
                </button>
              {/each}
              {#if idx.columns.length === 0}
                <span class="field-error">Select at least one column</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>

<style>
  .idx-tab {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .idx-head {
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .idx-body {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .idx-card {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }
  .add-card {
    background: var(--bg-ctx);
    border-style: dashed;
    border-color: var(--border-strong);
  }
  .idx-card.is-new {
    border-color: color-mix(in srgb, var(--teal) 45%, var(--border));
    background: color-mix(in srgb, var(--teal-bg) 35%, var(--surface));
  }
  .idx-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }
  .name-input {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    min-width: 180px;
    max-width: 320px;
    flex: 1;
  }
  .idx-name {
    font-weight: 600;
    color: var(--text);
  }
  .flag-label {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .flag-check {
    width: 14px;
    height: 14px;
    accent-color: var(--accent);
  }
  .chips-wrap {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .col-chip {
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text-2);
    font-size: 0.7857rem;
  }
  .col-chip:hover:not(:disabled) {
    background: var(--surface-hover);
    color: var(--text);
  }
  .col-chip.active {
    background: var(--accent-bg);
    border-color: var(--accent-border);
    color: var(--text);
    font-weight: 600;
  }
  .col-chip:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
  .hint-text {
    font-size: 0.7857rem;
  }
</style>
