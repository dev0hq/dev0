import type { UiTabItem } from '../../components/ui';
import type { LogEntry } from '../../lib/types';

export const MODE_TABS: UiTabItem[] = [
  { id: 'buffer', label: 'Events' },
  { id: 'file', label: 'File' },
];

export const LEVEL_ITEMS = [
  { value: 'all', label: 'All levels' },
  { value: 'err', label: 'error' },
  { value: 'warn', label: 'warn' },
  { value: 'ok', label: 'ok' },
  { value: 'info', label: 'info' },
  { value: 'debug', label: 'debug' },
];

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

export function filterLogEntries(
  baseEntries: LogEntry[],
  mode: 'buffer' | 'file',
  source: string,
  level: string,
  minLevelMode: boolean,
  filter: CompiledLogFilter,
): LogDisplayRow[] {
  const { q, lower, re } = filter;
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
    if (q) {
      const hay = e.details ? `${meta.rawText}\n${e.details}` : meta.rawText;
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
