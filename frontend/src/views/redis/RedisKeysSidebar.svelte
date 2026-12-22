<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { RedisKeyDetail, RedisKeyInfo } from '../../lib/types';
  import type { RedisConnection } from '../../modules/redis/api';
  import { KEY_TYPE_OPTIONS } from './redisHelpers';
  import RedisKeyListRows from './RedisKeyListRows.svelte';
  import { buildNamespaceTree, flattenVisibleTree } from './redisNamespaceTree';

  interface Props {
    redisConns: RedisConnection[];
    connSelectItems: UiSelectItem[];
    activeConn: RedisConnection | null;
    selectedId: string;
    loadingConns: boolean;
    pattern: string;
    keyFilter: string;
    keyTypeFilter: string;
    keys: RedisKeyInfo[];
    nextCursorToken: string;
    hasScanned: boolean;
    scanning: boolean;
    loadingMore: boolean;
    detail: RedisKeyDetail | null;
    selectedKeys: string[];
    hasPanePrimary?: boolean;
    onSelectConn: (id: string) => void;
    onNewConn: () => void;
    onEditConn: (c: RedisConnection) => void;
    onPatternChange: (val: string) => void;
    onKeyFilterChange: (val: string) => void;
    onKeyTypeFilterChange: (val: string) => void;
    onScan: (append: boolean) => void;
    onInspect: (key: string) => void;
    onSelectedKeysChange: (next: string[]) => void;
    onRequestBulkDelete: (targets: string[]) => void;
  }

  let {
    redisConns,
    connSelectItems,
    activeConn,
    selectedId,
    loadingConns,
    pattern,
    keyFilter,
    keyTypeFilter,
    keys,
    nextCursorToken,
    hasScanned,
    scanning,
    loadingMore,
    detail,
    selectedKeys,
    hasPanePrimary = false,
    onSelectConn,
    onNewConn,
    onEditConn,
    onPatternChange,
    onKeyFilterChange,
    onKeyTypeFilterChange,
    onScan,
    onInspect,
    onSelectedKeysChange,
    onRequestBulkDelete,
  }: Props = $props();

  let viewMode = $state<'flat' | 'tree'>('flat');
  let selectMode = $state(false);
  let expandedFolders = $state<Set<string>>(new Set());

  const canDelete = $derived(Boolean(activeConn && !activeConn.readOnly));
  const selectedSet = $derived(new Set(selectedKeys));
  const showCheckboxes = $derived(selectMode || selectedKeys.length > 0);
  const hasMoreCursor = $derived(Boolean(nextCursorToken && nextCursorToken !== '0'));

  const filteredKeys = $derived.by(() => {
    const q = keyFilter.trim().toLowerCase();
    return keys.filter((k) => {
      if (keyTypeFilter !== 'all' && k.type !== keyTypeFilter) return false;
      if (q && !k.key.toLowerCase().includes(q)) return false;
      return true;
    });
  });
  const treeRoots = $derived.by(() => (viewMode === 'tree' ? buildNamespaceTree(filteredKeys, ':') : []));
  const visibleTreeNodes = $derived.by(() =>
    viewMode === 'tree' ? flattenVisibleTree(treeRoots, expandedFolders) : [],
  );

  function toggleFolder(folderId: string) {
    const next = new Set(expandedFolders);
    if (next.has(folderId)) next.delete(folderId);
    else next.add(folderId);
    expandedFolders = next;
  }

  function toggleKeySelection(key: string) {
    if (selectedSet.has(key)) onSelectedKeysChange(selectedKeys.filter((k) => k !== key));
    else onSelectedKeysChange([...selectedKeys, key]);
  }

  function toggleBatchSelection(batch: string[]) {
    const allSelected = batch.every((k) => selectedSet.has(k));
    if (allSelected) {
      const drop = new Set(batch);
      onSelectedKeysChange(selectedKeys.filter((k) => !drop.has(k)));
    } else {
      const merged = new Set(selectedKeys);
      for (const k of batch) merged.add(k);
      onSelectedKeysChange([...merged]);
    }
  }
</script>

