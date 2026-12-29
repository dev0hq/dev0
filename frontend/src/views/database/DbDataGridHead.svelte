<script lang="ts">
  import type { TableSortSpec } from '../../lib/types';
  import { getColumnSortMeta } from './dbHelpers';

  interface Props {
    selectable: boolean;
    allVisibleSelected: boolean;
    visibleIndices: number[];
    columns: string[];
    visibleColIndices: number[];
    colWidths: Record<string, number>;
    isTableMode: boolean;
    sorts: TableSortSpec[];
    sortCol: string;
    sortDir: 'ASC' | 'DESC' | '';
    pkColSet: Set<string>;
    onSelectAllVisible?: (indices: number[], select: boolean) => void;
    onToggleSort?: (col: string, additive?: boolean) => void;
    onStartColResize: (e: PointerEvent, col: string) => void;
    onAutoFitCol: (col: string, cIdx: number) => void;
  }

  let {
    selectable,
    allVisibleSelected,
    visibleIndices,
    columns,
    visibleColIndices,
    colWidths,
    isTableMode,
    sorts,
    sortCol,
    sortDir,
    pkColSet,
    onSelectAllVisible,
    onToggleSort,
    onStartColResize,
    onAutoFitCol,
  }: Props = $props();
</script>

<thead>
  <tr>
    {#if selectable}
      <th class="col-sel-head">
        <input
          type="checkbox"
          class="row-chk"
          checked={allVisibleSelected}
          aria-label="Select all visible rows"
          onchange={(e) => onSelectAllVisible?.(visibleIndices, (e.currentTarget as HTMLInputElement).checked)}
        />
      </th>
    {/if}
    {#each visibleColIndices as cIdx (cIdx)}
      {const col = $derived(columns[cIdx])}
      {const sortMeta = $derived(isTableMode ? getColumnSortMeta(col, sorts, sortCol, sortDir) : { dir: '', rank: 0 })}
      {const customW = $derived(colWidths[col])}
      <th
        class="mono"
        style={customW ? `width:${customW}px;min-width:${customW}px;max-width:${customW}px` : undefined}
        aria-sort={sortMeta.dir === 'ASC' ? 'ascending' : sortMeta.dir === 'DESC' ? 'descending' : 'none'}
      >
        {#if isTableMode && onToggleSort}
          <button
            type="button"
            class="sort-head-btn mono"
            title="Click to sort, Shift+Click to add secondary sort"
            onclick={(e) => onToggleSort?.(col, e.shiftKey)}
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
          onpointerdown={(e) => onStartColResize(e, col)}
          ondblclick={() => onAutoFitCol(col, cIdx)}
        ></span>
      </th>
    {/each}
    <th class="col-actions-head" aria-label="Row actions"></th>
  </tr>
</thead>

<style>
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
  .col-actions-head {
    width: 62px;
    padding: 0 8px;
    text-align: right;
    white-space: nowrap;
  }
</style>
