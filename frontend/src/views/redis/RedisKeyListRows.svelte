<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { RedisKeyDetail, RedisKeyInfo } from '../../lib/types';
  import { formatTTL, typeTag } from './redisHelpers';
  import type { NamespaceTreeNode } from './redisNamespaceTree';
  import { computeVirtualWindow, MAX_VIRTUAL_ROWS } from './redisVirtualWindow';

  interface Props {
    viewMode: 'flat' | 'tree';
    scanning: boolean;
    selectedId: string;
    totalKeyCount: number;
    keyFilter: string;
    flatKeys: RedisKeyInfo[];
    visibleTreeNodes: NamespaceTreeNode[];
    detail: RedisKeyDetail | null;
    canDelete: boolean;
    showCheckboxes: boolean;
    selectedSet: Set<string>;
    expandedFolders: Set<string>;
    onScan: (append: boolean) => void;
    onNewConn: () => void;
    onInspect: (key: string) => void;
    onToggleFolder: (folderId: string) => void;
    onToggleKeySelection: (key: string) => void;
    onToggleBatchSelection: (batch: string[]) => void;
  }

  const ROW_HEIGHT = 30;
  const OVERSCAN = 8;

  let {
    viewMode,
    scanning,
    selectedId,
    totalKeyCount,
    keyFilter,
    flatKeys,
    visibleTreeNodes,
    detail,
    canDelete,
    showCheckboxes,
    selectedSet,
    expandedFolders,
    onScan,
    onNewConn,
    onInspect,
    onToggleFolder,
    onToggleKeySelection,
    onToggleBatchSelection,
  }: Props = $props();

  let listEl: HTMLDivElement | undefined = $state();
  let scrollTop = $state(0);
  let viewportHeight = $state(480);

  const rowCount = $derived(viewMode === 'tree' ? visibleTreeNodes.length : flatKeys.length);
  const win = $derived(
    computeVirtualWindow(rowCount, scrollTop, viewportHeight, ROW_HEIGHT, OVERSCAN, MAX_VIRTUAL_ROWS),
  );
  const slicedTree = $derived(viewMode === 'tree' ? visibleTreeNodes.slice(win.start, win.end) : []);
  const slicedFlat = $derived(
    viewMode === 'flat' ? flatKeys.slice(win.start, win.end).map((item) => ({ item, ttl: formatTTL(item.ttlMs) })) : [],
  );

  $effect(() => {
    const _mode = viewMode;
    const _count = rowCount;
    void _mode;
    void _count;
    if (listEl && listEl.scrollTop > rowCount * ROW_HEIGHT) {
      listEl.scrollTop = 0;
      scrollTop = 0;
    }
  });

  onMount(() => {
    if (!listEl) return;
    viewportHeight = listEl.clientHeight || 480;
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        viewportHeight = entry.contentRect.height || 480;
      }
    });
    ro.observe(listEl);
    return () => ro.disconnect();
  });
</script>

<div
  class="wb-sidebar-list virtual-list"
  bind:this={listEl}
  onscroll={(e) => {
    scrollTop = (e.currentTarget as HTMLDivElement).scrollTop;
  }}
