<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiStatusDot, UiTabs, UiToolbar, type UiMenuItem } from '../../components/ui';

  interface Props {
    bindAddress: string;
    tld: string;
    runningCount: number;
    conflictCount: number;
    phpLabel: string;
    mailpitUnread: number;
    svcQuery: string;
    filteredCount: number;
    totalCount: number;
    busy: string;
    allInstalledRunning: boolean;
    installedCount: number;
    moreMenuItems: UiMenuItem[];
    viewMode?: 'table' | 'topology';
    onViewModeChange?: (mode: 'table' | 'topology') => void;
    onQueryChange: (value: string) => void;
    onOpenMailpit: () => void;
    onOpenPresetModal: () => void;
    onOpenRuntimesModal: () => void;
    onStopAll: () => void;
    onStartAll: () => void;
  }

  let {
    bindAddress,
    tld,
    runningCount,
    conflictCount,
    phpLabel,
    mailpitUnread,
    svcQuery,
    filteredCount,
    totalCount,
    busy,
    allInstalledRunning,
    installedCount,
    moreMenuItems,
    viewMode = 'table',
    onViewModeChange,
    onQueryChange,
    onOpenMailpit,
    onOpenPresetModal,
    onOpenRuntimesModal,
    onStopAll,
    onStartAll,
  }: Props = $props();

  const viewTabs = [
    { id: 'table', label: 'Table' },
    { id: 'topology', label: 'Topology' },
  ];
</script>

<UiToolbar title="Services">
  {#snippet meta()}
    <span class="meta-item" title="{bindAddress} · .{tld}">
      {#if runningCount > 0}
        <UiStatusDot tone="ok" label="{runningCount} running" />
      {:else}
        <span class="muted">0 running</span>
      {/if}
    </span>
    {#if conflictCount > 0}
      <span class="meta-item">
        <UiStatusDot tone="err" label="{conflictCount} conflict{conflictCount === 1 ? '' : 's'}" />
      </span>
    {/if}
    {#if phpLabel}
      <span class="meta-item mono">PHP {phpLabel}</span>
    {/if}
    {#if mailpitUnread > 0}
      <button
        class="meta-btn"
        type="button"
        title="Open Mailpit inbox"
        aria-label="Mailpit: {mailpitUnread} unread. Open inbox."
        onclick={onOpenMailpit}
      >
        <UiStatusDot tone="warn" />
        <span class="mono">{mailpitUnread}</span>
        <span>Mailpit</span>
      </button>
    {/if}
  {/snippet}

  {#snippet center()}
    {#if onViewModeChange}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Services view mode"
        items={viewTabs}
        value={viewMode}
        onValueChange={(next) => onViewModeChange(next as 'table' | 'topology')}
      />
    {/if}
    {#if viewMode === 'table'}
      <div class="svc-search-wrap">
        <span class="search-ico" aria-hidden="true"><Icon name="search" size={13} /></span>
        <input
          class="ui-input svc-search"
          type="search"
          aria-label="Filter services"
          placeholder="Filter services…"
          value={svcQuery}
          oninput={(e) => onQueryChange((e.currentTarget as HTMLInputElement).value)}
        />
        {#if svcQuery}
          <span class="mono muted filter-count">{filteredCount}/{totalCount}</span>
          <button class="btn-icon sm" type="button" aria-label="Clear filter" onclick={() => onQueryChange('')}>
            <Icon name="close" size={12} />
          </button>
        {/if}
      </div>
    {/if}
  {/snippet}

  {#snippet actions()}
    <button class="btn btn-sm btn-ghost" type="button" disabled={busy !== ''} onclick={onOpenPresetModal}>
      <Icon name="plus" size={13} />
      <span>Add Preset</span>
    </button>
    <button class="btn btn-sm btn-ghost" type="button" disabled={busy !== ''} onclick={onOpenRuntimesModal}>
      <Icon name="cpu" size={13} />
      <span>Runtimes</span>
    </button>
    {#if allInstalledRunning && runningCount > 0}
      <button class="btn btn-sm btn-primary" type="button" disabled={busy !== ''} onclick={onStopAll}>
        <Icon name="stop" size={12} />
        <span>Stop all</span>
      </button>
    {:else}
      <button
        class="btn btn-sm btn-primary"
        type="button"
        disabled={busy !== '' || installedCount === 0 || allInstalledRunning}
        onclick={onStartAll}
      >
        <Icon name="play" size={12} />
        <span>Start all</span>
      </button>
    {/if}
    <UiDropdownMenu
      triggerClass="btn-icon"
      triggerIcon="more-horizontal"
      triggerIconSize={15}
      align="end"
      ariaLabel="More service actions"
      items={moreMenuItems}
    />
  {/snippet}
</UiToolbar>

<style>
  .meta-item {
    display: inline-flex;
    align-items: center;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .meta-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 6px;
    margin: -2px -4px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .meta-btn:hover,
  .meta-btn:focus-visible {
    background: var(--surface-2);
    color: var(--text);
  }
  .svc-search-wrap {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    width: 220px;
    max-width: 100%;
    min-width: 120px;
  }
  .search-ico {
    position: absolute;
    left: 8px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .svc-search {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 8px 0 26px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .filter-count {
    font-size: 0.7857rem;
    white-space: nowrap;
    flex: none;
  }
</style>
