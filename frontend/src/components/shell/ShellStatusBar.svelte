<script lang="ts">
  import { onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import Icon from '../Icon.svelte';
  import { coreApi } from '../../lib/coreApi';
  import { logStore } from '../../lib/logStore.svelte';
  import type { ShellContext, StatusItemSpec } from '../../lib/moduleTypes';

  interface Props {
    left: StatusItemSpec[];
    right: StatusItemSpec[];
    ctx: ShellContext;
    logCollapsed?: boolean;
    logShortcut?: string;
    showLogToggle?: boolean;
    onToggleLogs?: () => void;
  }

  let {
    left,
    right,
    ctx,
    logCollapsed = true,
    logShortcut = 'Ctrl+`',
    showLogToggle = true,
    onToggleLogs,
  }: Props = $props();

  let windowCount = $state(1);
  onMount(() => {
    if (!coreApi.isDesktop()) return;
    let disposed = false;
    const refresh = () => {
      void coreApi
        .listOpenWindows()
        .then((list) => {
          if (!disposed && Array.isArray(list)) windowCount = list.length;
        })
        .catch(() => {});
    };
    refresh();
    const off = Events.On('shell:window-sync', refresh);
    return () => {
      disposed = true;
      off();
    };
  });

  const logs = $derived(logStore.items);
  const logCounts = $derived.by(() => {
    let err = 0;
    let warn = 0;
    for (let i = 0; i < logs.length; i++) {
      const lvl = logs[i].level;
      if (lvl === 'err') err++;
      else if (lvl === 'warn') warn++;
    }
    return { err, warn };
  });
</script>

{#snippet statusList(items: StatusItemSpec[])}
  {#each items as item (item.id)}
    {@const tone = item.tone?.(ctx) ?? 'muted'}
    {#if item.onClick}
      <button
        class="status-link"
        class:status-ok={tone === 'ok'}
        class:status-warn={tone === 'warn'}
        class:status-err={tone === 'err'}
        type="button"
        title={item.tooltip?.(ctx)}
        onclick={() => item.onClick?.(ctx)}
      >
        {item.label(ctx)}
      </button>
    {:else}
      <span
        class:status-ok={tone === 'ok'}
        class:status-warn={tone === 'warn'}
        class:status-err={tone === 'err'}
        title={item.tooltip?.(ctx)}
      >
        {item.label(ctx)}
      </span>
    {/if}
  {/each}
{/snippet}

<footer class="statusbar">
  <div class="status-group">
    {@render statusList(left)}
  </div>
  <div class="status-group">
    {@render statusList(right)}
    {#if windowCount > 1}
      <span
        class="status-win"
        title={`${windowCount} synchronized windows open`}
        aria-label={`${windowCount} synchronized windows open`}
      >
        {windowCount} windows
      </span>
    {/if}
    {#if showLogToggle && onToggleLogs}
      <button
        class="status-link status-logs"
        class:active={!logCollapsed}
        type="button"
        aria-expanded={!logCollapsed}
        aria-label={`Toggle system log drawer (${logs.length} entries)`}
        title={`Toggle system log drawer (${logShortcut})`}
        onclick={onToggleLogs}
      >
        <Icon name="logs" size={12} />
        <span>Logs <span class="status-count">({logs.length})</span></span>
        {#if logCounts.err > 0}
          <span class="status-err status-count">{logCounts.err} err</span>
        {/if}
        {#if logCounts.warn > 0}
          <span class="status-warn status-count">{logCounts.warn} warn</span>
        {/if}
      </button>
    {/if}
  </div>
</footer>

<style>
  .statusbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    height: var(--statusbar-h, 26px);
    padding: 0 12px;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
    font-family: var(--font-ui);
    font-size: 0.7857rem;
    color: var(--muted);
    overflow: hidden;
    white-space: nowrap;
  }
  .status-group {
    display: flex;
    align-items: center;
    gap: 14px;
    min-width: 0;
    overflow: hidden;
  }
  .status-group > * {
    flex: none;
  }
  .status-ok {
    color: var(--teal);
  }
  .status-warn {
    color: var(--accent);
  }
  .status-err {
    color: var(--red);
  }
  .status-link {
    font-family: var(--font-ui);
    font-size: 0.7857rem;
    color: inherit;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 20px;
    padding: 0 4px;
    border-radius: var(--radius-xs);
  }
  .status-link:hover,
  .status-link:focus-visible {
    color: var(--text);
    background: var(--surface-2);
  }
  .status-logs.active {
    color: var(--text);
    background: var(--surface-2);
  }
  .status-count {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
  }
  .status-win {
    font-family: var(--font-mono);
    color: var(--muted);
  }
  @media (max-width: 980px) {
    .status-group {
      gap: 10px;
    }
  }
</style>
