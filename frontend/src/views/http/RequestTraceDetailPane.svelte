<script lang="ts">
  import { UiButton, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import { httpApi, type RequestTraceDetail } from '../../modules/http/api';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import { downloadSpecFile } from './httpSpecHelpers';
  import { headerEntries, methodBadgeTone, statusTone } from './httpHelpers';

  interface Props {
    detail: RequestTraceDetail;
    isPinned?: boolean;
    onPinChange?: () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { detail, isPinned = false, onPinChange, onLog }: Props = $props();

  let activeTab = $state<'waterfall' | 'sql' | 'redis' | 'logs' | 'mail' | 'headers'>('waterfall');
  let timelineComp = $state.raw<typeof import('./RequestTraceTimeline.svelte').default | null>(null);
  let busyAction = $state(false);

  $effect(() => {
    if (activeTab === 'waterfall' && !timelineComp) {
      void import('./RequestTraceTimeline.svelte').then((mod) => {
        timelineComp = mod.default;
      });
    }
  });

  function normalizeHeaders(src?: Record<string, string | undefined>): Record<string, string> {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(src ?? {})) {
      if (typeof v === 'string') out[k] = v;
    }
    return out;
  }

  const redisCommands = $derived(
    (
      detail as unknown as {
        redisCommands?: Array<{ id: string; timestampMs: number; command: string; durationMs: number; error?: string }>;
      }
    ).redisCommands ?? [],
  );
  const reqHeaders = $derived(headerEntries(normalizeHeaders(detail.reqHeaders)));
  const respHeaders = $derived(headerEntries(normalizeHeaders(detail.respHeaders)));

  const tabs = $derived<UiTabItem[]>([
    { id: 'waterfall', label: 'Timeline' },
    { id: 'sql', label: 'SQL', count: detail.sqlQueries.length },
    { id: 'redis', label: 'Redis', count: redisCommands.length },
    { id: 'logs', label: 'Logs', count: detail.logs.length },
    { id: 'mail', label: 'Mail', count: detail.emails.length },
    { id: 'headers', label: 'Headers', count: reqHeaders.length + respHeaders.length },
  ]);

  async function togglePin() {
    if (busyAction) return;
    busyAction = true;
    try {
      if (isPinned) {
        await httpApi.unpinRequestTrace(detail.summary.id);
        onLog?.('trace', 'info', 'Unpinned request trace');
      } else {
        await httpApi.pinRequestTrace(detail.summary.id);
        onLog?.('trace', 'ok', 'Pinned request trace to SQLite');
      }
      onPinChange?.();
    } catch (err) {
      onLog?.('trace', 'err', String(err));
    } finally {
      busyAction = false;
    }
  }

  async function exportBundle() {
    if (busyAction) return;
    busyAction = true;
    try {
      const json = await httpApi.exportRequestTraceBundle(detail.summary.id);
      downloadSpecFile(detail.summary.id, json, '.dev0trace.json');
      onLog?.('trace', 'ok', `Exported ${detail.summary.id}.dev0trace.json`);
    } catch (err) {
      onLog?.('trace', 'err', String(err));
    } finally {
      busyAction = false;
    }
  }

  function levelTone(level: string): string {
    const low = level.toLowerCase();
    if (low === 'err' || low === 'error' || low === 'fatal') return 'err';
    if (low === 'warn' || low === 'warning') return 'warn';
    if (low === 'ok' || low === 'success') return 'ok';
    return 'info';
  }

  function formatTsMs(ms: number): string {
    if (!ms) return '';
    try {
      return new Date(ms).toISOString().slice(11, 23);
    } catch {
      return '';
    }
  }
</script>

<div class="td-root">
  <div class="td-summary">
    <div class="td-head-row">
      <span class="mono td-method tone-{methodBadgeTone(detail.summary.method)}">{detail.summary.method}</span>
      <span class="mono td-status tone-{statusTone(detail.summary.statusCode)}">
        {detail.summary.statusCode || 'ERR'}
      </span>
      <span class="mono muted td-meta">{detail.summary.durationMs} ms</span>
      <span class="mono muted td-meta">{detail.summary.capturedAt}</span>
    </div>
    <div class="mono td-url" title={detail.summary.url}>{detail.summary.url}</div>
    <div class="td-badges">
      <span class="td-chip mono">{detail.summary.host}</span>
      {#if detail.summary.requestId}
        <span class="td-chip mono">req:{detail.summary.requestId}</span>
      {/if}
      <span class="td-summary-actions">
        <UiButton size="sm" variant="ghost" disabled={busyAction} onclick={() => void togglePin()}>
          {isPinned ? 'Unpin' : 'Pin'}
        </UiButton>
        <UiButton size="sm" variant="ghost" icon="download" disabled={busyAction} onclick={() => void exportBundle()}>
          .dev0trace.json
        </UiButton>
      </span>
    </div>
  </div>

  <div class="td-tabs">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Trace correlation sections"
      items={tabs}
      value={activeTab}
      onValueChange={(v) => (activeTab = v as 'waterfall' | 'sql' | 'redis' | 'logs' | 'mail' | 'headers')}
    />
  </div>

  <div class="td-body">
    {#if activeTab === 'waterfall'}
      <div class="td-list">
        {#if timelineComp}
          {@const Timeline = timelineComp}
          <Timeline {detail} />
        {:else}
          <div class="muted td-meta">Loading timeline…</div>
        {/if}
      </div>
    {:else if activeTab === 'redis'}
      {#if redisCommands.length === 0}
        <UiEmptyState
          centered
          icon="database"
          title="No Redis commands"
          description="No Redis commands correlated within this request window."
        />
      {:else}
        <div class="td-list">
          {#each redisCommands as cmd (cmd.id)}
            <div class="td-card" class:has-err={Boolean(cmd.error)}>
              <div class="td-card-head mono">
                <span class="muted">{formatTsMs(cmd.timestampMs)}</span>
                <span class="td-dur">{cmd.durationMs} ms</span>
              </div>
              <pre class="td-code mono">{cmd.command}</pre>
              {#if cmd.error}
                <div class="td-err mono">{cmd.error}</div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    {:else if activeTab === 'sql'}
      {#if detail.sqlQueries.length === 0}
        <UiEmptyState
          centered
          icon="database"
          title="No SQL queries"
          description="No database queries correlated within this request window."
        />
      {:else}
        <div class="td-list">
          {#each detail.sqlQueries as q (q.id)}
            <div class="td-card" class:has-err={Boolean(q.error)}>
              <div class="td-card-head mono">
                <span class="muted">{formatTsMs(q.timestampMs)}</span>
                {#if q.database}
                  <span class="td-chip">{q.database}</span>
                {/if}
                <span class="td-dur">{q.durationMs} ms</span>
              </div>
              <pre class="td-code mono">{q.query}</pre>
              {#if q.error}
                <div class="td-err mono">{q.error}</div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    {:else if activeTab === 'logs'}
      {#if detail.logs.length === 0}
        <UiEmptyState
          centered
          icon="logs"
          title="No log entries"
          description="No application logs matched this request window."
        />
      {:else}
        <div class="td-list">
          {#each detail.logs as entry (entry.id)}
            <div class="td-card">
              <div class="td-card-head mono">
                <span class="muted">{entry.ts}</span>
                <span class="td-lvl lvl-{levelTone(entry.level)}">{entry.level}</span>
                <span class="td-chip">{entry.source}</span>
              </div>
              <div class="td-msg mono">{entry.message}</div>
              {#if entry.details}
                <pre class="td-code mono muted">{entry.details}</pre>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    {:else if activeTab === 'mail'}
      {#if detail.emails.length === 0}
        <UiEmptyState
          centered
          icon="mail"
          title="No Mailpit messages"
          description="No captured emails correlated within this request window."
        />
      {:else}
        <div class="td-list">
          {#each detail.emails as mail (mail.id)}
            <div class="td-card">
              <div class="td-card-head">
                <strong class="td-subject">{mail.subject || '(no subject)'}</strong>
                <span class="mono muted td-meta">{mail.created}</span>
              </div>
              <div class="mono muted td-mail-meta">{mail.from} → {mail.to}</div>
              {#if mail.snippet}
                <div class="td-msg">{mail.snippet}</div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    {:else}
      <div class="td-headers-wrap">
        <div class="td-hdr-title">Response Headers ({respHeaders.length})</div>
        <HttpHeadersList headers={respHeaders} emptyText="No response headers." />
        <div class="td-hdr-title">Request Headers ({reqHeaders.length})</div>
        <HttpHeadersList headers={reqHeaders} emptyText="No request headers." />
      </div>
    {/if}
  </div>
</div>

<style>
  .td-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }
  .td-summary {
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    display: flex;
    flex-direction: column;
    gap: 4px;
    flex: none;
  }
  .td-head-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .td-method,
  .td-status {
    font-size: 0.7857rem;
    font-weight: 700;
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-warn {
    color: var(--accent);
  }
  .tone-red {
    color: var(--red);
  }
  .tone-off {
    color: var(--text-2);
  }
  .td-meta {
    font-size: 0.7857rem;
  }
  .td-url {
    font-size: 0.8571rem;
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .td-badges {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .td-summary-actions {
    margin-left: auto;
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .td-chip {
    font-size: 0.7143rem;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--text-2);
    border: 1px solid var(--border);
  }
  .td-tabs {
    padding: 0 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .td-body {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    background: var(--bg-deep);
  }
  .td-list {
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .td-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .td-card.has-err {
    border-color: var(--red-border);
  }
  .td-card-head {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.7857rem;
    flex-wrap: wrap;
  }
  .td-dur {
    margin-left: auto;
    color: var(--accent);
    font-weight: 600;
  }
  .td-code {
    margin: 0;
    font-size: 0.7857rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    color: var(--text);
  }
  .td-err {
    font-size: 0.7857rem;
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .td-lvl {
    font-weight: 700;
    text-transform: uppercase;
    font-size: 0.7143rem;
  }
  .lvl-err {
    color: var(--red);
  }
  .lvl-warn {
    color: var(--accent);
  }
  .lvl-ok {
    color: var(--teal);
  }
  .lvl-info {
    color: var(--text-2);
  }
  .td-msg,
  .td-mail-meta {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .td-subject {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .td-headers-wrap {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 0;
  }
  .td-hdr-title {
    padding: 4px 12px;
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
</style>
