<script lang="ts">
  import { Events } from '@wailsio/runtime';
  import { onDestroy, onMount } from 'svelte';
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import { databaseApi, type CDCEvent, type CDCStatus } from '../../modules/database/api';
  import {
    cdcModeLabel,
    cdcTransportLabel,
    formatCDCRow,
    mergeCDCEvents,
    opBadgeClass,
    type CDCLiveEvent,
  } from './cdcHelpers';

  interface Props {
    connId?: string;
    table?: string;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { connId = '', table = '', onLog }: Props = $props();

  let connOptions = $state<UiSelectItem[]>([]);
  let selectedConnId = $state('');
  let targetTable = $state('');
  let streamKey = $state('');
  let pkColumn = $state('id');
  let cursorColumn = $state('');
  let pollIntervalMs = $state(1500);
  let redactSecrets = $state(true);
  let sessionId = $state('');
  let status = $state.raw<CDCStatus | null>(null);
  let activeSessions = $state.raw<CDCStatus[]>([]);
  let events = $state.raw<CDCEvent[]>([]);
  let lastSeq = 0;
  let lastConnId = '';
  let busy = $state(false);
  let errMsg = $state('');
  let timer: ReturnType<typeof setInterval> | null = null;
  let offCDCEvent: (() => void) | null = null;

  const effectiveConnId = $derived(connId || selectedConnId);

  function clearTimer() {
    if (timer) {
      clearInterval(timer);
      timer = null;
    }
  }

  function stopSessionSilent(sid: string) {
    if (!sid) return;
    void databaseApi.stopDBCDCSession(sid).catch(() => undefined);
  }

  async function refreshMeta() {
    try {
      const [conns, sessions] = await Promise.all([
        connId ? Promise.resolve([]) : databaseApi.listDBConnections().catch(() => []),
        databaseApi.listDBCDCSessions().catch(() => [] as CDCStatus[]),
      ]);
      if (!connId) {
        const items = conns.map((c) => ({ value: c.id, label: `${c.label || c.id} (${c.engine})` }));
        connOptions = items;
        if (!selectedConnId && items.length > 0) selectedConnId = items[0].value;
      }
      activeSessions = sessions;
    } catch {
      // Non-fatal metadata refresh.
    }
  }

  onMount(() => {
    if (isDesktop('DBAPI')) {
      offCDCEvent = Events.On('db:cdc-event', (ev) => {
        const payload = ev.data as CDCLiveEvent | null;
        if (!payload?.id || !sessionId) return;
        if (payload.sessionId && payload.sessionId !== sessionId) return;
        if (payload.seq > lastSeq) lastSeq = payload.seq;
        events = mergeCDCEvents(events, [payload], 300);
        if (status) {
          status = {
            ...status,
            eventCount: status.eventCount + 1,
            mode: payload.mode || status.mode,
          };
        }
      });
    }
  });

  $effect(() => {
    void refreshMeta();
  });

  $effect(() => {
    if (table && !targetTable) {
      targetTable = table;
    }
  });

  $effect(() => {
    const nextId = effectiveConnId;
    if (nextId !== lastConnId) {
      if (lastConnId && sessionId && !streamKey.trim()) {
        const prevSid = sessionId;
        clearTimer();
        sessionId = '';
        status = null;
        events = [];
        lastSeq = 0;
        stopSessionSilent(prevSid);
      }
      lastConnId = nextId;
    }
  });

  onDestroy(() => {
    offCDCEvent?.();
    offCDCEvent = null;
    clearTimer();
    if (sessionId) {
      const sid = sessionId;
      sessionId = '';
      stopSessionSilent(sid);
    }
  });

  async function refreshEvents(sid: string) {
    if (!sid) return;
    try {
      const next = await databaseApi.listDBCDCEvents(sid, lastSeq, 200);
      if (next && next.length > 0) {
        lastSeq = Math.max(lastSeq, next[next.length - 1].seq);
        events = mergeCDCEvents(events, next, 300);
      }
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function startSession() {
    const useRedisHook = streamKey.trim() !== '';
    if ((!useRedisHook && (!effectiveConnId || !targetTable.trim())) || busy) return;
    busy = true;
    errMsg = '';
    try {
      const interval = Math.max(250, Math.min(60000, Math.round(Number(pollIntervalMs) || 1500)));
      const st = await databaseApi.startDBCDCSession({
        connId: useRedisHook ? '' : effectiveConnId,
        table: useRedisHook ? streamKey.trim() : targetTable.trim(),
        streamKey: useRedisHook ? streamKey.trim() : undefined,
        pkColumn: pkColumn.trim(),
        cursorColumn: cursorColumn.trim(),
        pollIntervalMs: interval,
        redactSecrets,
      });
      sessionId = st.sessionId;
      status = st;
      lastSeq = 0;
      events = [];
      clearTimer();
      if (st.viaDaemon && isDesktop('DBAPI')) {
        void refreshEvents(st.sessionId);
      } else {
        timer = setInterval(() => void refreshEvents(sessionId), Math.max(500, interval));
      }
      activeSessions = await databaseApi.listDBCDCSessions().catch(() => [st]);
      onLog?.('db', 'ok', `Started live CDC on ${st.table} (${cdcTransportLabel(st)} · ${cdcModeLabel(st)})`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function pollNow() {
    if (!sessionId || busy) return;
    busy = true;
    errMsg = '';
    try {
      const res = await databaseApi.pollDBCDCSession(sessionId);
      status = res.status;
      if (res.events && res.events.length > 0) {
        lastSeq = Math.max(lastSeq, res.events[res.events.length - 1].seq);
        events = mergeCDCEvents(events, res.events, 300);
      }
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function stopSession(targetSid = sessionId) {
    if (!targetSid) return;
    const isCurrent = targetSid === sessionId;
    if (isCurrent) clearTimer();
    busy = true;
    errMsg = '';
    try {
      await databaseApi.stopDBCDCSession(targetSid);
      onLog?.('db', 'info', `Stopped live CDC session ${targetSid}`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      if (isCurrent) {
        sessionId = '';
        status = null;
      }
      activeSessions = await databaseApi.listDBCDCSessions().catch(() => []);
      busy = false;
    }
  }
</script>

<div class="cdc-root" aria-label="Live local CDC changes">
  <div class="cdc-bar">
    <span class="cdc-title">Live Changes (CDC)</span>
    {#if !connId}
      <UiSelect
        compact
        ariaLabel="CDC connection"
        items={connOptions}
        value={selectedConnId}
        onValueChange={(v) => (selectedConnId = v)}
        className="cdc-conn"
      />
    {/if}
    <input
      class="ui-input mono cdc-in"
      type="text"
      bind:value={targetTable}
      placeholder="table"
      aria-label="CDC table name"
    />
    <input
      class="ui-input mono cdc-in"
      type="text"
      bind:value={streamKey}
      placeholder="redis stream"
      aria-label="CDC Redis stream key"
    />
    <input
      class="ui-input mono cdc-sm"
      type="text"
      bind:value={pkColumn}
      placeholder="pk"
      aria-label="CDC primary key column"
    />
    <input
      class="ui-input mono cdc-sm"
      type="text"
      bind:value={cursorColumn}
      placeholder="cursor"
      aria-label="CDC cursor column"
    />
    <input
      class="ui-input mono cdc-ms"
      type="number"
      min="250"
      max="60000"
      bind:value={pollIntervalMs}
      aria-label="Poll interval ms"
    />
    <label class="cdc-chk muted mono">
      <input type="checkbox" bind:checked={redactSecrets} />
      Redact
    </label>
    {#if sessionId}
      <UiButton size="sm" variant="default" disabled={busy} onclick={() => void pollNow()}>Poll</UiButton>
      <UiButton size="sm" variant="default" disabled={busy} onclick={() => void stopSession()}>Stop</UiButton>
    {:else}
      <UiButton
        size="sm"
        variant="primary"
        icon="play"
        disabled={busy || (!streamKey.trim() && (!effectiveConnId || !targetTable.trim()))}
        onclick={() => void startSession()}
      >
        Watch
      </UiButton>
    {/if}
  </div>

  {#if status || activeSessions.length > 0}
    <div class="cdc-meta mono muted">
      {#if status}
        <span class={status.viaDaemon ? 'badge mono ok' : 'badge mono'}>{cdcTransportLabel(status)}</span>
        <span class="badge mono" title={status.fallbackReason || status.source}>{cdcModeLabel(status)}</span>
        <span>{status.running ? 'watching' : 'stopped'} · {status.source} · {status.eventCount} event(s)</span>
        {#if status.lastCursor}<span>cursor: {status.lastCursor}</span>{/if}
        {#if status.droppedCount > 0}<span>dropped: {status.droppedCount}</span>{/if}
        {#if status.truncated}<span>snapshot capped at 5000 rows</span>{/if}
      {/if}
      <span>sessions: {activeSessions.length}</span>
    </div>
  {/if}

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  <div class="cdc-body">
    {#if events.length === 0}
      <UiEmptyState
        centered
        icon="zap"
        title="No live change events yet"
        description="Start a read-only local CDC watcher (SQLite data_version delta, SQL poll fallback, or Redis stream hook) to stream row changes."
      />
    {:else}
      <table class="cdc-table mono">
        <thead>
          <tr>
            <th>Seq</th>
            <th>Op</th>
            <th>PK</th>
            <th>Payload</th>
          </tr>
        </thead>
        <tbody>
          {#each events as ev (ev.id)}
            <tr>
              <td>{ev.seq}</td>
              <td><span class={opBadgeClass(ev.op)}>{ev.op}</span></td>
              <td>{ev.pk || '—'}</td>
              <td class="cdc-payload">{formatCDCRow(ev.row || ev.before)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
</div>

<style>
  .cdc-root,
  .cdc-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .cdc-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .cdc-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
    margin-right: 4px;
    white-space: nowrap;
    flex-shrink: 0;
  }
  :global(.cdc-conn) {
    width: 148px;
    flex-shrink: 0;
  }
  .cdc-in {
    flex: 1 1 108px;
    min-width: 96px;
    height: var(--input-h-sm);
    padding: 0 7px;
  }
  .cdc-sm {
    flex: 0 1 88px;
    min-width: 76px;
    height: var(--input-h-sm);
    padding: 0 7px;
  }
  .cdc-ms {
    width: 66px;
    flex-shrink: 0;
    height: var(--input-h-sm);
    padding: 0 7px;
  }
  .cdc-chk {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7143rem;
    white-space: nowrap;
    flex-shrink: 0;
  }
  .cdc-meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 12px;
    padding: 4px 10px;
    font-size: 0.7143rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .cdc-body {
    overflow: auto;
    background: var(--bg-deep);
  }
  .cdc-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.7857rem;
  }
  .cdc-table th,
  .cdc-table td {
    text-align: left;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    vertical-align: top;
  }
  .cdc-table th {
    position: sticky;
    top: 0;
    background: var(--surface);
    color: var(--text-2);
    font-weight: 600;
  }
  .cdc-payload {
    max-width: 520px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
