<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { DBObjectInfo } from '../../modules/database/api';
  import type { ObjectKindFilter } from './dbConnStore.svelte';
  import DbObjectsToolbar from './DbObjectsToolbar.svelte';

  type SortKey = 'name' | 'kind' | 'rowCountEst' | 'size' | 'engine' | 'collation' | 'updatedAt';
  type MaintOp = 'analyze' | 'optimize' | 'check' | 'truncate' | 'drop';

  interface Props {
    objects: DBObjectInfo[];
    kindFilter?: ObjectKindFilter;
    filterText?: string;
    selectedNames?: string[];
    schemas?: string[];
    selectedSchema?: string;
    loading?: boolean;
    hasActive?: boolean;
    activeDatabase?: string;
    isReadOnly?: boolean;
    onKindChange?: (kind: ObjectKindFilter) => void;
    onFilterChange?: (val: string) => void;
    onSelectedNamesChange?: (names: string[]) => void;
    onSelectSchema?: (schema: string) => void;
    onRefresh: () => void;
    onNewTable?: () => void;
    onExportSql?: () => void;
    onOpenTableData: (tableName: string) => void;
    onDesignTable?: (tableName: string) => void;
    onInspectObjectDDL: (obj: DBObjectInfo) => void;
    onMaintainTables?: (tables: string[], op: MaintOp) => void;
  }

  const SORT_COLS: { key: SortKey; label: string; num?: boolean }[] = [
    { key: 'name', label: 'Name' },
    { key: 'kind', label: 'Kind' },
    { key: 'rowCountEst', label: 'Rows', num: true },
    { key: 'size', label: 'Size', num: true },
    { key: 'engine', label: 'Engine' },
    { key: 'collation', label: 'Collation' },
    { key: 'updatedAt', label: 'Updated' },
  ];
  const MAINT_OPS: { op: MaintOp; label: string; rw?: boolean; danger?: boolean }[] = [
    { op: 'analyze', label: 'Analyze', rw: true },
    { op: 'optimize', label: 'Optimize', rw: true },
    { op: 'check', label: 'Check' },
    { op: 'truncate', label: 'Truncate', rw: true },
    { op: 'drop', label: 'Drop', rw: true, danger: true },
  ];
  const KIND_ICONS: Record<string, string> = {
    table: 'table',
    view: 'eye',
    trigger: 'zap',
    routine: 'code',
    event: 'clock',
  };

  let {
    objects,
    kindFilter = 'all',
    filterText = '',
    selectedNames = [],
    schemas = [],
    selectedSchema = '',
    loading = false,
    hasActive = false,
    activeDatabase = '',
    isReadOnly = false,
    onKindChange,
    onFilterChange,
    onSelectedNamesChange,
    onSelectSchema,
    onRefresh,
    onNewTable,
    onExportSql,
    onOpenTableData,
    onDesignTable,
    onInspectObjectDDL,
    onMaintainTables,
  }: Props = $props();

  let toolbarRef = $state<DbObjectsToolbar | undefined>();
  let sortKey = $state<SortKey>('name');
  let sortDir = $state<'asc' | 'desc'>('asc');
  let focusedIndex = $state(0);

  const counts = $derived.by<Record<ObjectKindFilter, number>>(() => {
    const c: Record<ObjectKindFilter, number> = {
      all: objects.length,
      table: 0,
      view: 0,
      trigger: 0,
      routine: 0,
      event: 0,
    };
    for (const o of objects) if (o.kind in c) c[o.kind as Exclude<ObjectKindFilter, 'all'>]++;
    return c;
  });

  const sortedRows = $derived.by(() => {
    const q = filterText.trim().toLowerCase();
    const list = objects.filter(
      (o) =>
        (kindFilter === 'all' || o.kind === kindFilter) &&
        (!q || `${o.name} ${o.comment ?? ''} ${o.engine ?? ''}`.toLowerCase().includes(q)),
    );
    const m = sortDir === 'asc' ? 1 : -1;
    return [...list].sort((a, b) => {
      if (sortKey === 'rowCountEst') return (a.rowCountEst - b.rowCountEst) * m;
      if (sortKey === 'size') return (a.dataBytes + a.indexBytes - (b.dataBytes + b.indexBytes)) * m;
      return String(a[sortKey] ?? '').localeCompare(String(b[sortKey] ?? '')) * m;
    });
  });

  const selectedSet = $derived(new Set(selectedNames));
  const allSel = $derived(sortedRows.length > 0 && sortedRows.every((o) => selectedSet.has(o.name)));

  function toggleSort(key: SortKey) {
    if (sortKey === key) sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    else {
      sortKey = key;
      sortDir = key === 'rowCountEst' || key === 'size' ? 'desc' : 'asc';
    }
  }

  function toggleOne(name: string) {
    if (!onSelectedNamesChange) return;
    const next = new Set(selectedNames);
    if (next.has(name)) next.delete(name);
    else next.add(name);
    onSelectedNamesChange([...next]);
  }

  function openObject(obj: DBObjectInfo) {
    if (obj.kind === 'table') onOpenTableData(obj.name);
    else onInspectObjectDDL(obj);
  }

  function handleKeydown(e: KeyboardEvent) {
    const el = e.target as HTMLElement | null;
    const tag = el?.tagName ?? '';
    const inField = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || Boolean(el?.isContentEditable);
    if (e.key === '/' && !inField) {
      e.preventDefault();
      toolbarRef?.focusFilter();
      return;
    }
    if (inField || sortedRows.length === 0) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      focusedIndex = Math.min(sortedRows.length - 1, focusedIndex + 1);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      focusedIndex = Math.max(0, focusedIndex - 1);
    } else if (e.key === 'Enter' && tag !== 'BUTTON' && sortedRows[focusedIndex]) {
      e.preventDefault();
      openObject(sortedRows[focusedIndex]);
    }
  }

  function fmtSize(b: number): string {
    if (!b || b <= 0) return '—';
    if (b >= 1048576) return `${(b / 1048576).toFixed(1)} MB`;
    return b >= 1024 ? `${(b / 1024).toFixed(1)} KB` : `${b} B`;
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="obj-pane" onkeydown={handleKeydown}>
  <DbObjectsToolbar
    bind:this={toolbarRef}
    {kindFilter}
    {filterText}
    {counts}
    {schemas}
    {selectedSchema}
    {loading}
    hasActiveDb={hasActive}
    {isReadOnly}
    onKindChange={(k) => onKindChange?.(k)}
    onFilterChange={(v) => onFilterChange?.(v)}
    {onSelectSchema}
    {onRefresh}
    {onNewTable}
    {onExportSql}
  />

  {#if selectedNames.length > 0 && onMaintainTables}
    <div class="bulk-bar" role="region" aria-label="Bulk table actions">
      <span class="mono bulk-count">{selectedNames.length} selected</span>
      {#each MAINT_OPS as item (item.op)}
        <UiButton
          variant={item.danger ? 'danger' : 'default'}
          size="sm"
          disabled={Boolean(item.rw && isReadOnly)}
          onclick={() => onMaintainTables(selectedNames, item.op)}
        >
          {item.label}
        </UiButton>
      {/each}
      <span class="flex-1"></span>
      <UiButton variant="ghost" size="sm" onclick={() => onSelectedNamesChange?.([])}>Clear</UiButton>
    </div>
  {/if}

  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div class="obj-scroll" tabindex="0" aria-label="Database objects list">
    {#if !hasActive}
      <UiEmptyState
        icon="database"
        title="No connection selected"
        description="Pick a connection from the sidebar."
        centered
      />
    {:else if loading && objects.length === 0}
      <div class="obj-skel-wrap">
        <div class="skel obj-skel"></div>
        <div class="skel obj-skel"></div>
      </div>
    {:else if sortedRows.length === 0}
      <UiEmptyState
        icon="table"
        title={objects.length === 0 ? 'No objects found' : 'No matching objects'}
        description={activeDatabase ? `Database: ${activeDatabase}` : 'Try changing the filter or refreshing.'}
        centered
      />
    {:else}
      <table class="obj-table">
        <thead>
          <tr>
            <th class="col-chk">
              <input
                type="checkbox"
                aria-label="Select all objects"
                checked={allSel}
                onchange={() => onSelectedNamesChange?.(allSel ? [] : sortedRows.map((o) => o.name))}
              />
            </th>
            {#each SORT_COLS as col (col.key)}
              <th class:col-num={col.num}>
                <button class="sort-btn" type="button" onclick={() => toggleSort(col.key)}>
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
          {#each sortedRows as obj, idx (`${obj.kind}:${obj.schema ?? ''}:${obj.name}`)}
            <tr
              class:sel-row={idx === focusedIndex}
              onclick={() => (focusedIndex = idx)}
              ondblclick={() => openObject(obj)}
            >
              <td class="col-chk">
                <input
                  type="checkbox"
                  aria-label={`Select ${obj.name}`}
                  checked={selectedSet.has(obj.name)}
                  onchange={() => toggleOne(obj.name)}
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
    {/if}
  </div>
</div>

<style>
  .obj-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    height: 100%;
    background: var(--bg);
  }
  .bulk-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 6px 12px;
    background: var(--surface-2);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .bulk-count {
    font-size: 0.8214rem;
    color: var(--text);
    font-weight: 600;
    margin-right: 4px;
  }
  .obj-scroll {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: auto;
  }
  .obj-scroll:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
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
  .obj-skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 12px;
  }
  .obj-skel {
    height: 28px;
    width: 100%;
  }
</style>
