import type { UiSelectItem, UiTabItem } from '../../components/ui';

export const VIEWER_PREVIEW_LIMIT = 64 * 1024;
export const MAX_CLI_HISTORY = 50;

export const READ_ONLY_REDIS_CMDS = new Set([
  'GET',
  'MGET',
  'EXISTS',
  'TYPE',
  'TTL',
  'PTTL',
  'STRLEN',
  'GETRANGE',
  'SUBSTR',
  'HGET',
  'HMGET',
  'HGETALL',
  'HKEYS',
  'HVALS',
  'HLEN',
  'HEXISTS',
  'HSTRLEN',
  'LLEN',
  'LRANGE',
  'LINDEX',
  'SCARD',
  'SMEMBERS',
  'SISMEMBER',
  'SMISMEMBER',
  'ZCARD',
  'ZRANGE',
  'ZREVRANGE',
  'ZRANGEBYSCORE',
  'ZSCORE',
  'ZCOUNT',
  'ZRANK',
  'ZREVRANK',
  'SCAN',
  'HSCAN',
  'SSCAN',
  'ZSCAN',
  'DBSIZE',
  'INFO',
  'PING',
  'TIME',
  'OBJECT',
  'ECHO',
  'COMMAND',
  'PFCOUNT',
  'GEOPOS',
  'GEODIST',
  'XLEN',
  'XRANGE',
  'XREVRANGE',
  'XINFO',
  'BITCOUNT',
  'BITPOS',
  'GETBIT',
]);

export const KEY_TYPE_OPTIONS: UiSelectItem[] = [
  { value: 'all', label: 'All types' },
  { value: 'string', label: 'string' },
  { value: 'hash', label: 'hash' },
  { value: 'list', label: 'list' },
  { value: 'set', label: 'set' },
  { value: 'zset', label: 'zset' },
  { value: 'stream', label: 'stream' },
];

export const MODE_OPTIONS: UiSelectItem[] = [
  { value: 'standalone', label: 'Standalone' },
  { value: 'sentinel', label: 'Sentinel' },
  { value: 'cluster', label: 'Cluster' },
];

export const ENV_OPTIONS: UiSelectItem[] = [
  { value: 'local', label: 'local' },
  { value: 'staging', label: 'staging' },
  { value: 'production', label: 'production' },
];

export const TLS_OPTIONS: UiSelectItem[] = [
  { value: '', label: 'auto' },
  { value: 'disable', label: 'disable' },
  { value: 'skip-verify', label: 'skip-verify' },
  { value: 'require', label: 'require' },
  { value: 'verify-ca', label: 'verify-ca' },
  { value: 'verify-full', label: 'verify-full' },
];

export const INSPECTOR_TABS: UiTabItem[] = [
  { id: 'value', label: 'Value', icon: 'code' },
  { id: 'console', label: 'Console', icon: 'terminal' },
  { id: 'streams', label: 'Streams', icon: 'layers' },
  { id: 'prob', label: 'HLL / Bitmap', icon: 'hash' },
  { id: 'pubsub', label: 'Pub/Sub', icon: 'zap' },
];

const TTL_NONE = { text: 'no TTL', cls: 'off' } as const;
const TTL_EXPIRED = { text: 'expired/missing', cls: 'red' } as const;
const TTL_SUBSEC = { text: '<1s', cls: 'warn' } as const;
const ttlCache = new Map<number, { text: string; cls: string }>();

export type RedisInspectorTab = 'value' | 'console' | 'streams' | 'prob' | 'pubsub';
export type RedisStringViewMode = 'json' | 'hex' | 'raw';
export type RedisCollectionType = 'hash' | 'list' | 'set' | 'zset';

export const STRING_VIEW_TABS: UiTabItem[] = [
  { id: 'json', label: 'JSON' },
  { id: 'hex', label: 'Hex' },
  { id: 'raw', label: 'Raw' },
];

export function isCollectionType(t: string): t is RedisCollectionType {
  return t === 'hash' || t === 'list' || t === 'set' || t === 'zset';
}

const HEX_BYTES_LIMIT = 16 * 1024;
const utf8Encoder = new TextEncoder();

export function formatHexDump(input: string, maxBytes = HEX_BYTES_LIMIT): string {
  const bytes = utf8Encoder.encode(input);
  const limit = Math.min(bytes.length, maxBytes);
  const lines: string[] = [];
  for (let offset = 0; offset < limit; offset += 16) {
    const addr = offset.toString(16).padStart(8, '0');
    const hexLeft: string[] = [];
    const hexRight: string[] = [];
    let ascii = '';
    for (let i = 0; i < 16; i++) {
      const idx = offset + i;
      if (idx < limit) {
        const b = bytes[idx];
        const h = b.toString(16).padStart(2, '0');
        if (i < 8) hexLeft.push(h);
        else hexRight.push(h);
        ascii += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.';
      } else {
        if (i < 8) hexLeft.push('  ');
        else hexRight.push('  ');
        ascii += ' ';
      }
    }
    lines.push(`${addr}  ${hexLeft.join(' ')}  ${hexRight.join(' ')}  |${ascii}|`);
  }
  if (bytes.length > limit) {
    lines.push(`… (hex dump truncated at ${limit} of ${bytes.length} bytes)`);
  }
  return lines.join('\n');
}

