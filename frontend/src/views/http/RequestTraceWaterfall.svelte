<script lang="ts">
  import type { RequestTraceDetail } from '../../modules/http/api';

  interface Props {
    detail: RequestTraceDetail;
  }

  interface SpanRow {
    id: string;
    kind: 'http' | 'sql' | 'log' | 'mail';
    label: string;
    offsetMs: number;
    durationMs: number;
    meta: string;
    isError?: boolean;
  }

  let { detail }: Props = $props();

  const timeline = $derived.by(() => {
    const baseStart = detail.summary.startedAtMs || 0;
    const reqDur = Math.max(1, detail.summary.durationMs || 0);
    let maxEnd = reqDur;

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
      const start = baseStart > 0 && q.timestampMs > 0 ? q.timestampMs - baseStart : 0;
      const dur = Math.max(1, q.durationMs || 0);
      if (start + dur > maxEnd) maxEnd = start + dur;
      rows.push({
        id: `sql-${q.id}`,
        kind: 'sql',
        label: q.query.length > 56 ? `${q.query.slice(0, 56)}…` : q.query,
        offsetMs: Math.max(0, start),
        durationMs: dur,
        meta: `${q.durationMs} ms`,
        isError: Boolean(q.error),
      });
    }

    for (const entry of detail.logs ?? []) {
      const start = baseStart > 0 && entry.tsUnixMilli && entry.tsUnixMilli > 0 ? entry.tsUnixMilli - baseStart : 0;
      const clampedStart = Math.max(0, start);
      if (clampedStart > maxEnd) maxEnd = clampedStart;
      const lvl = entry.level.toLowerCase();
      rows.push({
        id: `log-${entry.id}`,
        kind: 'log',
        label: `${entry.source}: ${entry.message.length > 48 ? `${entry.message.slice(0, 48)}…` : entry.message}`,
        offsetMs: clampedStart,
        durationMs: 1,
        meta: `+${Math.round(clampedStart)} ms`,
        isError: lvl === 'err' || lvl === 'error' || lvl === 'fatal',
      });
    }

    for (const mail of detail.emails ?? []) {
      const parsed = mail.created ? Date.parse(mail.created) : NaN;
      const start = baseStart > 0 && Number.isFinite(parsed) ? parsed - baseStart : 0;
      const clampedStart = Math.max(0, start);
      if (clampedStart > maxEnd) maxEnd = clampedStart;
      rows.push({
        id: `mail-${mail.id}`,
        kind: 'mail',
        label: mail.subject || '(no subject)',
        offsetMs: clampedStart,
        durationMs: 1,
        meta: `+${Math.round(clampedStart)} ms`,
      });
    }

    const kindRank: Record<SpanRow['kind'], number> = { http: 0, sql: 1, log: 2, mail: 3 };
    rows.sort((a, b) => {
      if (a.offsetMs !== b.offsetMs) return a.offsetMs - b.offsetMs;
      if (kindRank[a.kind] !== kindRank[b.kind]) return kindRank[a.kind] - kindRank[b.kind];
      return a.id.localeCompare(b.id);
    });

    const totalMs = Math.max(1, maxEnd);
    return { totalMs, rows };
  });

  function barPct(offset: number, dur: number, total: number): { left: string; width: string } {
    const left = Math.min(98, Math.max(0, (offset / total) * 100));
    const rawW = (dur / total) * 100;
    const width = Math.min(100 - left, Math.max(1.5, rawW));
    return { left: `${left.toFixed(2)}%`, width: `${width.toFixed(2)}%` };
  }
</script>

<div class="wf-root" aria-label="Request trace waterfall">
  <div class="wf-axis mono muted">
    <span>0 ms</span>
    <span>{Math.round(timeline.totalMs / 2)} ms</span>
    <span>{Math.round(timeline.totalMs)} ms</span>
  </div>
  <div class="wf-rows">
    {#each timeline.rows as row (row.id)}
      {@const pos = barPct(row.offsetMs, row.durationMs, timeline.totalMs)}
      <div class="wf-row" class:wf-err={row.isError}>
        <div class="wf-label-col">
          <span class="wf-kind mono kind-{row.kind}">{row.kind.toUpperCase()}</span>
          <span class="wf-label truncate" title={row.label}>{row.label}</span>
        </div>
        <div class="wf-track-col">
          <svg class="wf-grid" viewBox="0 0 100 10" preserveAspectRatio="none" aria-hidden="true">
            <line x1="25" y1="0" x2="25" y2="10" stroke="var(--border)" stroke-width="0.4" />
            <line x1="50" y1="0" x2="50" y2="10" stroke="var(--border)" stroke-width="0.4" />
            <line x1="75" y1="0" x2="75" y2="10" stroke="var(--border)" stroke-width="0.4" />
          </svg>
          <span
            class="wf-bar bar-{row.kind}"
            class:bar-err={row.isError}
            style="left: {pos.left}; width: {pos.width};"
            title={`${row.label} (${row.meta})`}
          ></span>
        </div>
        <span class="wf-meta mono muted">{row.meta}</span>
      </div>
    {/each}
  </div>
</div>

<style>
  .wf-root {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    overflow: hidden;
  }
  .wf-axis {
    display: flex;
    justify-content: space-between;
    padding: 4px 10px 4px 236px;
    padding-right: 78px;
    font-size: 0.7143rem;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
  }
  .wf-rows {
    display: flex;
    flex-direction: column;
    max-height: 280px;
    overflow-y: auto;
  }
  .wf-row {
    display: grid;
    grid-template-columns: 224px minmax(120px, 1fr) 72px;
    align-items: center;
    gap: 8px;
    padding: 5px 8px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .wf-row:last-child {
    border-bottom: none;
  }
  .wf-label-col {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .wf-kind {
    font-size: 0.6429rem;
    font-weight: 700;
    min-width: 32px;
    flex: none;
    color: var(--text-2);
  }
  .kind-http {
    color: var(--accent);
  }
  .kind-sql {
    color: var(--teal);
  }
  .kind-mail {
    color: var(--text);
  }
  .wf-err .wf-kind {
    color: var(--red);
  }
  .wf-label {
    min-width: 0;
    flex: 1;
    color: var(--text);
  }
  .wf-track-col {
    position: relative;
    height: 14px;
    background: var(--bg-deep);
    border-radius: var(--radius-xs);
    overflow: hidden;
  }
  .wf-grid {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
  }
  .wf-bar {
    position: absolute;
    top: 2px;
    bottom: 2px;
    border-radius: var(--radius-xs);
    background: var(--accent);
  }
  .bar-sql {
    background: var(--teal);
  }
  .bar-log {
    background: var(--text-2);
  }
  .bar-mail {
    background: var(--accent);
  }
  .bar-err {
    background: var(--red);
  }
  .wf-meta {
    text-align: right;
    font-size: 0.7143rem;
    white-space: nowrap;
  }
</style>
