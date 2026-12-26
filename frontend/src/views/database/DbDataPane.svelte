<script lang="ts">
  import type { ComponentProps } from 'svelte';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import type { UiMenuItem, UiSelectItem } from '../../components/ui';
  import { databaseApi } from '../../modules/database/api';
  import DbCellOverlays from './DbCellOverlays.svelte';
  import DbDataGrid from './DbDataGrid.svelte';
  import DbDataToolbar from './DbDataToolbar.svelte';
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
  <DbDataToolbar
    activeTable={p.grid.activeTable}
    {tableItems}
    isTableMode={p.grid.isTableMode}
    {filterBarOpen}
    {activeFilterCount}
    {columns}
    {hiddenColumns}
    {hiddenSet}
    {editable}
    canEditRows={p.grid.canEditRows}
    pkCount={p.grid.pkCols.length}
    selectedCount={selectedIndices.length}
    hasResult={Boolean(p.grid.result)}
    rowCount={rows.length}
    {copyAsItems}
    {exportItems}
    pageSize={p.pageSize ?? 50}
    {pageSizeItems}
    includeTotalCount={p.includeTotalCount}
    {showingDisplay}
    {gridOffset}
    hasMoreRows={p.hasMoreRows}
    running={p.grid.running}
    canBackFK={p.canBackFK}
    canForwardFK={p.canForwardFK}
    onSelectTable={p.onSelectTable}
    onBackFK={p.onBackFK}
    onForwardFK={p.onForwardFK}
    onToggleFilterBar={() => (filterBarOpen = !filterBarOpen)}
    onToggleColumn={toggleColumn}
    onShowAllColumns={() => (hiddenColumns = [])}
    onInsertRow={p.onInsertRow}
    onDuplicateRow={p.onDuplicateRow}
    onStageBulkDelete={p.onStageBulkDelete}
    onExportAs={p.onExportAs}
    onPageSizeChange={p.onPageSizeChange}
    onToggleTotalCount={p.onToggleTotalCount}
    onPageGrid={p.onPageGrid}
  />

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
</style>
