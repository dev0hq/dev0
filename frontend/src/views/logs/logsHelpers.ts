import type { UiMenuItem, UiTabItem } from '../../components/ui';
import type { LogEntry } from '../../lib/types';

export const MODE_TABS: UiTabItem[] = [
  { id: 'buffer', label: 'Events' },
  { id: 'file', label: 'File' },
];

export const LEVEL_ITEMS = [
  { value: 'all', label: 'All levels' },
  { value: 'err', label: 'Error' },
  { value: 'warn+', label: 'Warn+' },
  { value: 'warn', label: 'Warn only' },
  { value: 'ok', label: 'OK' },
  { value: 'info+', label: 'Info+' },
  { value: 'info', label: 'Info only' },
  { value: 'debug', label: 'Debug' },
];

export const MAX_MERGED_LOG_FILES = 8;

export function parseSeverityFilter(value: string): { level: string; minLevelMode: boolean } {
  if (value === 'warn+') return { level: 'warn', minLevelMode: true };
  if (value === 'info+') return { level: 'info', minLevelMode: true };
  return { level: value || 'all', minLevelMode: false };
}

export function formatSeverityFilter(level: string, minLevelMode: boolean): string {
  if (minLevelMode && (level === 'warn' || level === 'info')) return `${level}+`;
  return level || 'all';
}

export function isEditableEventTarget(target: EventTarget | null): boolean {
  if (!target || typeof target !== 'object') return false;
  const el = target as { tagName?: string; isContentEditable?: boolean; closest?: (sel: string) => unknown };
  const tag = (el.tagName || '').toUpperCase();
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (el.isContentEditable) return true;
  if (typeof el.closest === 'function' && el.closest('[contenteditable="true"], [role="textbox"]')) return true;
  return false;
}

export function formatEntriesAsJSONL(entries: LogEntry[]): string {
  return entries
    .map((entry) => {
      const rec: Record<string, unknown> = {
        ts: entry.ts,
        source: entry.source,
        level: entry.level,
        message: entry.message,
      };
      if (entry.tsUnixMilli) rec.tsUnixMilli = entry.tsUnixMilli;
      if (entry.fields && Object.keys(entry.fields).length > 0) rec.fields = entry.fields;
      if (entry.details) rec.details = entry.details;
      if (entry.fingerprint) rec.fingerprint = entry.fingerprint;
      return JSON.stringify(rec);
    })
    .join('\n');
}

export const CAP_ITEMS = [
  { value: '100', label: '100 lines' },
  { value: '300', label: '300 lines' },
  { value: '1000', label: '1000 lines' },
];

export const LEVEL_RANK: Record<string, number> = { debug: 0, info: 1, ok: 1, warn: 2, err: 3 };
export const MAX_REGEX_LEN = 256;

export interface CompiledLogFilter {
  q: string;
  lower: string;
  re: RegExp | null;
  invalidRegex: boolean;
  regexTooLong: boolean;
  regexErr: string;
}

export interface EntryMeta {
  rawText: string;
  lowerText: string;
  hashKey?: string;
  isJson?: boolean;
}

export interface LogDisplayRow {
  entry: LogEntry;
  key: string;
}

const entryMetaCache = new WeakMap<LogEntry, EntryMeta>();

export function hashString(input: string): string {
  let h = 2166136261;
  for (let i = 0; i < input.length; i++) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return (h >>> 0).toString(36);
}

export function fileBasename(p: string): string {
  return p.split(/[\\/]/).pop() || p;
}

export function levelTone(lvl: string): 'ok' | 'warn' | 'err' | 'idle' {
  if (lvl === 'err') return 'err';
  if (lvl === 'warn') return 'warn';
  if (lvl === 'ok') return 'ok';
  return 'idle';
}

export function getEntryMeta(e: LogEntry): EntryMeta {
  let meta = entryMetaCache.get(e);
  if (!meta) {
    const rawText = e.raw || e.message;
    meta = {
      rawText,
      lowerText: rawText.toLowerCase(),
    };
    entryMetaCache.set(e, meta);
  }
  return meta;
}

export function getEntryHashKey(e: LogEntry, meta: EntryMeta): string {
  if (!meta.hashKey) {
    meta.hashKey = `h-${hashString(`${e.id}|${e.ts}|${e.source}|${e.level}|${meta.rawText}|${e.details || ''}`)}`;
  }
  return meta.hashKey;
}

export function looksLikeJson(details: string): boolean {
  let i = 0;
  while (i < details.length && details.charCodeAt(i) <= 32) i++;
  if (i >= details.length) return false;
  const ch = details[i];
  return ch === '{' || ch === '[';
}

