import * as wailsPlugins from '../../../bindings/github.com/dev0hq/dev0/internal/app/pluginsapi';
import * as wailsRedis from '../../../bindings/github.com/dev0hq/dev0/internal/app/redisapi';
import type * as wredis from '../../../bindings/github.com/dev0hq/dev0/internal/redisx/models';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';
import type {
  RedisKeyDetail,
  RedisKeyMemoryEntry,
  RedisMemoryStats,
  RedisPipelineCmdResult,
  RedisPrefixMemNode,
  RedisPubSubMessage,
  RedisScanResult,
  RedisSlowlogV2Entry,
  RedisStreamEntry,
  RedisStreamRangeResult,
} from '../../lib/types';

export interface RedisConnection {
  id: string;
  label: string;
  host: string;
  port: number;
  username: string;
  databaseIndex: number;
  secretRef: string;
  sshHostId: string;
  env: 'local' | 'staging' | 'production' | string;
  readOnly: boolean;
  tlsMode: string;
  mode?: 'standalone' | 'sentinel' | 'cluster' | string;
  masterName?: string;
  sentinelAddrs?: string[];
  clusterAddrs?: string[];
  protocol?: number;
  createdAt?: string;
}

export interface RedisModuleInfo {
  name: string;
  version: number;
}

export interface RedisTelemetrySample {
  connId: string;
  timestamp: string;
  usedMemoryBytes: number;
  peakMemoryBytes: number;
  opsPerSec: number;
  connectedClients: number;
  keyspaceHits: number;
  keyspaceMisses: number;
  hitRate: number;
  totalKeys: number;
}

