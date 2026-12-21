<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiStatusDot, UiToolbar, type UiMenuItem } from '../../components/ui';

  interface Props {
    bindAddress: string;
    tld: string;
    runningCount: number;
    conflictCount: number;
    phpLabel: string;
    mailpitUnread: number;
    busy: string;
    hasInspectablePreset: boolean;
    showPHPPanel: boolean;
    allInstalledRunning: boolean;
    installedCount: number;
    moreMenuItems: UiMenuItem[];
    onOpenMailpit: () => void;
    onOpenPresetModal: () => void;
    onOpenRuntimesModal: () => void;
    onOpenJobsModal: () => void;
    onOpenInspectModal: () => void;
    onTogglePHPPanel: () => void;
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
    busy,
    hasInspectablePreset,
    showPHPPanel,
    allInstalledRunning,
    installedCount,
    moreMenuItems,
    onOpenMailpit,
    onOpenPresetModal,
    onOpenRuntimesModal,
    onOpenJobsModal,
    onOpenInspectModal,
    onTogglePHPPanel,
    onStopAll,
    onStartAll,
  }: Props = $props();
</script>

<UiToolbar title="Services">
  {#snippet meta()}
    <span class="meta-item" title="{bindAddress} · .{tld}">
      <UiStatusDot tone={runningCount > 0 ? 'ok' : 'idle'} label="{runningCount} running" />
    </span>
    <span class="meta-sep" aria-hidden="true">·</span>
    <span class="meta-item">
      <UiStatusDot
        tone={conflictCount > 0 ? 'err' : 'idle'}
        label="{conflictCount} conflict{conflictCount === 1 ? '' : 's'}"
      />
    </span>
    {#if phpLabel}
      <span class="meta-sep" aria-hidden="true">·</span>
      <span class="meta-item mono">PHP {phpLabel}</span>
    {/if}
    <span class="meta-sep" aria-hidden="true">·</span>
    <button
      class="meta-btn"
      type="button"
      title="Open Mailpit inbox"
      aria-label="Mailpit: {mailpitUnread} unread. Open inbox."
      onclick={onOpenMailpit}
    >
      <UiStatusDot tone={mailpitUnread > 0 ? 'warn' : 'idle'} />
      <span class="mono">{mailpitUnread}</span>
      <span>unread Mailpit</span>
    </button>
  {/snippet}

  {#snippet actions()}
    <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={onOpenPresetModal}>
      <Icon name="plus" size={13} />
      <span>Add Preset</span>
    </button>
    <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={onOpenRuntimesModal}>
      <Icon name="cpu" size={13} />
      <span>Runtimes</span>
    </button>
    <button class="btn btn-sm" type="button" onclick={onOpenJobsModal}>
      <Icon name="clock" size={13} />
      <span>Jobs</span>
    </button>
    {#if hasInspectablePreset}
      <button class="btn btn-sm" type="button" onclick={onOpenInspectModal}>
        <Icon name="search" size={13} />
        <span>Inspect</span>
      </button>
    {/if}
    <button
      class="btn btn-sm"
      class:php-open={showPHPPanel}
      type="button"
      aria-pressed={showPHPPanel}
      onclick={onTogglePHPPanel}
    >
      <Icon name="sliders" size={13} />
      <span>PHP ini</span>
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
  .meta-sep {
    color: var(--border-strong);
    flex: none;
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
  .php-open {
    background: var(--surface-2);
    border-color: var(--border-strong);
    color: var(--text);
  }
</style>
