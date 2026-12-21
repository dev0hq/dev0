<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import type { ForeignKeyEdge, QueryResult } from '../../lib/types';
  import type { QueryResultSet } from '../../modules/database/api';
  import { buildRowPKValues, serializeRowPK, type CellPreview, type StagedRowEdit } from './dbHelpers';

  interface Props {
    hasActive: boolean;
    running: boolean;
    result: QueryResult | null;
    resultSets: QueryResultSet[];
    activeResultSet: QueryResultSet | null;
    activeResultSetIdx: number;
    previewRows: CellPreview[][];
    activeTable: string;
    pkCols: string[];
    canEditRows: boolean;
    stagedEdits?: StagedRowEdit[];
    fkByColumn: Map<string, ForeignKeyEdge>;
    onResultSetChange: (idx: number) => void;
    onNewConnection: () => void;
    onInspectCell: (col: string, cell: unknown) => void;
    onEditCell: (pkValues: Record<string, unknown>, col: string, cell: unknown) => void;
    onJumpFK: (fk: ForeignKeyEdge, cellVal: unknown) => void;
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
    pkCols,
    canEditRows,
    stagedEdits = [],
    fkByColumn,
    onResultSetChange,
    onNewConnection,
    onInspectCell,
    onEditCell,
    onJumpFK,
    onCopyRowJSON,
    onDeleteRow,
  }: Props = $props();

  const pkColSet = $derived(new Set(pkCols.map((c) => c.toLowerCase())));

  const stagedUpdateMap = $derived.by(() => {
    const map = new Map<string, unknown>();
    for (const ed of stagedEdits) {
      if (ed.op === 'update' && ed.targetCol) {
        map.set(`${ed.rowKey}::${ed.targetCol}`, ed.newVal);
      }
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
    resultSets.map((set, idx) => ({
      id: String(idx),
      label: `Result ${idx + 1}`,
      count: set.rowCount,
    })),
  );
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
    <div class="grid-scroll">
      <table class="data-grid">
        <thead>
          <tr>
            {#each activeResultSet.columns as col, cIdx (cIdx)}
              <th class="mono">
                {col}
                {#if pkColSet.has(col.toLowerCase())}
                  <span class="pk-tag">PK</span>
                {/if}
              </th>
            {/each}
            <th class="col-actions-head" aria-label="Row actions"></th>
          </tr>
        </thead>
        <tbody>
          {#each activeResultSet.rows as row, rIdx (rIdx)}
            {@const previewRow = previewRows[rIdx]}
            {@const rowPK = canEditRows ? buildRowPKValues(pkCols, activeResultSet.columns, row) : null}
            {@const rowKey = rowPK ? serializeRowPK(rowPK) : ''}
            {@const isRowDeleted = Boolean(rowKey && stagedDeleteSet.has(rowKey))}
            <tr class:staged-delete={isRowDeleted}>
              {#each row as cell, cIdx (cIdx)}
                {@const colName = activeResultSet.columns[cIdx]}
                {@const preview = previewRow[cIdx]}
                {@const isPKCol = pkColSet.has(colName.toLowerCase())}
                {@const cellEditable = Boolean(canEditRows && rowPK && !isPKCol && !isRowDeleted)}
                {@const stagedKey = rowKey ? `${rowKey}::${colName}` : ''}
                {@const hasStagedVal = Boolean(stagedKey && stagedUpdateMap.has(stagedKey))}
                {@const effectiveCell = hasStagedVal ? stagedUpdateMap.get(stagedKey) : cell}
                {@const fk = activeTable ? fkByColumn.get(colName.toLowerCase()) : undefined}
                <td class="mono cell-td" class:editable={cellEditable} class:staged-cell={hasStagedVal}>
                  <div class="cell-inner">
                    <button
                      type="button"
                      class="cell-btn mono"
                      title={effectiveCell === null
                        ? 'SQL NULL'
                        : cellEditable
                          ? 'Inspect (Enter) / Edit (Double-click or F2)'
                          : 'Inspect cell (Enter)'}
                      aria-label={`${colName}: ${effectiveCell === null ? 'NULL' : String(effectiveCell)}`}
                      onclick={() => onInspectCell(colName, effectiveCell)}
                      ondblclick={() => {
                        if (cellEditable && rowPK) onEditCell(rowPK, colName, effectiveCell);
                      }}
                      onkeydown={(e) => {
                        if (e.key === 'F2' && cellEditable && rowPK) {
                          e.preventDefault();
                          onEditCell(rowPK, colName, effectiveCell);
                        }
                      }}
                    >
                      {#if effectiveCell === null}
                        <span class="null-badge">NULL</span>
                      {:else if hasStagedVal}
                        {String(effectiveCell)}
                      {:else}
                        {preview.text}
                      {/if}
                    </button>
                    {#if !preview.isNull && fk}
                      <button
                        class="fk-jump-btn"
                        type="button"
                        title="Jump to {fk.toTable}.{fk.toColumn} = {preview.text}"
                        aria-label="Follow foreign key to {fk.toTable}.{fk.toColumn}"
                        onclick={() => onJumpFK(fk, cell)}
                      >
                        <Icon name="arrow-right" size={11} />
                      </button>
                    {/if}
                  </div>
                </td>
              {/each}
              <td class="col-actions-cell">
                <div class="row-hover-actions">
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="copy"
                    title="Copy row as JSON"
                    ariaLabel="Copy row as JSON"
                    onclick={() => onCopyRowJSON(row)}
                  />
                  {#if canEditRows && rowPK}
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="trash"
                      className="danger"
                      title="Delete row"
                      ariaLabel="Delete row"
                      onclick={() => onDeleteRow(rowPK)}
                    />
                  {/if}
                </div>
              </td>
            </tr>
          {/each}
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
    padding: 7px 12px;
    white-space: nowrap;
  }
  .pk-tag {
    margin-left: 5px;
    font-size: 0.7143rem;
    color: var(--accent);
    font-weight: 600;
  }
  .data-grid tbody tr {
    content-visibility: auto;
    contain-intrinsic-size: 0 28px;
  }
  .data-grid tbody tr:hover {
    background: var(--row-hover);
  }
  .data-grid tbody tr.staged-delete {
    opacity: 0.55;
    text-decoration: line-through;
  }
  .data-grid td {
    padding: 0;
  }
  .cell-td {
    max-width: 320px;
    font-size: 0.8571rem;
  }
  .cell-td.editable:hover {
    background: var(--surface-2);
  }
  .cell-td.staged-cell {
    background: var(--accent-bg);
  }
  .cell-inner {
    display: flex;
    align-items: center;
    min-width: 0;
  }
  .cell-btn {
    flex: 1;
    min-width: 0;
    padding: 5px 12px;
    border: none;
    background: transparent;
    color: inherit;
    text-align: left;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    cursor: pointer;
    font-size: inherit;
  }
  .cell-btn:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .null-badge {
    font-style: italic;
    color: var(--muted);
    background: var(--surface-2);
    padding: 1px 5px;
    border-radius: var(--radius-xs);
    font-size: 0.7857rem;
  }
  .col-actions-head,
  .col-actions-cell {
    width: 62px;
    padding: 0 8px;
    text-align: right;
    white-space: nowrap;
  }
  .fk-jump-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-right: 6px;
    padding: 1px 3px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--accent);
    cursor: pointer;
    flex: none;
  }
  .fk-jump-btn:hover,
  .fk-jump-btn:focus-visible {
    background: var(--surface-hover);
  }
</style>
