<script lang="ts">
  import {
    UiButton,
    UiDropdownMenu,
    UiPopover,
    UiSelect,
    type UiMenuItem,
    type UiSelectItem,
  } from '../../components/ui';

  interface Props {
    activeTable: string;
    tableItems: UiSelectItem[];
    isTableMode?: boolean;
    filterBarOpen: boolean;
    activeFilterCount: number;
    columns: string[];
    hiddenColumns: string[];
    hiddenSet: Set<string>;
    editable: boolean;
    canEditRows: boolean;
    pkCount: number;
    selectedCount: number;
    hasResult: boolean;
    rowCount: number;
    copyAsItems: UiMenuItem[];
    exportItems: UiMenuItem[];
    pageSize: number;
    pageSizeItems: UiSelectItem[];
    includeTotalCount?: boolean;
    showingDisplay: string;
    gridOffset: number;
    hasMoreRows?: boolean;
    running: boolean;
    canBackFK?: boolean;
    canForwardFK?: boolean;
    onSelectTable?: (table: string) => void;
    onBackFK?: () => void;
    onForwardFK?: () => void;
    onToggleFilterBar: () => void;
    onToggleColumn: (col: string) => void;
    onShowAllColumns: () => void;
    onInsertRow?: () => void;
    onDuplicateRow?: () => void;
    onStageBulkDelete?: () => void;
    onExportAs?: (format: 'csv' | 'json') => void;
    onPageSizeChange?: (size: number) => void;
    onToggleTotalCount?: () => void;
    onPageGrid?: (delta: number) => void;
  }

  let {
    activeTable,
    tableItems,
    isTableMode = false,
    filterBarOpen,
    activeFilterCount,
    columns,
    hiddenColumns,
    hiddenSet,
    editable,
    canEditRows,
    pkCount,
    selectedCount,
    hasResult,
    rowCount,
    copyAsItems,
    exportItems,
    pageSize,
    pageSizeItems,
    includeTotalCount = false,
    showingDisplay,
    gridOffset,
    hasMoreRows = false,
    running,
    canBackFK = false,
    canForwardFK = false,
    onSelectTable,
    onBackFK,
    onForwardFK,
    onToggleFilterBar,
    onToggleColumn,
    onShowAllColumns,
    onInsertRow,
    onDuplicateRow,
    onStageBulkDelete,
    onExportAs,
    onPageSizeChange,
    onToggleTotalCount,
    onPageGrid,
  }: Props = $props();

  let colVisOpen = $state(false);
</script>

