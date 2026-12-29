<script lang="ts">
  import { UiButton, UiMetaRow } from '../../components/ui';
  import type { QueryResult } from '../../lib/types';
  import { MAX_SQL_TABS, type SqlTab } from './sqlUtils';

  interface Props {
    sqlTabs: SqlTab[];
    activeSqlTabId: string;
    activeDatabase?: string;
    paneLabel: string;
    draggingSQL: boolean;
    result: QueryResult | null;
    onSelectTab: (id: string) => void;
    onAddTab: () => void;
    onCloseTab: (id: string) => void;
    onRenameTab?: (id: string, title: string) => void;
  }

  let {
    sqlTabs,
    activeSqlTabId,
    activeDatabase = '',
    paneLabel,
    draggingSQL,
    result,
    onSelectTab,
    onAddTab,
    onCloseTab,
    onRenameTab,
  }: Props = $props();

  let editingTabId = $state('');
  let editingTabTitle = $state('');

  function commitRename() {
    if (editingTabId && onRenameTab && editingTabTitle.trim()) onRenameTab(editingTabId, editingTabTitle.trim());
    editingTabId = '';
  }
</script>

<div class="sql-strip flex-1 min-w-0" role="tablist" aria-label="SQL editor tabs">
  {#each sqlTabs as tab (tab.id)}
    {const active = $derived(tab.id === activeSqlTabId)}
    <div class={['sql-tab', { active: Boolean(active) }]}>
      {#if editingTabId === tab.id}
        <input
          class="ui-input tab-rename"
          aria-label="Rename SQL tab"
          bind:value={editingTabTitle}
          onblur={commitRename}
          onkeydown={(e) => {
            if (e.key === 'Enter') commitRename();
            if (e.key === 'Escape') editingTabId = '';
          }}
        />
      {:else}
        <button
          type="button"
          role="tab"
          class="tab-btn"
          aria-selected={active}
          title={onRenameTab ? 'Double-click to rename' : tab.title}
          onclick={() => onSelectTab(tab.id)}
          ondblclick={() => onRenameTab && ((editingTabId = tab.id), (editingTabTitle = tab.title))}
        >
          <span>{tab.title}</span>{#if tab.dirty}<span class="dirty-dot" aria-label="Unsaved changes"></span>{/if}
        </button>
      {/if}
      {#if sqlTabs.length > 1}
        <button type="button" class="tab-x" aria-label={`Close ${tab.title}`} onclick={() => onCloseTab(tab.id)}>
          ×
        </button>
      {/if}
    </div>
  {/each}
  {#if sqlTabs.length < MAX_SQL_TABS}
    <UiButton
      variant="icon"
      size="sm"
      icon="plus"
      title="New SQL tab (Ctrl+T)"
      ariaLabel="New SQL tab"
      onclick={onAddTab}
    />
  {/if}
  {#if activeDatabase}<span class="badge warn mono" title="Active database context">{activeDatabase}</span>{/if}
  {#if paneLabel}<span class={['pane-lbl mono', { muted: Boolean(!draggingSQL) }]}>{paneLabel}</span>{/if}
  {#if !draggingSQL && result}<UiMetaRow mono items={[`${result.rowCount} rows`, `${result.durationMs} ms`]} />{/if}
</div>

<style>
  .sql-strip {
    display: flex;
    align-items: center;
    gap: 4px;
    overflow-x: auto;
  }
  .sql-tab {
    display: inline-flex;
    align-items: center;
    border-radius: var(--radius-sm);
    border: 1px solid transparent;
    flex: none;
  }
  .sql-tab.active {
    background: var(--surface-2);
    border-color: var(--border);
  }
  .tab-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    border: none;
    background: transparent;
    color: var(--text-2);
    font-size: 0.7857rem;
    font-weight: 500;
    padding: 3px 7px;
    cursor: pointer;
    white-space: nowrap;
  }
  .sql-tab.active .tab-btn {
    color: var(--text);
    font-weight: 600;
  }
  .dirty-dot {
    width: 6px;
    height: 6px;
    border-radius: var(--radius-full);
    background: var(--accent);
    flex: none;
  }
  .tab-rename {
    height: var(--input-h-sm);
    padding: 0 5px;
    font-size: 0.7857rem;
    width: 112px;
  }
  .tab-x {
    border: none;
    background: transparent;
    color: var(--muted);
    padding: 0 5px 0 0;
    font-size: 0.8571rem;
    cursor: pointer;
    line-height: 1;
  }
  .tab-x:hover,
  .tab-x:focus-visible {
    color: var(--text);
  }
  .tab-x:focus-visible {
    outline: 2px solid var(--accent);
    border-radius: var(--radius-xs);
  }
  .pane-lbl {
    font-size: 0.7857rem;
    font-weight: 600;
    margin-left: 6px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
