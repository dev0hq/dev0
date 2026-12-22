import type { UiMenuItem } from '../../components/ui';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { databaseApi } from '../../modules/database/api';
import { redisApi } from '../../modules/redis/api';
import { sshApi } from '../../modules/ssh/api';
import type { DBConnection, RedisKeyDetail, RedisKeyInfo, SSHHost } from '../../lib/types';

export interface PendingProdAction {
  title: string;
  message: string;
  confirmLabel: string;
  run: () => Promise<void>;
}

export function buildConnMenuItems(opts: {
  activeConn: DBConnection | null;
  testingId: string;
  onNewConn: () => void;
  onTestConn: (c: DBConnection) => void;
  onEditConn: (c: DBConnection) => void;
  onDeleteConn: (c: DBConnection) => void;
  onRefresh: () => void;
}): UiMenuItem[] {
  const { activeConn, testingId, onNewConn, onTestConn, onEditConn, onDeleteConn, onRefresh } = opts;
  const items: UiMenuItem[] = [{ id: 'new-conn', label: 'New connection', icon: 'plus', onSelect: onNewConn }];
  if (activeConn) {
    items.push(
      {
        id: 'test-conn',
        label: testingId === activeConn.id ? 'Testing…' : 'Test connection',
        icon: 'plug',
        disabled: testingId === activeConn.id,
        onSelect: () => onTestConn(activeConn),
      },
      { id: 'edit-conn', label: 'Edit connection', icon: 'edit', onSelect: () => onEditConn(activeConn) },
      { kind: 'separator', id: 'sep-del' },
      {
        id: 'delete-conn',
        label: 'Delete connection',
        icon: 'trash',
        danger: true,
        onSelect: () => onDeleteConn(activeConn),
      },
    );
  }
  items.push(
    { kind: 'separator', id: 'sep-ref' },
    { id: 'refresh-conns', label: 'Refresh connections', icon: 'refresh', onSelect: onRefresh },
  );
  return items;
}

export function buildKeyMenuItems(opts: {
  detail: RedisKeyDetail | null;
  activeConn: DBConnection | null;
  onCopyKey: (key: string) => void;
  onCopyVal: (val: string) => void;
  onEditKey: (detail: RedisKeyDetail) => void;
  onDeleteKey: (key: string) => void;
}): UiMenuItem[] {
  const { detail, activeConn, onCopyKey, onCopyVal, onEditKey, onDeleteKey } = opts;
  if (!detail) return [];
  const items: UiMenuItem[] = [
    { id: 'copy-key', label: 'Copy key name', icon: 'copy', onSelect: () => onCopyKey(detail.key) },
    { id: 'copy-val', label: 'Copy value', icon: 'copy', onSelect: () => onCopyVal(detail.value) },
  ];
  if (activeConn && !activeConn.readOnly) {
    items.push({ kind: 'separator', id: 'sep-key' });
    if (detail.type === 'string') {
      items.push({ id: 'edit-key', label: 'Edit value', icon: 'edit', onSelect: () => onEditKey(detail) });
    }
    items.push({
      id: 'delete-key',
      label: 'Delete key',
      icon: 'trash',
      danger: true,
      onSelect: () => onDeleteKey(detail.key),
    });
  }
  return items;
}

export function mergeScannedKeys(existing: RedisKeyInfo[], incoming: RedisKeyInfo[]): RedisKeyInfo[] {
  const seen = new Set(existing.map((k) => k.key));
  const merged = [...existing];
  for (const item of incoming) {
    if (!seen.has(item.key)) {
      seen.add(item.key);
      merged.push(item);
    }
  }
  return merged;
}

export async function fetchRedisConnectionsAndSSH(
  forceConns = false,
): Promise<{ connections: DBConnection[]; sshHosts: SSHHost[] }> {
  const [connections, sshHosts] = await Promise.all([
    cachedFetch('db:connections', 45_000, () => databaseApi.listDBConnections(), forceConns),
    cachedFetch('ssh:hosts', 45_000, () => sshApi.listSSHHosts(), false),
  ]);
  return { connections, sshHosts };
}

export async function deleteRedisConnection(id: string): Promise<void> {
  await databaseApi.deleteDBConnection(id);
  invalidateCache('db:connections');
}

export async function fetchSlowLogFormatted(connId: string): Promise<string> {
  const entries = await redisApi.redisSlowLog(connId, 32);
  return entries.length
    ? entries.map((e) => `#${e.id} [${e.time}] (${e.durationUs}us) ${e.args.join(' ')}`).join('\n')
    : '(slowlog empty)';
}

export async function fetchConsoleHistoryCommands(connId: string, limit: number): Promise<string[]> {
  const list = await redisApi.redisConsoleHistory(connId, limit);
  return list.map((e) => e.command);
}

export function formatRedisTestSummary(
  label: string,
  res: { mode: string; version: string; dbSize: number; latencyMs: number; shards?: number },
): string {
  const shardInfo = res.shards ? `, ${res.shards} shards` : '';
  const verInfo = res.version ? ` v${res.version}` : '';
  return `Connection "${label}" OK (${res.mode}${verInfo}${shardInfo}, ${res.dbSize} keys, ${res.latencyMs} ms)`;
}
