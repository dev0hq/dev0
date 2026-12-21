<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import type { ForeignKeyEdge, QueryResult } from '../../lib/types';
  import type { QueryResultSet } from '../../modules/database/api';
  import type { CellPreview } from './dbHelpers';

  interface Props {
    hasActive: boolean;
    running: boolean;
    result: QueryResult | null;
    resultSets: QueryResultSet[];
    activeResultSet: QueryResultSet | null;
    activeResultSetIdx: number;
    previewRows: CellPreview[][];
    activeTable: string;
    pkCol: string;
    pkIdx: number;
    canEditRows: boolean;
    fkByColumn: Map<string, ForeignKeyEdge>;
    onResultSetChange: (idx: number) => void;
    onNewConnection: () => void;
    onInspectCell: (col: string, cell: unknown) => void;
    onEditCell: (pkVal: unknown, col: string, cell: unknown) => void;
    onJumpFK: (fk: ForeignKeyEdge, cellVal: unknown) => void;
    onCopyRowJSON: (row: unknown[]) => void;
    onDeleteRow: (pkVal: unknown) => void;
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
    pkCol,
    pkIdx,
    canEditRows,
    fkByColumn,
    onResultSetChange,
    onNewConnection,
    onInspectCell,
    onEditCell,
    onJumpFK,
    onCopyRowJSON,
    onDeleteRow,
  }: Props = $props();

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
            {#each activeResultSet.columns as col, cIdx (cIdx)}<th class="mono">{col}</th>{/each}
            <th class="col-actions-head" aria-label="Row actions"></th>
          </tr>
        </thead>
        <tbody>
          {#each activeResultSet.rows as row, rIdx (rIdx)}
            {@const previewRow = previewRows[rIdx]}
            <tr>
              {#each row as cell, cIdx (cIdx)}
                {@const colName = activeResultSet.columns[cIdx]}
                {@const preview = previewRow[cIdx]}
                {@const cellEditable = canEditRows && colName !== pkCol}
                <td
                  class="mono cell-td"
                  class:editable={cellEditable}
                  title={preview.isNull
                    ? 'SQL NULL'
                    : preview.isTrunc
                      ? `${cellEditable ? 'Double-click to edit · ' : ''}Click to inspect (${preview.length} chars)`
                      : cellEditable
                        ? 'Click to inspect · Double-click to edit'
                        : 'Click to inspect'}
                  onclick={() => onInspectCell(colName, cell)}
                  ondblclick={() => {
                    if (cellEditable) onEditCell(row[pkIdx], colName, cell);
                  }}
                >
                  {#if preview.isNull}
                    <span class="null-badge">NULL</span>
                  {:else}
                    {@const fk = activeTable ? fkByColumn.get(colName.toLowerCase()) : undefined}
                    {preview.text}
                    {#if fk}
                      <button
                        class="fk-jump-btn"
                        type="button"
                        title="Jump to {fk.toTable}.{fk.toColumn} = {preview.text}"
                        aria-label="Follow foreign key to {fk.toTable}.{fk.toColumn}"
                        onclick={(e) => {
                          e.stopPropagation();
                          onJumpFK(fk, cell);
                        }}
                      >
                        <Icon name="arrow-right" size={11} />
                      </button>
                    {/if}
                  {/if}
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
                  {#if canEditRows}
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="trash"
                      className="danger"
                      title="Delete row"
                      ariaLabel="Delete row"
                      onclick={() => onDeleteRow(row[pkIdx])}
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
  .data-grid tbody tr {
    content-visibility: auto;
    contain-intrinsic-size: 0 28px;
  }
  .data-grid tbody tr:hover {
    background: var(--row-hover);
  }
  .data-grid td {
    padding: 5px 12px;
  }
  .cell-td {
    cursor: pointer;
    max-width: 320px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .cell-td.editable:hover {
    background: var(--surface-2);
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
    text-align: right;
    white-space: nowrap;
  }
  .fk-jump-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-left: 6px;
    padding: 1px 3px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--accent);
    cursor: pointer;
    vertical-align: middle;
  }
  .fk-jump-btn:hover,
  .fk-jump-btn:focus-visible {
    background: var(--surface-hover);
  }
</style>
