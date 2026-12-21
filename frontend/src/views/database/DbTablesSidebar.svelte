<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiSelect, type UiSelectItem } from '../../components/ui';

  interface Props {
    hasActive: boolean;
    schemas?: string[];
    selectedSchema?: string;
    tables: string[];
    filteredTables: string[];
    tableFilter: string;
    activeTable: string;
    loadingTables: boolean;
    onSelectSchema?: (schema: string) => void;
    onSelectTable: (tbl: string) => void;
  }

  let {
    hasActive,
    schemas = [],
    selectedSchema = '',
    tables,
    filteredTables,
    tableFilter = $bindable(),
    activeTable,
    loadingTables,
    onSelectSchema,
    onSelectTable,
  }: Props = $props();

  const schemaItems = $derived<UiSelectItem[]>([
    { value: '', label: 'All schemas' },
    ...schemas.map((s) => ({ value: s, label: s })),
  ]);
</script>

<div class="wb-sidebar-head">
  <span class="sidebar-title">Tables</span>
  {#if tables.length > 0}
    <span class="mono muted sidebar-count">{filteredTables.length}/{tables.length}</span>
  {/if}
</div>

{#if schemas.length > 0 && onSelectSchema}
  <div class="schema-picker-row">
    <UiSelect
      fullWidth
      compact
      ariaLabel="PostgreSQL schema"
      items={schemaItems}
      value={selectedSchema}
      onValueChange={onSelectSchema}
    />
  </div>
{/if}

<div class="sidebar-search">
  <span class="search-ico" aria-hidden="true">
    <Icon name="search" size={13} />
  </span>
  <input
    class="search-in"
    type="text"
    aria-label="Filter tables"
    placeholder="Filter tables…"
    bind:value={tableFilter}
  />
</div>

<div class="wb-sidebar-list">
  {#if loadingTables}
    <div class="tbl-skel-wrap">
      <div class="skel tbl-skel"></div>
      <div class="skel tbl-skel"></div>
      <div class="skel tbl-skel"></div>
    </div>
  {:else if tables.length === 0}
    <div class="sidebar-empty-note muted">
      {hasActive ? 'No tables found.' : 'Select a connection.'}
    </div>
  {:else if filteredTables.length === 0}
    <div class="sidebar-empty-note muted">No match for "{tableFilter}".</div>
  {:else}
    {#each filteredTables as tbl (tbl)}
      <button
        class="list-row tbl-row"
        class:sel-row={activeTable === tbl}
        type="button"
        aria-pressed={activeTable === tbl}
        onclick={() => onSelectTable(tbl)}
      >
        <span class="tbl-ico" aria-hidden="true">
          <Icon name="table" size={13} />
        </span>
        <span class="mono tbl-name" title={tbl}>{tbl}</span>
      </button>
    {/each}
  {/if}
</div>

<style>
  .sidebar-title {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .sidebar-count {
    font-size: 0.7857rem;
  }
  .schema-picker-row {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
  }
  .sidebar-search {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 10px;
    height: 32px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
  }
  .sidebar-search:focus-within {
    border-bottom-color: var(--accent);
    box-shadow: inset 0 -1px 0 var(--accent);
  }
  .search-ico {
    color: var(--muted);
    display: inline-flex;
    flex: none;
  }
  .search-in {
    flex: 1;
    min-width: 0;
    border: none;
    background: transparent;
    color: var(--text);
    font-size: 0.8571rem;
    padding: 0;
  }
  .search-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
  }
  .search-in::placeholder {
    color: var(--muted);
  }
  .tbl-skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px;
  }
  .tbl-skel {
    height: 24px;
    width: 100%;
  }
  .sidebar-empty-note {
    padding: 12px;
    font-size: 0.8571rem;
  }
  .tbl-row {
    width: 100%;
    text-align: left;
    gap: 7px;
    padding: 6px 10px;
    cursor: pointer;
  }
  .tbl-ico {
    color: var(--muted);
    display: inline-flex;
    flex: none;
  }
  .tbl-row.sel-row .tbl-ico {
    color: var(--accent);
  }
  .tbl-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
</style>
