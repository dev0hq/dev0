<script lang="ts">
  import { onDestroy } from 'svelte';
  import { UiButton, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import type { ForeignKeyEdge, QueryResult, TableSortSpec } from '../../lib/types';
  import type { QueryResultSet, TableFilterInput } from '../../modules/database/api';
  import DbDataGridRow, { type RowSharedContext } from './DbDataGridRow.svelte';
  import DbFilterBar from './DbFilterBar.svelte';
  import {
    buildStagedEditMaps,
    computeAutoFitColWidth,
    computeVirtualRange,
    getColumnSortMeta,
    resolveGridArrowTarget,
    type CellPreview,
    type StagedRowEdit,
  } from './dbHelpers';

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
    sorts?: TableSortSpec[];
    filters?: TableFilterInput[];
    rawWhere?: string;
    filterBarOpen?: boolean;
    hiddenColumns?: string[];
    pkCols: string[];
    canEditRows: boolean;
    selectable?: boolean;
    selectedRowIndices?: number[];
    stagedEdits?: StagedRowEdit[];
    fkByColumn: Map<string, ForeignKeyEdge>;
    onResultSetChange: (idx: number) => void;
    onToggleSort?: (col: string, additive?: boolean) => void;
    onApplyFilters?: (next: TableFilterInput[]) => void;
    onApplyRawWhere?: (clause: string) => void;
    onToggleRowSelect?: (rIdx: number) => void;
    onSelectAllVisible?: (indices: number[], select: boolean) => void;
    onNewConnection: () => void;
    onInspectCell: (col: string, cell: unknown) => void;
    onEditCell: (pkValues: Record<string, unknown>, col: string, cell: unknown) => void;
    onJumpFK: (fk: ForeignKeyEdge, cellVal: unknown) => void;
    onCopyCell?: (cell: unknown) => void;
    onCopyRowJSON: (row: unknown[]) => void;
    onDeleteRow: (pkValues: Record<string, unknown>) => void;
  }

  let props: Props = $props();

  let scrollEl: HTMLDivElement | undefined = $state();
  let scrollTop = $state(0);
  let viewportHeight = $state(420);
  let colWidths = $state<Record<string, number>>({});
  let resizeObs: ResizeObserver | null = null;
  let stopDrag: (() => void) | null = null;

  $effect(() => {
    const el = scrollEl;
    resizeObs?.disconnect();
    resizeObs = null;
    if (!el) return;
    viewportHeight = el.clientHeight || 420;
    if (typeof ResizeObserver !== 'undefined') {
      resizeObs = new ResizeObserver((es) => {
        if (es[0]?.contentRect.height) viewportHeight = es[0].contentRect.height;
      });
      resizeObs.observe(el);
    }
  });
  onDestroy(() => {
    resizeObs?.disconnect();
    stopDrag?.();
  });
  $effect(() => {
    void props.activeResultSet;
    scrollTop = 0;
    if (scrollEl) scrollEl.scrollTop = 0;
  });

  const totalRows = $derived(props.activeResultSet?.rows.length ?? 0);
  const visibleRange = $derived(
    computeVirtualRange(totalRows, viewportHeight, scrollTop, ROW_HEIGHT, OVERSCAN, MAX_MOUNTED_ROWS),
  );
  const visibleSlice = $derived(
    props.activeResultSet?.rows.slice(visibleRange.start, visibleRange.end).map((row, i) => ({
      rIdx: visibleRange.start + i,
      row,
    })) ?? [],
  );
  const hiddenSet = $derived(new Set(props.hiddenColumns ?? []));
  const visibleColIndices = $derived(
    props.activeResultSet?.columns.map((_, i) => i).filter((i) => !hiddenSet.has(props.activeResultSet!.columns[i])) ??
      [],
  );
  const pkColSet = $derived(new Set(props.pkCols.map((c) => c.toLowerCase())));
  const selectedSet = $derived(new Set(props.selectedRowIndices ?? []));
  const allVisibleSelected = $derived(visibleSlice.length > 0 && visibleSlice.every((it) => selectedSet.has(it.rIdx)));
  const stagedMaps = $derived(buildStagedEditMaps(props.stagedEdits ?? []));
  const resultSetTabs = $derived<UiTabItem[]>(
    props.resultSets.map((s, idx) => ({ id: String(idx), label: `Result ${idx + 1}`, count: s.rowCount })),
  );
  const rowCtx = $derived<RowSharedContext>({
    columns: props.activeResultSet?.columns ?? [],
    visibleColIndices,
    colWidths,
    activeTable: props.activeTable,
    pkCols: props.pkCols,
    pkColSet,
    canEditRows: props.canEditRows,
    selectable: Boolean(props.selectable),
    stagedUpdateMap: stagedMaps.updates,
    stagedDeleteSet: stagedMaps.deletes,
    fkByColumn: props.fkByColumn,
    onToggleSelect: props.onToggleRowSelect,
    onInspectCell: props.onInspectCell,
    onEditCell: props.onEditCell,
    onJumpFK: props.onJumpFK,
    onCopyRowJSON: props.onCopyRowJSON,
    onDeleteRow: props.onDeleteRow,
    onCellKeydown: handleCellKeydown,
  });

  function startColResize(e: PointerEvent, col: string) {
    e.preventDefault();
    e.stopPropagation();
    stopDrag?.();
    const startX = e.clientX;
    const startW =
      colWidths[col] ?? (e.currentTarget as HTMLElement).closest('th')?.getBoundingClientRect().width ?? 140;
    const onMove = (ev: PointerEvent) =>
      (colWidths = { ...colWidths, [col]: Math.round(Math.min(800, Math.max(64, startW + ev.clientX - startX))) });
    const cleanup = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', cleanup);
      stopDrag = null;
    };
    stopDrag = cleanup;
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', cleanup);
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
      return props.onEditCell(rowPK, colName, effectiveCell);
    }
    const nav = resolveGridArrowTarget(e.key, rIdx, cIdx, totalRows, visibleColIndices);
    if (nav) {
      e.preventDefault();
      if (scrollEl && (nav.r < visibleRange.start || nav.r >= visibleRange.end)) {
        scrollTop = scrollEl.scrollTop = Math.max(0, nav.r * ROW_HEIGHT - viewportHeight / 2);
      }
      queueMicrotask(() => scrollEl?.querySelector<HTMLButtonElement>(`button[data-rc="${nav.r}:${nav.c}"]`)?.focus());
    } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'c') {
      e.preventDefault();
      if (e.shiftKey) props.onCopyRowJSON(row);
      else props.onCopyCell?.(effectiveCell);
    }
  }
