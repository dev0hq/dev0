<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { TableFilterInput } from '../../modules/database/api';

  interface Props {
    columns: string[];
    filters: TableFilterInput[];
    onApply: (next: TableFilterInput[]) => void;
  }

  let { columns, filters, onApply }: Props = $props();

  const opItems: UiSelectItem[] = [
    { value: '=', label: '=' },
    { value: '!=', label: '!=' },
    { value: '<', label: '<' },
    { value: '<=', label: '<=' },
    { value: '>', label: '>' },
    { value: '>=', label: '>=' },
    { value: 'LIKE', label: 'LIKE' },
    { value: 'ILIKE', label: 'ILIKE' },
    { value: 'IS NULL', label: 'IS NULL' },
    { value: 'IS NOT NULL', label: 'IS NOT NULL' },
  ];

  let draftCol = $state('');
  let draftOp = $state('=');
  let draftVal = $state('');

  const colItems = $derived<UiSelectItem[]>(columns.map((c) => ({ value: c, label: c })));
  const selectedCol = $derived(draftCol && columns.includes(draftCol) ? draftCol : (columns[0] ?? ''));
  const needsValue = $derived(draftOp !== 'IS NULL' && draftOp !== 'IS NOT NULL');

  function addFilter() {
    if (!selectedCol) return;
    const next: TableFilterInput = needsValue
      ? { column: selectedCol, op: draftOp, value: draftVal }
      : { column: selectedCol, op: draftOp };
    onApply([...filters, next]);
    draftVal = '';
  }

  function removeFilter(idx: number) {
    onApply(filters.filter((_, i) => i !== idx));
  }
</script>

<div class="filter-bar">
  <form
    class="filter-form"
    onsubmit={(e) => {
      e.preventDefault();
      addFilter();
    }}
  >
    <UiSelect
      compact
      ariaLabel="Filter column"
      items={colItems}
      value={selectedCol}
      onValueChange={(v) => (draftCol = v)}
      className="flt-col"
    />
    <UiSelect
      compact
      ariaLabel="Filter operator"
      items={opItems}
      value={draftOp}
      onValueChange={(v) => (draftOp = v)}
      className="flt-op"
    />
    {#if needsValue}
      <input
        class="ui-input mono flt-val"
        type="text"
        aria-label="Filter value"
        placeholder={draftOp === 'LIKE' || draftOp === 'ILIKE' ? '%value%' : 'value'}
        bind:value={draftVal}
      />
    {/if}
    <UiButton size="sm" variant="default" type="submit" disabled={!selectedCol}>Add filter</UiButton>
    {#if filters.length > 0}
      <UiButton size="sm" variant="ghost" onclick={() => onApply([])}>Clear ({filters.length})</UiButton>
    {/if}
  </form>

  {#if filters.length > 0}
    <div class="filter-chips">
      {#each filters as f, idx (`${f.column}:${f.op}:${f.value ?? ''}:${idx}`)}
        <span class="flt-chip mono">
          <span>{f.column} {f.op}{f.op === 'IS NULL' || f.op === 'IS NOT NULL' ? '' : ` ${f.value ?? ''}`}</span>
          <button
            type="button"
            class="flt-chip-x"
            aria-label={`Remove filter on ${f.column}`}
            onclick={() => removeFilter(idx)}
          >
            ×
          </button>
        </span>
      {/each}
    </div>
  {/if}
</div>

<style>
  .filter-bar {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 6px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .filter-form {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  :global(.flt-col) {
    min-width: 130px;
    max-width: 200px;
  }
  :global(.flt-op) {
    min-width: 100px;
    max-width: 130px;
  }
  .flt-val {
    height: var(--input-h-sm);
    width: 180px;
    font-size: 0.8571rem;
  }
  .filter-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .flt-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    background: var(--surface-2);
    border: 1px solid var(--border);
    font-size: 0.7857rem;
    color: var(--text);
  }
  .flt-chip-x {
    border: none;
    background: transparent;
    color: var(--muted);
    cursor: pointer;
    padding: 0 2px;
    font-size: 0.8571rem;
    line-height: 1;
  }
  .flt-chip-x:hover {
    color: var(--text);
  }
</style>
