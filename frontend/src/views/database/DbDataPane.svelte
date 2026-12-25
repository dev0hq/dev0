<script lang="ts">
  import type { ComponentProps } from 'svelte';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import {
    UiButton,
    UiDropdownMenu,
    UiPopover,
    UiSelect,
    type UiMenuItem,
    type UiSelectItem,
  } from '../../components/ui';
  import { databaseApi } from '../../modules/database/api';
  import DbCellOverlays from './DbCellOverlays.svelte';
  import DbDataGrid from './DbDataGrid.svelte';
  import DbFkAutocomplete from './DbFkAutocomplete.svelte';
  import DbSelectionStatsStrip from './DbSelectionStatsStrip.svelte';
  import { DATA_PAGE_SIZES } from './dbHelpers';

  type CopyFormat = 'insert' | 'update' | 'csv' | 'tsv' | 'json' | 'markdown';
  type GridProps = Omit<ComponentProps<typeof DbDataGrid>, 'hiddenColumns' | 'filterBarOpen' | 'selectable'>;
  type OverlayProps = Omit<ComponentProps<typeof DbCellOverlays>, 'activeTable' | 'stagedCount' | 'editCell'>;

  interface Props {
    grid: GridProps;
    overlay: OverlayProps;
    editCell: ComponentProps<typeof DbCellOverlays>['editCell'];
    connId?: string;
    database?: string;
    engine?: string;
    tables?: string[];
    readOnly?: boolean;
    showingRange?: string;
    gridOffset?: number;
    hasMoreRows?: boolean;
    pageSize?: number;
    includeTotalCount?: boolean;
    canBackFK?: boolean;
    canForwardFK?: boolean;
    onSelectTable?: (table: string) => void;
    onBackFK?: () => void;
    onForwardFK?: () => void;
    onPageSizeChange?: (size: number) => void;
    onToggleTotalCount?: () => void;
    onPageGrid?: (delta: number) => void;
    onInsertRow?: () => void;
    onDuplicateRow?: () => void;
    onStageBulkDelete?: () => void;
    onCopyAs?: (format: CopyFormat) => void;
    onExportAs?: (format: 'csv' | 'json') => void;
    onStreamExport?: () => void;
  }

  let { editCell = $bindable(), ...p }: Props = $props();

  let filterBarOpen = $state(false);
  let colVisOpen = $state(false);
  let hiddenColumns = $state<string[]>([]);

  $effect(() => {
    void p.grid.activeTable;
    hiddenColumns = [];
  });

  const tableItems = $derived<UiSelectItem[]>((p.tables ?? []).map((t) => ({ value: t, label: t })));
  const pageSizeItems: UiSelectItem[] = DATA_PAGE_SIZES.map((n) => ({ value: String(n), label: `${n}/pg` }));
  const columns = $derived(p.grid.activeResultSet?.columns ?? []);
  const rows = $derived(p.grid.activeResultSet?.rows ?? []);
  const selectedIndices = $derived(p.grid.selectedRowIndices ?? []);
  const activeFilterCount = $derived((p.grid.filters?.length ?? 0) + (p.grid.rawWhere?.trim() ? 1 : 0));
  const hiddenSet = $derived(new Set(hiddenColumns));
  const editable = $derived(Boolean(p.grid.hasActive && p.grid.activeTable && !p.readOnly));
  const gridOffset = $derived(p.gridOffset ?? 0);
  const activeEditFK = $derived(
    editCell && p.connId ? (p.grid.fkByColumn?.get(editCell.col.toLowerCase()) ?? null) : null,
  );
  const showingDisplay = $derived.by(() => {
    const total = p.grid.result?.totalCount;
    if (!p.grid.result || !p.grid.activeResultSet || total == null) return p.showingRange ?? '';
    return rows.length === 0
      ? `Showing 0 of ${total}`
      : `Showing ${gridOffset + 1}–${gridOffset + rows.length} of ${total}`;
  });

  function toggleColumn(col: string) {
    if (hiddenSet.has(col)) hiddenColumns = hiddenColumns.filter((c) => c !== col);
    else if (columns.length - hiddenColumns.length > 1) hiddenColumns = [...hiddenColumns, col];
  }

  async function runCopyAs(format: CopyFormat) {
    if (p.onCopyAs) return p.onCopyAs(format);
    const targetRows =
      selectedIndices.length > 0 ? selectedIndices.map((i) => rows[i]).filter((r): r is unknown[] => Boolean(r)) : rows;
    if (columns.length === 0 || targetRows.length === 0) return;
    const out = await databaseApi.formatDBRows(
      p.engine ?? 'postgres',
      p.grid.activeTable || 'table',
      columns,
      targetRows,
      p.grid.pkCols,
      format,
    );
    if (out && (await copyText(out)))
      p.overlay.onCopyText(out, `Copied ${targetRows.length} rows as ${format.toUpperCase()}`);
  }

  const copySpecs: { id: CopyFormat; label: string; icon: string }[] = [
    { id: 'insert', label: 'SQL INSERT', icon: 'code' },
    { id: 'update', label: 'SQL UPDATE', icon: 'code' },
    { id: 'csv', label: 'CSV', icon: 'table' },
    { id: 'tsv', label: 'TSV', icon: 'table' },
    { id: 'json', label: 'JSON', icon: 'code' },
    { id: 'markdown', label: 'Markdown', icon: 'file-text' },
  ];
  const copyAsItems = $derived<UiMenuItem[]>([
    ...copySpecs.slice(0, 2).map((s) => ({ ...s, onSelect: () => void runCopyAs(s.id) })),
    { kind: 'separator', id: 'sep-txt' },
    ...copySpecs.slice(2).map((s) => ({ ...s, onSelect: () => void runCopyAs(s.id) })),
  ]);
  const exportItems = $derived<UiMenuItem[]>([
    {
      id: 'csv',
      label: 'Export CSV',
      icon: 'download',
      disabled: !p.grid.result,
      onSelect: () => p.onExportAs?.('csv'),
    },
    {
      id: 'json',
      label: 'Export JSON',
      icon: 'code',
      disabled: !p.grid.result,
      onSelect: () => p.onExportAs?.('json'),
    },
    ...(coreApi.isDesktop() && p.onStreamExport
      ? [
          {
            id: 'stream',
            label: 'Stream export to file…',
            icon: 'save',
            disabled: !p.grid.hasActive || !p.grid.activeTable,
            onSelect: p.onStreamExport,
          },
        ]
      : []),
  ]);
