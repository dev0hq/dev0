<script lang="ts">
  import ConfirmModal from './ConfirmModal.svelte';
  import Icon from './Icon.svelte';
  import { logStore } from '../lib/logStore.svelte';

  interface Props {
    collapsed: boolean;
    shortcut?: string;
    onOpenLogs: () => void;
    onToggle: () => void;
    onClear?: () => void | Promise<void>;
    onResizeHeight?: (px: number) => void;
  }

  const MAX_DRAWER_LINES = 50;

  let { collapsed, shortcut = 'Ctrl+`', onOpenLogs, onToggle, onClear, onResizeHeight }: Props = $props();
  let confirmClear = $state(false);
  let dragging = $state(false);

  const logs = $derived(logStore.items);
  const counts = $derived.by(() => {
    let err = 0;
    let warn = 0;
    for (let i = 0; i < logs.length; i++) {
      const lvl = logs[i].level;
      if (lvl === 'err') err++;
      else if (lvl === 'warn') warn++;
    }
    return { err, warn };
  });
  const errCount = $derived(counts.err);
  const warnCount = $derived(counts.warn);
  const visibleLogs = $derived(logs.slice(0, MAX_DRAWER_LINES));

  function startResize(e: PointerEvent) {
    if (collapsed || !onResizeHeight) return;
    e.preventDefault();
    dragging = true;
    const startY = e.clientY;
    const drawerEl = (e.currentTarget as HTMLElement).closest('.log-drawer') as HTMLElement | null;
    const startHeight = drawerEl?.getBoundingClientRect().height ?? 160;

    const onMove = (ev: PointerEvent) => {
      const next = Math.min(360, Math.max(96, Math.round(startHeight + (startY - ev.clientY))));
      onResizeHeight(next);
    };
    const onUp = () => {
      dragging = false;
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onUp);
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onUp);
  }
</script>

<section class="log-drawer" aria-label="System log drawer">
  {#if !collapsed && onResizeHeight}
    <div
      class="resize-grip"
      class:dragging
      role="separator"
      aria-orientation="horizontal"
      aria-label="Resize system log drawer"
      onpointerdown={startResize}
    ></div>
  {/if}
  <div class="log-head">
    <button
      class="head-toggle"
      type="button"
      aria-expanded={!collapsed}
      onclick={onToggle}
      title={`Toggle system log drawer (${shortcut})`}
    >
      <span class="drawer-title">System log <span class="drawer-count">({logs.length})</span></span>
      {#if errCount > 0}
        <span class="badge red">{errCount} err</span>
      {/if}
      {#if warnCount > 0}
        <span class="badge warn">{warnCount} warn</span>
      {/if}
    </button>
    <div class="drawer-actions">
      {#if onClear && logs.length > 0 && !collapsed}
        <button
          class="btn-icon danger"
          type="button"
          title="Clear system log buffer"
          aria-label="Clear system log buffer"
          onclick={() => (confirmClear = true)}
        >
          <Icon name="trash" size={14} />
        </button>
      {/if}
      <button
        class="btn-icon"
        type="button"
        title="Open full Logs view"
        aria-label="Open full Logs view"
        onclick={onOpenLogs}
      >
        <Icon name="external" size={14} />
      </button>
      <button
        class="btn-icon"
        type="button"
        title={collapsed ? `Expand system log drawer (${shortcut})` : `Collapse system log drawer (${shortcut})`}
        aria-label={collapsed ? 'Expand system log drawer' : 'Collapse system log drawer'}
        aria-expanded={!collapsed}
        onclick={onToggle}
      >
        <Icon name={collapsed ? 'chevron-up' : 'chevron-down'} size={14} />
      </button>
    </div>
  </div>
  {#if !collapsed}
    <div class="log-lines">
      {#if logs.length === 0}
        <div class="log-empty muted">No system log entries yet.</div>
      {:else}
        {#each visibleLogs as entry (entry.id)}
          <div class="log-line">
            <span class="log-ts">{entry.ts}</span>
            <span class="log-svc">{entry.source}</span>
            <span class="log-msg {entry.level}">{entry.message}</span>
          </div>
        {/each}
        {#if logs.length > MAX_DRAWER_LINES}
          <div class="log-trunc muted">
            Showing latest {MAX_DRAWER_LINES} of {logs.length} entries.
            <button class="inline-link" type="button" onclick={onOpenLogs}>Open full Logs view</button>
          </div>
        {/if}
      {/if}
    </div>
  {/if}
</section>

<ConfirmModal
  open={confirmClear}
  title="Clear system log buffer?"
  message={`Clear all ${logs.length} log entries from the in-memory ring buffer? Log files on disk are kept.`}
  confirmLabel="Clear buffer"
  danger={true}
  onCancel={() => (confirmClear = false)}
  onConfirm={async () => {
    confirmClear = false;
    await onClear?.();
  }}
/>

<style>
  .log-drawer {
    grid-column: 2 / -1;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    min-height: 0;
    position: relative;
  }
  .resize-grip {
    height: 5px;
    width: 100%;
    cursor: ns-resize;
    position: absolute;
    top: -3px;
    left: 0;
    z-index: var(--z-sticky);
    touch-action: none;
  }
  .resize-grip:hover,
  .resize-grip.dragging {
    background: var(--accent-border);
  }
  .log-head {
    min-height: 40px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 4px 12px 4px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    font-family: var(--font-ui);
  }
  .head-toggle {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-height: 28px;
    text-align: left;
    color: var(--text);
    font-family: var(--font-ui);
  }
  .drawer-title {
    font-family: var(--font-ui);
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .drawer-count {
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    font-weight: 400;
    color: var(--muted);
  }
  .head-toggle:hover .drawer-title {
    color: var(--accent);
  }
  .drawer-actions {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  .log-lines {
    flex: 1;
    overflow-y: auto;
    padding: 6px 14px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.5;
  }
  .log-empty {
    padding: 8px 0;
    font-family: var(--font-ui);
    font-size: 0.9286rem;
  }
  .log-line {
    display: flex;
    gap: 12px;
  }
  .log-ts {
    color: var(--muted);
    flex: none;
  }
  .log-svc {
    color: var(--text-2);
    width: 82px;
    flex: none;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .log-msg {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .log-msg.ok {
    color: var(--teal);
  }
  .log-msg.warn {
    color: var(--accent);
  }
  .log-msg.err {
    color: var(--red);
  }
  .log-trunc {
    padding-top: 8px;
    font-family: var(--font-ui);
    font-size: 0.8571rem;
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .inline-link {
    color: var(--accent);
    font-size: 0.8571rem;
  }
  .inline-link:hover,
  .inline-link:focus-visible {
    text-decoration: underline;
  }
</style>
