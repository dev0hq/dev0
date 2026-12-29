<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton } from '../../components/ui';
  import type { DBObjectInfo } from '../../modules/database/api';

  export type ObjectSortKey = 'name' | 'kind' | 'rowCountEst' | 'size' | 'engine' | 'collation' | 'updatedAt';

  interface Props {
    rows: DBObjectInfo[];
    selectedSet: Set<string>;
    allSel: boolean;
    sortKey: ObjectSortKey;
    sortDir: 'asc' | 'desc';
    focusedIndex: number;
    onToggleSort: (key: ObjectSortKey) => void;
    onToggleAll: () => void;
    onToggleOne: (name: string) => void;
    onFocusRow: (idx: number) => void;
    onOpenObject: (obj: DBObjectInfo) => void;
    onOpenTableData: (tableName: string) => void;
    onDesignTable?: (tableName: string) => void;
    onInspectObjectDDL: (obj: DBObjectInfo) => void;
  }

  const SORT_COLS: { key: ObjectSortKey; label: string; num?: boolean }[] = [
    { key: 'name', label: 'Name' },
    { key: 'kind', label: 'Kind' },
    { key: 'rowCountEst', label: 'Rows', num: true },
    { key: 'size', label: 'Size', num: true },
    { key: 'engine', label: 'Engine' },
    { key: 'collation', label: 'Collation' },
    { key: 'updatedAt', label: 'Updated' },
  ];
  const KIND_ICONS: Record<string, string> = {
    table: 'table',
    view: 'eye',
    trigger: 'zap',
    routine: 'code',
    event: 'clock',
  };

  let {
    rows,
    selectedSet,
    allSel,
    sortKey,
    sortDir,
    focusedIndex,
    onToggleSort,
    onToggleAll,
    onToggleOne,
    onFocusRow,
    onOpenObject,
    onOpenTableData,
    onDesignTable,
    onInspectObjectDDL,
  }: Props = $props();

  function fmtSize(b: number): string {
    if (!b || b <= 0) return '—';
    if (b >= 1048576) return `${(b / 1048576).toFixed(1)} MB`;
    return b >= 1024 ? `${(b / 1024).toFixed(1)} KB` : `${b} B`;
  }
</script>

<table class="obj-table">
  <thead>
    <tr>
      <th class="col-chk">
        <input type="checkbox" aria-label="Select all objects" checked={allSel} onchange={onToggleAll} />
      </th>
      {#each SORT_COLS as col (col.key)}
        <th class={[col.num && 'col-num']}>
          <button class="sort-btn" type="button" onclick={() => onToggleSort(col.key)}>
            {col.label}
            {sortKey === col.key ? (sortDir === 'asc' ? '↑' : '↓') : ''}
          </button>
        </th>
      {/each}
      <th>Comment</th>
      <th class="col-act">Actions</th>
    </tr>
  </thead>
  <tbody>
    {#each rows as obj, idx (`${obj.kind}:${obj.schema ?? ''}:${obj.name}`)}
      <tr
        class={[idx === focusedIndex && 'sel-row']}
        onclick={() => onFocusRow(idx)}
        ondblclick={() => onOpenObject(obj)}
      >
        <td class="col-chk">
          <input
            type="checkbox"
            aria-label={`Select ${obj.name}`}
            checked={selectedSet.has(obj.name)}
            onchange={() => onToggleOne(obj.name)}
          />
        </td>
        <td class="mono obj-name" title={obj.name}>
          <div class="obj-name-inner">
            <Icon name={KIND_ICONS[obj.kind] ?? 'layers'} size={13} />
            <span>{obj.name}</span>
          </div>
        </td>
        <td><span class="badge off">{obj.kind}</span></td>
        <td class="mono col-num">{obj.kind === 'table' ? obj.rowCountEst.toLocaleString() : '—'}</td>
        <td class="mono col-num">{fmtSize(obj.dataBytes + obj.indexBytes)}</td>
        <td class="mono muted">{obj.engine || '—'}</td>
        <td class="mono muted">{obj.collation || '—'}</td>
        <td class="mono muted">{obj.updatedAt || '—'}</td>
        <td class="muted truncate obj-cmt" title={obj.comment || ''}>{obj.comment || '—'}</td>
        <td class="col-act">
          <div class="row-hover-actions row-gap-sm">
            {#if obj.kind === 'table'}
              <UiButton variant="ghost" size="sm" onclick={() => onOpenTableData(obj.name)}>Data</UiButton>
              {#if onDesignTable}
                <UiButton variant="ghost" size="sm" onclick={() => onDesignTable(obj.name)}>Design</UiButton>
              {/if}
            {/if}
            <UiButton variant="ghost" size="sm" onclick={() => onInspectObjectDDL(obj)}>DDL</UiButton>
          </div>
        </td>
      </tr>
    {/each}
  </tbody>
</table>

<style>
  .obj-table {
    font-size: 0.8571rem;
  }
  .obj-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    padding: 6px 10px;
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .obj-table td {
    padding: var(--row-pad-y) 10px;
    white-space: nowrap;
  }
  .obj-table tbody tr:hover {
    background: var(--row-hover);
  }
  .sort-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: inherit;
    font-weight: 600;
  }
  .sort-btn:hover {
    color: var(--text);
  }
  .col-chk {
    width: 32px;
    text-align: center;
  }
  .col-chk input[type='checkbox'] {
    vertical-align: middle;
    margin: 0;
  }
  .col-num {
    text-align: right;
  }
  .col-act {
    text-align: right;
    width: 1%;
  }
  .obj-name {
    color: var(--text);
    font-weight: 500;
  }
  .obj-name-inner {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .obj-cmt {
    max-width: 220px;
  }
</style>