<aside class="wb-sidebar redis-sidebar">
  <div class="wb-sidebar-head conn-select-head">
    <div class="flex-1 min-w-0">
      <UiSelect
        fullWidth
        compact
        ariaLabel="Redis connection"
        placeholder={loadingConns ? 'Loading…' : 'No connections…'}
        items={connSelectItems}
        value={selectedId}
        disabled={redisConns.length === 0}
        onValueChange={onSelectConn}
      />
    </div>
    <UiButton
      variant="icon"
      size="sm"
      icon="plus"
      title="New Redis connection"
      ariaLabel="New Redis connection"
      onclick={onNewConn}
    />
    {#if activeConn}
      <UiButton
        variant="icon"
        size="sm"
        icon="edit"
        title={`Edit ${activeConn.label}`}
        ariaLabel={`Edit connection ${activeConn.label}`}
        onclick={() => activeConn && onEditConn(activeConn)}
      />
    {/if}
  </div>

  <div class="scan-bar">
    <input
      class="ui-input mono flex-1 scan-in"
      aria-label="SCAN key pattern"
      placeholder="Pattern (e.g. session:*)"
      value={pattern}
      oninput={(e) => onPatternChange((e.currentTarget as HTMLInputElement).value)}
      onkeydown={(e) => {
        if (e.key === 'Enter' && selectedId && !scanning) {
          e.preventDefault();
          onScan(false);
        }
      }}
    />
    <UiButton
      variant={hasPanePrimary ? 'default' : 'primary'}
      size="sm"
      disabled={!selectedId || scanning}
      loading={scanning}
      onclick={() => onScan(false)}
    >
      {scanning ? 'Scan…' : 'SCAN'}
    </UiButton>
  </div>

  <div class="filter-bar">
    <div class="filter-search flex-1 min-w-0">
      <span class="search-ico" aria-hidden="true">
        <Icon name="search" size={13} />
      </span>
      <input
        class="search-in"
        aria-label="Filter loaded keys"
        placeholder="Filter keys…"
        value={keyFilter}
        oninput={(e) => onKeyFilterChange((e.currentTarget as HTMLInputElement).value)}
      />
    </div>
    <UiSelect
      compact
      ariaLabel="Filter key type"
      items={KEY_TYPE_OPTIONS}
      value={keyTypeFilter}
      onValueChange={onKeyTypeFilterChange}
    />
    <UiButton
      variant="icon"
      size="sm"
      icon={viewMode === 'tree' ? 'layers' : 'folder'}
      active={viewMode === 'tree'}
      ariaPressed={viewMode === 'tree'}
      title={viewMode === 'tree' ? 'Switch to flat key list' : 'Group keys into : namespace tree'}
      ariaLabel={viewMode === 'tree' ? 'Switch to flat key list' : 'Group keys into namespace tree'}
      onclick={() => (viewMode = viewMode === 'tree' ? 'flat' : 'tree')}
    />
    {#if canDelete && keys.length > 0}
      <UiButton
        variant="icon"
        size="sm"
        icon="check"
        active={showCheckboxes}
        ariaPressed={showCheckboxes}
        title="Multi-select keys for bulk delete"
        ariaLabel="Toggle multi-select keys"
        onclick={() => {
          selectMode = !selectMode;
          if (!selectMode) onSelectedKeysChange([]);
        }}
      />
    {/if}
  </div>

  {#if canDelete && showCheckboxes}
    <div class="bulk-bar">
      <span class="mono muted bulk-count">{selectedKeys.length} selected</span>
      <div class="row-gap-sm">
        <UiButton
          size="sm"
          variant="ghost"
          disabled={filteredKeys.length === 0}
          onclick={() => toggleBatchSelection(filteredKeys.map((k) => k.key))}
        >
          {filteredKeys.length > 0 && filteredKeys.every((k) => selectedSet.has(k.key)) ? 'None' : 'All'}
        </UiButton>
        <UiButton
          size="sm"
          variant="danger"
          icon="trash"
          disabled={selectedKeys.length === 0}
          onclick={() => onRequestBulkDelete(selectedKeys)}
        >
          Delete ({selectedKeys.length})
        </UiButton>
      </div>
    </div>
  {/if}

  <RedisKeyListRows
    {viewMode}
    {scanning}
    {selectedId}
    totalKeyCount={keys.length}
    {keyFilter}
    flatKeys={filteredKeys}
    {visibleTreeNodes}
    {detail}
    {canDelete}
    {showCheckboxes}
    {selectedSet}
    {expandedFolders}
    {onScan}
    {onNewConn}
    {onInspect}
    onToggleFolder={toggleFolder}
    onToggleKeySelection={toggleKeySelection}
    onToggleBatchSelection={toggleBatchSelection}
  />

  {#if hasScanned}
    <div class="scan-foot">
      <span class="mono muted foot-meta">
        <span>{keys.length} loaded</span>
        <span>{hasMoreCursor ? `cursor ${nextCursorToken}` : 'complete'}</span>
      </span>
      {#if hasMoreCursor}
        <UiButton size="sm" disabled={loadingMore || scanning} loading={loadingMore} onclick={() => onScan(true)}>
          More
        </UiButton>
      {/if}
    </div>
  {/if}
</aside>

<style>
  .redis-sidebar {
    height: 100%;
  }
  .conn-select-head {
    gap: 5px;
  }
  .scan-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .scan-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .filter-bar {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
  }
  .filter-search {
    display: flex;
    align-items: center;
    gap: 6px;
    border-radius: var(--radius-xs);
  }
  .filter-search:focus-within {
    box-shadow: inset 0 -1px 0 var(--accent);
  }
  .search-ico {
    color: var(--muted);
    display: inline-flex;
    flex: none;
  }
  .search-in {
    flex: 1;
    min-width: 0;
    border: none;
    background: transparent;
    color: var(--text);
    font-size: 0.8571rem;
    padding: 0;
  }
  .search-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
  }
  .search-in::placeholder {
    color: var(--muted);
  }
  .bulk-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 5px 10px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .bulk-count {
    font-size: 0.7857rem;
  }
  .scan-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 10px;
    border-top: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .foot-meta {
    display: inline-flex;
    align-items: center;
    gap: 10px;
    font-size: 0.7857rem;
    white-space: nowrap;
  }
</style>
