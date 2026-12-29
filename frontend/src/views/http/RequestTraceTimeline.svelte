<script lang="ts">
  import { httpApi, type RequestTraceDetail } from '../../modules/http/api';

  interface RedisActivityLike {
    id: string;
    timestampMs: number;
    command: string;
    durationMs: number;
    error?: string;
  }

  interface Props {
    detail: RequestTraceDetail & { redisCommands?: RedisActivityLike[] };
  }

  interface SpanRow {
    id: string;
    kind: 'http' | 'sql' | 'redis' | 'log' | 'mail';
    label: string;
    offsetMs: number;
    durationMs: number;
    meta: string;
    isError?: boolean;
  }

  let { detail }: Props = $props();
  let filterKind = $state<'all' | 'http' | 'sql' | 'redis' | 'log' | 'mail'>('all');
  let remoteTimeline = $state.raw<{ traceId: string; totalMs: number; rows: SpanRow[] } | null>(null);
  let loadErr = $state('');
  let fetchSeq = 0;

  $effect(() => {
    const traceId = detail.summary.id;
    if (!traceId) {
      remoteTimeline = null;
      return;
    }
    const seq = ++fetchSeq;
    loadErr = '';
    void httpApi
      .getRequestTraceTimeline(traceId)
      .then((res) => {
        if (seq !== fetchSeq) return;
        const rows: SpanRow[] = (res.spans ?? []).map((s) => ({
          id: s.id,
          kind: (['http', 'sql', 'redis', 'log', 'mail'].includes(s.kind) ? s.kind : 'log') as SpanRow['kind'],
          label: s.label,
          offsetMs: s.offsetMs,
          durationMs: s.durationMs,
          meta: s.meta,
          isError: Boolean(s.isError),
        }));
        remoteTimeline = { traceId, totalMs: Math.max(1, res.totalMs || 1), rows };
      })
      .catch((err) => {
        if (seq !== fetchSeq) return;
        remoteTimeline = null;
        loadErr = String(err);
      });
  });

  const timeline = $derived.by(() => {
    if (remoteTimeline && remoteTimeline.traceId === detail.summary.id) {
      return { totalMs: remoteTimeline.totalMs, rows: remoteTimeline.rows };
    }
    const baseStart = detail.summary.startedAtMs || 0;
    const reqDur = Math.max(1, detail.summary.durationMs || 0);
    let maxEnd = reqDur;
    const trunc = (s: string, n: number) => (s.length > n ? `${s.slice(0, n)}…` : s);

    const rows: SpanRow[] = [
      {
        id: `http-${detail.summary.id}`,
        kind: 'http',
        label: `${detail.summary.method} ${detail.summary.host || ''}`.trim(),
        offsetMs: 0,
        durationMs: reqDur,
        meta: `${detail.summary.statusCode || 'ERR'} · ${reqDur} ms`,
        isError: detail.summary.statusCode >= 400 || detail.summary.statusCode === 0,
      },
    ];

    for (const q of detail.sqlQueries ?? []) {
      const start = baseStart > 0 && q.timestampMs > baseStart ? q.timestampMs - baseStart : 0;
      const dur = Math.max(1, q.durationMs || 0);
      if (start + dur > maxEnd) maxEnd = start + dur;
      rows.push({
        id: `sql-${q.id}`,
        kind: 'sql',
        label: trunc(q.query, 58),
        offsetMs: start,
        durationMs: dur,
        meta: `${q.durationMs} ms`,
        isError: Boolean(q.error),
      });
    }

    for (const r of detail.redisCommands ?? []) {
      const start = baseStart > 0 && r.timestampMs > baseStart ? r.timestampMs - baseStart : 0;
      const dur = Math.max(1, r.durationMs || 0);
      if (start + dur > maxEnd) maxEnd = start + dur;
      rows.push({
        id: `redis-${r.id}`,
        kind: 'redis',
        label: trunc(r.command, 58),
        offsetMs: start,
        durationMs: dur,
        meta: `${r.durationMs} ms`,
        isError: Boolean(r.error),
      });
    }

    for (const entry of detail.logs ?? []) {
      const start = baseStart > 0 && (entry.tsUnixMilli ?? 0) > baseStart ? (entry.tsUnixMilli ?? 0) - baseStart : 0;
      if (start > maxEnd) maxEnd = start;
      const lvl = entry.level.toLowerCase();
      rows.push({
        id: `log-${entry.id}`,
        kind: 'log',
        label: `${entry.source}: ${trunc(entry.message, 48)}`,
        offsetMs: start,
        durationMs: 1,
        meta: `+${Math.round(start)} ms`,
        isError: lvl === 'err' || lvl === 'error' || lvl === 'fatal',
      });
    }

    for (const mail of detail.emails ?? []) {
      const parsed = mail.created ? Date.parse(mail.created) : NaN;
      const start = baseStart > 0 && Number.isFinite(parsed) && parsed > baseStart ? parsed - baseStart : 0;
      if (start > maxEnd) maxEnd = start;
      rows.push({
        id: `mail-${mail.id}`,
        kind: 'mail',
        label: trunc(mail.subject || '(no subject)', 56),
        offsetMs: start,
        durationMs: 1,
        meta: `+${Math.round(start)} ms`,
      });
    }

    const rank: Record<SpanRow['kind'], number> = { http: 0, sql: 1, redis: 2, log: 3, mail: 4 };
    rows.sort((a, b) => a.offsetMs - b.offsetMs || rank[a.kind] - rank[b.kind] || a.id.localeCompare(b.id));
    return { totalMs: Math.max(1, maxEnd), rows };
  });

  const visibleRows = $derived(
    filterKind === 'all' ? timeline.rows : timeline.rows.filter((r) => r.kind === filterKind),
  );

  function countKind(kind: SpanRow['kind']): number {
    return timeline.rows.filter((r) => r.kind === kind).length;
  }

  function barRect(offset: number, dur: number, total: number): { x: number; w: number } {
    const x = Math.min(98, Math.max(0, (offset / total) * 100));
    const w = Math.min(100 - x, Math.max(1.5, (dur / total) * 100));
    return { x, w };
  }
