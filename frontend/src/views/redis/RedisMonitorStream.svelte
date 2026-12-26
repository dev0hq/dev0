<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiEmptyState, UiStatusDot } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import { isProdEnv } from '../../lib/prodEnv';
  import { redisApi, type RedisConnection } from '../../modules/redis/api';

  interface Props {
    conn: RedisConnection;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
      includeReadOnly?: boolean,
    ) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  interface MonitorLine {
    seq: number;
    timestamp: string;
    line: string;
  }

  const MAX_MONITOR_LINES = 200;

  let { conn, onGuardMutation, onLog }: Props = $props();

  let monitoring = $state(false);
  let monBusy = $state(false);
  let monPaused = $state(false);
  let monErr = $state('');
  let monLines = $state.raw<MonitorLine[]>([]);
  let monLineSeq = 0;
  let activeMonConnId = '';
  let lastConnId = '';
  let offMonitor: (() => void) | null = null;

  function stopMonitorSilent(targetId: string) {
    if (targetId) void redisApi.redisStopMonitor(targetId).catch(() => undefined);
  }

  $effect(() => {
    const id = conn.id;
    if (id !== lastConnId) {
      if (monitoring && activeMonConnId) {
        stopMonitorSilent(activeMonConnId);
        monitoring = false;
        activeMonConnId = '';
      }
      lastConnId = id;
      monLines = [];
      monErr = '';
      monPaused = false;
    }
  });

  onMount(() => {
    if (isDesktop('RedisAPI')) {
      offMonitor = Events.On('redis:monitor-line', (ev) => {
        const payload = ev.data as { connId?: string; line?: string; timestamp?: string } | null;
        if (!payload?.line || !activeMonConnId || payload.connId !== activeMonConnId || monPaused) return;
        const entry: MonitorLine = {
          seq: ++monLineSeq,
          timestamp: payload.timestamp ? payload.timestamp.slice(11, 23) : '',
          line: payload.line,
        };
        const next = [entry, ...monLines];
        monLines = next.length > MAX_MONITOR_LINES ? next.slice(0, MAX_MONITOR_LINES) : next;
      });
    }
  });

  onDestroy(() => {
    offMonitor?.();
    offMonitor = null;
    if (monitoring && activeMonConnId) stopMonitorSilent(activeMonConnId);
  });

  async function startMonitor(confirmProd: boolean) {
    if (monBusy) return;
    const connId = conn.id;
    monBusy = true;
    monErr = '';
    try {
      await redisApi.redisStartMonitor(connId, confirmProd);
      if (conn.id !== connId) {
        stopMonitorSilent(connId);
        return;
      }
      activeMonConnId = connId;
      monitoring = true;
      monPaused = false;
      onLog('redis', 'info', `Started bounded MONITOR on "${conn.label}" (auto-stops after 5 min)`);
    } catch (err) {
      if (conn.id === connId) monErr = String(err);
    } finally {
      monBusy = false;
    }
  }

  async function stopMonitor() {
    const targetId = activeMonConnId || conn.id;
    if (!targetId || monBusy) return;
    monBusy = true;
    monErr = '';
    try {
      await redisApi.redisStopMonitor(targetId);
      monitoring = false;
      activeMonConnId = '';
      onLog('redis', 'info', 'Stopped Redis MONITOR stream');
    } catch (err) {
      monErr = String(err);
    } finally {
      monBusy = false;
    }
  }

  function handleToggle() {
    if (monitoring) {
      void stopMonitor();
      return;
    }
    if (isProdEnv(conn.env)) {
      onGuardMutation(
        'Start MONITOR on production?',
        `MONITOR adds server overhead on "${conn.label}". Stream is redacted and auto-stops after 5 minutes.`,
        'Start MONITOR',
        startMonitor,
        true,
      );
      return;
    }
    void startMonitor(false);
  }
</script>

<div class="mon-col">
  <div class="wb-pane-head mon-head">
    <div class="row-gap-sm">
      <UiStatusDot tone={monitoring ? (monPaused ? 'warn' : 'ok') : 'off'} label="MONITOR" />
      <span class="mono muted meta-sm">{monLines.length}/{MAX_MONITOR_LINES}</span>
    </div>
    <div class="row-gap-sm">
      {#if monitoring}
        <UiButton size="sm" variant="ghost" ariaPressed={monPaused} onclick={() => (monPaused = !monPaused)}>
          {monPaused ? 'Resume' : 'Pause'}
        </UiButton>
      {/if}
      <UiButton size="sm" variant="ghost" disabled={monLines.length === 0} onclick={() => (monLines = [])}>
        Clear
      </UiButton>
      <UiButton
        size="sm"
        variant={monitoring ? 'danger' : 'primary'}
        icon={monitoring ? 'stop' : 'play'}
        loading={monBusy}
        disabled={monBusy}
        onclick={handleToggle}
      >
        {monitoring ? 'Stop' : 'Start'}
      </UiButton>
    </div>
  </div>
  {#if monErr}
    <div class="inline-banner err" role="alert">{monErr}</div>
  {/if}
  <div class="mon-note muted">Redacted command stream · 5-min auto-stop · capped at {MAX_MONITOR_LINES} lines</div>
  {#if monLines.length === 0}
    <UiEmptyState
      centered
      icon="terminal"
      title={monitoring ? 'Waiting for commands…' : 'Monitor idle'}
      description="Start MONITOR to watch live Redis commands on the active connection."
    />
  {:else}
    <div class="mon-feed mono">
      {#each monLines as item (item.seq)}
        <div class="mon-row">
          <span class="muted mon-ts">{item.timestamp}</span>
          <span class="mon-cmd">{item.line}</span>
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .mon-col {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow: hidden;
    background: var(--bg);
  }
  .mon-head {
    padding: 0 10px;
    gap: 8px;
    min-height: 36px;
    flex-wrap: wrap;
  }
  .meta-sm {
    font-size: 0.7857rem;
  }
  .mon-note {
    padding: 4px 10px;
    font-size: 0.7143rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
  }
  .mon-feed {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    font-size: 0.7857rem;
  }
  .mon-row {
    display: flex;
    gap: 8px;
    padding: 3px 10px;
    border-bottom: 1px solid var(--border);
  }
  .mon-ts {
    flex: none;
  }
  .mon-cmd {
    overflow-wrap: anywhere;
    min-width: 0;
  }
</style>
