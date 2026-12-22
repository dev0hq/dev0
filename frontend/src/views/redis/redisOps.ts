import type { UiMenuItem } from '../../components/ui';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import {
  redisApi,
  type RedisConnection,
  type RedisHashField,
  type RedisListItem,
  type RedisTestResult,
  type RedisZSetMember,
} from '../../modules/redis/api';
import type { RedisCollectionType } from './redisHelpers';
import { sshApi } from '../../modules/ssh/api';
import type { RedisKeyDetail, RedisKeyInfo, SSHHost } from '../../lib/types';

export interface PendingProdAction {
  title: string;
  message: string;
  confirmLabel: string;
  run: () => Promise<void>;
}

export function buildConnMenuItems(opts: {
  activeConn: RedisConnection | null;
  testingId: string;
  onNewConn: () => void;
  onTestConn: (c: RedisConnection) => void;
  onEditConn: (c: RedisConnection) => void;
  onDeleteConn: (c: RedisConnection) => void;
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
  activeConn: RedisConnection | null;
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
): Promise<{ connections: RedisConnection[]; sshHosts: SSHHost[] }> {
  const [connections, sshHosts] = await Promise.all([
    cachedFetch('redis:connections', 45_000, () => redisApi.listRedisConnections(), forceConns),
    cachedFetch('ssh:hosts', 45_000, () => sshApi.listSSHHosts(), false),
  ]);
  return { connections, sshHosts };
}

export async function deleteRedisConnection(id: string): Promise<void> {
  await redisApi.deleteRedisConnection(id);
  invalidateCache('redis:connections');
}

export async function fetchSlowLogFormatted(connId: string): Promise<string> {
  const entries = await redisApi.redisSlowlog(connId, 32);
  return entries.length
    ? entries.map((e) => `#${e.id} [${e.timestamp}] (${e.durationUs}us) ${e.args.join(' ')}`).join('\n')
    : '(slowlog empty)';
}

export async function fetchConsoleHistoryCommands(connId: string, limit: number): Promise<string[]> {
  const list = await redisApi.redisConsoleHistory(connId, limit);
  return list.map((e) => e.command);
}

export interface RedisCollectionPage {
  totalLength: number;
  nextCursor?: number;
  pageStart?: number;
  hashFields?: RedisHashField[];
  listItems?: RedisListItem[];
  setMembers?: string[];
  zsetMembers?: RedisZSetMember[];
}

export async function loadRedisCollectionPage(
  connId: string,
  keyName: string,
  keyType: RedisCollectionType,
  cursor: number,
  start: number,
  pattern: string,
  pageSize: number,
): Promise<RedisCollectionPage> {
  if (keyType === 'hash') {
    const res = await redisApi.redisHashScan(connId, keyName, cursor, pattern, pageSize);
    return { hashFields: res.fields, totalLength: res.length, nextCursor: res.cursor };
  }
  if (keyType === 'set') {
    const res = await redisApi.redisSetScan(connId, keyName, cursor, pattern, pageSize);
    return { setMembers: res.members, totalLength: res.length, nextCursor: res.cursor };
  }
  if (keyType === 'list') {
    const res = await redisApi.redisListRange(connId, keyName, start, start + pageSize - 1);
    return { listItems: res.items, totalLength: res.length, pageStart: res.start };
  }
  const res = await redisApi.redisZSetRange(connId, keyName, start, start + pageSize - 1);
  return { zsetMembers: res.members, totalLength: res.length, pageStart: res.start };
}

export type RedisCollectionMutateFn = (
  title: string,
  msg: string,
  btn: string,
  op: (cp: boolean) => Promise<unknown>,
  logMsg: string,
) => void;

export function buildCollectionTableHandlers(
  getConnId: () => string,
  getKeyName: () => string,
  mut: RedisCollectionMutateFn,
) {
  return {
    onUpdateHash: (f: string, v: string) =>
      mut(
        `Update hash field "${f}"?`,
        `Overwrite "${f}" in "${getKeyName()}"?`,
        'Update field',
        (cp) => redisApi.redisHashSet(getConnId(), getKeyName(), f, v, cp),
        `Updated ${getKeyName()}.${f}`,
      ),
    onDeleteHash: (f: string) =>
      mut(
        `Delete hash field "${f}"?`,
        `Remove "${f}" from "${getKeyName()}"?`,
        'Delete field',
        (cp) => redisApi.redisHashDel(getConnId(), getKeyName(), [f], cp),
        `HDEL ${getKeyName()} ${f}`,
      ),
    onUpdateList: (i: number, v: string) =>
      mut(
        `Update list index ${i}?`,
        `Run LSET at index ${i} in "${getKeyName()}"?`,
        'Update item',
        (cp) => redisApi.redisListSet(getConnId(), getKeyName(), i, v, cp),
        `LSET ${getKeyName()}[${i}]`,
      ),
    onDeleteList: (v: string) =>
      mut(
        `Remove item from "${getKeyName()}"?`,
        `Run LREM 1 on "${getKeyName()}"?`,
        'Remove item',
        (cp) => redisApi.redisListRem(getConnId(), getKeyName(), 1, v, cp),
        `LREM ${getKeyName()}`,
      ),
    onDeleteSet: (m: string) =>
      mut(
        'Remove set member?',
        `Run SREM "${m}" on "${getKeyName()}"?`,
        'Remove member',
        (cp) => redisApi.redisSetRem(getConnId(), getKeyName(), [m], cp),
        `SREM ${getKeyName()}`,
      ),
    onUpdateZSet: (m: string, s: number) =>
      mut(
        `Update score for "${m}"?`,
        `Set score to ${s} in "${getKeyName()}"?`,
        'Update score',
        (cp) => redisApi.redisZSetAdd(getConnId(), getKeyName(), s, m, cp),
        `ZADD ${getKeyName()} ${s} ${m}`,
      ),
    onDeleteZSet: (m: string) =>
      mut(
        `Remove ZSet member "${m}"?`,
        `Run ZREM "${m}" on "${getKeyName()}"?`,
        'Remove member',
        (cp) => redisApi.redisZSetRem(getConnId(), getKeyName(), [m], cp),
        `ZREM ${getKeyName()} ${m}`,
      ),
  };
}

export function formatRedisTestSummary(label: string, res: RedisTestResult): string {
  const shardInfo = res.shards ? `, ${res.shards} shards` : '';
  const verInfo = res.version ? ` v${res.version}` : '';
  const protoInfo = res.protocol === 3 ? ', RESP3' : '';
  const modTags: string[] = [];
  if (res.hasJson) modTags.push('RedisJSON');
  if (res.hasSearch) modTags.push('RediSearch');
  const modInfo = modTags.length ? `, modules: ${modTags.join('+')}` : '';
  return `Connection "${label}" OK (${res.mode}${verInfo}${protoInfo}${shardInfo}${modInfo}, ${res.dbSize} keys, ${res.latencyMs} ms)`;
}
