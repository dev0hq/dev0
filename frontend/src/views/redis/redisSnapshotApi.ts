import type * as wredis from '../../../bindings/github.com/dev0hq/dev0/internal/redisx/models';
import { redisApi } from '../../modules/redis/api';

export interface RedisSnapshotOptions {
  pattern?: string;
  shardAddr?: string;
  maxKeys?: number;
}

export interface RedisSnapshotResult {
  connId: string;
  mode: string;
  shardAddr?: string;
  format: string;
  capturedAt: string;
  keyCount: number;
  truncated?: boolean;
  jsonl: string;
}

export interface RedisSnapshotDiffEntry {
  key: string;
  change: 'added' | 'removed' | 'changed' | string;
  typeBefore?: string;
  typeAfter?: string;
  ttlBefore?: number;
  ttlAfter?: number;
  note?: string;
}

export interface RedisSnapshotDiffResult {
  added: number;
  removed: number;
  changed: number;
  unchangedCount: number;
  truncated?: boolean;
  summary: string;
  entries: RedisSnapshotDiffEntry[];
}

export const redisSnapshotApi = {
  listClusterShards(connID: string): Promise<string[]> {
    return redisApi.redisListClusterShards(connID);
  },
  captureSnapshot(connID: string, opts: RedisSnapshotOptions): Promise<RedisSnapshotResult> {
    return redisApi.redisCaptureKeyspaceSnapshot(
      connID,
      opts as unknown as wredis.SnapshotOptions,
    ) as unknown as Promise<RedisSnapshotResult>;
  },
  diffSnapshots(
    baselineJSONL: string,
    candidateJSONL: string,
    ignoreTTLDiff: boolean,
  ): Promise<RedisSnapshotDiffResult> {
    return redisApi.redisDiffKeyspaceSnapshots(
      baselineJSONL,
      candidateJSONL,
      ignoreTTLDiff,
    ) as unknown as Promise<RedisSnapshotDiffResult>;
  },
  startShardMonitor(connID: string, shardAddr: string, confirmProd: boolean): Promise<void> {
    return redisApi.redisStartShardMonitor(connID, shardAddr, confirmProd);
  },
  stopMonitor(connID: string): Promise<void> {
    return redisApi.redisStopMonitor(connID);
  },
  saveSnapshotFile(path: string, jsonl: string): Promise<void> {
    return redisApi.redisSaveKeyspaceSnapshotFile(path, jsonl);
  },
  loadSnapshotFile(path: string): Promise<string> {
    return redisApi.redisLoadKeyspaceSnapshotFile(path);
  },
};