</script>

<div class="tl-root" aria-label="Unified request-to-data trace timeline">
  <div class="tl-filters">
    {#each ['all', 'http', 'sql', 'redis', 'log', 'mail'] as const as kind (kind)}
      {const count = $derived(kind === 'all' ? timeline.rows.length : countKind(kind))}
      <button
        type="button"
        class={['tl-pill mono', { active: Boolean(filterKind === kind) }]}
        onclick={() => (filterKind = kind)}
      >
        {kind.toUpperCase()} ({count})
      </button>
    {/each}
    <span class="tl-total mono muted" title={loadErr || undefined}>
      {Math.round(timeline.totalMs)} ms span{loadErr ? ' (local)' : ''}
    </span>
  </div>

  <div class="tl-axis mono muted">
    <span>0 ms</span>
    <span>{Math.round(timeline.totalMs / 2)} ms</span>
    <span>{Math.round(timeline.totalMs)} ms</span>
  </div>

  <div class="tl-rows">
    {#each visibleRows as row (row.id)}
      {const bar = $derived(barRect(row.offsetMs, row.durationMs, timeline.totalMs))}
      <div class={['tl-row', { 'tl-err': Boolean(row.isError) }]}>
        <div class="tl-label-col">
          <span class="tl-kind mono kind-{row.kind}">{row.kind.toUpperCase()}</span>
          <span class="tl-label truncate" title={row.label}>{row.label}</span>
        </div>
        <div class="tl-track-col">
          <svg class="tl-svg" viewBox="0 0 100 12" preserveAspectRatio="none" aria-hidden="true">
            <line x1="25" y1="0" x2="25" y2="12" stroke="var(--border)" stroke-width="0.35" />
            <line x1="50" y1="0" x2="50" y2="12" stroke="var(--border)" stroke-width="0.35" />
            <line x1="75" y1="0" x2="75" y2="12" stroke="var(--border)" stroke-width="0.35" />
            <rect
              x={bar.x}
              y="2.5"
              width={bar.w}
              height="7"
              rx="1"
              class={[`svg-bar bar-${row.kind}`, { 'bar-err': Boolean(row.isError) }]}
            />
          </svg>
        </div>
        <span class="tl-meta mono muted">{row.meta}</span>
      </div>
    {/each}
  </div>
</div>

<style>
  .tl-root {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    overflow: hidden;
  }
  .tl-filters {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    flex-wrap: wrap;
  }
  .tl-pill {
    border: 1px solid var(--border);
    border-radius: var(--radius-xs);
    background: var(--bg);
    color: var(--text-2);
    font-size: 0.6429rem;
    font-weight: 600;
    padding: 2px 6px;
    cursor: pointer;
  }
  .tl-pill.active {
    background: var(--surface-2);
    color: var(--text);
    border-color: var(--accent);
  }
  .tl-total {
    margin-left: auto;
    font-size: 0.7143rem;
  }
  .tl-axis {
    display: flex;
    justify-content: space-between;
    padding: 4px 78px 4px 236px;
    font-size: 0.7143rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
  }
  .tl-rows {
    display: flex;
    flex-direction: column;
    max-height: 300px;
    overflow-y: auto;
  }
  .tl-row {
    display: grid;
    grid-template-columns: 224px minmax(120px, 1fr) 72px;
    align-items: center;
    gap: 8px;
    padding: 5px 8px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .tl-row:last-child {
    border-bottom: none;
  }
  .tl-label-col {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .tl-kind {
    font-size: 0.6429rem;
    font-weight: 700;
    min-width: 36px;
    flex: none;
    color: var(--text-2);
  }
  .kind-http {
    color: var(--accent);
  }
  .kind-sql {
    color: var(--teal);
  }
  .kind-redis {
    color: var(--red);
  }
  .kind-mail {
    color: var(--text);
  }
  .tl-err .tl-kind {
    color: var(--red);
  }
  .tl-label {
    min-width: 0;
    flex: 1;
    color: var(--text);
  }
  .tl-track-col {
    height: 16px;
    background: var(--bg-deep);
    border-radius: var(--radius-xs);
    overflow: hidden;
  }
  .tl-svg {
    display: block;
    width: 100%;
    height: 100%;
  }
  .svg-bar {
    fill: var(--accent);
  }
  .bar-sql {
    fill: var(--teal);
  }
  .bar-redis {
    fill: var(--accent);
    opacity: 0.85;
  }
  .bar-log {
    fill: var(--text-2);
  }
  .bar-mail {
    fill: var(--text);
  }
  .bar-err {
    fill: var(--red);
  }
  .tl-meta {
    text-align: right;
    font-size: 0.7143rem;
    white-space: nowrap;
  }
</style>