export function formatStringDisplay(
  raw: string,
  mode: RedisStringViewMode,
): { text: string; lang: 'json' | 'text'; invalidJson: boolean; truncated: boolean } {
  const truncated = raw.length > VIEWER_PREVIEW_LIMIT;
  const bounded = truncated ? raw.slice(0, VIEWER_PREVIEW_LIMIT) : raw;
  if (mode === 'hex') {
    return { text: formatHexDump(bounded), lang: 'text', invalidJson: false, truncated };
  }
  if (mode === 'json') {
    const trimmed = bounded.trim();
    if (trimmed) {
      try {
        const parsed = JSON.parse(trimmed) as unknown;
        return { text: JSON.stringify(parsed, null, 2), lang: 'json', invalidJson: false, truncated };
      } catch {
        return { text: bounded, lang: 'text', invalidJson: true, truncated };
      }
    }
    return { text: bounded, lang: 'json', invalidJson: false, truncated };
  }
  return { text: bounded, lang: 'text', invalidJson: false, truncated };
}

export function typeTag(t: string): string {
  switch (t) {
    case 'string':
      return 'str';
    case 'hash':
      return 'hsh';
    case 'list':
      return 'lst';
    case 'set':
      return 'set';
    case 'zset':
      return 'zst';
    case 'stream':
      return 'stm';
    default:
      return t.slice(0, 3);
  }
}

export function formatTTL(ttlMs: number): { text: string; cls: string } {
  if (ttlMs === -1) return TTL_NONE;
  if (ttlMs === -2) return TTL_EXPIRED;
  if (ttlMs < 1000) return TTL_SUBSEC;
  const secs = Math.round(ttlMs / 1000);
  const cached = ttlCache.get(secs);
  if (cached) return cached;
  let out: { text: string; cls: string };
  if (secs < 60) out = { text: `${secs}s`, cls: 'ok' };
  else if (secs < 3600) out = { text: `${Math.floor(secs / 60)}m`, cls: 'ok' };
  else {
    const hrs = Math.floor(secs / 3600);
    out = hrs < 48 ? { text: `${hrs}h`, cls: 'ok' } : { text: `${Math.floor(hrs / 24)}d`, cls: 'ok' };
  }
  if (ttlCache.size < 256) ttlCache.set(secs, out);
  return out;
}

export function isMutatingCommand(cmd: string): boolean {
  const op = cmd.trim().split(/\s+/)[0]?.toUpperCase() ?? '';
  return Boolean(op) && !READ_ONLY_REDIS_CMDS.has(op);
}

export function parseAddrList(raw: string): string[] {
  return raw
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

const PUBSUB_FRAME_DATA = 0x00;
const PUBSUB_FRAME_CTRL = 0x01;
const utf8Decoder = new TextDecoder();

export function encodePubSubCtrl(payload: Record<string, unknown>): ArrayBuffer {
  const body = utf8Encoder.encode(JSON.stringify(payload));
  const frame = new Uint8Array(1 + body.byteLength);
  frame[0] = PUBSUB_FRAME_CTRL;
  frame.set(body, 1);
  return frame.buffer;
}

export function decodePubSubFrame(
  data: unknown,
):
  | { kind: 'ctrl'; ctrl: { type?: string; count?: number; message?: string } }
  | { kind: 'data'; batch: unknown[] }
  | null {
  if (!(data instanceof ArrayBuffer)) return null;
  const bytes = new Uint8Array(data);
  if (bytes.byteLength < 2) return null;
  try {
    const parsed = JSON.parse(utf8Decoder.decode(bytes.subarray(1))) as unknown;
    if (bytes[0] === PUBSUB_FRAME_CTRL && parsed && typeof parsed === 'object') {
      return { kind: 'ctrl', ctrl: parsed as { type?: string; count?: number; message?: string } };
    }
    if (bytes[0] === PUBSUB_FRAME_DATA && Array.isArray(parsed)) {
      return { kind: 'data', batch: parsed };
    }
  } catch {
    return null;
  }
  return null;
}

export function formatRedisBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function parseStreamFieldsInput(raw: string): Record<string, string> {
  const trimmed = raw.trim();
  if (!trimmed) throw new Error('Enter at least one field (JSON object or field=value lines).');
  if (trimmed.startsWith('{')) {
    const parsed = JSON.parse(trimmed) as unknown;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('JSON fields must be a flat object.');
    }
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (!k.trim()) throw new Error('Field name cannot be empty.');
      out[k] = typeof v === 'string' ? v : JSON.stringify(v);
    }
    if (Object.keys(out).length === 0) throw new Error('At least one field is required.');
    return out;
  }
  const out: Record<string, string> = {};
  for (const line of trimmed.split(/\r?\n/)) {
    const t = line.trim();
    if (!t) continue;
    const idx = t.indexOf('=');
    if (idx <= 0) throw new Error(`Invalid field line "${t}" (use field=value or JSON).`);
    out[t.slice(0, idx).trim()] = t.slice(idx + 1).trim();
  }
  if (Object.keys(out).length === 0) throw new Error('At least one field is required.');
  return out;
}
