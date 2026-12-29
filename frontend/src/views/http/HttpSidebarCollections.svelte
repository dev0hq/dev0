<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { HTTPCollection, HTTPSavedRequest } from '../../lib/types';
  import { methodBadgeTone } from './httpHelpers';

  interface Props {
    collections: HTTPCollection[];
    savedRequests: HTTPSavedRequest[];
    unfiledRequests: HTTPSavedRequest[];
    selectedRequestId: string;
    collapsed: Record<string, boolean>;
    addingCol: boolean;
    newColName: string;
    busy: boolean;
    onNewColNameChange: (v: string) => void;
    onCreateCollection: () => void;
    onToggleCol: (colId: string) => void;
    onSelectSaved: (saved: HTTPSavedRequest) => void;
    onRunCollection?: (col: HTTPCollection) => void;
    onDeleteCollection: (col: HTTPCollection) => void;
    onRemoveSavedRequest: (ev: MouseEvent, req: HTTPSavedRequest) => void;
  }

  let {
    collections,
    savedRequests,
    unfiledRequests,
    selectedRequestId,
    collapsed,
    addingCol,
    newColName,
    busy,
    onNewColNameChange,
    onCreateCollection,
    onToggleCol,
    onSelectSaved,
    onRunCollection,
    onDeleteCollection,
    onRemoveSavedRequest,
  }: Props = $props();

  function requestsIn(colId: string): HTTPSavedRequest[] {
    return savedRequests.filter((r) => r.collectionId === colId);
  }
</script>

{#if addingCol}
  <form
    class="new-col-row"
    onsubmit={(e) => {
      e.preventDefault();
      onCreateCollection();
    }}
  >
    <input
      class="ui-input sm-input flex-1"
      type="text"
      aria-label="Collection name"
      placeholder="Collection name"
      value={newColName}
      oninput={(e) => onNewColNameChange((e.currentTarget as HTMLInputElement).value)}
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
      {const reqs = $derived(requestsIn(col.id))}
      {const isCollapsed = $derived(Boolean(collapsed[col.id]))}
      <div class="col-group">
        <div class="col-head">
          <button type="button" class="col-toggle" onclick={() => onToggleCol(col.id)}>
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
            onclick={() => onDeleteCollection(col)}
          />
        </div>
        {#if !isCollapsed}
          {#each reqs as req (req.id)}
            <div class={['req-row-wrap', { 'sel-row': Boolean(selectedRequestId === req.id) }]}>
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
                onclick={(e) => onRemoveSavedRequest(e, req)}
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
          <div class={['req-row-wrap', { 'sel-row': Boolean(selectedRequestId === req.id) }]}>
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
              onclick={(e) => onRemoveSavedRequest(e, req)}
            />
          </div>
        {/each}
      </div>
    {/if}
  {/if}
</div>

<style>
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
  .col-cnt {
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
  .req-row {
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
  .req-name {
    flex: 1;
    min-width: 0;
    font-size: 0.8571rem;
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