export function isJsonDetails(e: LogEntry): boolean {
  const details = e.details;
  if (!details) return false;
  const meta = getEntryMeta(e);
  if (meta.isJson !== undefined) return meta.isJson;
  let valid = false;
  if (looksLikeJson(details)) {
    try {
      JSON.parse(details);
      valid = true;
    } catch {
      valid = false;
    }
  }
  meta.isJson = valid;
  return valid;
}

export function formatDetails(entry: LogEntry, isJson: boolean): string {
  const raw = entry.details || '';
  if (!isJson || !raw) return raw;
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

export function formatEntry(entry: LogEntry): string {
  return entry.raw || `${entry.ts} [${entry.source}] ${entry.level}: ${entry.message}`;
}

export function compileLogFilter(debouncedSearch: string, useRegex: boolean): CompiledLogFilter {
  const q = debouncedSearch.trim();
  if (!q) {
    return { q: '', lower: '', re: null, invalidRegex: false, regexTooLong: false, regexErr: '' };
  }
  if (!useRegex) {
    return { q, lower: q.toLowerCase(), re: null, invalidRegex: false, regexTooLong: false, regexErr: '' };
  }
  if (q.length > MAX_REGEX_LEN) {
    return { q, lower: q.toLowerCase(), re: null, invalidRegex: false, regexTooLong: true, regexErr: '' };
  }
  try {
    return {
      q,
      lower: q.toLowerCase(),
      re: new RegExp(q, 'i'),
      invalidRegex: false,
      regexTooLong: false,
      regexErr: '',
    };
  } catch (err) {
    return {
      q,
      lower: q.toLowerCase(),
      re: null,
      invalidRegex: true,
      regexTooLong: false,
      regexErr: err instanceof Error ? err.message : String(err),
    };
  }
}

export interface FieldPredicate {
  key: string;
  value: string;
  token: string;
}

export function formatFieldToken(key: string, value: string): string {
  return `${key}=${value}`;
}

export function parseFieldPredicate(token: string): FieldPredicate | null {
  const idx = token.indexOf('=');
  if (idx <= 0) return null;
  const key = token.slice(0, idx).trim();
  const value = token.slice(idx + 1).trim();
  if (!key || !value) return null;
  return { key, value, token: `${key}=${value}` };
}

export function toggleFieldPredicate(current: string[], key: string, value: string): string[] {
  const token = formatFieldToken(key, value);
  if (current.includes(token)) {
    return current.filter((t) => t !== token);
  }
  return [...current, token];
}

export function computeVirtualWindow(
  totalCount: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight = 31,
  overscan = 12,
  maxMounted = 80,
): { startIdx: number; endIdx: number; topSpacerPx: number; bottomSpacerPx: number } {
  if (totalCount <= maxMounted) {
    return { startIdx: 0, endIdx: totalCount, topSpacerPx: 0, bottomSpacerPx: 0 };
  }
  const safeRowH = Math.max(16, rowHeight);
  const safeViewport = Math.max(safeRowH * 4, viewportHeight);
  const visibleCount = Math.ceil(safeViewport / safeRowH);
  const windowSize = Math.min(maxMounted, visibleCount + overscan * 2);
  const rawStart = Math.max(0, Math.floor(Math.max(0, scrollTop) / safeRowH) - overscan);
  const endIdx = Math.min(totalCount, rawStart + windowSize);
  const startIdx = Math.max(0, endIdx - windowSize);
  return {
    startIdx,
    endIdx,
    topSpacerPx: startIdx * safeRowH,
    bottomSpacerPx: Math.max(0, (totalCount - endIdx) * safeRowH),
  };
}

export interface ActiveLogBanner {
  tone: 'warn' | 'err' | 'info';
  text: string;
  actionKind?: 'loadFile' | 'refreshFiles' | 'refreshGroups' | 'refreshPresets' | 'stopWatch';
  actionLabel?: string;
}

export function resolveActiveLogBanner(opts: {
  mode: 'buffer' | 'file';
  groupedMode: boolean;
  compiledFilter: CompiledLogFilter;
  tailErr: string;
  listErr: string;
  groupErr: string;
  presetErr: string;
  watchedFile: string;
}): ActiveLogBanner | null {
  if (opts.compiledFilter.regexTooLong) {
    return { tone: 'warn', text: 'Regex exceeds 256 characters. Using plain substring match.' };
  }
  if (opts.compiledFilter.invalidRegex) {
    return {
      tone: 'warn',
      text: `Invalid regex${opts.compiledFilter.regexErr ? ` (${opts.compiledFilter.regexErr})` : ''}. Using plain substring match.`,
    };
  }
  if (opts.mode === 'file' && opts.tailErr) {
    return { tone: 'err', text: opts.tailErr, actionLabel: 'Retry', actionKind: 'loadFile' };
  }
  if (opts.mode === 'file' && opts.listErr) {
    return {
      tone: 'err',
      text: `Failed to list log files: ${opts.listErr}`,
      actionLabel: 'Retry',
      actionKind: 'refreshFiles',
    };
  }
  if (opts.mode === 'buffer' && opts.groupedMode && opts.groupErr) {
    return {
      tone: 'err',
      text: `Failed to group logs: ${opts.groupErr}`,
      actionLabel: 'Retry',
      actionKind: 'refreshGroups',
    };
  }
  if (opts.presetErr) {
    return {
      tone: 'err',
      text: `Presets error: ${opts.presetErr}`,
      actionLabel: 'Retry',
      actionKind: 'refreshPresets',
    };
  }
  if (opts.watchedFile) {
    return {
      tone: 'info',
      text: `Streaming ${fileBasename(opts.watchedFile)} into Events`,
      actionLabel: 'Stop stream',
      actionKind: 'stopWatch',
    };
  }
  return null;
}

export function filterLogEntries(
  baseEntries: LogEntry[],
  mode: 'buffer' | 'file',
  source: string,
  level: string,
  minLevelMode: boolean,
  filter: CompiledLogFilter,
  fieldPredicates: string[] = [],
): LogDisplayRow[] {
  const { q, lower, re } = filter;
  const parsedPredicates = fieldPredicates.map(parseFieldPredicate).filter((p): p is FieldPredicate => p !== null);
  const seen = new Map<string, number>();
  const out: LogDisplayRow[] = [];
  const wantRank = LEVEL_RANK[level] ?? -1;
  for (const e of baseEntries) {
    if (mode === 'buffer' && source !== 'all' && e.source !== source) continue;
    if (level !== 'all') {
      if (minLevelMode) {
        if ((LEVEL_RANK[e.level] ?? 0) < wantRank) continue;
      } else if (e.level !== level) {
        continue;
      }
    }
    const meta = getEntryMeta(e);
    if (parsedPredicates.length > 0) {
      let matchedAll = true;
      for (const pred of parsedPredicates) {
        const fieldVal = e.fields?.[pred.key];
        if (fieldVal !== undefined) {
          if (fieldVal.toLowerCase() !== pred.value.toLowerCase()) {
            matchedAll = false;
            break;
          }
        } else if (!meta.lowerText.includes(pred.token.toLowerCase())) {
          matchedAll = false;
          break;
        }
      }
      if (!matchedAll) continue;
    }
    if (q) {
      const fieldsText = e.fields
        ? Object.entries(e.fields)
            .map(([k, v]) => `${k}=${v}`)
            .join(' ')
        : '';
      const hay = [meta.rawText, e.details || '', fieldsText].filter(Boolean).join('\n');
      if (re) {
        if (!re.test(hay)) continue;
      } else if (!hay.toLowerCase().includes(lower)) {
        continue;
      }
    }
    const baseKey = mode === 'buffer' && e.id ? `id-${e.id}` : getEntryHashKey(e, meta);
    const count = (seen.get(baseKey) ?? 0) + 1;
    seen.set(baseKey, count);
    const key = count === 1 ? baseKey : `${baseKey}-${count}`;
    out.push({ entry: e, key });
  }
  return out;
}

export function buildLogMoreMenuItems(opts: {
  mode: 'buffer' | 'file';
  hasDisplayed: boolean;
  hasLiveLogs: boolean;
  onExport: (format: 'log' | 'jsonl') => void;
  onScroll: (edge: 'top' | 'bottom') => void;
  onRequestClear: () => void;
}): UiMenuItem[] {
  const items: UiMenuItem[] = [
    {
      id: 'export-log',
      label: 'Export .log…',
      icon: 'download',
      disabled: !opts.hasDisplayed,
      onSelect: () => opts.onExport('log'),
    },
    {
      id: 'export-jsonl',
      label: 'Export .jsonl…',
      icon: 'code',
      disabled: !opts.hasDisplayed,
      onSelect: () => opts.onExport('jsonl'),
    },
    { kind: 'separator', id: 'sep-nav' },
    { id: 'top', label: 'Jump to top', icon: 'arrow-up', onSelect: () => opts.onScroll('top') },
    { id: 'bottom', label: 'Jump to bottom', icon: 'arrow-down', onSelect: () => opts.onScroll('bottom') },
  ];
  if (opts.mode === 'buffer') {
    items.push(
      { kind: 'separator', id: 'sep-clear' },
      {
        id: 'clear',
        label: 'Clear buffer',
        icon: 'trash',
        danger: true,
        disabled: !opts.hasLiveLogs,
        onSelect: opts.onRequestClear,
      },
    );
  }
  return items;
}
