<script lang="ts">
  import { onDestroy } from 'svelte';
  import { UiButton, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import type { ForeignKeyEdge, QueryResult } from '../../lib/types';
  import type { QueryResultSet, TableFilterInput } from '../../modules/database/api';
  import DbDataGridRow from './DbDataGridRow.svelte';
  import DbFilterBar from './DbFilterBar.svelte';
  import type { CellPreview, StagedRowEdit } from './dbHelpers';

  const ROW_HEIGHT = 30;
  const OVERSCAN = 6;
  const MAX_MOUNTED_ROWS = 76;

  interface Props {
    hasActive: boolean;
    running: boolean;
    result: QueryResult | null;
    resultSets: QueryResultSet[];
    activeResultSet: QueryResultSet | null;
    activeResultSetIdx: number;
    previewRows: CellPreview[][];
    activeTable: string;
    isTableMode?: boolean;
    sortCol?: string;
    sortDir?: 'ASC' | 'DESC' | '';
    filters?: TableFilterInput[];
    filterBarOpen?: boolean;
    pkCols: string[];
    canEditRows: boolean;
    stagedEdits?: StagedRowEdit[];
    fkByColumn: Map<string, ForeignKeyEdge>;
    onResultSetChange: (idx: number) => void;
    onToggleSort?: (col: string) => void;
    onApplyFilters?: (next: TableFilterInput[]) => void;
    onNewConnection: () => void;
    onInspectCell: (col: string, cell: unknown) => void;
    onEditCell: (pkValues: Record<string, unknown>, col: string, cell: unknown) => void;
    onJumpFK: (fk: ForeignKeyEdge, cellVal: unknown) => void;
    onCopyCell?: (cell: unknown) => void;
    onCopyRowJSON: (row: unknown[]) => void;
    onDeleteRow: (pkValues: Record<string, unknown>) => void;
  }

  let {
    hasActive,
    running,
    result,
    resultSets,
    activeResultSet,
    activeResultSetIdx,
    previewRows,
    activeTable,
    isTableMode = false,
    sortCol = '',
    sortDir = '',
    filters = [],
    filterBarOpen = false,
    pkCols,
    canEditRows,
    stagedEdits = [],
    fkByColumn,
    onResultSetChange,
    onToggleSort,
    onApplyFilters,
    onNewConnection,
    onInspectCell,
    onEditCell,
    onJumpFK,
    onCopyCell,
    onCopyRowJSON,
    onDeleteRow,
  }: Props = $props();

  let scrollEl: HTMLDivElement | undefined = $state();
  let scrollTop = $state(0);
  let viewportHeight = $state(420);
  let resizeObs: ResizeObserver | null = null;

  $effect(() => {
    const el = scrollEl;
    resizeObs?.disconnect();
    resizeObs = null;
    if (!el) return;
    viewportHeight = el.clientHeight || 420;
    if (typeof ResizeObserver !== 'undefined') {
      resizeObs = new ResizeObserver((entries) => {
        const h = entries[0]?.contentRect.height;
        if (h && h > 0) viewportHeight = h;
      });
      resizeObs.observe(el);
    }
  });

  onDestroy(() => {
    resizeObs?.disconnect();
    resizeObs = null;
  });

  $effect(() => {
    void activeResultSet;
    scrollTop = 0;
    if (scrollEl) scrollEl.scrollTop = 0;
  });

  const totalRows = $derived(activeResultSet?.rows.length ?? 0);
  const visibleRange = $derived.by(() => {
    if (totalRows === 0) return { start: 0, end: 0, topPad: 0, bottomPad: 0 };
    const visibleCount = Math.ceil(viewportHeight / ROW_HEIGHT) + OVERSCAN * 2;
    const count = Math.min(MAX_MOUNTED_ROWS, Math.max(20, visibleCount));
    const start = Math.max(0, Math.min(totalRows - 1, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN));
    const end = Math.min(totalRows, start + count);
    return {
      start,
      end,
      topPad: start * ROW_HEIGHT,
      bottomPad: Math.max(0, (totalRows - end) * ROW_HEIGHT),
    };
  });

  const visibleSlice = $derived.by(() => {
    if (!activeResultSet) return [];
    const { start, end } = visibleRange;
    const out: { rIdx: number; row: unknown[] }[] = [];
    for (let i = start; i < end; i++) out.push({ rIdx: i, row: activeResultSet.rows[i] });
    return out;
  });

  const pkColSet = $derived(new Set(pkCols.map((c) => c.toLowerCase())));
  const stagedUpdateMap = $derived.by(() => {
    const map = new Map<string, unknown>();
    for (const ed of stagedEdits) {
      if (ed.op === 'update' && ed.targetCol) map.set(`${ed.rowKey}::${ed.targetCol}`, ed.newVal);
    }
    return map;
  });
  const stagedDeleteSet = $derived.by(() => {
    const set = new Set<string>();
    for (const ed of stagedEdits) {
      if (ed.op === 'delete') set.add(ed.rowKey);
    }
    return set;
  });
  const resultSetTabs = $derived<UiTabItem[]>(
    resultSets.map((set, idx) => ({ id: String(idx), label: `Result ${idx + 1}`, count: set.rowCount })),
  );

  function focusGridCell(rowIdx: number, colIdx: number) {
    if (!scrollEl || !activeResultSet) return;
    const maxR = activeResultSet.rows.length - 1;
    const maxC = activeResultSet.columns.length - 1;
    if (maxR < 0 || maxC < 0) return;
    const nextR = Math.max(0, Math.min(maxR, rowIdx));
    const nextC = Math.max(0, Math.min(maxC, colIdx));
    if (nextR < visibleRange.start || nextR >= visibleRange.end) {
      scrollEl.scrollTop = Math.max(0, nextR * ROW_HEIGHT - viewportHeight / 2);
      scrollTop = scrollEl.scrollTop;
    }
    queueMicrotask(() => {
      scrollEl?.querySelector<HTMLButtonElement>(`button[data-rc="${nextR}:${nextC}"]`)?.focus();
    });
  }

  function handleCellKeydown(
    e: KeyboardEvent,
    rIdx: number,
    cIdx: number,
    cellEditable: boolean,
    rowPK: Record<string, unknown> | null,
    colName: string,
    effectiveCell: unknown,
    row: unknown[],
  ) {
    if (e.key === 'F2' && cellEditable && rowPK) {
      e.preventDefault();
      onEditCell(rowPK, colName, effectiveCell);
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      focusGridCell(rIdx + 1, cIdx);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      focusGridCell(rIdx - 1, cIdx);
    } else if (e.key === 'ArrowRight') {
      e.preventDefault();
      focusGridCell(rIdx, cIdx + 1);
    } else if (e.key === 'ArrowLeft') {
      e.preventDefault();
      focusGridCell(rIdx, cIdx - 1);
    } else if ((e.ctrlKey || e.metaKey) && e.shiftKey && (e.key === 'C' || e.key === 'c')) {
      e.preventDefault();
      onCopyRowJSON(row);
    } else if ((e.ctrlKey || e.metaKey) && !e.shiftKey && (e.key === 'c' || e.key === 'C')) {
      e.preventDefault();
      onCopyCell?.(effectiveCell);
    }
  }
</script>

{#if running}
  <div class="grid-skel-wrap">
    <div class="skel row-skel"></div>
    <div class="skel row-skel"></div>
    <div class="skel row-skel"></div>
  </div>
{:else if !result}
  <UiEmptyState
    centered
    icon="table"
    title={hasActive ? 'No query result' : 'No connection selected'}
    description={hasActive
      ? 'Select a table from the sidebar or run a query above.'
      : 'Add a connection to browse tables and run SQL.'}
  >
    {#snippet action()}
      {#if !hasActive}
        <UiButton variant="primary" size="sm" icon="plus" onclick={onNewConnection}>New connection</UiButton>
      {/if}
    {/snippet}
  </UiEmptyState>
{:else}
  {#if isTableMode && (filterBarOpen || filters.length > 0) && activeResultSet && onApplyFilters}
    <DbFilterBar columns={activeResultSet.columns} {filters} onApply={onApplyFilters} />
  {/if}
  {#if resultSets.length > 1}
    <div class="result-sets-bar">
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Query result sets"
        items={resultSetTabs}
        value={String(activeResultSetIdx)}
        onValueChange={(v) => onResultSetChange(Number(v) || 0)}
      />
      <span class="mono muted pane-metrics">{resultSets.length} result sets</span>
    </div>
  {/if}
  {#if activeResultSet?.warning || (resultSets.length === 1 && result.warning)}
    <div class="inline-banner warn">
      <span>{activeResultSet?.warning || result.warning}</span>
    </div>
  {/if}
  {#if activeResultSet}
    {@const colSpanAll = activeResultSet.columns.length + 1}
    <div
      class="grid-scroll"
      bind:this={scrollEl}
      onscroll={(e) => {
        scrollTop = (e.currentTarget as HTMLDivElement).scrollTop;
      }}
    >
      <table class="data-grid">
        <thead>
          <tr>
            {#each activeResultSet.columns as col, cIdx (cIdx)}
              {@const isSorted = isTableMode && sortCol === col && Boolean(sortDir)}
              <th class="mono" aria-sort={isSorted ? (sortDir === 'ASC' ? 'ascending' : 'descending') : 'none'}>
                {#if isTableMode && onToggleSort}
                  <button type="button" class="sort-head-btn mono" onclick={() => onToggleSort(col)}>
                    <span>{col}</span>
                    {#if pkColSet.has(col.toLowerCase())}
                      <span class="pk-tag">PK</span>
                    {/if}
                    {#if isSorted}
                      <span class="sort-ind">{sortDir === 'ASC' ? '▲' : '▼'}</span>
                    {/if}
                  </button>
                {:else}
                  {col}
                  {#if pkColSet.has(col.toLowerCase())}
                    <span class="pk-tag">PK</span>
                  {/if}
                {/if}
              </th>
            {/each}
            <th class="col-actions-head" aria-label="Row actions"></th>
          </tr>
        </thead>
        <tbody>
          {#if visibleRange.topPad > 0}
            <tr class="v-spacer" aria-hidden="true">
              <td colspan={colSpanAll} style={`height: ${visibleRange.topPad}px`}></td>
            </tr>
          {/if}
          {#each visibleSlice as item (item.rIdx)}
            <DbDataGridRow
              rIdx={item.rIdx}
              row={item.row}
              columns={activeResultSet.columns}
              previewRow={previewRows[item.rIdx]}
              {activeTable}
              {pkCols}
              {pkColSet}
              {canEditRows}
              {stagedUpdateMap}
              {stagedDeleteSet}
              {fkByColumn}
              {onInspectCell}
              {onEditCell}
              {onJumpFK}
              {onCopyRowJSON}
              {onDeleteRow}
              onCellKeydown={handleCellKeydown}
            />
          {/each}
          {#if visibleRange.bottomPad > 0}
            <tr class="v-spacer" aria-hidden="true">
              <td colspan={colSpanAll} style={`height: ${visibleRange.bottomPad}px`}></td>
            </tr>
          {/if}
        </tbody>
      </table>
    </div>
  {/if}
{/if}

<style>
  .pane-metrics {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .result-sets-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .grid-skel-wrap {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .row-skel {
    height: 24px;
    width: 100%;
  }
  .grid-scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .grid-scroll thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg-ctx);
    padding: 6px 12px;
    white-space: nowrap;
  }
  .sort-head-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    border: none;
    background: transparent;
    color: inherit;
    font: inherit;
    font-weight: 600;
    padding: 0;
    cursor: pointer;
  }
  .sort-head-btn:hover,
  .sort-head-btn:focus-visible {
    color: var(--text);
  }
  .sort-head-btn:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
    border-radius: var(--radius-xs);
  }
  .sort-ind {
    font-size: 0.7143rem;
    color: var(--accent);
  }
  .pk-tag {
    margin-left: 4px;
    font-size: 0.7143rem;
    color: var(--accent);
    font-weight: 600;
  }
  .v-spacer td {
    padding: 0;
    border: none;
  }
  .col-actions-head {
    width: 62px;
    padding: 0 8px;
    text-align: right;
    white-space: nowrap;
  }
</style>