</script>

{#if props.running}
  <div class="grid-skel-wrap">
    {#each [0, 1, 2] as n (n)}<div class="skel row-skel"></div>{/each}
  </div>
{:else if !props.result}
  <UiEmptyState
    centered
    icon="table"
    title={props.hasActive ? 'No query result' : 'No connection selected'}
    description={props.hasActive
      ? 'Select a table or run a query above.'
      : 'Add a connection to browse tables and run SQL.'}
  >
    {#snippet action()}
      {#if !props.hasActive}
        <UiButton variant="primary" size="sm" icon="plus" onclick={props.onNewConnection}>New connection</UiButton>
      {/if}
    {/snippet}
  </UiEmptyState>
{:else}
  {#if props.isTableMode && (props.filterBarOpen || (props.filters?.length ?? 0) > 0 || (props.rawWhere?.trim().length ?? 0) > 0) && props.activeResultSet && (props.onApplyFilters || props.onApplyRawWhere)}
    <DbFilterBar
      columns={props.activeResultSet.columns}
      filters={props.filters ?? []}
      rawWhere={props.rawWhere ?? ''}
      onApply={props.onApplyFilters ?? (() => undefined)}
      onApplyRawWhere={props.onApplyRawWhere}
    />
  {/if}
  {#if props.resultSets.length > 1}
    <div class="result-sets-bar">
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Query result sets"
        items={resultSetTabs}
        value={String(props.activeResultSetIdx)}
        onValueChange={(v) => props.onResultSetChange(Number(v) || 0)}
      />
      <span class="mono muted pane-metrics">{props.resultSets.length} result sets</span>
    </div>
  {/if}
  {#if props.activeResultSet?.warning || (props.resultSets.length === 1 && props.result.warning)}
    <div class="inline-banner warn"><span>{props.activeResultSet?.warning || props.result.warning}</span></div>
  {/if}
  {#if props.activeResultSet}
    {@const activeSet = props.activeResultSet}
    {@const colSpanAll = visibleColIndices.length + 1 + (props.selectable ? 1 : 0)}
    <div
      class="grid-scroll"
      bind:this={scrollEl}
      onscroll={(e) => (scrollTop = (e.currentTarget as HTMLDivElement).scrollTop)}
    >
      <table class="data-grid">
        <thead>
          <tr>
            {#if props.selectable}
              <th class="col-sel-head">
                <input
                  type="checkbox"
                  class="row-chk"
                  checked={allVisibleSelected}
                  aria-label="Select all visible rows"
                  onchange={(e) =>
                    props.onSelectAllVisible?.(
                      visibleSlice.map((it) => it.rIdx),
                      (e.currentTarget as HTMLInputElement).checked,
                    )}
                />
              </th>
            {/if}
            {#each visibleColIndices as cIdx (cIdx)}
              {@const col = activeSet.columns[cIdx]}
              {@const sortMeta = props.isTableMode
                ? getColumnSortMeta(col, props.sorts ?? [], props.sortCol ?? '', props.sortDir ?? '')
                : { dir: '', rank: 0 }}
              {@const customW = colWidths[col]}
              <th
                class="mono"
                style={customW ? `width:${customW}px;min-width:${customW}px;max-width:${customW}px` : undefined}
                aria-sort={sortMeta.dir === 'ASC' ? 'ascending' : sortMeta.dir === 'DESC' ? 'descending' : 'none'}
              >
                {#if props.isTableMode && props.onToggleSort}
                  <button
                    type="button"
                    class="sort-head-btn mono"
                    title="Click to sort, Shift+Click to add secondary sort"
                    onclick={(e) => props.onToggleSort?.(col, e.shiftKey)}
                  >
                    <span>{col}</span>
                    {#if pkColSet.has(col.toLowerCase())}<span class="pk-tag">PK</span>{/if}
                    {#if sortMeta.dir}
                      <span class="sort-ind">
                        {sortMeta.rank > 0 ? `${sortMeta.rank} ` : ''}{sortMeta.dir === 'ASC' ? '▲' : '▼'}
                      </span>
                    {/if}
                  </button>
                {:else}
                  {col}{#if pkColSet.has(col.toLowerCase())}<span class="pk-tag">PK</span>{/if}
                {/if}
                <span
                  class="col-resize"
                  role="separator"
                  aria-orientation="vertical"
                  aria-label={`Resize ${col} column`}
                  title="Drag to resize, double-click to auto-fit"
                  onpointerdown={(e) => startColResize(e, col)}
                  ondblclick={() =>
                    (colWidths = {
                      ...colWidths,
                      [col]: computeAutoFitColWidth(col, cIdx, activeSet.rows),
                    })}
                ></span>
              </th>
            {/each}
            <th class="col-actions-head" aria-label="Row actions"></th>
          </tr>
        </thead>
        <tbody>
          {#if visibleRange.topPad > 0}
            <tr class="v-spacer" aria-hidden="true">
              <td colspan={colSpanAll} style={`height:${visibleRange.topPad}px`}></td>
            </tr>
          {/if}
          {#each visibleSlice as item (item.rIdx)}
            <DbDataGridRow
              rIdx={item.rIdx}
              row={item.row}
              previewRow={props.previewRows[item.rIdx]}
              selected={selectedSet.has(item.rIdx)}
              ctx={rowCtx}
            />
          {/each}
          {#if visibleRange.bottomPad > 0}
            <tr class="v-spacer" aria-hidden="true">
              <td colspan={colSpanAll} style={`height:${visibleRange.bottomPad}px`}></td>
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
    background: var(--bg);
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
    background: var(--bg);
    padding: 6px 12px;
    white-space: nowrap;
  }
  .col-sel-head {
    width: 32px;
    min-width: 32px;
    padding: 0 4px;
    text-align: center;
  }
  .row-chk {
    margin: 0;
    cursor: pointer;
    vertical-align: middle;
  }
  .col-resize {
    position: absolute;
    top: 0;
    right: 0;
    bottom: 0;
    width: 6px;
    cursor: col-resize;
    touch-action: none;
  }
  .col-resize:hover {
    background: var(--accent-border);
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
  .sort-ind,
  .pk-tag {
    color: var(--accent);
    font-size: 0.7143rem;
  }
  .pk-tag {
    margin-left: 4px;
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
