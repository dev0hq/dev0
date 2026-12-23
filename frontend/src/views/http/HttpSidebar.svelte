<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import { UiButton, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import HttpImportSpecDialog from './HttpImportSpecDialog.svelte';
  import { httpApi } from '../../modules/http/api';
  import type { HTTPCollection, HTTPHistoryItem, HTTPRequestSpec, HTTPSavedRequest } from '../../lib/types';
  import { methodBadgeTone, sanitizeLogURL, statusTone } from './httpHelpers';

  interface Props {
    collections: HTTPCollection[];
    savedRequests: HTTPSavedRequest[];
    history: HTTPHistoryItem[];
    selectedRequestId: string;
    onSelectSaved: (saved: HTTPSavedRequest) => void;
    onSelectHistory: (req: HTTPRequestSpec) => void;
    onRunCollection?: (col: HTTPCollection) => void;
    onCollectionsChanged: () => void;
    onHistoryCleared: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    collections,
    savedRequests,
    history,
    selectedRequestId,
    onSelectSaved,
    onSelectHistory,
    onRunCollection,
    onCollectionsChanged,
    onHistoryCleared,
    onLog,
  }: Props = $props();

  let tab = $state<'collections' | 'history'>('collections');
  let collapsed = $state<Record<string, boolean>>({});
  let addingCol = $state(false);
  let newColName = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let deleteColTarget = $state<HTTPCollection | null>(null);
  let specDialogOpen = $state(false);

  const tabs = $derived<UiTabItem[]>([
    { id: 'collections', label: 'Collections', count: savedRequests.length || undefined },
    { id: 'history', label: 'History', count: history.length || undefined },
  ]);

  const unfiledRequests = $derived(
    savedRequests.filter((r) => !r.collectionId || !collections.some((c) => c.id === r.collectionId)),
  );

  function requestsIn(colId: string): HTTPSavedRequest[] {
    return savedRequests.filter((r) => r.collectionId === colId);
  }

  function toggleCol(colId: string) {
    collapsed = { ...collapsed, [colId]: !collapsed[colId] };
  }

  async function createCollection() {
    const name = newColName.trim();
    if (!name || busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.saveHTTPCollection({ id: '', name, parentId: '' });
      newColName = '';
      addingCol = false;
      onCollectionsChanged();
      onLog('http', 'ok', `Created collection "${name}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function confirmDeleteCollection() {
    const col = deleteColTarget;
    deleteColTarget = null;
    if (!col || busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.deleteHTTPCollection(col.id);
      onCollectionsChanged();
      onLog('http', 'info', `Deleted collection "${col.name}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function removeSavedRequest(ev: MouseEvent, req: HTTPSavedRequest) {
    ev.stopPropagation();
    if (busy) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.deleteHTTPRequest(req.id);
      onCollectionsChanged();
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function clearHistory() {
    if (busy || history.length === 0) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.clearHTTPHistory();
      onHistoryCleared();
      onLog('http', 'info', 'Cleared HTTP history');
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }
</script>

<aside class="wb-sidebar sb-pane">
  <div class="wb-sidebar-head sb-head">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="HTTP sidebar section"
      items={tabs}
      value={tab}
      onValueChange={(v) => (tab = v as 'collections' | 'history')}
    />
    {#if tab === 'collections'}
      <UiButton
        variant="icon"
        size="sm"
        icon="upload"
        title="Import / Export OpenAPI or Postman"
        ariaLabel="Import or export API spec"
        onclick={() => (specDialogOpen = true)}
      />
      <UiButton
        variant="icon"
        size="sm"
        icon="plus"
        title="New collection"
        ariaLabel="New collection"
        onclick={() => (addingCol = !addingCol)}
      />
    {:else}
      <UiButton
        variant="icon"
        size="sm"
        icon="trash"
        disabled={busy || history.length === 0}
        title="Clear history"
        ariaLabel="Clear history"
        onclick={clearHistory}
      />
    {/if}
  </div>

  {#if errMsg}
    <div class="inline-banner err">{errMsg}</div>
  {/if}

  {#if tab === 'collections'}
    {#if addingCol}
      <form
        class="new-col-row"
        onsubmit={(e) => {
          e.preventDefault();
          void createCollection();
        }}
      >
        <input
          class="ui-input sm-input flex-1"
          type="text"
          aria-label="Collection name"
          placeholder="Collection name"
          bind:value={newColName}
        />
        <UiButton size="sm" variant="primary" type="submit" disabled={busy || !newColName.trim()}>Add</UiButton>
      </form>
    {/if}
    <div class="wb-sidebar-list">
      {#if collections.length === 0 && unfiledRequests.length === 0}
        <UiEmptyState
          centered
          icon="folder"
          title="No collections"
          description="Create a collection, save a request, or import OpenAPI / Postman / cURL."
        />
      {:else}
        {#each collections as col (col.id)}
          {@const reqs = requestsIn(col.id)}
          {@const isCollapsed = Boolean(collapsed[col.id])}
          <div class="col-group">
            <div class="col-head">
              <button type="button" class="col-toggle" onclick={() => toggleCol(col.id)}>
                <span class="col-chev mono">{isCollapsed ? '▸' : '▾'}</span>
                <span class="col-name truncate" title={col.name}>{col.name}</span>
                <span class="mono muted col-cnt">{reqs.length}</span>
              </button>
              {#if onRunCollection && reqs.length > 0}
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="play"
                  title={`Run collection "${col.name}"`}
                  ariaLabel={`Run collection ${col.name}`}
                  onclick={() => onRunCollection(col)}
                />
              {/if}
              <UiButton
                variant="icon"
                size="sm"
                icon="trash"
                title="Delete collection"
                ariaLabel={`Delete collection ${col.name}`}
                onclick={() => (deleteColTarget = col)}
              />
            </div>
            {#if !isCollapsed}
              {#each reqs as req (req.id)}
                <div class="req-row-wrap" class:sel-row={selectedRequestId === req.id}>
                  <button type="button" class="list-row req-row" onclick={() => onSelectSaved(req)}>
                    <span class="mono m-tag tone-{methodBadgeTone(req.request.method)}">{req.request.method}</span>
                    <span class="req-name truncate" title={req.name}>{req.name}</span>
                  </button>
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="trash"
                    title="Delete request"
                    ariaLabel={`Delete request ${req.name}`}
                    onclick={(e) => void removeSavedRequest(e, req)}
                  />
                </div>
              {/each}
            {/if}
          </div>
        {/each}
        {#if unfiledRequests.length > 0}
          <div class="col-group">
            <div class="col-head"><span class="col-name muted unfiled-lbl">Saved Requests</span></div>
            {#each unfiledRequests as req (req.id)}
              <div class="req-row-wrap" class:sel-row={selectedRequestId === req.id}>
                <button type="button" class="list-row req-row" onclick={() => onSelectSaved(req)}>
                  <span class="mono m-tag tone-{methodBadgeTone(req.request.method)}">{req.request.method}</span>
                  <span class="req-name truncate" title={req.name}>{req.name}</span>
                </button>
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="trash"
                  title="Delete request"
                  ariaLabel={`Delete request ${req.name}`}
                  onclick={(e) => void removeSavedRequest(e, req)}
                />
              </div>
            {/each}
          </div>
        {/if}
      {/if}
    </div>
  {:else}
    <div class="wb-sidebar-list">
      {#if history.length === 0}
        <UiEmptyState centered icon="clock" title="No history" description="Sent requests appear here." />
      {:else}
        {#each history as item (item.id)}
          <button type="button" class="list-row hist-row" onclick={() => onSelectHistory(item.request)}>
            <span class="mono m-tag tone-{methodBadgeTone(item.request.method)}">{item.request.method}</span>
            <span class="mono hist-url truncate" title={item.request.url}>{sanitizeLogURL(item.request.url)}</span>
            <span class="mono h-stat tone-{statusTone(item.status)}">{item.status}</span>
            <span class="mono muted h-ms">{item.durationMs}ms</span>
          </button>
        {/each}
      {/if}
    </div>
  {/if}
</aside>

<ConfirmModal
  open={deleteColTarget !== null}
  title="Delete collection?"
  message={`Delete "${deleteColTarget?.name ?? ''}" and all saved requests inside it?`}
  confirmLabel="Delete"
  danger={true}
  onCancel={() => (deleteColTarget = null)}
  onConfirm={confirmDeleteCollection}
/>

<HttpImportSpecDialog
  open={specDialogOpen}
  {collections}
  onClose={() => (specDialogOpen = false)}
  onImported={onCollectionsChanged}
  {onLog}
/>

<style>
  .sb-pane {
    height: 100%;
  }
  .sb-head {
    padding: 0 6px 0 0;
    gap: 4px;
    min-height: 34px;
  }
  .new-col-row {
    display: flex;
    gap: 6px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .sm-input {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .col-group {
    border-bottom: 1px solid var(--border);
  }
  .col-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 6px;
    background: var(--bg);
    gap: 4px;
  }
  .col-toggle {
    display: flex;
    align-items: center;
    gap: 5px;
    flex: 1;
    min-width: 0;
    border: none;
    background: transparent;
    color: var(--text);
    font-size: 0.8571rem;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
    padding: 2px 4px;
  }
  .col-chev,
  .col-cnt,
  .h-ms {
    font-size: 0.7857rem;
    flex: none;
  }
  .unfiled-lbl {
    font-size: 0.7857rem;
    padding: 2px 4px;
  }
  .req-row-wrap {
    display: flex;
    align-items: center;
    padding-right: 4px;
  }
  .req-row,
  .hist-row {
    width: 100%;
    text-align: left;
    gap: 6px;
    padding: 6px 8px;
    cursor: pointer;
    flex: 1;
    min-width: 0;
  }
  .m-tag {
    font-size: 0.7143rem;
    font-weight: 700;
    min-width: 38px;
    flex: none;
  }
  .req-name,
  .hist-url {
    flex: 1;
    min-width: 0;
    font-size: 0.8571rem;
  }
  .h-stat {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-warn {
    color: var(--accent);
  }
  .tone-red {
    color: var(--red);
  }
  .tone-off {
    color: var(--text-2);
  }
</style>