<div class="data-toolbar">
  <div class="toolbar-group">
    {#if onBackFK || onForwardFK}
      <UiButton
        variant="icon"
        size="sm"
        icon="chevron-left"
        disabled={!canBackFK}
        title="Back FK"
        ariaLabel="Back FK"
        onclick={onBackFK}
      />
      <UiButton
        variant="icon"
        size="sm"
        icon="chevron-right"
        disabled={!canForwardFK}
        title="Forward FK"
        ariaLabel="Forward FK"
        onclick={onForwardFK}
      />
    {/if}
    {#if tableItems.length > 0 && onSelectTable}
      <UiSelect
        compact
        mono
        ariaLabel="Quick table switcher"
        placeholder="Select table…"
        items={tableItems}
        value={activeTable}
        onValueChange={onSelectTable}
        className="tbl-switch"
      />
    {/if}
    {#if isTableMode}
      <UiButton
        size="sm"
        variant={filterBarOpen || activeFilterCount > 0 ? 'default' : 'ghost'}
        icon="search"
        ariaPressed={filterBarOpen}
        onclick={onToggleFilterBar}
      >
        Filter{#if activeFilterCount > 0}<span class="flt-badge mono">{activeFilterCount}</span>{/if}
      </UiButton>
    {/if}
    {#if columns.length > 0}
      <UiPopover
        open={colVisOpen}
        onOpenChange={(v) => (colVisOpen = v)}
        align="start"
        ariaLabel="Column visibility"
        contentClass="col-vis-pop"
      >
        {#snippet trigger({ props })}
          <button {...props} type="button" class="btn btn-sm btn-ghost">
            Columns{hiddenColumns.length > 0 ? ` (${columns.length - hiddenColumns.length}/${columns.length})` : ''}
          </button>
        {/snippet}
        <div class="col-vis-head">
          <span class="muted col-vis-title">Visible columns</span>
          {#if hiddenColumns.length > 0}
            <UiButton size="sm" variant="ghost" onclick={onShowAllColumns}>Show all</UiButton>
          {/if}
        </div>
        <div class="col-vis-list">
          {#each columns as col (col)}
            <label class="col-vis-item mono">
              <input type="checkbox" checked={!hiddenSet.has(col)} onchange={() => onToggleColumn(col)} />
              <span>{col}</span>
            </label>
          {/each}
        </div>
      </UiPopover>
    {/if}
  </div>

  <div class="toolbar-group">
    {#if editable && onInsertRow}
      <UiButton size="sm" variant="ghost" icon="plus" onclick={onInsertRow}>Insert</UiButton>
    {/if}
    {#if editable && selectedCount === 1 && onDuplicateRow}
      <UiButton size="sm" variant="ghost" icon="copy" onclick={onDuplicateRow}>Duplicate row</UiButton>
    {/if}
    {#if canEditRows && pkCount > 0 && selectedCount > 0 && onStageBulkDelete}
      <UiButton size="sm" variant="ghost" icon="trash" className="danger" onclick={onStageBulkDelete}>
        Delete ({selectedCount})
      </UiButton>
    {/if}
    {#if hasResult && rowCount > 0}
      <UiDropdownMenu
        label={selectedCount > 0 ? `Copy (${selectedCount}) as…` : 'Copy as…'}
        triggerClass="btn btn-sm btn-ghost"
        showChevron
        align="end"
        ariaLabel="Copy rows as format"
        items={copyAsItems}
      />
    {/if}
    {#if onExportAs}
      <UiDropdownMenu
        label="Export"
        triggerIcon="download"
        triggerIconSize={13}
        triggerClass="btn btn-sm btn-ghost"
        showChevron
        align="end"
        ariaLabel="Export data"
        items={exportItems}
      />
    {/if}
    {#if onPageSizeChange}
      <UiSelect
        compact
        mono
        ariaLabel="Rows per page"
        items={pageSizeItems}
        value={String(pageSize)}
        onValueChange={(v) => onPageSizeChange?.(Number(v) || 50)}
        className="pg-size-sel"
      />
    {/if}
    {#if isTableMode && onToggleTotalCount}
      <UiButton
        size="sm"
        variant={includeTotalCount ? 'default' : 'ghost'}
        icon="hash"
        ariaPressed={Boolean(includeTotalCount)}
        title="Toggle exact COUNT(*) total"
        onclick={onToggleTotalCount}
      >
        Count
      </UiButton>
    {/if}
    {#if showingDisplay}<span class="mono muted pane-metrics">{showingDisplay}</span>{/if}
    {#if onPageGrid}
      <UiButton
        variant="icon"
        size="sm"
        icon="chevron-left"
        disabled={gridOffset === 0 || running}
        title="Previous page"
        ariaLabel="Previous page"
        onclick={() => onPageGrid?.(-1)}
      />
      <UiButton
        variant="icon"
        size="sm"
        icon="chevron-right"
        disabled={!hasMoreRows || running}
        title="Next page"
        ariaLabel="Next page"
        onclick={() => onPageGrid?.(1)}
      />
    {/if}
  </div>
</div>

<style>
  .data-toolbar,
  .toolbar-group {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px;
  }
  .data-toolbar {
    justify-content: space-between;
    padding: 5px 10px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .toolbar-group {
    min-width: 0;
  }
  .pane-metrics {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .flt-badge {
    margin-left: 4px;
    padding: 0 5px;
    border-radius: var(--radius-xs);
    background: var(--accent-bg);
    color: var(--accent);
    font-size: 0.7143rem;
  }
  :global(.tbl-switch) {
    min-width: 150px;
    max-width: 240px;
  }
  :global(.pg-size-sel) {
    min-width: 78px;
    max-width: 96px;
  }
  :global(.col-vis-pop) {
    width: 220px;
    max-height: 280px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .col-vis-head,
  .col-vis-item {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .col-vis-head {
    justify-content: space-between;
    padding-bottom: 4px;
    border-bottom: 1px solid var(--border);
  }
  .col-vis-title,
  .col-vis-item {
    font-size: 0.7857rem;
  }
  .col-vis-title {
    font-weight: 600;
  }
  .col-vis-list {
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 3px;
    max-height: 210px;
  }
  .col-vis-item {
    padding: 3px 4px;
    border-radius: var(--radius-xs);
    cursor: pointer;
  }
  .col-vis-item:hover {
    background: var(--surface-hover);
  }
  .col-vis-item input {
    margin: 0;
  }
</style>
