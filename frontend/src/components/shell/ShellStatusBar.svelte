<script lang="ts">
  import { onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import type { DaemonBridgeStatus } from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
  import Icon from '../Icon.svelte';
  import { coreApi, getDaemonOwnershipStatus, runtimeApi } from '../../lib/coreApi';
  import { logStore } from '../../lib/logStore.svelte';
  import type { ShellContext, StatusItemSpec } from '../../lib/moduleTypes';
  import type { ConnectionLockEntry, WindowState } from '../../lib/types';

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
  let syncState = $state.raw<WindowState | null>(null);
  let activeLocks = $state.raw<ConnectionLockEntry[]>([]);
  let locksLoaded = $state(false);
  let liveDaemon = $state.raw<DaemonBridgeStatus | null>(null);

  const WINDOW_LOCK_HEARTBEAT_MS = 10_000;
  const WINDOW_LOCK_LEASE_SEC = 30;

  onMount(() => {
    if (!coreApi.isDesktop()) return;
    let disposed = false;
    const probeDaemon = () => {
      void runtimeApi
        .probeDaemonStatus()
        .then((res) => {
          if (disposed || !res || typeof res !== 'object') return;
          liveDaemon = res;
        })
        .catch(() => {
          if (!disposed) liveDaemon = null;
        });
    };
    const refreshLocks = () => {
      void coreApi
        .listWindowConnectionLocks()
        .then((locks) => {
          if (!disposed && Array.isArray(locks)) {
            activeLocks = locks;
            locksLoaded = true;
          }
        })
        .catch(() => {
          // Retain last known lock list on transient IPC errors.
        });
    };
    const heartbeatOwnedLocks = () => {
      const ownLocks = activeLocks.filter((l) => l.windowId === 'main');
      for (const lock of ownLocks) {
        void coreApi.heartbeatWindowConnectionLock(lock.connId, lock.windowId, WINDOW_LOCK_LEASE_SEC).catch(() => {
          // Expired/released lock will be pruned on the next list refresh.
        });
      }
      refreshLocks();
    };
    const refresh = () => {
      void Promise.all([
        coreApi.listOpenWindows().catch(() => null),
        coreApi.getWindowSyncState().catch(() => null),
        coreApi.listWindowConnectionLocks().catch(() => null),
      ]).then(([list, state, locks]) => {
        if (disposed) return;
        if (Array.isArray(list)) windowCount = list.length;
        if (state) syncState = state;
        if (Array.isArray(locks)) {
          activeLocks = locks;
          locksLoaded = true;
        }
      });
      probeDaemon();
    };
    refresh();
    const timer = setInterval(probeDaemon, 15_000);
    const lockTimer = setInterval(heartbeatOwnedLocks, WINDOW_LOCK_HEARTBEAT_MS);
    const off = Events.On('shell:window-sync', refresh);
    const offV2 = Events.On('shell:window-state-v2', (event) => {
      if (disposed) return;
      const next = event?.data as WindowState | undefined;
      if (next && typeof next === 'object') {
        syncState = next;
        refreshLocks();
      } else {
        refresh();
      }
    });
    return () => {
      disposed = true;
      clearInterval(timer);
      clearInterval(lockTimer);
      off();
      offV2();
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

  const mailpitUnread = $derived(ctx.getData<number>('mailpitUnread', 0));
  const hasMailpitItem = $derived(right.some((item) => item.id === 'services-mailpit'));
  const daemonStatus = $derived(getDaemonOwnershipStatus(ctx.cfg));
  const daemonEnabled = $derived(liveDaemon ? liveDaemon.enabled : daemonStatus.enabled);
  const daemonReachable = $derived(liveDaemon?.reachable ?? false);
  const daemonTooltip = $derived.by(() => {
    if (liveDaemon) {
      if (liveDaemon.reachable) {
        const meta = [`dev0d ${liveDaemon.version ?? ''}`.trim()];
        if (liveDaemon.protocolVersion) meta.push(`ipc v${liveDaemon.protocolVersion}`);
        if (liveDaemon.pid) meta.push(`pid ${liveDaemon.pid}`);
        if (daemonStatus.activeCount > 0) meta.push(`owns: ${daemonStatus.ownedLabels.join(', ')}`);
        return `${meta.join(' · ')} (click to configure)`;
      }
      return `dev0d unreachable${liveDaemon.error ? `: ${liveDaemon.error}` : ''} (click to configure)`;
    }
    return daemonStatus.activeCount > 0
      ? `dev0d owns: ${daemonStatus.ownedLabels.join(', ')} (click to configure)`
      : 'dev0d daemon enabled (click to configure ownership)';
  });
  const lockCount = $derived(locksLoaded ? activeLocks.length : (syncState?.connectionLocks?.length ?? 0));
  const detachedCount = $derived(syncState?.detachedPanes?.length ?? 0);
  const showWindowBadge = $derived(windowCount > 1 || lockCount > 0 || detachedCount > 0);
  const windowBadgeText = $derived.by(() => {
    const parts: string[] = [];
    if (windowCount > 1) parts.push(`${windowCount} win`);
    if (detachedCount > 0) parts.push(`${detachedCount} detached`);
    if (lockCount > 0) parts.push(`${lockCount} lock${lockCount === 1 ? '' : 's'}`);
    return parts.join(' · ');
  });
  const windowBadgeTooltip = $derived.by(() => {
    const lines = [`Window sync v2: ${windowCount} open window${windowCount === 1 ? '' : 's'}`];
    if (syncState?.activeWorkspace) lines.push(`Workspace: ${syncState.activeWorkspace}`);
    if (syncState?.activeOverlay) lines.push(`Overlay: ${syncState.activeOverlay}`);
    if (detachedCount > 0) lines.push(`${detachedCount} detached pane${detachedCount === 1 ? '' : 's'}`);
    if (lockCount > 0) lines.push(`${lockCount} active connection lock${lockCount === 1 ? '' : 's'}`);
    if (syncState?.version) lines.push(`Rev v${syncState.version}`);
    return lines.join(' · ');
  });
</script>

{#snippet statusList(items: StatusItemSpec[])}
  {#each items as item (item.id)}
    {const tone = $derived(item.tone?.(ctx) ?? 'muted')}
    {#if item.onClick}
      <button
        class={[
          'status-link',
          {
            'status-ok': Boolean(tone === 'ok'),
            'status-warn': Boolean(tone === 'warn'),
            'status-err': Boolean(tone === 'err'),
          },
        ]}
        type="button"
        title={item.tooltip?.(ctx)}
        onclick={() => item.onClick?.(ctx)}
      >
        {item.label(ctx)}
      </button>
    {:else}
      <span
        class={{
          'status-ok': Boolean(tone === 'ok'),
          'status-warn': Boolean(tone === 'warn'),
          'status-err': Boolean(tone === 'err'),
        }}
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
    {#if daemonEnabled}
      <button
        class={[
          'status-link status-daemon',
          { 'status-ok': Boolean(daemonReachable), 'status-warn': Boolean(liveDaemon !== null && !daemonReachable) },
        ]}
        type="button"
        title={daemonTooltip}
        aria-label={daemonTooltip}
        onclick={() => ctx.selectView('settings')}
      >
        <Icon name="cpu" size={12} />
        <span>
          dev0d{#if liveDaemon && !daemonReachable}<span class="status-count">
              · offline
            </span>{:else if daemonStatus.activeCount > 0}<span class="status-count">
              · {daemonStatus.ownedLabels.join('/')}
            </span>{/if}
        </span>
      </button>
    {/if}
  </div>
  <div class="status-group">
    {@render statusList(right)}
    {#if mailpitUnread > 0 && !hasMailpitItem}
      <button
        class="status-link status-warn"
        type="button"
        title={`Open Mailpit (${mailpitUnread} unread)`}
        aria-label={`Open Mailpit (${mailpitUnread} unread)`}
        onclick={() => ctx.openModal('mailpit')}
      >
        <Icon name="mail" size={12} />
        <span>{mailpitUnread} unread</span>
      </button>
    {/if}
    {#if showWindowBadge}
      <span class="status-win" title={windowBadgeTooltip} aria-label={windowBadgeTooltip}>
        {windowBadgeText}
      </span>
    {/if}
    {#if showLogToggle && onToggleLogs}
      <button
        class={['status-link status-logs', { active: Boolean(!logCollapsed) }]}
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
  .status-daemon {
    font-family: var(--font-mono);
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
