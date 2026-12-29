import type { RequestTraceDetail } from '../../modules/http/api';

export type TraceSpanKind = 'http' | 'sql' | 'redis' | 'log' | 'mail';

export interface RedisActivityLike {
  id: string;
  timestampMs: number;
  connectionId?: string;
  command: string;
  durationMs: number;
  error?: string;
}

export interface TraceSpanRow {
  id: string;
  kind: TraceSpanKind;
  label: string;
  offsetMs: number;
  durationMs: number;
  meta: string;
  isError?: boolean;
  connId?: string;
  targetRef?: string;
}

export interface TraceSpanJumpTarget {
  kind: TraceSpanKind;
  action: 'db-explain' | 'redis-inspect';
  connId?: string;
  targetRef?: string;
}

export function normalizeSpanKind(raw: string): TraceSpanKind {
  return raw === 'http' || raw === 'sql' || raw === 'redis' || raw === 'log' || raw === 'mail' ? raw : 'log';
}

export function buildLocalTraceTimeline(
  detail: RequestTraceDetail & { redisCommands?: RedisActivityLike[] },
): { totalMs: number; rows: TraceSpanRow[] } {
  const baseStart = detail.summary.startedAtMs || 0;
  const reqDur = Math.max(1, detail.summary.durationMs || 0);
  let maxEnd = reqDur;
  const trunc = (s: string, n: number) => (s.length > n ? `${s.slice(0, n)}…` : s);

  const rows: TraceSpanRow[] = [
    {
      id: `http-${detail.summary.id}`,
      kind: 'http',
      label: `${detail.summary.method} ${detail.summary.host || ''}`.trim(),
      offsetMs: 0,
      durationMs: reqDur,
      meta: `${detail.summary.statusCode || 'ERR'} · ${reqDur} ms`,
      isError: detail.summary.statusCode >= 400 || detail.summary.statusCode === 0,
      targetRef: detail.summary.url,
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
      connId: q.connectionId || undefined,
      targetRef: q.query,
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
      connId: r.connectionId || undefined,
      targetRef: r.command,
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
      targetRef: mail.id,
    });
  }

  const rank: Record<TraceSpanKind, number> = { http: 0, sql: 1, redis: 2, log: 3, mail: 4 };
  rows.sort((a, b) => a.offsetMs - b.offsetMs || rank[a.kind] - rank[b.kind] || a.id.localeCompare(b.id));
  return { totalMs: Math.max(1, maxEnd), rows };
}

export function traceBarRect(offset: number, dur: number, total: number): { x: number; w: number } {
  const x = Math.min(98, Math.max(0, (offset / total) * 100));
  const w = Math.min(100 - x, Math.max(1.5, (dur / total) * 100));
  return { x, w };
}

export function canJumpTraceSpan(row: TraceSpanRow): boolean {
  return (row.kind === 'sql' || row.kind === 'redis') && Boolean(row.connId || row.targetRef);
}

export function makeTraceSpanJumpTarget(row: TraceSpanRow): TraceSpanJumpTarget {
  return {
    kind: row.kind,
    action: row.kind === 'sql' ? 'db-explain' : 'redis-inspect',
    connId: row.connId,
    targetRef: row.targetRef,
  };
}