export interface RedisTestResult {
  mode: string;
  version: string;
  dbSize: number;
  latencyMs: number;
  shards?: number;
  protocol?: number;
  modules?: RedisModuleInfo[];
  hasJson?: boolean;
  hasSearch?: boolean;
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

export interface RedisStreamGroupInfo {
  name: string;
  consumers: number;
  pending: number;
  lastDeliveredId: string;
  entriesRead: number;
  lag: number;
}

export interface RedisStreamPendingEntry {
  id: string;
  consumer: string;
  idleMs: number;
  retryCount: number;
}

export interface RedisStreamAutoClaimResult {
  nextStart: string;
  entries: RedisStreamEntry[];
  deletedIds?: string[];
}

export interface RedisStreamLagAlert {
  group: string;
  lag: number;
  pending: number;
  severity: 'warn' | 'err' | string;
  message: string;
}

export interface RedisPrefixMemReport {
  pattern: string;
  separator: string;
  sampledKeys: number;
  sampledBytes: number;
  avgBytesPerKey: number;
  totalDbKeys: number;
  estimatedTotalBytes: number;
  estimatedExact: boolean;
  estimationNote?: string;
  scanIterations: number;
  truncated: boolean;
  nodes: RedisPrefixMemNode[];
}

export interface RedisConsoleHistoryEntry {
  id: number;
  connectionId: string;
  command: string;
  ok: boolean;
  executedAt: string;
}

export type {
  RedisKeyMemoryEntry,
  RedisMemoryStats,
  RedisPipelineCmdResult,
  RedisPrefixMemNode,
  RedisPubSubMessage,
  RedisSlowlogV2Entry,
  RedisStreamEntry,
  RedisStreamRangeResult,
};

export const redisApi = {
  listRedisConnections: () =>
    invoke<RedisConnection[]>(
      'RedisAPI',
      'ListRedisConnections',
      () => wailsRedis.ListRedisConnections(),
      () => [],
    ),
  saveRedisConnection: (c: RedisConnection, password: string) =>
    invoke<RedisConnection>('RedisAPI', 'SaveRedisConnection', () =>
      wailsRedis.SaveRedisConnection(c as unknown as wstore.RedisConnection, password),
    ),
  deleteRedisConnection: (id: string) =>
    invoke<void>('RedisAPI', 'DeleteRedisConnection', () => wailsRedis.DeleteRedisConnection(id)),
  redisDetectModules: (connId: string) =>
    invoke<RedisModuleInfo[]>(
      'RedisAPI',
      'RedisDetectModules',
      () => wailsRedis.RedisDetectModules(connId),
      () => [],
    ),
  startRedisTelemetry: (connId: string) =>
    invoke<void>(
      'RedisAPI',
      'StartRedisTelemetry',
      () => wailsRedis.StartRedisTelemetry(connId),
      () => undefined,
    ),
  stopRedisTelemetry: () =>
    invoke<void>(
      'RedisAPI',
      'StopRedisTelemetry',
      () => wailsRedis.StopRedisTelemetry(),
      () => undefined,
    ),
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
    invoke<RedisHashScanResult>('RedisAPI', 'RedisHashScan', () =>
      wailsRedis.RedisHashScan(connId, key, cursor, match, count),
    ),
  redisHashSet: (connId: string, key: string, field: string, value: string, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisHashSet', () => wailsRedis.RedisHashSet(connId, key, field, value, confirmProd)),
  redisHashDel: (connId: string, key: string, fields: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisHashDel', () => wailsRedis.RedisHashDel(connId, key, fields, confirmProd)),

  redisListRange: (connId: string, key: string, start = 0, stop = 49) =>
    invoke<RedisListRangeResult>('RedisAPI', 'RedisListRange', () =>
      wailsRedis.RedisListRange(connId, key, start, stop),
    ),
  redisListPush: (connId: string, key: string, values: string[], left: boolean, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisListPush', () => wailsRedis.RedisListPush(connId, key, values, left, confirmProd)),
  redisListSet: (connId: string, key: string, index: number, value: string, confirmProd: boolean) =>
    invoke<void>('RedisAPI', 'RedisListSet', () => wailsRedis.RedisListSet(connId, key, index, value, confirmProd)),
  redisListRem: (connId: string, key: string, count: number, value: string, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisListRem', () => wailsRedis.RedisListRem(connId, key, count, value, confirmProd)),

  redisSetScan: (connId: string, key: string, cursor = 0, match = '*', count = 50) =>
    invoke<RedisSetScanResult>('RedisAPI', 'RedisSetScan', () =>
      wailsRedis.RedisSetScan(connId, key, cursor, match, count),
    ),
  redisSetAdd: (connId: string, key: string, members: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisSetAdd', () => wailsRedis.RedisSetAdd(connId, key, members, confirmProd)),
  redisSetRem: (connId: string, key: string, members: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisSetRem', () => wailsRedis.RedisSetRem(connId, key, members, confirmProd)),

  redisZSetRange: (connId: string, key: string, start = 0, stop = 49) =>
    invoke<RedisZSetRangeResult>('RedisAPI', 'RedisZSetRange', () =>
      wailsRedis.RedisZSetRange(connId, key, start, stop),
    ),
  redisZSetAdd: (connId: string, key: string, score: number, member: string, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisZSetAdd', () => wailsRedis.RedisZSetAdd(connId, key, score, member, confirmProd)),
  redisZSetRem: (connId: string, key: string, members: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisZSetRem', () => wailsRedis.RedisZSetRem(connId, key, members, confirmProd)),

  // Wave 3 Streams v2, Pub/Sub Publish, and Console History
  redisStreamRevRange: (connId: string, key: string, start = '+', end = '-', count = 50) =>
    invoke<RedisStreamRangeResult>('RedisAPI', 'RedisStreamRevRange', () =>
      wailsRedis.RedisStreamRevRange(connId, key, start, end, count),
    ),
  redisStreamTrim: (connId: string, key: string, maxLen: number, approx: boolean, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisStreamTrim', () =>
      wailsRedis.RedisStreamTrim(connId, key, maxLen, approx, confirmProd),
    ),
  redisStreamInfoGroups: (connId: string, key: string) =>
    invoke<RedisStreamGroupInfo[]>(
      'RedisAPI',
      'RedisStreamInfoGroups',
      () => wailsRedis.RedisStreamInfoGroups(connId, key),
      () => [],
    ),
  redisStreamPending: (connId: string, key: string, group: string, count = 50) =>
    invoke<RedisStreamPendingEntry[]>(
      'RedisAPI',
      'RedisStreamPending',
      () => wailsRedis.RedisStreamPending(connId, key, group, count),
      () => [],
    ),
  redisStreamAck: (connId: string, key: string, group: string, ids: string[], confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisStreamAck', () => wailsRedis.RedisStreamAck(connId, key, group, ids, confirmProd)),
  redisStreamGroupCreate: (
    connId: string,
    key: string,
    group: string,
    startId: string,
    mkStream: boolean,
    confirmProd: boolean,
  ) =>
    invoke<void>('RedisAPI', 'RedisStreamGroupCreate', () =>
      wailsRedis.RedisStreamGroupCreate(connId, key, group, startId, mkStream, confirmProd),
    ),
  redisStreamGroupDestroy: (connId: string, key: string, group: string, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisStreamGroupDestroy', () =>
      wailsRedis.RedisStreamGroupDestroy(connId, key, group, confirmProd),
    ),
  redisStreamClaim: (
    connId: string,
    key: string,
    group: string,
    consumer: string,
    minIdleMs: number,
    ids: string[],
    confirmProd: boolean,
  ) =>
    invoke<RedisStreamEntry[]>('RedisAPI', 'RedisStreamClaim', () =>
      wailsRedis.RedisStreamClaim(connId, key, group, consumer, minIdleMs, ids, confirmProd),
    ),
  redisStreamAutoClaim: (
    connId: string,
    key: string,
    group: string,
    consumer: string,
    minIdleMs: number,
    start: string,
    count: number,
    confirmProd: boolean,
  ) =>
    invoke<RedisStreamAutoClaimResult>('RedisAPI', 'RedisStreamAutoClaim', () =>
      wailsRedis.RedisStreamAutoClaim(connId, key, group, consumer, minIdleMs, start, count, confirmProd),
    ),
  redisStreamLagAlerts: (connId: string, key: string, threshold = 100) =>
    invoke<RedisStreamLagAlert[]>(
      'RedisAPI',
      'RedisStreamLagAlerts',
      () => wailsRedis.RedisStreamLagAlerts(connId, key, threshold),
      () => [],
    ),
  redisPublish: (connId: string, channel: string, payload: string, confirmProd: boolean) =>
    invoke<number>('RedisAPI', 'RedisPublish', () => wailsRedis.RedisPublish(connId, channel, payload, confirmProd)),
  redisConsoleHistory: (connId: string, limit = 200) =>
    invoke<RedisConsoleHistoryEntry[]>(
      'RedisAPI',
      'RedisConsoleHistory',
      () => wailsRedis.RedisConsoleHistory(connId, limit),
      () => [],
    ),
  clearRedisConsoleHistory: (connId: string) =>
    invoke<void>(
      'RedisAPI',
      'ClearRedisConsoleHistory',
      () => wailsRedis.ClearRedisConsoleHistory(connId),
      () => undefined,
    ),
  redisTestConnectionDetailed: (id: string) =>
    invoke<RedisTestResult>('RedisAPI', 'RedisTestConnectionDetailed', () =>
      wailsRedis.RedisTestConnectionDetailed(id),
    ),
  redisTestConnectionDraft: (c: RedisConnection, password: string) =>
    invoke<RedisTestResult>('RedisAPI', 'RedisTestConnectionDraft', () =>
      wailsRedis.RedisTestConnectionDraft(c as unknown as wstore.RedisConnection, password),
    ),
  setRedisConnectionFolder: (id: string, folder: string) =>
    invoke<void>('RedisAPI', 'SetRedisConnectionFolder', () => wailsRedis.SetRedisConnectionFolder(id, folder)),
  listRedisConnectionFolders: () =>
    invoke<Record<string, string>>(
      'RedisAPI',
      'ListRedisConnectionFolders',
      () => wailsRedis.ListRedisConnectionFolders(),
      () => ({}),
    ),
  redisEvalLua: (connId: string, script: string, keys: string[], args: string[], confirmProd = false) =>
    invoke<unknown>('RedisAPI', 'RedisEvalLua', () => wailsRedis.RedisEvalLua(connId, script, keys, args, confirmProd)),
  redisRunPipeline: (connId: string, commands: string[], confirmProd = false) =>
    invoke<RedisPipelineCmdResult[]>(
      'RedisAPI',
      'RedisRunPipeline',
      () => wailsRedis.RedisRunPipeline(connId, commands, confirmProd),
      () => [],
    ),
  redisAnalyzePrefixMemory: (connId: string, sep = ':', maxKeys = 2000) =>
    invoke<RedisPrefixMemNode[]>(
      'RedisAPI',
      'RedisAnalyzePrefixMemory',
      () => wailsRedis.RedisAnalyzePrefixMemory(connId, sep, maxKeys),
      () => [],
    ),
  redisAnalyzePrefixMemoryFiltered: (connId: string, sep = ':', pattern = '*', maxKeys = 2000) =>
    invoke<RedisPrefixMemReport>(
      'RedisAPI',
      'RedisAnalyzePrefixMemoryFiltered',
      () => wailsRedis.RedisAnalyzePrefixMemoryFiltered(connId, sep, pattern, maxKeys),
      () => ({
        pattern,
        separator: sep,
        sampledKeys: 0,
        sampledBytes: 0,
        avgBytesPerKey: 0,
        totalDbKeys: 0,
        estimatedTotalBytes: 0,
        estimatedExact: true,
        scanIterations: 0,
        truncated: false,
        nodes: [],
      }),
    ),
  redisStartMonitor: (connId: string, confirmProd = false) =>
    invoke<void>('RedisAPI', 'RedisStartMonitor', () => wailsRedis.RedisStartMonitor(connId, confirmProd)),
  redisStopMonitor: (connId: string) =>
    invoke<void>(
      'RedisAPI',
      'RedisStopMonitor',
      () => wailsRedis.RedisStopMonitor(connId),
      () => undefined,
    ),
  formatRedisWithPlugin: (pluginId: string, value: string) =>
    invoke<string>('PluginsAPI', 'FormatRedisWithPlugin', () => wailsPlugins.FormatRedisWithPlugin(pluginId, value)),
  redisListClusterShards: (connId: string) =>
    invoke<string[]>(
      'RedisAPI',
      'RedisListClusterShards',
      () => wailsRedis.RedisListClusterShards(connId),
      () => [],
    ),
  redisCaptureKeyspaceSnapshot: (connId: string, opts: wredis.SnapshotOptions) =>
    invoke<wredis.SnapshotResult>('RedisAPI', 'RedisCaptureKeyspaceSnapshot', () =>
      wailsRedis.RedisCaptureKeyspaceSnapshot(connId, opts),
    ),
  redisDiffKeyspaceSnapshots: (baselineJSONL: string, candidateJSONL: string, ignoreTTLDiff: boolean) =>
    invoke<wredis.SnapshotDiffResult>('RedisAPI', 'RedisDiffKeyspaceSnapshots', () =>
      wailsRedis.RedisDiffKeyspaceSnapshots(baselineJSONL, candidateJSONL, ignoreTTLDiff),
    ),
  redisStartShardMonitor: (connId: string, shardAddr: string, confirmProd = false) =>
    invoke<void>('RedisAPI', 'RedisStartShardMonitor', () =>
      wailsRedis.RedisStartShardMonitor(connId, shardAddr, confirmProd),
    ),
  redisSaveKeyspaceSnapshotFile: (path: string, jsonl: string) =>
    invoke<void>('RedisAPI', 'RedisSaveKeyspaceSnapshotFile', () =>
      wailsRedis.RedisSaveKeyspaceSnapshotFile(path, jsonl),
    ),
  redisLoadKeyspaceSnapshotFile: (path: string) =>
    invoke<string>('RedisAPI', 'RedisLoadKeyspaceSnapshotFile', () => wailsRedis.RedisLoadKeyspaceSnapshotFile(path)),
};