</script>

<div class="data-pane">
  <div class="data-toolbar">
    <div class="toolbar-group">
      {#if p.onBackFK || p.onForwardFK}
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-left"
          disabled={!p.canBackFK}
          title="Back FK"
          ariaLabel="Back FK"
          onclick={p.onBackFK}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-right"
          disabled={!p.canForwardFK}
          title="Forward FK"
          ariaLabel="Forward FK"
          onclick={p.onForwardFK}
        />
      {/if}
      {#if (p.tables?.length ?? 0) > 0 && p.onSelectTable}
        <UiSelect
          compact
          mono
          ariaLabel="Quick table switcher"
          placeholder="Select table…"
          items={tableItems}
          value={p.grid.activeTable}
          onValueChange={p.onSelectTable}
          className="tbl-switch"
        />
      {/if}
      {#if p.grid.isTableMode}
        <UiButton
          size="sm"
          variant={filterBarOpen || activeFilterCount > 0 ? 'default' : 'ghost'}
          icon="search"
          ariaPressed={filterBarOpen}
          onclick={() => (filterBarOpen = !filterBarOpen)}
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
              <UiButton size="sm" variant="ghost" onclick={() => (hiddenColumns = [])}>Show all</UiButton>
            {/if}
          </div>
          <div class="col-vis-list">
            {#each columns as col (col)}
              <label class="col-vis-item mono">
                <input type="checkbox" checked={!hiddenSet.has(col)} onchange={() => toggleColumn(col)} />
                <span>{col}</span>
              </label>
            {/each}
          </div>
        </UiPopover>
      {/if}
    </div>

    <div class="toolbar-group">
      {#if editable && p.onInsertRow}
        <UiButton size="sm" variant="ghost" icon="plus" onclick={p.onInsertRow}>Insert</UiButton>
      {/if}
      {#if editable && selectedIndices.length === 1 && p.onDuplicateRow}
        <UiButton size="sm" variant="ghost" icon="copy" onclick={p.onDuplicateRow}>Duplicate row</UiButton>
      {/if}
      {#if p.grid.canEditRows && p.grid.pkCols.length > 0 && selectedIndices.length > 0 && p.onStageBulkDelete}
        <UiButton size="sm" variant="ghost" icon="trash" className="danger" onclick={p.onStageBulkDelete}>
          Delete ({selectedIndices.length})
        </UiButton>
      {/if}
      {#if p.grid.result && rows.length > 0}
        <UiDropdownMenu
          label={selectedIndices.length > 0 ? `Copy (${selectedIndices.length}) as…` : 'Copy as…'}
          triggerClass="btn btn-sm btn-ghost"
          showChevron
          align="end"
          ariaLabel="Copy rows as format"
          items={copyAsItems}
        />
      {/if}
      {#if p.onExportAs}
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
      {#if p.onPageSizeChange}
        <UiSelect
          compact
          mono
          ariaLabel="Rows per page"
          items={pageSizeItems}
          value={String(p.pageSize ?? 50)}
          onValueChange={(v) => p.onPageSizeChange?.(Number(v) || 50)}
          className="pg-size-sel"
        />
      {/if}
      {#if p.grid.isTableMode && p.onToggleTotalCount}
        <UiButton
          size="sm"
          variant={p.includeTotalCount ? 'default' : 'ghost'}
          icon="hash"
          ariaPressed={Boolean(p.includeTotalCount)}
          title="Toggle exact COUNT(*) total"
          onclick={p.onToggleTotalCount}
        >
          Count
        </UiButton>
      {/if}
      {#if showingDisplay}<span class="mono muted pane-metrics">{showingDisplay}</span>{/if}
      {#if p.onPageGrid}
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-left"
          disabled={gridOffset === 0 || p.grid.running}
          title="Previous page"
          ariaLabel="Previous page"
          onclick={() => p.onPageGrid?.(-1)}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-right"
          disabled={!p.hasMoreRows || p.grid.running}
          title="Next page"
          ariaLabel="Next page"
          onclick={() => p.onPageGrid?.(1)}
        />
      {/if}
    </div>
  </div>

  <div class="data-body">
    <DbDataGrid {...p.grid} {filterBarOpen} {hiddenColumns} selectable={Boolean(p.grid.onToggleRowSelect)} />
    {#if !p.grid.running && p.grid.result}
      {#if editCell && activeEditFK && p.connId && !editCell.isNull}
        <div class="fk-ac-wrap">
          <DbFkAutocomplete
            connId={p.connId}
            database={p.database}
            fk={activeEditFK}
            search={editCell.val}
            onSelect={(val) => {
              if (editCell) editCell.val = val;
            }}
            onJumpFK={p.grid.onJumpFK}
          />
        </div>
      {/if}
      <DbCellOverlays
        {...p.overlay}
        activeTable={p.grid.activeTable}
        stagedCount={p.grid.stagedEdits?.length ?? 0}
        bind:editCell
      />
    {/if}
  </div>
  <DbSelectionStatsStrip {columns} {rows} {selectedIndices} />
</div>

<style>
  .data-pane,
  .data-body {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow: hidden;
  }
  .data-pane {
    height: 100%;
  }
  .data-body {
    flex: 1;
  }
  .fk-ac-wrap {
    padding: 6px 14px 0;
    background: var(--bg);
    border-top: 1px solid var(--border);
    flex: none;
  }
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
