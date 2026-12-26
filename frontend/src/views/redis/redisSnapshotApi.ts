import { Call } from '@wailsio/runtime';
import { invoke } from '../../lib/invoke';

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
    return invoke<string[]>('RedisAPI', 'RedisListClusterShards', () =>
      Call.ByName('github.com/dev0hq/dev0/internal/app.RedisAPI.RedisListClusterShards', connID),
    );
  },
  captureSnapshot(connID: string, opts: RedisSnapshotOptions): Promise<RedisSnapshotResult> {
    return invoke<RedisSnapshotResult>('RedisAPI', 'RedisCaptureKeyspaceSnapshot', () =>
      Call.ByName('github.com/dev0hq/dev0/internal/app.RedisAPI.RedisCaptureKeyspaceSnapshot', connID, opts),
    );
  },
  diffSnapshots(
    baselineJSONL: string,
    candidateJSONL: string,
    ignoreTTLDiff: boolean,
  ): Promise<RedisSnapshotDiffResult> {
    return invoke<RedisSnapshotDiffResult>('RedisAPI', 'RedisDiffKeyspaceSnapshots', () =>
      Call.ByName(
        'github.com/dev0hq/dev0/internal/app.RedisAPI.RedisDiffKeyspaceSnapshots',
        baselineJSONL,
        candidateJSONL,
        ignoreTTLDiff,
      ),
    );
  },
  startShardMonitor(connID: string, shardAddr: string, confirmProd: boolean): Promise<void> {
    return invoke<void>('RedisAPI', 'RedisStartShardMonitor', () =>
      Call.ByName(
        'github.com/dev0hq/dev0/internal/app.RedisAPI.RedisStartShardMonitor',
        connID,
        shardAddr,
        confirmProd,
      ),
    );
  },
};
