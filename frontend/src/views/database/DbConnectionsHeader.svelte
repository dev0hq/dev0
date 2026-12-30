<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton } from '../../components/ui';
  import type { ConnGroupMode } from './dbConnGrouping';

  interface Props {
    totalCount: number;
    effectiveGroupMode: ConnGroupMode;
    showSystemDbs: boolean;
    connFilter: string;
    onSetGroupMode: (mode: ConnGroupMode) => void;
    onToggleShowSystemDbs?: () => void;
    onAddConnection: () => void;
  }

  let {
    totalCount,
    effectiveGroupMode,
    showSystemDbs,
    connFilter = $bindable(''),
    onSetGroupMode,
    onToggleShowSystemDbs,
    onAddConnection,
  }: Props = $props();

  const GROUP_MODES: Array<{ id: ConnGroupMode; icon: string; label: string }> = [
    { id: 'folder', icon: 'folder', label: 'Group by folder' },
    { id: 'env', icon: 'layers', label: 'Group by environment' },
    { id: 'flat', icon: 'logs', label: 'Flat list' },
  ];
</script>

<div class="wb-sidebar-head">
  <span class="sb-meta">Connections</span>
  <span class="mono sb-meta">{totalCount}</span>
  <span class="flex-1"></span>
  <div class="grp-toggle" role="group" aria-label="Group connections by">
    {#each GROUP_MODES as m (m.id)}
      <UiButton
        variant="icon"
        size="sm"
        icon={m.icon}
        iconSize={12}
        active={effectiveGroupMode === m.id}
        ariaPressed={effectiveGroupMode === m.id}
        title={m.label}
        ariaLabel={m.label}
        onclick={() => onSetGroupMode(m.id)}
      />
    {/each}
  </div>
  {#if onToggleShowSystemDbs}
    <UiButton
      variant="icon"
      size="sm"
      icon={showSystemDbs ? 'eye' : 'eye-off'}
      active={showSystemDbs}
      ariaPressed={showSystemDbs}
      title={showSystemDbs ? 'Hide system databases' : 'Show system databases'}
      ariaLabel={showSystemDbs ? 'Hide system databases' : 'Show system databases'}
      onclick={onToggleShowSystemDbs}
    />
  {/if}
  <UiButton
    variant="icon"
    size="sm"
    icon="plus"
    title="New connection"
    ariaLabel="New connection"
    onclick={onAddConnection}
  />
</div>

<div class="sb-search">
  <Icon name="search" size={13} />
  <input
    class="sb-search-in flex-1"
    type="text"
    aria-label="Filter connections"
    placeholder="Filter connections…"
    bind:value={connFilter}
  />
  {#if connFilter}
    <button class="btn-icon sm" type="button" aria-label="Clear filter" onclick={() => (connFilter = '')}>
      <Icon name="close" size={11} />
    </button>
  {/if}
</div>

<style>
  .sb-meta {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .sb-search {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 8px 0 10px;
    height: 32px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    color: var(--muted);
    flex: none;
  }
  .sb-search:focus-within {
    border-bottom-color: var(--accent);
    box-shadow: inset 0 -1px 0 var(--accent);
  }
  .sb-search-in {
    border: none;
    background: transparent;
    color: var(--text);
    font-size: 0.8571rem;
  }
  .sb-search-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
  }
  .grp-toggle {
    display: flex;
    align-items: center;
    gap: 1px;
    padding: 1px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
  }
</style>
