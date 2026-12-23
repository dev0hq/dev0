<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiTabs, type UiTabItem } from '../../components/ui';

  export type WorkspaceTab = 'database' | 'table' | 'data' | 'query' | 'er' | 'diff' | 'backups' | 'server';

  interface Props {
    value: WorkspaceTab;
    onValueChange: (tab: WorkspaceTab) => void;
    hasActive: boolean;
    activeDatabase?: string;
    activeTable?: string;
    objectCount?: number;
    rowCount?: number;
    erTableCount?: number;
    backupCount?: number;
    sqlLogCount?: number;
    sqlLogOpen?: boolean;
    onToggleSqlLog?: () => void;
  }

  let {
    value,
    onValueChange,
    hasActive,
    activeDatabase = '',
    activeTable = '',
    objectCount,
    rowCount,
    erTableCount,
    backupCount,
    sqlLogCount = 0,
    sqlLogOpen = false,
    onToggleSqlLog,
  }: Props = $props();

  const items = $derived<UiTabItem[]>([
    { id: 'database', label: 'Database', icon: 'database', count: objectCount || undefined },
    { id: 'table', label: 'Table', icon: 'sliders', disabled: !hasActive },
    { id: 'data', label: 'Data', icon: 'table', count: rowCount, disabled: !hasActive },
    { id: 'query', label: 'Query', icon: 'code', disabled: !hasActive },
    { id: 'er', label: 'ER', icon: 'git-branch', count: erTableCount || undefined, disabled: !hasActive },
    { id: 'diff', label: 'Diff', icon: 'layers', disabled: !hasActive },
    { id: 'backups', label: 'Backups', icon: 'archive', count: backupCount || undefined },
    { id: 'server', label: 'Server', icon: 'cpu', disabled: !hasActive },
  ]);
</script>

<nav class="ws-tabs-bar" aria-label="Database workspace views">
  <div class="ws-tabs-scroll">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Database workspace tabs"
      {items}
      {value}
      onValueChange={(next) => onValueChange(next as WorkspaceTab)}
    />
  </div>

  <div class="ws-tabs-right">
    {#if activeDatabase || activeTable}
      <div class="ws-crumb mono muted" title={[activeDatabase, activeTable].filter(Boolean).join(' / ')}>
        {#if activeDatabase}
          <span class="ws-crumb-seg truncate">{activeDatabase}</span>
        {/if}
        {#if activeDatabase && activeTable}
          <Icon name="chevron-right" size={11} />
        {/if}
        {#if activeTable}
          <span class="ws-crumb-seg ws-crumb-tbl truncate">{activeTable}</span>
        {/if}
      </div>
    {/if}

    {#if onToggleSqlLog}
      <UiButton
        variant={sqlLogOpen ? 'default' : 'ghost'}
        size="sm"
        icon="logs"
        ariaPressed={sqlLogOpen}
        onclick={onToggleSqlLog}
      >
        SQL Log ({sqlLogCount})
      </UiButton>
    {/if}
  </div>
</nav>

<style>
  .ws-tabs-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 36px;
    padding: 0 10px 0 4px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .ws-tabs-scroll {
    display: flex;
    align-items: stretch;
    min-width: 0;
    flex: 1;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .ws-tabs-scroll::-webkit-scrollbar {
    display: none;
  }
  .ws-tabs-scroll :global(.ui-tabs-list.variant-underline) {
    border-bottom: none;
  }
  .ws-tabs-right {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex: none;
    min-width: 0;
  }
  .ws-crumb {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 0.7857rem;
    max-width: 240px;
    min-width: 0;
  }
  .ws-crumb-seg {
    max-width: 112px;
  }
  .ws-crumb-tbl {
    color: var(--text-2);
    font-weight: 500;
  }
</style>
