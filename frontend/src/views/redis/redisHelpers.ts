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
