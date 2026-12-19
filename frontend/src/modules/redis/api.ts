import * as wailsRedis from '../../../bindings/github.com/dev0hq/dev0/internal/app/redisapi';
import { invoke } from '../../lib/invoke';
import type { RedisKeyDetail, RedisScanResult, RedisSlowLogEntry } from '../../lib/types';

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
};
