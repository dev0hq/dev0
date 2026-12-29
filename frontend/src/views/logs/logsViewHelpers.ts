import { coreApi } from '../../lib/coreApi';
import type { LogEntry } from '../../lib/types';
import { formatEntriesAsJSONL, formatEntry, isEditableEventTarget } from './logsHelpers';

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

export interface LogsKeydownDeps {
  confirmClear: boolean;
  mode: 'buffer' | 'file';
  searchEl?: HTMLInputElement;
  selectedKey: string | null;
  expandedKey: string | null;
  displayedRows: Array<{ key: string; entry: LogEntry }>;
  onTogglePause: () => void;
  onStepSelection: (delta: number) => void;
  onSetExpandedKey: (next: string | null) => void;
  onSetSelectedKey: (next: string | null) => void;
  onToggleGrouped: () => void;
  onCopyContent: (text: string, label: string) => void;
}

export function handleLogsViewKeydown(e: KeyboardEvent, deps: LogsKeydownDeps): void {
  if (deps.confirmClear) return;
  const ctrl = e.ctrlKey || e.metaKey;
  if (ctrl && e.key.toLowerCase() === 'f' && deps.searchEl) {
    e.preventDefault();
    deps.searchEl.focus();
    deps.searchEl.select();
    return;
  }
  if (ctrl || e.altKey || isEditableEventTarget(e.target)) return;
  const key = e.key.toLowerCase();
  if (e.key === ' ' && deps.mode === 'buffer') {
    e.preventDefault();
    deps.onTogglePause();
  } else if (key === 'j' || e.key === 'ArrowDown') {
    e.preventDefault();
    deps.onStepSelection(1);
  } else if (key === 'k' || e.key === 'ArrowUp') {
    e.preventDefault();
    deps.onStepSelection(-1);
  } else if (e.key === 'Enter' && deps.selectedKey) {
    e.preventDefault();
    deps.onSetExpandedKey(deps.expandedKey === deps.selectedKey ? null : deps.selectedKey);
  } else if (key === 'g' && deps.mode === 'buffer') {
    e.preventDefault();
    deps.onToggleGrouped();
  } else if (key === 'c') {
    e.preventDefault();
    const row = deps.selectedKey ? deps.displayedRows.find((r) => r.key === deps.selectedKey) : null;
    if (row) deps.onCopyContent(formatEntry(row.entry), 'line');
    else if (deps.displayedRows.length > 0) {
      deps.onCopyContent(
        deps.displayedRows.map((r) => formatEntry(r.entry)).join('\n'),
        `${deps.displayedRows.length} line${deps.displayedRows.length === 1 ? '' : 's'}`,
      );
    }
  } else if (e.key === 'Escape' && deps.selectedKey) {
    deps.onSetSelectedKey(null);
  }
}
