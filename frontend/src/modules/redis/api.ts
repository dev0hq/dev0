import { Call } from '@wailsio/runtime';
import * as wailsRedis from '../../../bindings/github.com/dev0hq/dev0/internal/app/redisapi';
import { invoke } from '../../lib/invoke';
import type {
  RedisKeyDetail,
  RedisKeyMemoryEntry,
  RedisMemoryStats,
  RedisPubSubMessage,
  RedisScanResult,
  RedisSlowLogEntry,
  RedisSlowlogV2Entry,
  RedisStreamEntry,
  RedisStreamRangeResult,
} from '../../lib/types';

const REDIS_API_FQN = 'github.com/dev0hq/dev0/internal/app.RedisAPI';

function callRedisByName<T>(method: string, ...args: unknown[]): Promise<T> {
  return invoke<T>('RedisAPI', method, () => Call.ByName(`${REDIS_API_FQN}.${method}`, ...args));
}

export interface RedisTestResult {
  mode: string;
  version: string;
  dbSize: number;
  latencyMs: number;
  shards?: number;
}

export interface RedisKeyspaceDB {
  db: number;
  keys: number;
  expires: number;
  avgTtl: number;
}

export interface RedisScanCursorResult extends RedisScanResult {
  nextCursor?: string;
}

export interface RedisHashField {
  field: string;
  value: string;
}

export interface RedisHashScanResult {
  key: string;
  length: number;
  cursor: number;
  fields: RedisHashField[];
}

export interface RedisListItem {
  index: number;
  value: string;
}

export interface RedisListRangeResult {
  key: string;
  length: number;
  start: number;
  stop: number;
  items: RedisListItem[];
}

export interface RedisSetScanResult {
  key: string;
  length: number;
  cursor: number;
  members: string[];
}

export interface RedisZSetMember {
  rank: number;
  member: string;
  score: number;
}

export interface RedisZSetRangeResult {
  key: string;
  length: number;
  start: number;
  stop: number;
  members: RedisZSetMember[];
}

export type {
  RedisKeyMemoryEntry,
  RedisMemoryStats,
  RedisPubSubMessage,
  RedisSlowlogV2Entry,
  RedisStreamEntry,
  RedisStreamRangeResult,
};

