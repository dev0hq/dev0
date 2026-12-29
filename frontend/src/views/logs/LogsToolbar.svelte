<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiStatusDot, UiTabs, UiToolbar, type UiMenuItem } from '../../components/ui';
  import { MODE_TABS } from './logsHelpers';

  interface Props {
    mode: 'buffer' | 'file';
    displayedCount: number;
    baseCount: number;
    paused: boolean;
    groupedMode: boolean;
    loadingFile: boolean;
    level: string;
    minLevelMode: boolean;
    errCount: number;
    warnCount: number;
    copyHint: string;
    moreMenuItems: UiMenuItem[];
    onModeChange: (next: 'buffer' | 'file') => void;
    onToggleSeverityQuick: (lvl: 'err' | 'warn') => void;
    onToggleGrouped: () => void;
    onTogglePause: () => void;
    onRefreshFiles: () => void;
    onCopyVisible: () => void;
  }

  let {
    mode,
    displayedCount,
    baseCount,
    paused,
    groupedMode,
    loadingFile,
    level,
    minLevelMode,
    errCount,
    warnCount,
    copyHint,
    moreMenuItems,
    onModeChange,
    onToggleSeverityQuick,
    onToggleGrouped,
    onTogglePause,
    onRefreshFiles,
    onCopyVisible,
  }: Props = $props();
</script>

<UiToolbar title="Logs">
  {#snippet meta()}
    <span class="mono meta-count">{displayedCount}/{baseCount}</span>
    {#if mode === 'buffer' && paused}
      <UiStatusDot tone="warn" label="Paused" />
    {/if}
    {#if errCount > 0}
      <button
        class={['meta-filter err', { active: Boolean(level === 'err' && !minLevelMode) }]}
        type="button"
        onclick={() => onToggleSeverityQuick('err')}
      >
        <UiStatusDot tone="err" /><span class="mono">{errCount} err</span>
      </button>
    {/if}
    {#if warnCount > 0}
      <button
        class={['meta-filter warn', { active: Boolean(level === 'warn' && !minLevelMode) }]}
        type="button"
        onclick={() => onToggleSeverityQuick('warn')}
      >
        <UiStatusDot tone="warn" /><span class="mono">{warnCount} warn</span>
      </button>
    {/if}
    {#if copyHint}
      <span class="mono copy-hint" role="status">{copyHint}</span>
    {/if}
  {/snippet}

  {#snippet center()}
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Log source mode"
      items={MODE_TABS}
      value={mode}
      onValueChange={(next) => {
        if (next === 'file' || next === 'buffer') onModeChange(next);
      }}
    />
  {/snippet}

  {#snippet actions()}
    {#if mode === 'buffer'}
      <button
        class={['btn btn-sm', { 'grouped-active': Boolean(groupedMode) }]}
        type="button"
        aria-pressed={groupedMode}
        title="Group repeated warnings and errors (g)"
        onclick={onToggleGrouped}
      >
        {#if groupedMode}<UiStatusDot tone="ok" />{/if}
        <span>Grouped</span>
      </button>
      <button
        class={['btn btn-sm', { 'paused-btn': Boolean(paused) }]}
        type="button"
        aria-pressed={paused}
        title="Pause or resume live events (Space)"
        onclick={onTogglePause}
      >
        {#if paused}<UiStatusDot tone="warn" />{:else}<Icon name="pause" size={12} />{/if}
        <span>{paused ? 'Resume' : 'Pause'}</span>
      </button>
    {:else}
      <button
        class="btn-icon"
        type="button"
        disabled={loadingFile}
        title="Refresh log files"
        aria-label="Refresh log files"
        onclick={onRefreshFiles}
      >
        <Icon name="refresh" size={14} />
      </button>
    {/if}
    <button
      class="btn-icon"
      type="button"
      disabled={displayedCount === 0}
      title="Copy visible lines (c)"
      aria-label="Copy visible lines"
      onclick={onCopyVisible}
    >
      <Icon name="copy" size={14} />
    </button>
    <UiDropdownMenu
      triggerClass="btn-icon"
      triggerIcon="more-horizontal"
      triggerIconSize={15}
      align="end"
      ariaLabel="More log actions"
      items={moreMenuItems}
    />
  {/snippet}
</UiToolbar>

<style>
  .meta-count {
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .meta-filter {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 1px 6px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .meta-filter:hover {
    background: var(--surface-2);
  }
  .meta-filter.err.active {
    background: var(--red-bg);
    color: var(--red);
  }
  .meta-filter.warn.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .copy-hint {
    font-size: 0.8571rem;
    color: var(--teal);
  }
  .paused-btn,
  .grouped-active {
    background: var(--surface-2);
    border-color: var(--border-strong);
    color: var(--text);
  }
</style>
