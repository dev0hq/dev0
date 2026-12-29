<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState } from '../../components/ui';
  import { databaseApi } from '../../modules/database/api';
  import type { QueryHistoryEntry } from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';

  interface Props {
    open: boolean;
    loading: boolean;
    error: string;
    items: QueryHistoryEntry[];
    connId?: string;
    onClose: () => void;
    onRestore: (statement: string) => void;
    onDeleted?: (id: number) => void;
    onCleared?: () => void;
  }

  let { open, loading, error, items, connId = '', onClose, onRestore, onDeleted, onCleared }: Props = $props();

  let search = $state('');
  let actionErr = $state('');
  let displayed = $state.raw<QueryHistoryEntry[]>([]);
  let searching = $state(false);
  let busyId = $state<number | null>(null);
  let confirmClear = $state(false);
  let clearing = $state(false);
  let reqSeq = 0;
  let searchTimer: ReturnType<typeof setTimeout> | undefined;

  const effectiveConnId = $derived(connId || items[0]?.connectionId || '');

  function filterLocal(q: string): QueryHistoryEntry[] {
    const norm = q.trim().toLowerCase();
    if (!norm) return items;
    return items.filter((e) => e.statement.toLowerCase().includes(norm));
  }

  $effect(() => {
    if (!open) {
      if (searchTimer) clearTimeout(searchTimer);
      search = '';
      actionErr = '';
      confirmClear = false;
      busyId = null;
      reqSeq++;
      return;
    }
    displayed = filterLocal(search);
  });

  function handleSearchInput(val: string) {
    search = val;
    actionErr = '';
    if (searchTimer) clearTimeout(searchTimer);
    if (!val.trim()) {
      reqSeq++;
      displayed = items;
      searching = false;
      return;
    }
    searchTimer = setTimeout(() => {
      void runSearch(val);
    }, 180);
  }

  async function runSearch(q: string) {
    const seq = ++reqSeq;
    if (!effectiveConnId) {
      displayed = filterLocal(q);
      return;
    }
    searching = true;
    try {
      const rows = await databaseApi.searchQueryHistory(effectiveConnId, q.trim(), 200);
      if (seq !== reqSeq) return;
      displayed = rows;
    } catch {
      if (seq === reqSeq) displayed = filterLocal(q);
    } finally {
      if (seq === reqSeq) searching = false;
    }
  }

  async function deleteEntry(id: number) {
    busyId = id;
    actionErr = '';
    try {
      await databaseApi.deleteQueryHistoryEntry(id);
      displayed = displayed.filter((e) => e.id !== id);
      onDeleted?.(id);
    } catch (err) {
      actionErr = String(err);
    } finally {
      if (busyId === id) busyId = null;
    }
  }

  async function clearAll() {
    if (!confirmClear) {
      confirmClear = true;
      return;
    }
    clearing = true;
    actionErr = '';
    try {
      await databaseApi.clearQueryHistory(effectiveConnId);
      displayed = [];
      confirmClear = false;
      onCleared?.();
    } catch (err) {
      actionErr = String(err);
    } finally {
      clearing = false;
    }
  }
</script>

<UiDialog {open} {onClose} title="Query history" width="660px">
  <div class="history-bar">
    <input
      class="ui-input mono history-search"
      type="search"
      value={search}
      oninput={(e) => handleSearchInput((e.currentTarget as HTMLInputElement).value)}
      placeholder="Search executed SQL…"
      aria-label="Search query history"
      spellcheck="false"
    />
    {#if displayed.length > 0 || confirmClear}
      <UiButton
        size="sm"
        variant={confirmClear ? 'danger' : 'ghost'}
        loading={clearing}
        disabled={clearing}
        onclick={() => void clearAll()}
      >
        {confirmClear ? 'Confirm clear' : 'Clear history'}
      </UiButton>
    {/if}
  </div>

  {#if actionErr}
    <div class="field-error" role="alert">{actionErr}</div>
  {/if}

  {#if loading || searching}
    <div class="stack-sm">
      <div class="skel hist-skel"></div>
      <div class="skel hist-skel"></div>
      <div class="skel hist-skel"></div>
    </div>
  {:else if error}
    <div class="field-error" role="alert">{error}</div>
  {:else if displayed.length === 0}
    <UiEmptyState
      centered
      icon="history"
      title={search.trim() ? 'No matching queries' : 'No saved queries'}
      description={search.trim()
        ? `No history entry matches "${search.trim()}".`
        : 'Executed queries for this connection appear here.'}
    />
  {:else}
    <div class="history-list">
      {#each displayed as item (item.id)}
        <div class="list-row history-row">
          <button class="history-item" type="button" onclick={() => onRestore(item.statement)}>
            <span class="mono history-sql">{item.statement}</span>
            <span class="mono muted history-meta">{item.durationMs} ms</span>
          </button>
          <UiButton
            size="sm"
            variant="icon"
            icon="trash"
            disabled={busyId === item.id}
            title="Delete history entry"
            ariaLabel="Delete history entry"
            onclick={() => void deleteEntry(item.id)}
          />
        </div>
      {/each}
    </div>
  {/if}
</UiDialog>

<style>
  .history-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
  }
  .history-search {
    flex: 1;
    height: var(--input-h-sm);
  }
  .hist-skel {
    height: 30px;
    width: 100%;
  }
  .history-list {
    display: flex;
    flex-direction: column;
    max-height: 55dvh;
    overflow-y: auto;
    border-top: 1px solid var(--border);
  }
  .history-row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 4px 0 0;
  }
  .history-item {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 10px;
    text-align: left;
    cursor: pointer;
    justify-content: space-between;
  }
  .history-sql {
    font-size: 0.8571rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
    flex: 1;
  }
  .history-meta {
    font-size: 0.7857rem;
    flex: none;
  }
</style>