export const redisApi = {
  redisTestConnection: (id: string) =>
    invoke<RedisTestResult>('RedisAPI', 'RedisTestConnection', () => wailsRedis.RedisTestConnection(id)),
  redisScan: (connId: string, pattern: string, cursor: number, count: number) =>
    invoke<RedisScanCursorResult>('RedisAPI', 'RedisScan', () => wailsRedis.RedisScan(connId, pattern, cursor, count)),
  redisScanCursor: (connId: string, pattern: string, cursorToken: string, count: number) =>
    invoke<RedisScanCursorResult>('RedisAPI', 'RedisScanCursor', () =>
      wailsRedis.RedisScanCursor(connId, pattern, cursorToken, count),
    ),
  redisKeyspaceDBs: (connId: string) =>
    invoke<RedisKeyspaceDB[]>(
      'RedisAPI',
      'RedisKeyspaceDBs',
      () => wailsRedis.RedisKeyspaceDBs(connId),
      () => [],
    ),
  redisSelectDB: (connId: string, dbIndex: number) =>
    invoke<void>('RedisAPI', 'RedisSelectDB', () => wailsRedis.RedisSelectDB(connId, dbIndex)),
  redisGetKey: (connId: string, key: string) =>
    invoke<RedisKeyDetail>('RedisAPI', 'RedisGetKey', () => wailsRedis.RedisGetKey(connId, key)),
  redisExec: (connId: string, cmd: string) =>
    invoke<string>('RedisAPI', 'RedisExec', () => wailsRedis.RedisExec(connId, cmd)),
  redisExecConfirmed: (connId: string, cmd: string, confirmProd: boolean) =>
    invoke<string>('RedisAPI', 'RedisExecConfirmed', () => wailsRedis.RedisExecConfirmed(connId, cmd, confirmProd)),
  redisSetKey: (connId: string, key: string, value: string, ttlSeconds: number, confirmProd: boolean) =>
    invoke<void>('RedisAPI', 'RedisSetKey', () => wailsRedis.RedisSetKey(connId, key, value, ttlSeconds, confirmProd)),
  redisDeleteKeys: (connId: string, keys: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisDeleteKeys', () => wailsRedis.RedisDeleteKeys(connId, keys, confirmProd)),
  redisRenameKey: (connId: string, oldKey: string, newKey: string, confirmProd: boolean) =>
    invoke<void>('RedisAPI', 'RedisRenameKey', () => wailsRedis.RedisRenameKey(connId, oldKey, newKey, confirmProd)),
  redisSetTTL: (connId: string, key: string, ttlSeconds: number, confirmProd: boolean) =>
    invoke<void>('RedisAPI', 'RedisSetTTL', () => wailsRedis.RedisSetTTL(connId, key, ttlSeconds, confirmProd)),
  redisInfo: (connId: string, section = '') =>
    invoke<string>('RedisAPI', 'RedisInfo', () => wailsRedis.RedisInfo(connId, section)),
  redisSlowLog: (connId: string, limit = 32) =>
    invoke<RedisSlowLogEntry[]>('RedisAPI', 'RedisSlowLog', () => wailsRedis.RedisSlowLog(connId, limit)),
  redisStreamRange: (connId: string, key: string, start = '-', end = '+', count = 50) =>
    invoke<RedisStreamRangeResult>('RedisAPI', 'RedisStreamRange', () =>
      wailsRedis.RedisStreamRange(connId, key, start, end, count),
    ),
  redisStreamAdd: (connId: string, key: string, id: string, fields: Record<string, string>, confirmProd: boolean) =>
    invoke<string>('RedisAPI', 'RedisStreamAdd', () => wailsRedis.RedisStreamAdd(connId, key, id, fields, confirmProd)),
  redisStreamDel: (connId: string, key: string, ids: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisStreamDel', () => wailsRedis.RedisStreamDel(connId, key, ids, confirmProd)),
  redisPFCount: (connId: string, keys: string[]) =>
    invoke<number>('RedisAPI', 'RedisPFCount', () => wailsRedis.RedisPFCount(connId, keys)),
  redisPFAdd: (connId: string, key: string, elements: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisPFAdd', () => wailsRedis.RedisPFAdd(connId, key, elements, confirmProd)),
  redisBitCount: (connId: string, key: string, start = 0, end = -1, useBit = false) =>
    invoke<number>('RedisAPI', 'RedisBitCount', () => wailsRedis.RedisBitCount(connId, key, start, end, useBit)),
  redisGetBit: (connId: string, key: string, offset: number) =>
    invoke<number>('RedisAPI', 'RedisGetBit', () => wailsRedis.RedisGetBit(connId, key, offset)),
  redisSetBit: (connId: string, key: string, offset: number, value: number, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisSetBit', () => wailsRedis.RedisSetBit(connId, key, offset, value, confirmProd)),
  redisMemoryStats: (connId: string, maxKeys = 500) =>
    invoke<RedisMemoryStats>('RedisAPI', 'RedisMemoryStats', () => wailsRedis.RedisMemoryStats(connId, maxKeys)),
  redisSlowlog: (connId: string, count = 64) =>
    invoke<RedisSlowlogV2Entry[]>('RedisAPI', 'RedisSlowlog', () => wailsRedis.RedisSlowlog(connId, count)),

  // Wave 2 typed paginated collection editors
  redisHashScan: (connId: string, key: string, cursor = 0, match = '*', count = 50) =>
    callRedisByName<RedisHashScanResult>('RedisHashScan', connId, key, cursor, match, count),
  redisHashSet: (connId: string, key: string, field: string, value: string, confirmProd: boolean) =>
    callRedisByName<number>('RedisHashSet', connId, key, field, value, confirmProd),
  redisHashDel: (connId: string, key: string, fields: string[], confirmProd: boolean) =>
    callRedisByName<number>('RedisHashDel', connId, key, fields, confirmProd),

  redisListRange: (connId: string, key: string, start = 0, stop = 49) =>
    callRedisByName<RedisListRangeResult>('RedisListRange', connId, key, start, stop),
  redisListPush: (connId: string, key: string, values: string[], left: boolean, confirmProd: boolean) =>
    callRedisByName<number>('RedisListPush', connId, key, values, left, confirmProd),
  redisListSet: (connId: string, key: string, index: number, value: string, confirmProd: boolean) =>
    callRedisByName<void>('RedisListSet', connId, key, index, value, confirmProd),
  redisListRem: (connId: string, key: string, count: number, value: string, confirmProd: boolean) =>
    callRedisByName<number>('RedisListRem', connId, key, count, value, confirmProd),

  redisSetScan: (connId: string, key: string, cursor = 0, match = '*', count = 50) =>
    callRedisByName<RedisSetScanResult>('RedisSetScan', connId, key, cursor, match, count),
  redisSetAdd: (connId: string, key: string, members: string[], confirmProd: boolean) =>
    callRedisByName<number>('RedisSetAdd', connId, key, members, confirmProd),
  redisSetRem: (connId: string, key: string, members: string[], confirmProd: boolean) =>
    callRedisByName<number>('RedisSetRem', connId, key, members, confirmProd),

  redisZSetRange: (connId: string, key: string, start = 0, stop = 49) =>
    callRedisByName<RedisZSetRangeResult>('RedisZSetRange', connId, key, start, stop),
  redisZSetAdd: (connId: string, key: string, score: number, member: string, confirmProd: boolean) =>
    callRedisByName<number>('RedisZSetAdd', connId, key, score, member, confirmProd),
  redisZSetRem: (connId: string, key: string, members: string[], confirmProd: boolean) =>
    callRedisByName<number>('RedisZSetRem', connId, key, members, confirmProd),
};
