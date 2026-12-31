import type { CDCStatus, CDCEvent } from '../../modules/database/api';

export interface CDCLiveEvent extends CDCEvent {
  sessionId?: string;
  mode?: string;
}

export function formatCDCRow(row?: Record<string, unknown>): string {
  if (!row) return '—';
  const text = JSON.stringify(row);
  return text.length > 180 ? `${text.slice(0, 180)}…` : text;
}

export function opBadgeClass(op: string): string {
  if (op === 'insert') return 'badge mono ok';
  if (op === 'delete') return 'badge mono err';
  if (op === 'update') return 'badge mono warn';
  return 'badge mono';
}

export function mergeCDCEvents(existing: CDCEvent[], incoming: CDCEvent[], cap = 300): CDCEvent[] {
  if (!incoming || incoming.length === 0) return existing;
  const seen = new Set<string>();
  const combined: CDCEvent[] = [];
  for (const ev of incoming) {
    if (!ev || !ev.id) continue;
    const key = `${ev.seq}:${ev.id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    combined.push(ev);
  }
  for (const ev of existing) {
    if (!ev || !ev.id) continue;
    const key = `${ev.seq}:${ev.id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    combined.push(ev);
  }
  combined.sort((a, b) => b.seq - a.seq);
  return combined.length > cap ? combined.slice(0, cap) : combined;
}

export function cdcTransportLabel(status: CDCStatus | null): string {
  if (!status) return '';
  return status.viaDaemon ? 'daemon' : 'in-process';
}

export function cdcModeLabel(status: CDCStatus | null): string {
  if (!status) return '';
  if (status.mode) return status.mode;
  return status.source === 'redis_stream' ? 'stream' : 'poll';
}
