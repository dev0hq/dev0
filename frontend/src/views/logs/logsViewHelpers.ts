import { coreApi } from '../../lib/coreApi';
import type { LogEntry } from '../../lib/types';
import { formatEntriesAsJSONL, formatEntry } from './logsHelpers';

export function computeAvailableSources(
  liveLogs: LogEntry[],
  pausedSnapshot: LogEntry[],
  activeSource: string,
): string[] {
  const set = new Set<string>();
  for (const e of liveLogs) if (e.source) set.add(e.source);
  for (const e of pausedSnapshot) if (e.source) set.add(e.source);
  if (activeSource !== 'all') set.add(activeSource);
  return Array.from(set).sort();
}

export function computeLogLevelCounts(entries: LogEntry[]): { err: number; warn: number } {
  let err = 0;
  let warn = 0;
  for (const e of entries) {
    if (e.level === 'err') err++;
    else if (e.level === 'warn') warn++;
  }
  return { err, warn };
}

export async function exportLogEntriesWithDialog(entries: LogEntry[], format: 'log' | 'jsonl'): Promise<string | null> {
  if (entries.length === 0) return null;
  const content = format === 'jsonl' ? formatEntriesAsJSONL(entries) : entries.map(formatEntry).join('\n');
  const filename = format === 'jsonl' ? 'dev0-logs.jsonl' : 'dev0-logs.log';
  const filterLabel = format === 'jsonl' ? 'JSON Lines' : 'Log files';
  const pattern = format === 'jsonl' ? '*.jsonl' : '*.log;*.txt';
  const saved = await coreApi.saveFileWithDialog('Export logs', filename, filterLabel, pattern, content);
  return saved ? `Exported ${entries.length} ${format === 'jsonl' ? 'JSONL' : 'lines'}` : null;
}

export function computeNextLogSelectionKey(
  keys: string[],
  selectedKey: string | null,
  delta: number,
): { nextKey: string; nextIdx: number } | null {
  if (keys.length === 0) return null;
  const cur = selectedKey ? keys.indexOf(selectedKey) : -1;
  const nextIdx = cur < 0 ? (delta > 0 ? 0 : keys.length - 1) : Math.max(0, Math.min(keys.length - 1, cur + delta));
  return { nextKey: keys[nextIdx], nextIdx };
}
