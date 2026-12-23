<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiSelect, UiTabs, type UiSelectItem, type UiTabItem } from '../../components/ui';
  import type { ObjectKindFilter } from './dbConnStore.svelte';

  interface Props {
    kindFilter: ObjectKindFilter;
    filterText: string;
    counts: Record<ObjectKindFilter, number>;
    schemas?: string[];
    selectedSchema?: string;
    loading?: boolean;
    hasActiveDb?: boolean;
    isReadOnly?: boolean;
    onKindChange: (kind: ObjectKindFilter) => void;
    onFilterChange: (val: string) => void;
    onSelectSchema?: (schema: string) => void;
    onRefresh: () => void;
    onNewTable?: () => void;
    onExportSql?: () => void;
  }

  let {
    kindFilter,
    filterText,
    counts,
    schemas = [],
    selectedSchema = '',
    loading = false,
    hasActiveDb = false,
    isReadOnly = false,
    onKindChange,
    onFilterChange,
    onSelectSchema,
    onRefresh,
    onNewTable,
    onExportSql,
  }: Props = $props();

  let filterInputEl = $state<HTMLInputElement | null>(null);

  export function focusFilter() {
    filterInputEl?.focus();
    filterInputEl?.select();
  }

  const kindTabs = $derived<UiTabItem[]>([
    { id: 'all', label: 'All', count: counts.all },
    { id: 'table', label: 'Tables', count: counts.table },
    { id: 'view', label: 'Views', count: counts.view },
    { id: 'trigger', label: 'Triggers', count: counts.trigger },
    { id: 'routine', label: 'Routines', count: counts.routine },
    { id: 'event', label: 'Events', count: counts.event },
  ]);

  const schemaItems = $derived<UiSelectItem[]>([
    { value: '', label: 'All schemas' },
    ...schemas.map((s) => ({ value: s, label: s })),
  ]);
</script>

<div class="obj-toolbar">
  <div class="obj-tabs-wrap">
    <UiTabs
      items={kindTabs}
      value={kindFilter}
      onValueChange={(v) => onKindChange(v as ObjectKindFilter)}
      variant="segmented"
      size="sm"
      ariaLabel="Object kind filter"
    />
  </div>

  <div class="obj-controls">
    <div class="obj-search">
      <span class="search-ico" aria-hidden="true">
        <Icon name="search" size={13} />
      </span>
      <input
        bind:this={filterInputEl}
        class="search-in"
        type="text"
        aria-label="Filter database objects"
        placeholder="Filter objects… (/)"
        value={filterText}
        oninput={(e) => onFilterChange((e.currentTarget as HTMLInputElement).value)}
      />
      {#if filterText}
        <button class="btn-icon sm" type="button" aria-label="Clear object filter" onclick={() => onFilterChange('')}>
          <Icon name="close" size={11} />
        </button>
      {/if}
    </div>

    {#if schemas.length > 0 && onSelectSchema}
      <UiSelect
        compact
        ariaLabel="PostgreSQL schema"
        items={schemaItems}
        value={selectedSchema}
        onValueChange={onSelectSchema}
      />
    {/if}

    <span class="flex-1"></span>

    <UiButton
      variant="icon"
      size="sm"
      icon="refresh"
      {loading}
      disabled={!hasActiveDb || loading}
      title="Refresh objects"
      ariaLabel="Refresh objects"
      onclick={onRefresh}
    />
    {#if onNewTable}
      <UiButton size="sm" icon="plus" disabled={!hasActiveDb || isReadOnly} onclick={onNewTable}>New table</UiButton>
    {/if}
    {#if onExportSql}
      <UiButton size="sm" icon="download" disabled={!hasActiveDb} onclick={onExportSql}>Export SQL</UiButton>
    {/if}
  </div>
</div>

<style>
  .obj-toolbar {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .obj-tabs-wrap {
    overflow-x: auto;
    scrollbar-width: none;
  }
  .obj-controls {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    min-width: 0;
  }
  .obj-search {
    display: flex;
    align-items: center;
    gap: 6px;
    height: var(--input-h-sm);
    padding: 0 6px 0 8px;
    min-width: 180px;
    max-width: 300px;
    flex: 1 1 200px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
  }
  .obj-search:focus-within {
    border-color: var(--accent);
    box-shadow: var(--focus-ring);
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
</style>
