<script lang="ts">
  import { UiAlertDialog, UiButton, UiEmptyState } from '../../components/ui';
  import { databaseApi } from '../../modules/database/api';
  import type { SavedQuery } from '../../lib/types';

  interface Props {
    open: boolean;
    connId: string;
    currentSql: string;
    onLoadSql: (sql: string, title: string) => void;
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, connId, currentSql, onLoadSql, onClose, onLog }: Props = $props();

  let items = $state.raw<SavedQuery[]>([]);
  let loading = $state(false);
  let saving = $state(false);
  let errMsg = $state('');
  let loadErr = $state('');
  let search = $state('');
  let title = $state('');
  let folder = $state('');
  let scopeGlobal = $state(false);
  let deleteTarget = $state<SavedQuery | null>(null);
  let loadedKey: string | null = null;
  let reqSeq = 0;

  const filtered = $derived.by(() => {
    const q = search.trim().toLowerCase();
    if (!q) return items;
    return items.filter(
      (item) =>
        item.title.toLowerCase().includes(q) ||
        item.folder.toLowerCase().includes(q) ||
        item.sqlText.toLowerCase().includes(q),
    );
  });

  const grouped = $derived.by(() => {
    const map = new Map<string, SavedQuery[]>();
    for (const item of filtered) {
      const key = item.folder.trim() || 'General';
      const list = map.get(key) ?? [];
      list.push(item);
      map.set(key, list);
    }
    return [...map.entries()].sort(([a], [b]) => a.localeCompare(b));
  });

  async function refresh() {
    const targetConn = connId;
    const seq = ++reqSeq;
    loading = true;
    errMsg = '';
    loadErr = '';
    try {
      const next = await databaseApi.listSavedQueries(targetConn);
      if (seq !== reqSeq) return;
      items = next;
      loadedKey = targetConn;
    } catch (err) {
      if (seq !== reqSeq) return;
      const msg = String(err);
      errMsg = msg;
      loadErr = msg;
      onLog('db', 'err', `Failed to load saved queries: ${msg}`);
    } finally {
      if (seq === reqSeq) loading = false;
    }
  }

  async function handleSave() {
    const cleanTitle = title.trim();
    const sqlText = currentSql.trim();
    if (!cleanTitle || !sqlText) return;
    saving = true;
    errMsg = '';
    try {
      await databaseApi.saveQuery({
        id: '',
        title: cleanTitle,
        folder: folder.trim(),
        connId: scopeGlobal ? '' : connId,
        sqlText,
      });
      title = '';
      onLog('db', 'ok', `Saved query "${cleanTitle}"`);
      await refresh();
    } catch (err) {
      errMsg = String(err);
      onLog('db', 'err', `Failed to save query: ${errMsg}`);
    } finally {
      saving = false;
    }
  }

  async function confirmDelete() {
    const tgt = deleteTarget;
    deleteTarget = null;
    if (!tgt) return;
    errMsg = '';
    try {
      await databaseApi.deleteSavedQuery(tgt.id);
      items = items.filter((q) => q.id !== tgt.id);
      onLog('db', 'ok', `Deleted saved query "${tgt.title}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('db', 'err', `Failed to delete saved query: ${errMsg}`);
    }
  }

  $effect(() => {
    const cid = connId;
    if (!open) {
      reqSeq++;
      return;
    }
    if (loadedKey !== cid) {
      items = [];
      errMsg = '';
      loadErr = '';
      void refresh();
    }
  });
</script>

{#if open}
  <aside class="sq-panel" aria-label="Saved SQL queries">
    <div class="wb-pane-head sq-head">
      <strong class="sq-title">Saved Queries</strong>
      <div class="row-gap-sm">
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          disabled={loading}
          ariaLabel="Refresh saved queries"
          onclick={() => void refresh()}
        />
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close saved queries" onclick={onClose} />
      </div>
    </div>

    <form
      class="sq-form"
      onsubmit={(e) => {
        e.preventDefault();
        void handleSave();
      }}
    >
      <input class="sq-in" type="text" placeholder="Query title" aria-label="Query title" bind:value={title} />
      <input class="sq-in" type="text" placeholder="Folder (optional)" aria-label="Folder" bind:value={folder} />
      <label class="sq-check">
        <input type="checkbox" bind:checked={scopeGlobal} />
        <span>Global (all connections)</span>
      </label>
      <UiButton
        size="sm"
        variant="primary"
        type="submit"
        icon="save"
        disabled={saving || !title.trim() || !currentSql.trim()}
        loading={saving}
      >
        Save current SQL
      </UiButton>
    </form>

    <div class="sq-search-wrap">
      <input
        class="sq-in"
        type="text"
        placeholder="Filter saved queries…"
        aria-label="Filter saved queries"
        bind:value={search}
      />
    </div>

    {#if errMsg}
      <div class="inline-banner err" role="alert">
        <span class="err-text">{errMsg}</span>
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
      </div>
    {/if}

    <div class="sq-list">
      {#if !loading && grouped.length === 0}
        {#if loadErr && items.length === 0}
          <UiEmptyState
            icon="alert-circle"
            title="Could not load saved queries"
            description="Check connection state and retry."
          >
            {#snippet action()}
              <UiButton size="sm" icon="refresh" onclick={() => void refresh()}>Retry</UiButton>
            {/snippet}
          </UiEmptyState>
        {:else}
          <UiEmptyState
            icon="bookmark"
            title="No saved queries"
            description="Save the current SQL editor query to reuse it later."
          />
        {/if}
      {:else}
        {#each grouped as [groupName, list] (groupName)}
          <div class="sq-group">
            <div class="sq-group-head">{groupName}</div>
            {#each list as q (q.id)}
              <div class="sq-row">
                <button
                  type="button"
                  class="sq-row-btn"
                  title={q.sqlText}
                  onclick={() => onLoadSql(q.sqlText, q.title)}
                >
                  <span class="sq-row-title truncate">{q.title}</span>
                  <span class="sq-row-sql mono truncate">{q.sqlText.replace(/\s+/g, ' ').trim()}</span>
                </button>
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="trash"
                  title="Delete saved query"
                  ariaLabel={`Delete ${q.title}`}
                  onclick={() => (deleteTarget = q)}
                />
              </div>
            {/each}
          </div>
        {/each}
      {/if}
    </div>
  </aside>
{/if}

<UiAlertDialog
  open={deleteTarget !== null}
  title="Delete saved query?"
  description={deleteTarget ? `Remove "${deleteTarget.title}" from saved queries?` : ''}
  onClose={() => (deleteTarget = null)}
>
  {#snippet actions()}
    <UiButton onclick={() => (deleteTarget = null)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void confirmDelete()}>Delete</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .sq-panel {
    width: min(280px, 42vw);
    min-width: 200px;
    flex: none;
    height: 100%;
    border-left: 1px solid var(--border);
    background: var(--bg);
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  .sq-head {
    min-height: 34px;
  }
  .sq-title {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .sq-form {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
  }
  .sq-search-wrap {
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
  }
  .sq-in {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .sq-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
    border-color: var(--accent-border);
    box-shadow: var(--focus-ring);
  }
  .sq-check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.7857rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .sq-list {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 6px 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .sq-group {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .sq-group-head {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    padding: 4px 4px 0;
  }
  .sq-row {
    display: flex;
    align-items: center;
    gap: 4px;
    border-bottom: 1px solid var(--border);
    padding: 5px 4px 5px 6px;
  }
  .sq-row:hover {
    background: var(--surface-hover);
  }
  .sq-row-btn {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    background: transparent;
    border: none;
    padding: 0;
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }
  .sq-row-title {
    font-size: 0.8571rem;
    font-weight: 500;
    width: 100%;
  }
  .sq-row-sql {
    font-size: 0.7857rem;
    color: var(--muted);
    width: 100%;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
</style>
