<script lang="ts">
  import { UiButton, UiFormField } from '../../components/ui';

  interface Props {
    tables: string[];
    selectedTables: string[];
    tableFilter: string;
    exporting: boolean;
    onFilterChange: (value: string) => void;
    onToggleTable: (tbl: string, on: boolean) => void;
    onSetFilteredSelection: (add: boolean) => void;
  }

  let { tables, selectedTables, tableFilter, exporting, onFilterChange, onToggleTable, onSetFilteredSelection }: Props =
    $props();

  const filteredTables = $derived(
    tableFilter.trim() ? tables.filter((t) => t.toLowerCase().includes(tableFilter.trim().toLowerCase())) : tables,
  );
  const selectedSet = $derived(new Set(selectedTables));
</script>

<UiFormField label={`Tables (${selectedTables.length} / ${tables.length} selected)`}>
  {#snippet headerRight()}
    <div class="row-gap-sm">
      <UiButton
        size="sm"
        variant="ghost"
        disabled={exporting || filteredTables.length === 0}
        onclick={() => onSetFilteredSelection(true)}
      >
        Select all
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        disabled={exporting || filteredTables.length === 0}
        onclick={() => onSetFilteredSelection(false)}
      >
        Select none
      </UiButton>
    </div>
  {/snippet}
  <input
    class="ui-input"
    type="search"
    placeholder="Filter tables…"
    aria-label="Filter tables"
    disabled={exporting}
    value={tableFilter}
    oninput={(e) => onFilterChange((e.currentTarget as HTMLInputElement).value)}
  />
  <div class="tbl-list" role="group" aria-label="Tables to export">
    {#if filteredTables.length === 0}
      <span class="tbl-empty muted">
        {tables.length === 0 ? 'No tables available.' : 'No tables match filter.'}
      </span>
    {:else}
      {#each filteredTables as tbl (tbl)}
        <label class="tbl-item">
          <input
            type="checkbox"
            disabled={exporting}
            checked={selectedSet.has(tbl)}
            onchange={(e) => onToggleTable(tbl, (e.currentTarget as HTMLInputElement).checked)}
          />
          <span class="mono">{tbl}</span>
        </label>
      {/each}
    {/if}
  </div>
</UiFormField>

<style>
  .tbl-list {
    display: flex;
    flex-direction: column;
    max-height: 152px;
    overflow: auto;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 4px;
  }
  .tbl-item {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 8px;
    border-radius: var(--radius-xs);
    font-size: 0.8571rem;
    cursor: pointer;
  }
  .tbl-item:hover {
    background: var(--row-hover);
  }
  .tbl-empty {
    padding: 10px;
    font-size: 0.8571rem;
  }
</style>
