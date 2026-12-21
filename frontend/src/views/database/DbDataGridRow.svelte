<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton } from '../../components/ui';
  import type { ForeignKeyEdge } from '../../lib/types';
  import { buildRowPKValues, serializeRowPK, type CellPreview } from './dbHelpers';

  interface Props {
    rIdx: number;
    row: unknown[];
    columns: string[];
    previewRow: CellPreview[] | undefined;
    activeTable: string;
    pkCols: string[];
    pkColSet: Set<string>;
    canEditRows: boolean;
    stagedUpdateMap: Map<string, unknown>;
    stagedDeleteSet: Set<string>;
    fkByColumn: Map<string, ForeignKeyEdge>;
    onInspectCell: (col: string, cell: unknown) => void;
    onEditCell: (pkValues: Record<string, unknown>, col: string, cell: unknown) => void;
    onJumpFK: (fk: ForeignKeyEdge, cellVal: unknown) => void;
    onCopyRowJSON: (row: unknown[]) => void;
    onDeleteRow: (pkValues: Record<string, unknown>) => void;
    onCellKeydown: (
      e: KeyboardEvent,
      rIdx: number,
      cIdx: number,
      cellEditable: boolean,
      rowPK: Record<string, unknown> | null,
      colName: string,
      effectiveCell: unknown,
      row: unknown[],
    ) => void;
  }

  let {
    rIdx,
    row,
    columns,
    previewRow,
    activeTable,
    pkCols,
    pkColSet,
    canEditRows,
    stagedUpdateMap,
    stagedDeleteSet,
    fkByColumn,
    onInspectCell,
    onEditCell,
    onJumpFK,
    onCopyRowJSON,
    onDeleteRow,
    onCellKeydown,
  }: Props = $props();

  const rowPK = $derived(canEditRows ? buildRowPKValues(pkCols, columns, row) : null);
  const rowKey = $derived(rowPK ? serializeRowPK(rowPK) : '');
  const isRowDeleted = $derived(Boolean(rowKey && stagedDeleteSet.has(rowKey)));
</script>

<tr class="v-row" class:staged-delete={isRowDeleted}>
  {#each row as cell, cIdx (cIdx)}
    {@const colName = columns[cIdx]}
    {@const preview = previewRow?.[cIdx]}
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
          data-rc={`${rIdx}:${cIdx}`}
          title={effectiveCell === null
            ? 'SQL NULL'
            : cellEditable
              ? 'Inspect (Enter) / Edit (Double-click or F2) / Copy (Ctrl+C)'
              : 'Inspect (Enter) / Copy (Ctrl+C)'}
          aria-label={`${colName}: ${effectiveCell === null ? 'NULL' : String(effectiveCell)}`}
          onclick={() => onInspectCell(colName, effectiveCell)}
          ondblclick={() => {
            if (cellEditable && rowPK) onEditCell(rowPK, colName, effectiveCell);
          }}
          onkeydown={(e) => onCellKeydown(e, rIdx, cIdx, cellEditable, rowPK, colName, effectiveCell, row)}
        >
          {#if effectiveCell === null}
            <span class="null-badge">NULL</span>
          {:else if hasStagedVal}
            {String(effectiveCell)}
          {:else}
            {preview?.text ?? String(effectiveCell)}
          {/if}
        </button>
        {#if preview && !preview.isNull && fk}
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
        title="Copy row as JSON (Ctrl+Shift+C)"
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

<style>
  .v-row {
    height: 30px;
  }
  .v-row:hover {
    background: var(--row-hover);
  }
  .v-row.staged-delete {
    opacity: 0.55;
    text-decoration: line-through;
  }
  td {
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
    height: 30px;
    padding: 0 12px;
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
