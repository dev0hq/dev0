import { Call as $Call } from '@wailsio/runtime';
import * as wailsRedis from '../../../bindings/github.com/dev0hq/dev0/internal/app/redisapi';
import { invoke } from '../../lib/invoke';
import type { RedisKeyDetail, RedisScanResult, RedisSlowLogEntry } from '../../lib/types';

// Temporary local types — @integrator should hoist these into frontend/src/lib/types.ts
// and switch the Call.ByName wrappers below to generated wailsRedis.* bindings after
// running `wails3 generate bindings -ts -d frontend/bindings`.
export interface RedisStreamEntry {
  id: string;
  values: Record<string, string>;
}

export interface RedisStreamRangeResult {
  key: string;
  length: number;
  entries: RedisStreamEntry[];
}

export interface RedisPubSubMessage {
  kind: 'message' | 'pmessage' | string;
  channel: string;
  pattern?: string;
  payload: string;
  timestamp: string;
}

const REDIS_API_PKG = 'github.com/dev0hq/dev0/internal/app.RedisAPI';

export const redisApi = {
  redisScan: (connId: string, pattern: string, cursor: number, count: number) =>
    invoke<RedisScanResult>('RedisAPI', 'RedisScan', () => wailsRedis.RedisScan(connId, pattern, cursor, count)),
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
      $Call.ByName(`${REDIS_API_PKG}.RedisStreamRange`, connId, key, start, end, count),
    ),
  redisStreamAdd: (connId: string, key: string, id: string, fields: Record<string, string>, confirmProd: boolean) =>
    invoke<string>('RedisAPI', 'RedisStreamAdd', () =>
      $Call.ByName(`${REDIS_API_PKG}.RedisStreamAdd`, connId, key, id, fields, confirmProd),
    ),
  redisStreamDel: (connId: string, key: string, ids: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisStreamDel', () =>
      $Call.ByName(`${REDIS_API_PKG}.RedisStreamDel`, connId, key, ids, confirmProd),
    ),
  redisPFCount: (connId: string, keys: string[]) =>
    invoke<number>('RedisAPI', 'RedisPFCount', () => $Call.ByName(`${REDIS_API_PKG}.RedisPFCount`, connId, keys)),
  redisPFAdd: (connId: string, key: string, elements: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisPFAdd', () =>
      $Call.ByName(`${REDIS_API_PKG}.RedisPFAdd`, connId, key, elements, confirmProd),
    ),
  redisBitCount: (connId: string, key: string, start = 0, end = -1, useBit = false) =>
    invoke<number>('RedisAPI', 'RedisBitCount', () =>
      $Call.ByName(`${REDIS_API_PKG}.RedisBitCount`, connId, key, start, end, useBit),
    ),
  redisGetBit: (connId: string, key: string, offset: number) =>
    invoke<number>('RedisAPI', 'RedisGetBit', () => $Call.ByName(`${REDIS_API_PKG}.RedisGetBit`, connId, key, offset)),
  redisSetBit: (connId: string, key: string, offset: number, value: number, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisSetBit', () =>
      $Call.ByName(`${REDIS_API_PKG}.RedisSetBit`, connId, key, offset, value, confirmProd),
    ),
};
