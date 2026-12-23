<script lang="ts">
  import { onDestroy } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiDialog, UiEmptyState } from '../../components/ui';
  import type { DBCatalogHit } from '../../lib/types';
  import { databaseApi } from '../../modules/database/api';

  interface Props {
    open: boolean;
    onClose: () => void;
    onJump: (hit: DBCatalogHit) => void;
  }

  const KIND_ORDER = ['connection', 'database', 'table'] as const;
  const KIND_LABELS: Record<string, string> = { connection: 'Connections', database: 'Databases', table: 'Tables' };

  let { open, onClose, onJump }: Props = $props();
  let query = $state('');
  let hits = $state.raw<DBCatalogHit[]>([]);
  let loading = $state(false);
  let activeIdx = $state(0);
  let errorMsg = $state('');
  let listEl: HTMLDivElement | undefined = $state();
  let debounceTimer: ReturnType<typeof setTimeout> | null = null;
  let searchSeq = 0;
  let prevOpen = false;

  const groupedHits = $derived.by(() => {
    const groups: { kind: string; label: string; items: { hit: DBCatalogHit; idx: number }[] }[] = [];
    let idx = 0;
    for (const kind of KIND_ORDER) {
      const items = hits.filter((h) => h.kind === kind).map((hit) => ({ hit, idx: idx++ }));
      if (items.length > 0) groups.push({ kind, label: KIND_LABELS[kind], items });
    }
    const other = hits
      .filter((h) => !KIND_ORDER.includes(h.kind as (typeof KIND_ORDER)[number]))
      .map((hit) => ({ hit, idx: idx++ }));
    if (other.length > 0) groups.push({ kind: 'other', label: 'Other', items: other });
    return groups;
  });
  const flatHits = $derived(groupedHits.flatMap((g) => g.items.map((i) => i.hit)));

  const clearDebounce = () => {
    if (debounceTimer) clearTimeout(debounceTimer);
    debounceTimer = null;
  };

  async function runSearch(q: string) {
    const seq = ++searchSeq;
    loading = true;
    errorMsg = '';
    try {
      const res = await databaseApi.searchDBCatalog(q.trim(), 30);
      if (seq === searchSeq) {
        hits = res;
        activeIdx = 0;
      }
    } catch (err) {
      if (seq === searchSeq) errorMsg = String(err);
    } finally {
      if (seq === searchSeq) loading = false;
    }
  }

  function scheduleSearch(q: string) {
    clearDebounce();
    debounceTimer = setTimeout(() => void runSearch(q), 150);
  }

  function handleKeydown(e: KeyboardEvent) {
    if (flatHits.length === 0) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      activeIdx = (activeIdx + (e.key === 'ArrowDown' ? 1 : flatHits.length - 1)) % flatHits.length;
      queueMicrotask(() =>
        listEl?.querySelector<HTMLElement>(`[data-qj-idx="${activeIdx}"]`)?.scrollIntoView({ block: 'nearest' }),
      );
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const chosen = flatHits[activeIdx];
      if (chosen) selectHit(chosen);
    }
  }

  const selectHit = (hit: DBCatalogHit) => {
    onClose();
    onJump(hit);
  };
  const iconFor = (kind: string) => (kind === 'connection' ? 'plug' : kind === 'database' ? 'database' : 'table');
  const subtitleFor = (hit: DBCatalogHit) =>
    hit.kind === 'connection'
      ? [hit.engine, hit.folder || '', hit.env || ''].filter(Boolean).join(' · ')
      : hit.kind === 'database'
        ? [hit.connLabel, hit.engine].filter(Boolean).join(' · ')
        : [hit.connLabel, hit.database || ''].filter(Boolean).join(' / ');

  $effect(() => {
    if (open && !prevOpen) {
      query = '';
      hits = [];
      activeIdx = 0;
      errorMsg = '';
      void runSearch('');
    } else if (!open && prevOpen) {
      clearDebounce();
      searchSeq++;
    }
    prevOpen = open;
  });
  onDestroy(clearDebounce);
</script>

<UiDialog
  {open}
  {onClose}
  title="Quick jump"
  description="Search connections, databases, and tables (Ctrl+P)"
  width="540px"
  initialFocus="#db-quick-jump-input"
>
  <div class="qj-shell">
    <div class="qj-input-row">
      <span class="muted qj-ico"><Icon name="search" size={14} /></span>
      <input
        id="db-quick-jump-input"
        class="qj-input mono"
        type="search"
        role="combobox"
        aria-expanded="true"
        aria-controls="db-quick-jump-list"
        aria-label="Search database catalog"
        placeholder="Type a connection, database, or table name…"
        bind:value={query}
        oninput={() => scheduleSearch(query)}
        onkeydown={handleKeydown}
      />
      {#if loading}<span class="muted qj-meta">Searching…</span>{/if}
    </div>
    {#if errorMsg}<div class="field-error" role="alert">{errorMsg}</div>{/if}
    <div id="db-quick-jump-list" class="qj-list" role="listbox" bind:this={listEl}>
      {#if !loading && flatHits.length === 0}
        <UiEmptyState
          icon="search"
          title="No matches"
          description={query.trim()
            ? `Nothing found for "${query.trim()}".`
            : 'Add a database connection to jump across catalogs.'}
        />
      {:else}
        {#each groupedHits as group (group.kind)}
          <div class="wb-group-label">{group.label}</div>
          {#each group.items as item (`${item.hit.kind}:${item.hit.connId}:${item.hit.database ?? ''}:${item.hit.name}`)}
            <button
              type="button"
              role="option"
              aria-selected={item.idx === activeIdx}
              data-qj-idx={item.idx}
              class="list-row qj-item"
              class:sel-row={item.idx === activeIdx}
              onmouseenter={() => (activeIdx = item.idx)}
              onclick={() => selectHit(item.hit)}
            >
              <Icon name={iconFor(item.hit.kind)} size={14} />
              <span class="list-row-main">
                <span class="list-row-title mono">{item.hit.name}</span>
                <span class="list-row-sub">{subtitleFor(item.hit)}</span>
              </span>
              <span class="qj-meta muted">{item.hit.kind}</span>
            </button>
          {/each}
        {/each}
      {/if}
    </div>
    <div class="qj-footer qj-meta muted"><span>↑/↓ navigate</span><span>Enter jump</span><span>Esc close</span></div>
  </div>
</UiDialog>

<style>
  .qj-shell {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .qj-input-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 10px;
    height: var(--input-h);
    background: var(--bg-deep);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-sm);
  }
  .qj-input-row:focus-within {
    border-color: var(--accent);
    box-shadow: var(--focus-ring);
  }
  .qj-input {
    flex: 1;
    min-width: 0;
    background: transparent;
    border: none;
    outline: none;
    color: var(--text);
  }
  .qj-meta {
    font-size: 0.7857rem;
    flex: none;
  }
  .qj-ico {
    display: inline-flex;
    flex: none;
  }
  .qj-list {
    max-height: 320px;
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
  }
  .qj-item {
    width: 100%;
    text-align: left;
    cursor: pointer;
  }
  .qj-footer {
    display: flex;
    gap: 14px;
    padding-top: 2px;
  }
</style>
