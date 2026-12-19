import type { LogEntry } from './types';

const MAX_LOGS = 300;
const seenIds = new Set<number>();

let items = $state.raw<LogEntry[]>([]);

function rebuildSeen(next: LogEntry[]): void {
  seenIds.clear();
  for (let i = 0; i < next.length; i++) {
    seenIds.add(next[i].id);
  }
}

export const logStore = {
  get items(): LogEntry[] {
    return items;
  },
  replace(next: LogEntry[]): void {
    const capped = next.length > MAX_LOGS ? next.slice(0, MAX_LOGS) : next;
    items = capped;
    rebuildSeen(capped);
  },
  prepend(entry: LogEntry): void {
    if (seenIds.has(entry.id)) return;
    const next = items.length >= MAX_LOGS ? [entry, ...items.slice(0, MAX_LOGS - 1)] : [entry, ...items];
    seenIds.add(entry.id);
    if (items.length >= MAX_LOGS) {
      const evicted = items[MAX_LOGS - 1];
      if (evicted) seenIds.delete(evicted.id);
    }
    items = next;
  },
  prependBatch(batch: LogEntry[]): void {
    if (batch.length === 0) return;
    const fresh: LogEntry[] = [];
    for (let i = 0; i < batch.length; i++) {
      const entry = batch[i];
      if (!seenIds.has(entry.id)) {
        seenIds.add(entry.id);
        fresh.push(entry);
      }
    }
    if (fresh.length === 0) return;
    const combined = [...fresh, ...items];
    if (combined.length > MAX_LOGS) {
      for (let i = MAX_LOGS; i < combined.length; i++) {
        seenIds.delete(combined[i].id);
      }
      items = combined.slice(0, MAX_LOGS);
      return;
    }
    items = combined;
  },
  clear(): void {
    items = [];
    seenIds.clear();
  },
};
