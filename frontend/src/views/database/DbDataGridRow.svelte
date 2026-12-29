<script lang="ts" module>
  import type { ForeignKeyEdge } from '../../lib/types';

  export interface RowSharedContext {
    columns: string[];
    visibleColIndices: number[];
    colWidths: Record<string, number>;
    activeTable: string;
    pkCols: string[];
    pkColSet: Set<string>;
    canEditRows: boolean;
    selectable: boolean;
    stagedUpdateMap: Map<string, unknown>;
    stagedDeleteSet: Set<string>;
    fkByColumn: Map<string, ForeignKeyEdge>;
    onToggleSelect?: (rIdx: number) => void;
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
</script>

<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton } from '../../components/ui';
  import { buildRowPKValues, serializeRowPK, type CellPreview } from './dbHelpers';

  interface Props {
    rIdx: number;
    row: unknown[];
    previewRow: CellPreview[] | undefined;
    selected?: boolean;
    ctx: RowSharedContext;
  }

  let { rIdx, row, previewRow, selected = false, ctx }: Props = $props();

  const rowPK = $derived(ctx.canEditRows ? buildRowPKValues(ctx.pkCols, ctx.columns, row) : null);
  const rowKey = $derived(rowPK ? serializeRowPK(rowPK) : '');
  const isRowDeleted = $derived(Boolean(rowKey && ctx.stagedDeleteSet.has(rowKey)));
</script>

<tr class={['v-row', { 'staged-delete': Boolean(isRowDeleted), 'selected-row': Boolean(selected) }]}>
  {#if ctx.selectable}
    <td class="col-sel-cell">
      <input
        type="checkbox"
        class="row-chk"
        checked={selected}
        aria-label={`Select row ${rIdx + 1}`}
        onchange={() => ctx.onToggleSelect?.(rIdx)}
      />
    </td>
  {/if}
  {#each ctx.visibleColIndices as cIdx (cIdx)}
    {const colName = $derived(ctx.columns[cIdx])}
    {const cell = $derived(row[cIdx])}
    {const preview = $derived(previewRow?.[cIdx])}
    {const isPKCol = $derived(ctx.pkColSet.has(colName.toLowerCase()))}
    {const cellEditable = $derived(Boolean(ctx.canEditRows && rowPK && !isPKCol && !isRowDeleted))}
    {const stagedKey = $derived(rowKey ? `${rowKey}::${colName}` : '')}
    {const hasStagedVal = $derived(Boolean(stagedKey && ctx.stagedUpdateMap.has(stagedKey)))}
    {const effectiveCell = $derived(hasStagedVal ? ctx.stagedUpdateMap.get(stagedKey) : cell)}
    {const fk = $derived(ctx.activeTable ? ctx.fkByColumn.get(colName.toLowerCase()) : undefined)}
    {const customW = $derived(ctx.colWidths[colName])}
    <td
      class={['mono cell-td', { editable: Boolean(cellEditable), 'staged-cell': Boolean(hasStagedVal) }]}
      style={customW ? `width: ${customW}px; min-width: ${customW}px; max-width: ${customW}px;` : undefined}
    >
      <div class="cell-inner">
        <button
          type="button"
          class="cell-btn mono"
          data-rc={`${rIdx}:${cIdx}`}
          title={effectiveCell === null
            ? 'SQL NULL'
            : fk
              ? 'Inspect (Enter) / Ctrl+Click to jump FK / Double-click to edit'
              : cellEditable
                ? 'Inspect (Enter) / Edit (Double-click or F2) / Copy (Ctrl+C)'
                : 'Inspect (Enter) / Copy (Ctrl+C)'}
          aria-label={`${colName}: ${effectiveCell === null ? 'NULL' : String(effectiveCell)}`}
          onclick={(e) => {
            if ((e.ctrlKey || e.metaKey) && fk && preview && !preview.isNull) {
              e.preventDefault();
              ctx.onJumpFK(fk, effectiveCell);
              return;
            }
            ctx.onInspectCell(colName, effectiveCell);
          }}
          ondblclick={() => {
            if (cellEditable && rowPK) ctx.onEditCell(rowPK, colName, effectiveCell);
          }}
          onkeydown={(e) => ctx.onCellKeydown(e, rIdx, cIdx, cellEditable, rowPK, colName, effectiveCell, row)}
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
            onclick={() => ctx.onJumpFK(fk, cell)}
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
        onclick={() => ctx.onCopyRowJSON(row)}
      />
      {#if ctx.canEditRows && rowPK}
        <UiButton
          variant="icon"
          size="sm"
          icon="trash"
          className="danger"
          title="Delete row"
          ariaLabel="Delete row"
          onclick={() => ctx.onDeleteRow(rowPK)}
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
  .v-row.selected-row {
    background: var(--accent-bg);
  }
  .v-row.staged-delete {
    opacity: 0.55;
    text-decoration: line-through;
  }
  td {
    padding: 0;
  }
  .col-sel-cell {
    width: 32px;
    min-width: 32px;
    text-align: center;
    padding: 0 4px;
  }
  .row-chk {
    margin: 0;
    cursor: pointer;
    vertical-align: middle;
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
