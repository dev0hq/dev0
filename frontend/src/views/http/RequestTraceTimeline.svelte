<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { httpApi, type RequestTraceDetail } from '../../modules/http/api';
  import { downloadSpecFile } from './httpSpecHelpers';
  import {
    buildLocalTraceTimeline,
    canJumpTraceSpan,
    makeTraceSpanJumpTarget,
    normalizeSpanKind,
    traceBarRect,
    type RedisActivityLike,
    type TraceSpanJumpTarget,
    type TraceSpanKind,
    type TraceSpanRow,
  } from './requestTraceTimelineHelper';

  interface Props {
    detail: RequestTraceDetail & { redisCommands?: RedisActivityLike[] };
    onJumpToSpan?: (target: TraceSpanJumpTarget) => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { detail, onJumpToSpan, onLog }: Props = $props();
  let filterKind = $state<'all' | TraceSpanKind>('all');
  let remoteTimeline = $state.raw<{ traceId: string; totalMs: number; rows: TraceSpanRow[] } | null>(null);
  let loadErr = $state('');
  let exporting = $state<'otlp' | 'chrome' | ''>('');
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
        const rows: TraceSpanRow[] = (res.spans ?? []).map((s) => ({
          id: s.id,
          kind: normalizeSpanKind(s.kind),
          label: s.label,
          offsetMs: s.offsetMs,
          durationMs: s.durationMs,
          meta: s.meta,
          isError: Boolean(s.isError),
          connId: s.connId || undefined,
          targetRef: s.targetRef || undefined,
        }));
        remoteTimeline = { traceId, totalMs: Math.max(1, res.totalMs || 1), rows };
      })
      .catch((err) => {
        if (seq !== fetchSeq) return;
        remoteTimeline = null;
        loadErr = String(err);
      });
  });

  const timeline = $derived(
    remoteTimeline && remoteTimeline.traceId === detail.summary.id
      ? { totalMs: remoteTimeline.totalMs, rows: remoteTimeline.rows }
      : buildLocalTraceTimeline(detail),
  );

  const visibleRows = $derived(
    filterKind === 'all' ? timeline.rows : timeline.rows.filter((r) => r.kind === filterKind),
  );

  function countKind(kind: TraceSpanKind): number {
    return timeline.rows.filter((r) => r.kind === kind).length;
  }

  function jumpToSpan(row: TraceSpanRow) {
    if (!canJumpTraceSpan(row)) return;
    const target = makeTraceSpanJumpTarget(row);
    if (onJumpToSpan) {
      onJumpToSpan(target);
    } else if (typeof window !== 'undefined') {
      window.dispatchEvent(new CustomEvent('dev0:trace-jump', { detail: target }));
    }
  }

  async function exportTrace(format: 'otlp' | 'chrome') {
    const traceId = detail.summary.id;
    if (!traceId || exporting) return;
    exporting = format;
    loadErr = '';
    try {
      const json =
        format === 'otlp'
          ? await httpApi.exportRequestTraceOTLP(traceId)
          : await httpApi.exportRequestTraceChrome(traceId);
      const ext = format === 'otlp' ? '.otlp.json' : '.chrome-trace.json';
      downloadSpecFile(traceId, json, ext);
      onLog?.('trace', 'ok', `Exported ${traceId}${ext}`);
    } catch (err) {
      loadErr = String(err);
      onLog?.('trace', 'err', String(err));
    } finally {
      exporting = '';
    }
  }
</script>

{#snippet spanInner(row: TraceSpanRow, bar: { x: number; w: number })}
  <span class="tl-label-col">
    <span class="tl-kind mono kind-{row.kind}">{row.kind.toUpperCase()}</span>
    <span class="tl-label truncate" title={row.targetRef || row.label}>{row.label}</span>
  </span>
  <span class="tl-track-col">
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
  </span>
  <span class="tl-meta mono muted">{row.meta}</span>
{/snippet}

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
    <div class="tl-actions">
      <UiButton
        size="sm"
        variant="ghost"
        icon="download"
        disabled={Boolean(exporting) || !detail.summary.id}
        onclick={() => void exportTrace('otlp')}
      >
        OTLP
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        icon="download"
        disabled={Boolean(exporting) || !detail.summary.id}
        onclick={() => void exportTrace('chrome')}
      >
        Chrome
      </UiButton>
      <span class="tl-total mono muted" title={loadErr || undefined}>
        {Math.round(timeline.totalMs)} ms{loadErr ? ' (!)' : ''}
      </span>
    </div>
  </div>

  <div class="tl-axis mono muted">
    <span>0 ms</span>
    <span>{Math.round(timeline.totalMs / 2)} ms</span>
    <span>{Math.round(timeline.totalMs)} ms</span>
  </div>

  <div class="tl-rows">
    {#each visibleRows as row (row.id)}
      {const bar = $derived(traceBarRect(row.offsetMs, row.durationMs, timeline.totalMs))}
      {#if canJumpTraceSpan(row)}
        <button
          type="button"
          class={['tl-row tl-jumpable', { 'tl-err': Boolean(row.isError) }]}
          title={row.kind === 'sql' ? 'Jump to DB EXPLAIN' : 'Jump to Redis key inspector'}
          onclick={() => jumpToSpan(row)}
        >
          {@render spanInner(row, bar)}
        </button>
      {:else}
        <div class={['tl-row', { 'tl-err': Boolean(row.isError) }]}>
          {@render spanInner(row, bar)}
        </div>
      {/if}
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
  .tl-actions {
    margin-left: auto;
    display: inline-flex;
    align-items: center;
    gap: 4px;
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
    font-size: 0.7143rem;
    padding-left: 4px;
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
    border: 0;
    border-bottom: 1px solid var(--border);
    background: transparent;
    width: 100%;
    text-align: left;
    font-size: 0.7857rem;
  }
  .tl-jumpable {
    cursor: pointer;
  }
  .tl-jumpable:hover {
    background: var(--surface-2);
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