>
  {#if scanning}
    <div class="key-skel-wrap">
      <div class="skel key-skel"></div>
      <div class="skel key-skel"></div>
      <div class="skel key-skel"></div>
      <div class="skel key-skel"></div>
    </div>
  {:else if totalKeyCount === 0}
    <UiEmptyState
      centered
      icon="key"
      title={selectedId ? 'No keys loaded' : 'No connection'}
      description={selectedId ? 'Run SCAN to browse keys.' : 'Add a Redis connection to begin.'}
    >
      {#snippet action()}
        {#if selectedId}
          <UiButton size="sm" variant="primary" disabled={scanning} onclick={() => onScan(false)}>Run SCAN</UiButton>
        {:else}
          <UiButton size="sm" variant="primary" icon="plus" onclick={onNewConn}>Add connection</UiButton>
        {/if}
      {/snippet}
    </UiEmptyState>
  {:else if rowCount === 0}
    <div class="sidebar-empty-note muted">No keys match "{keyFilter}".</div>
  {:else}
    {#if win.padTop > 0}
      <div class="v-spacer" style:height={`${win.padTop}px`} aria-hidden="true"></div>
    {/if}

    {#if viewMode === 'tree'}
      {#each slicedTree as node (node.id)}
        {#if node.kind === 'folder'}
          {const isExpanded = $derived(expandedFolders.has(node.id))}
          {const allFolderSel = $derived(node.keys.length > 0 && node.keys.every((k) => selectedSet.has(k)))}
          <div class="tree-row-wrap" style={`padding-left: ${node.depth * 12}px`}>
            {#if canDelete && showCheckboxes}
              <input
                type="checkbox"
                class="key-chk"
                checked={allFolderSel}
                aria-label={`Select namespace ${node.fullPrefix}`}
                onchange={() => onToggleBatchSelection(node.keys)}
              />
            {/if}
            <button
              class="list-row key-row folder-row"
              type="button"
              aria-expanded={isExpanded}
              onclick={() => onToggleFolder(node.id)}
            >
              <span class="folder-chev" aria-hidden="true">
                <Icon name={isExpanded ? 'chevron-down' : 'chevron-right'} size={12} />
              </span>
              <span class="mono key-name" title={`${node.fullPrefix}:*`}>{node.label}:</span>
              <span class="mono muted folder-count">{node.keyCount}</span>
            </button>
          </div>
        {:else}
          {const k = $derived(node.item)}
          {const ttl = $derived(formatTTL(k.ttlMs))}
          <div class="tree-row-wrap" style={`padding-left: ${node.depth * 12}px`}>
            {#if canDelete && showCheckboxes}
              <input
                type="checkbox"
                class="key-chk"
                checked={selectedSet.has(k.key)}
                aria-label={`Select key ${k.key}`}
                onchange={() => onToggleKeySelection(k.key)}
              />
            {/if}
            <button
              class={['list-row key-row', { 'sel-row': Boolean(detail?.key === k.key) }]}
              type="button"
              aria-pressed={detail?.key === k.key}
              onclick={() => onInspect(k.key)}
            >
              <span class="type-tag mono type-{k.type}" title={k.type}>{typeTag(k.type)}</span>
              <span class="mono key-name" title={k.key}>{node.label}</span>
              {#if k.ttlMs !== -1}
                <span class="mono key-ttl ttl-{ttl.cls}">{ttl.text}</span>
              {/if}
            </button>
          </div>
        {/if}
      {/each}
    {:else}
      {#each slicedFlat as { item: k, ttl } (k.key)}
        <div class="tree-row-wrap">
          {#if canDelete && showCheckboxes}
            <input
              type="checkbox"
              class="key-chk"
              checked={selectedSet.has(k.key)}
              aria-label={`Select key ${k.key}`}
              onchange={() => onToggleKeySelection(k.key)}
            />
          {/if}
          <button
            class={['list-row key-row', { 'sel-row': Boolean(detail?.key === k.key) }]}
            type="button"
            aria-pressed={detail?.key === k.key}
            onclick={() => onInspect(k.key)}
          >
            <span class="type-tag mono type-{k.type}" title={k.type}>{typeTag(k.type)}</span>
            <span class="mono key-name" title={k.key}>{k.key}</span>
            {#if k.ttlMs !== -1}
              <span class="mono key-ttl ttl-{ttl.cls}">{ttl.text}</span>
            {/if}
          </button>
        </div>
      {/each}
    {/if}

    {#if win.padBottom > 0}
      <div class="v-spacer" style:height={`${win.padBottom}px`} aria-hidden="true"></div>
    {/if}
  {/if}
</div>

<style>
  .virtual-list {
    position: relative;
  }
  .v-spacer {
    flex: none;
    width: 100%;
    pointer-events: none;
  }
  .tree-row-wrap {
    display: flex;
    align-items: center;
    min-width: 0;
    height: 30px;
    flex: none;
  }
  .key-chk {
    margin: 0 0 0 8px;
    flex: none;
    cursor: pointer;
  }
  .key-skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px;
  }
  .key-skel {
    height: 28px;
    width: 100%;
  }
  .sidebar-empty-note {
    padding: 12px;
    font-size: 0.8571rem;
  }
  .key-row {
    flex: 1;
    min-width: 0;
    width: 100%;
    height: 30px;
    text-align: left;
    gap: 8px;
    padding: 0 10px;
    cursor: pointer;
  }
  .folder-row {
    color: var(--text-2);
  }
  .folder-chev {
    display: inline-flex;
    color: var(--muted);
    flex: none;
  }
  .folder-count {
    font-size: 0.7857rem;
    flex: none;
  }
  .type-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    text-transform: uppercase;
    min-width: 26px;
    flex: none;
    color: var(--muted);
  }
  .type-tag.type-string {
    color: var(--teal);
  }
  .type-tag.type-hash {
    color: var(--accent);
  }
  .type-tag.type-list,
  .type-tag.type-set,
  .type-tag.type-zset {
    color: var(--text-2);
  }
  .type-tag.type-stream {
    color: var(--red);
  }
  .key-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .key-ttl {
    font-size: 0.7857rem;
    flex: none;
    white-space: nowrap;
    color: var(--muted);
  }
  .key-ttl.ttl-ok {
    color: var(--teal);
  }
  .key-ttl.ttl-warn {
    color: var(--accent);
  }
  .key-ttl.ttl-red {
    color: var(--red);
  }
</style>
