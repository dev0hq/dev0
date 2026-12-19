import * as wailsRedis from '../../../wailsjs/go/app/RedisAPI';
import { invoke } from '../../lib/invoke';
import type { RedisKeyDetail, RedisScanResult } from '../../lib/types';

export const redisApi = {
  redisScan: (connId: string, pattern: string, cursor: number, count: number) =>
    invoke<RedisScanResult>('RedisAPI', 'RedisScan', () => wailsRedis.RedisScan(connId, pattern, cursor, count)),
  redisGetKey: (connId: string, key: string) => invoke<RedisKeyDetail>('RedisAPI', 'RedisGetKey', () => wailsRedis.RedisGetKey(connId, key)),
  redisExec: (connId: string, cmd: string) => invoke<string>('RedisAPI', 'RedisExec', () => wailsRedis.RedisExec(connId, cmd)),
};
