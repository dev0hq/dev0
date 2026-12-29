<script lang="ts">
  import { Call } from '@wailsio/runtime';
  import { UiButton, UiEmptyState } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';

  interface Props {
    connId?: string;
    table?: string;
    onLog?: (source: string, level: string, message: string) => void;
  }

  interface CDCEvent {
    id: string;
    seq: number;
    engine: string;
    table: string;
    op: string;
    pk?: string;
    row?: Record<string, unknown>;
    before?: Record<string, unknown>;
    capturedAtMs: number;
    source: string;
  }

  interface CDCStatus {
    sessionId: string;
    running: boolean;
    engine: string;
    table: string;
    source: string;
    lastVersion: number;
    lastCursor?: string;
    eventCount: number;
    buffered: number;
    droppedCount: number;
    truncated?: boolean;
    lastPollAtMs?: number;
    lastError?: string;
  }

  interface CDCPollResult {
    events: CDCEvent[];
    status: CDCStatus;
  }

  let { connId = '', table = '', onLog }: Props = $props();

  let targetTable = $state('');
  let pkColumn = $state('id');
  let cursorColumn = $state('');
  let pollIntervalMs = $state(1500);
  let redactSecrets = $state(true);
  let sessionId = $state('');
  let status = $state.raw<CDCStatus | null>(null);
  let events = $state.raw<CDCEvent[]>([]);
  let lastSeq = 0;
  let busy = $state(false);
  let errMsg = $state('');
  let timer: ReturnType<typeof setInterval> | null = null;

  $effect(() => {
    if (table && !targetTable) {
      targetTable = table;
    }
  });

  function clearTimer() {
    if (timer) {
      clearInterval(timer);
      timer = null;
    }
  }

  $effect(() => {
    return () => {
      clearTimer();
    };
  });

  async function callCDC<T>(method: string, ...args: unknown[]): Promise<T> {
    if (!isDesktop('DBAPI')) {
      throw new Error(`DBAPI.${method} requires desktop runtime`);
    }
    return Call.ByName(`github.com/dev0hq/dev0/internal/app.DBAPI.${method}`, ...args) as Promise<T>;
  }

  async function refreshEvents(sid: string) {
    if (!sid) return;
    try {
      const next = await callCDC<CDCEvent[]>('ListDBCDCEvents', sid, lastSeq, 200);
      if (next && next.length > 0) {
        lastSeq = next[next.length - 1].seq;
        events = [...next.slice().reverse(), ...events].slice(0, 300);
      }
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function startSession() {
    if (!connId || !targetTable.trim() || busy) return;
    busy = true;
    errMsg = '';
    try {
      const st = await callCDC<CDCStatus>('StartDBCDCSession', {
        connId,
        table: targetTable.trim(),
        pkColumn: pkColumn.trim(),
        cursorColumn: cursorColumn.trim(),
        pollIntervalMs: Math.max(250, Math.min(60000, Math.round(Number(pollIntervalMs) || 1500))),
        redactSecrets,
      });
      sessionId = st.sessionId;
      status = st;
      lastSeq = 0;
      events = [];
      clearTimer();
      timer = setInterval(() => void refreshEvents(sessionId), Math.max(500, pollIntervalMs));
      onLog?.('db', 'ok', `Started live CDC on ${st.table} (${st.source})`);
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
      const res = await callCDC<CDCPollResult>('PollDBCDCSession', sessionId);
      status = res.status;
      if (res.events && res.events.length > 0) {
        lastSeq = res.events[res.events.length - 1].seq;
        events = [...res.events.slice().reverse(), ...events].slice(0, 300);
      }
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function stopSession() {
    clearTimer();
    if (!sessionId) return;
    const sid = sessionId;
    busy = true;
    errMsg = '';
    try {
      await callCDC<void>('StopDBCDCSession', sid);
      onLog?.('db', 'info', `Stopped live CDC session ${sid}`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      sessionId = '';
      status = null;
      busy = false;
    }
  }

  function formatRow(row?: Record<string, unknown>): string {
    if (!row) return '—';
    const text = JSON.stringify(row);
    return text.length > 180 ? `${text.slice(0, 180)}…` : text;
  }

  function opBadgeClass(op: string): string {
    if (op === 'insert') return 'badge mono ok';
    if (op === 'delete') return 'badge mono err';
    if (op === 'update') return 'badge mono warn';
    return 'badge mono';
  }
</script>

<div class="cdc-root" aria-label="Live local CDC changes">
  <div class="cdc-bar">
    <span class="cdc-title">Live Changes (CDC)</span>
    <input
      class="ui-input mono cdc-in"
      type="text"
      bind:value={targetTable}
      placeholder="table name"
      aria-label="CDC table name"
    />
    <input
      class="ui-input mono cdc-sm"
      type="text"
      bind:value={pkColumn}
      placeholder="pk col"
      aria-label="CDC primary key column"
    />
    <input
      class="ui-input mono cdc-sm"
      type="text"
      bind:value={cursorColumn}
      placeholder="cursor (opt)"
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
        disabled={busy || !connId || !targetTable.trim()}
        onclick={() => void startSession()}
      >
        Watch
      </UiButton>
    {/if}
  </div>

  {#if status}
    <div class="cdc-meta mono muted">
      <span>{status.running ? 'watching' : 'stopped'} · {status.source} · {status.eventCount} event(s)</span>
      {#if status.lastCursor}<span>cursor: {status.lastCursor}</span>{/if}
      {#if status.droppedCount > 0}<span>dropped: {status.droppedCount}</span>{/if}
      {#if status.truncated}<span>snapshot capped at 5000 rows</span>{/if}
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
        description="Start a read-only local CDC watcher (SQLite data_version delta or SQL poll fallback) to stream row changes."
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
              <td class="cdc-payload">{formatRow(ev.row || ev.before)}</td>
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
  }
  .cdc-in {
    width: 140px;
    height: var(--input-h-sm);
  }
  .cdc-sm {
    width: 96px;
    height: var(--input-h-sm);
  }
  .cdc-ms {
    width: 72px;
    height: var(--input-h-sm);
  }
  .cdc-chk {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7143rem;
  }
  .cdc-meta {
    display: flex;
    align-items: center;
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
