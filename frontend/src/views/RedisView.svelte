<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import RedisStreamsPanel from './redis/RedisStreamsPanel.svelte';
  import RedisProbabilisticPanel from './redis/RedisProbabilisticPanel.svelte';
  import RedisPubSubPanel from './redis/RedisPubSubPanel.svelte';
  import {
    UiButton,
    UiDialog,
    UiDropdownMenu,
    UiEmptyState,
    UiFormField,
    UiSelect,
    UiSplitPane,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    UiTooltip,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../components/ui';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { databaseApi } from '../modules/database/api';
  import { redisApi } from '../modules/redis/api';
  import { sshApi } from '../modules/ssh/api';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import type { DBConnection, RedisKeyDetail, RedisKeyInfo, SSHHost } from '../lib/types';

  // Temporary local intersection until @integrator adds topology fields to DBConnection in types.ts.
  type RedisDBConnection = DBConnection & {
    mode?: string;
    masterName?: string;
    sentinelAddrs?: string[];
    clusterAddrs?: string[];
  };

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
    safeModeDefault?: boolean;
  }

  const VIEWER_PREVIEW_LIMIT = 64 * 1024;
  const MAX_CLI_HISTORY = 50;
  const READ_ONLY_REDIS_CMDS = new Set([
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

  let { onLog, safeModeDefault = true }: Props = $props();
  let connections = $state.raw<DBConnection[]>([]);
  let sshHosts = $state.raw<SSHHost[]>([]);
  let selectedId = $state(loadPref('redisConnId', ''));
  let pattern = $state('*');
  let keyFilter = $state('');
  let keyTypeFilter = $state('all');
  let keys = $state.raw<RedisKeyInfo[]>([]);
  let nextCursor = $state(0);
  let hasScanned = $state(false);
  let detail = $state.raw<RedisKeyDetail | null>(null);
  let editKeyOpen = $state(false);
  let editKeyName = $state('');
  let editKeyValue = $state('');
  let editKeyTTL = $state(0);
  let renameVal = $state('');
  let ttlVal = $state('');
  let cliCmd = $state('PING');
  let cliOut = $state('');
  let cliHistory = $state.raw<string[]>([]);
  let cliHistIdx = $state(-1);
  let errMsg = $state('');
  let formErr = $state('');

  let formOpen = $state(false);
  let inspectorTab = $state<'value' | 'console' | 'streams' | 'prob' | 'pubsub'>('value');
  let editingId = $state('');
  let label = $state('');
  let host = $state('127.0.0.1');
  let port = $state(6379);
  let username = $state('');
  let dbIndex = $state('0');
  let redisMode = $state<'standalone' | 'sentinel' | 'cluster'>('standalone');
  let masterName = $state('');
  let sentinelAddrsText = $state('');
  let clusterAddrsText = $state('');
  let sshHostId = $state('');
  let tlsMode = $state('');
  let env = $state<'local' | 'staging' | 'production'>('local');
  let readOnly = $state(false);
  let password = $state('');

  let loadingConns = $state(false);
  let testingId = $state('');
  let scanning = $state(false);
  let loadingMore = $state(false);
  let inspecting = $state(false);
  let cliRunning = $state(false);

  let deleteConnTarget = $state<DBConnection | null>(null);
  let pendingCliConfirm = $state<{ conn: DBConnection; cmd: string } | null>(null);
  let pendingDeleteKey = $state<string | null>(null);

  let scanSeq = 0;
  let inspectSeq = 0;
  let cliSeq = 0;

  const redisConns = $derived(connections.filter((c) => c.engine === 'redis') as RedisDBConnection[]);
  const activeConn = $derived(redisConns.find((c) => c.id === selectedId) ?? null);
  const activeMode = $derived(
    activeConn?.mode === 'sentinel' || activeConn?.mode === 'cluster' ? activeConn.mode : 'standalone',
  );
  const filteredKeys = $derived.by(() => {
    const q = keyFilter.trim().toLowerCase();
    return keys.filter((k) => {
      if (keyTypeFilter !== 'all' && k.type !== keyTypeFilter) return false;
      if (q && !k.key.toLowerCase().includes(q)) return false;
      return true;
    });
  });
  const filteredKeyRows = $derived.by(() => filteredKeys.map((item) => ({ item, ttl: formatTTL(item.ttlMs) })));
  const detailTTL = $derived(detail ? formatTTL(detail.ttlMs) : null);
  const detailPreview = $derived.by(() => {
    if (!detail) return 'Select a key from SCAN results to preview its formatted value.';
    if (detail.value.length <= VIEWER_PREVIEW_LIMIT) return detail.value;
    return `${detail.value.slice(0, VIEWER_PREVIEW_LIMIT)}\n\n… (preview truncated at 64 KiB of ${detail.value.length} chars; use Copy for full value)`;
  });
  const cliOutPreview = $derived.by(() => {
    if (!cliOut) return '';
    if (cliOut.length <= VIEWER_PREVIEW_LIMIT) return cliOut;
    return `${cliOut.slice(0, VIEWER_PREVIEW_LIMIT)}\n\n… (preview truncated at 64 KiB of ${cliOut.length} chars)`;
  });

  const TTL_NONE = { text: 'no TTL', cls: 'off' } as const;
  const TTL_EXPIRED = { text: 'expired/missing', cls: 'red' } as const;
  const TTL_SUBSEC = { text: '<1s', cls: 'warn' } as const;
  const ttlCache = new Map<number, { text: string; cls: string }>();

  const KEY_TYPE_OPTIONS: UiSelectItem[] = [
    { value: 'all', label: 'All types' },
    { value: 'string', label: 'string' },
    { value: 'hash', label: 'hash' },
    { value: 'list', label: 'list' },
    { value: 'set', label: 'set' },
    { value: 'zset', label: 'zset' },
    { value: 'stream', label: 'stream' },
  ];

  const MODE_OPTIONS: UiSelectItem[] = [
    { value: 'standalone', label: 'Standalone' },
    { value: 'sentinel', label: 'Sentinel' },
    { value: 'cluster', label: 'Cluster' },
  ];

  const ENV_OPTIONS: UiSelectItem[] = [
    { value: 'local', label: 'local' },
    { value: 'staging', label: 'staging' },
    { value: 'production', label: 'production' },
  ];

  const TLS_OPTIONS: UiSelectItem[] = [
    { value: '', label: 'auto' },
    { value: 'disable', label: 'disable' },
    { value: 'skip-verify', label: 'skip-verify' },
    { value: 'require', label: 'require' },
    { value: 'verify-ca', label: 'verify-ca' },
    { value: 'verify-full', label: 'verify-full' },
  ];

  const INSPECTOR_TABS: UiTabItem[] = [
    { id: 'value', label: 'Value', icon: 'code' },
    { id: 'console', label: 'Console', icon: 'terminal' },
    { id: 'streams', label: 'Streams', icon: 'layers' },
    { id: 'prob', label: 'HLL / Bitmap', icon: 'hash' },
    { id: 'pubsub', label: 'Pub/Sub', icon: 'zap' },
  ];

  const connSelectItems = $derived<UiSelectItem[]>(redisConns.map((c) => ({ value: c.id, label: c.label })));

  const sshSelectItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Direct (no SSH)' },
    ...sshHosts.map((h) => ({ value: h.id, label: `SSH: ${h.label}` })),
  ]);

  const activeEnvTone = $derived<'ok' | 'warn' | 'err'>(
    activeConn?.env === 'production' ? 'err' : activeConn?.env === 'staging' ? 'warn' : 'ok',
  );

  const connMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'new-conn',
        label: 'New connection',
        icon: 'plus',
        onSelect: openNewConnDialog,
      },
    ];
    if (activeConn) {
      items.push(
        {
          id: 'test-conn',
          label: testingId === activeConn.id ? 'Testing…' : 'Test connection',
          icon: 'plug',
          disabled: testingId === activeConn.id,
          onSelect: () => void testConn(activeConn),
        },
        {
          id: 'edit-conn',
          label: 'Edit connection',
          icon: 'edit',
          onSelect: () => startEditConn(activeConn),
        },
        { kind: 'separator', id: 'sep-del' },
        {
          id: 'delete-conn',
          label: 'Delete connection',
          icon: 'trash',
          danger: true,
          onSelect: () => (deleteConnTarget = activeConn),
        },
      );
    }
    items.push(
      { kind: 'separator', id: 'sep-ref' },
      {
        id: 'refresh-conns',
        label: 'Refresh connections',
        icon: 'refresh',
        onSelect: () => void refresh(true),
      },
    );
    return items;
  });

  const keyMenuItems = $derived.by<UiMenuItem[]>(() => {
    if (!detail) return [];
    const items: UiMenuItem[] = [
      {
        id: 'copy-key',
        label: 'Copy key name',
        icon: 'copy',
        onSelect: () => detail && void safeCopy(detail.key, 'Key name copied'),
      },
      {
        id: 'copy-val',
        label: 'Copy value',
        icon: 'copy',
        onSelect: () => detail && void safeCopy(detail.value, 'Value copied'),
      },
    ];
    if (activeConn && !activeConn.readOnly) {
      items.push({ kind: 'separator', id: 'sep-key' });
      if (detail.type === 'string') {
        items.push({
          id: 'edit-key',
          label: 'Edit value',
          icon: 'edit',
          onSelect: () => {
            if (!detail) return;
            editKeyName = detail.key;
            editKeyValue = detail.value;
            editKeyTTL = detail.ttlMs > 0 ? Math.ceil(detail.ttlMs / 1000) : 0;
            editKeyOpen = true;
          },
        });
      }
      items.push({
        id: 'delete-key',
        label: 'Delete key',
        icon: 'trash',
        danger: true,
        onSelect: () => (pendingDeleteKey = detail?.key ?? null),
      });
    }
    return items;
  });

  function typeTag(t: string): string {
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

  function openNewConnDialog() {
    resetForm();
    formOpen = true;
  }

  function openNewKeyEditor() {
    editKeyName = '';
    editKeyValue = '';
    editKeyTTL = 0;
    editKeyOpen = true;
  }

  function formatTTL(ttlMs: number): { text: string; cls: string } {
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

  function isMutatingCommand(cmd: string): boolean {
    const op = cmd.trim().split(/\s+/)[0]?.toUpperCase() ?? '';
    return Boolean(op) && !READ_ONLY_REDIS_CMDS.has(op);
  }

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    if (ok) {
      onLog('redis', 'ok', okMsg);
    } else {
      onLog('redis', 'warn', 'Clipboard write failed — copy manually.');
    }
  }

  function parseAddrList(raw: string): string[] {
    return raw
      .split(/[\s,]+/)
      .map((s) => s.trim())
      .filter(Boolean);
  }

  function resetForm() {
    editingId = '';
    label = '';
    host = '127.0.0.1';
    port = 6379;
    username = '';
    dbIndex = '0';
    redisMode = 'standalone';
    masterName = '';
    sentinelAddrsText = '';
    clusterAddrsText = '';
    sshHostId = '';
    tlsMode = '';
    env = 'local';
    readOnly = false;
    password = '';
    formErr = '';
  }

  function startEditConn(c: RedisDBConnection) {
    editingId = c.id;
    label = c.label;
    host = c.host;
    port = c.port || 6379;
    username = c.username || '';
    redisMode = c.mode === 'sentinel' || c.mode === 'cluster' ? c.mode : 'standalone';
    dbIndex = redisMode === 'cluster' ? '0' : c.databaseName || '0';
    masterName = c.masterName || '';
    sentinelAddrsText = (c.sentinelAddrs ?? []).join('\n');
    clusterAddrsText = (c.clusterAddrs ?? []).join('\n');
    sshHostId = c.sshHostId || '';
    tlsMode = c.tlsMode || '';
    env = c.env === 'staging' || c.env === 'production' ? c.env : 'local';
    readOnly = c.env === 'production' ? true : c.readOnly;
    password = '';
    formErr = '';
    formOpen = true;
  }

  function selectConn(id: string) {
    selectedId = id;
    savePref('redisConnId', id);
    scanSeq++;
    inspectSeq++;
    cliSeq++;
    scanning = false;
    loadingMore = false;
    inspecting = false;
    cliRunning = false;
    keys = [];
    nextCursor = 0;
    hasScanned = false;
    keyFilter = '';
    detail = null;
    cliOut = '';
    errMsg = '';
  }

  async function refresh(forceConns = false) {
    loadingConns = true;
    errMsg = '';
    try {
      const [nextConns, nextSSH] = await Promise.all([
        cachedFetch('db:connections', 45_000, () => databaseApi.listDBConnections(), forceConns),
        cachedFetch('ssh:hosts', 45_000, () => sshApi.listSSHHosts(), false),
      ]);
      connections = nextConns;
      sshHosts = nextSSH;
      const nextRedis = nextConns.filter((c) => c.engine === 'redis');
      if (nextRedis.length === 0) {
        selectedId = '';
        keys = [];
        detail = null;
        nextCursor = 0;
        hasScanned = false;
      } else if (!nextRedis.some((c) => c.id === selectedId)) {
        selectConn(nextRedis[0].id);
      }
    } catch (err) {
      errMsg = String(err);
      onLog('redis', 'err', errMsg);
    } finally {
      loadingConns = false;
    }
  }

  async function saveConn() {
    formErr = '';
    if (!label.trim()) {
      formErr = 'Enter a label for the Redis connection.';
      return;
    }
    const sentinelAddrs = parseAddrList(sentinelAddrsText);
    const clusterAddrs = parseAddrList(clusterAddrsText);
    let cleanHost = host.trim();
    let p = Number(port);
    if (redisMode === 'standalone') {
      if (!cleanHost) {
        formErr = 'Enter a host for the Redis connection.';
        return;
      }
      if (!Number.isInteger(p) || p < 1 || p > 65535) {
        formErr = 'Enter a valid port (1–65535).';
        return;
      }
    } else if (redisMode === 'sentinel') {
      if (!masterName.trim()) {
        formErr = 'Sentinel mode requires a master name.';
        return;
      }
      if (sentinelAddrs.length === 0) {
        formErr = 'Enter at least one Sentinel address (host:port).';
        return;
      }
      if (!cleanHost) cleanHost = sentinelAddrs[0].split(':')[0] || '127.0.0.1';
      if (!Number.isInteger(p) || p < 1 || p > 65535) p = 26379;
    } else if (redisMode === 'cluster') {
      if (clusterAddrs.length === 0) {
        formErr = 'Enter at least one Cluster seed address (host:port).';
        return;
      }
      if (!cleanHost) cleanHost = clusterAddrs[0].split(':')[0] || '127.0.0.1';
      if (!Number.isInteger(p) || p < 1 || p > 65535) p = 6379;
    }
    const cleanDB = redisMode === 'cluster' ? '0' : dbIndex.trim() || '0';
    if (!/^\d+$/.test(cleanDB)) {
      formErr = 'Database index must be a non-negative integer.';
      return;
    }
    const pw = password;
    const targetEnv = env;
    const targetReadOnly = targetEnv === 'production' ? true : readOnly;
    const payload: RedisDBConnection = {
      id: editingId || '',
      label: label.trim(),
      engine: 'redis',
      host: cleanHost,
      port: p,
      username: username.trim(),
      databaseName: cleanDB,
      filePath: '',
      secretRef: '',
      sshHostId,
      env: targetEnv,
      readOnly: targetReadOnly,
      tlsMode: tlsMode || '',
      mode: redisMode,
      masterName: redisMode === 'sentinel' ? masterName.trim() : '',
      sentinelAddrs: redisMode === 'sentinel' ? sentinelAddrs : [],
      clusterAddrs: redisMode === 'cluster' ? clusterAddrs : [],
    };
    try {
      const saved = await databaseApi.saveDBConnection(payload as DBConnection, pw);
      resetForm();
      formOpen = false;
      onLog('redis', 'ok', `Saved Redis connection "${saved.label}"`);
      invalidateCache('db:connections');
      selectConn(saved.id);
      await refresh(true);
    } catch (err) {
      formErr = String(err);
    } finally {
      password = '';
    }
  }

  async function testConn(c: DBConnection) {
    testingId = c.id;
    errMsg = '';
    try {
      await databaseApi.testDBConnection(c.id);
      onLog('redis', 'ok', `Connection "${c.label}" succeeded`);
    } catch (err) {
      errMsg = `Test failed for "${c.label}": ${String(err)}`;
      onLog('redis', 'err', errMsg);
    } finally {
      testingId = '';
    }
  }

  async function confirmDeleteConn() {
    const tgt = deleteConnTarget;
    deleteConnTarget = null;
    if (!tgt) return;
    try {
      await databaseApi.deleteDBConnection(tgt.id);
      invalidateCache('db:connections');
      if (editingId === tgt.id) resetForm();
      if (selectedId === tgt.id) selectedId = '';
      onLog('redis', 'ok', `Deleted connection "${tgt.label}"`);
      await refresh(true);
    } catch (err) {
      errMsg = String(err);
      onLog('redis', 'err', errMsg);
    }
  }

  async function scan(append = false) {
    if (!selectedId) return;
    const connId = selectedId;
    const cursor = append ? nextCursor : 0;
    const seq = ++scanSeq;
    if (append) {
      loadingMore = true;
    } else {
      scanning = true;
    }
    errMsg = '';
    try {
      const res = await redisApi.redisScan(connId, pattern.trim() || '*', cursor, 100);
      if (seq !== scanSeq) return;
      if (append) {
        const seen = new Set(keys.map((k) => k.key));
        const merged = [...keys];
        for (const item of res.keys) {
          if (!seen.has(item.key)) {
            seen.add(item.key);
            merged.push(item);
          }
        }
        keys = merged;
      } else {
        keys = res.keys;
      }
      nextCursor = res.cursor;
      hasScanned = true;
    } catch (err) {
      if (seq !== scanSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === scanSeq) {
        scanning = false;
        loadingMore = false;
      }
    }
  }

  async function inspect(k: string) {
    if (!selectedId) return;
    const connId = selectedId;
    const seq = ++inspectSeq;
    inspecting = true;
    errMsg = '';
    try {
      const res = await redisApi.redisGetKey(connId, k);
      if (seq !== inspectSeq) return;
      detail = res;
      inspectorTab = 'value';
    } catch (err) {
      if (seq !== inspectSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === inspectSeq) inspecting = false;
    }
  }

  async function executeCli(connId: string, cmd: string, confirmProd = false) {
    const seq = ++cliSeq;
    cliRunning = true;
    errMsg = '';
    try {
      const out = await redisApi.redisExecConfirmed(connId, cmd, confirmProd);
      if (seq !== cliSeq) return;
      cliOut = out;
      if (cliHistory[0] !== cmd) {
        cliHistory = [cmd, ...cliHistory].slice(0, MAX_CLI_HISTORY);
      }
      cliHistIdx = -1;
    } catch (err) {
      if (seq !== cliSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === cliSeq) cliRunning = false;
    }
  }

  let pendingProdAction = $state<{
    title: string;
    message: string;
    confirmLabel: string;
    run: () => Promise<void>;
  } | null>(null);

  function guardProdMutation(
    title: string,
    message: string,
    confirmLabel: string,
    run: (confirmProd: boolean) => Promise<void>,
  ) {
    if (!activeConn) return;
    if (activeConn.env === 'production' && !activeConn.readOnly) {
      pendingProdAction = { title, message, confirmLabel, run: () => run(true) };
      return;
    }
    void run(false);
  }

  async function runSaveKeyEntry(confirmProd: boolean) {
    if (!activeConn || !editKeyName.trim()) return;
    const connId = activeConn.id;
    const keyName = editKeyName.trim();
    const keyVal = editKeyValue;
    const keyTTL = Number(editKeyTTL) || 0;
    errMsg = '';
    try {
      await redisApi.redisSetKey(connId, keyName, keyVal, keyTTL, confirmProd);
      if (selectedId !== connId) return;
      onLog('redis', 'ok', `Saved key "${keyName}"`);
      editKeyOpen = false;
      await scan(false);
      if (selectedId === connId) await inspect(keyName);
    } catch (err) {
      if (selectedId === connId) errMsg = String(err);
    }
  }

  function saveKeyEntry() {
    if (!activeConn || !editKeyName.trim()) return;
    const k = editKeyName.trim();
    guardProdMutation(
      `Save key "${k}" on production?`,
      `Overwrite "${k}" on production Redis "${activeConn.label}"?`,
      'Save key',
      runSaveKeyEntry,
    );
  }

  async function confirmDeleteKey() {
    const k = pendingDeleteKey;
    pendingDeleteKey = null;
    if (!activeConn || !k) return;
    const connId = activeConn.id;
    const confirmProd = activeConn.env === 'production' && !activeConn.readOnly;
    errMsg = '';
    try {
      await redisApi.redisDeleteKeys(connId, [k], confirmProd);
      if (selectedId !== connId) return;
      onLog('redis', 'ok', `Deleted key "${k}"`);
      if (detail?.key === k) detail = null;
      keys = keys.filter((item) => item.key !== k);
    } catch (err) {
      if (selectedId === connId) errMsg = String(err);
    }
  }

  async function runRenameActiveKey(confirmProd: boolean) {
    if (!activeConn || !detail || !renameVal.trim() || renameVal.trim() === detail.key) return;
    const connId = activeConn.id;
    const oldKey = detail.key;
    const nextName = renameVal.trim();
    errMsg = '';
    try {
      await redisApi.redisRenameKey(connId, oldKey, nextName, confirmProd);
      if (selectedId !== connId) return;
      onLog('redis', 'ok', `Renamed key to "${nextName}"`);
      renameVal = '';
      await scan(false);
      if (selectedId === connId) await inspect(nextName);
    } catch (err) {
      if (selectedId === connId) errMsg = String(err);
    }
  }

  function renameActiveKey() {
    if (!activeConn || !detail || !renameVal.trim() || renameVal.trim() === detail.key) return;
    const oldKey = detail.key;
    const nextName = renameVal.trim();
    guardProdMutation(
      `Rename "${oldKey}" on production?`,
      `Rename "${oldKey}" to "${nextName}" on production Redis "${activeConn.label}"?`,
      'Rename key',
      runRenameActiveKey,
    );
  }

  async function runUpdateActiveTTL(secs: number, confirmProd: boolean) {
    if (!activeConn || !detail) return;
    const connId = activeConn.id;
    const targetKey = detail.key;
    errMsg = '';
    try {
      await redisApi.redisSetTTL(connId, targetKey, secs, confirmProd);
      if (selectedId !== connId) return;
      onLog('redis', 'ok', `Updated TTL for "${targetKey}" to ${secs}s`);
      ttlVal = '';
      await inspect(targetKey);
    } catch (err) {
      if (selectedId === connId) errMsg = String(err);
    }
  }

  function updateActiveTTL() {
    if (!activeConn || !detail || ttlVal.trim() === '') return;
    const secs = Number(ttlVal);
    if (!Number.isInteger(secs) || secs < -1) {
      errMsg = 'TTL must be -1 (persist) or >= 0 seconds.';
      return;
    }
    const targetKey = detail.key;
    guardProdMutation(
      `Update TTL on production?`,
      `Set TTL for "${targetKey}" to ${secs}s on production Redis "${activeConn.label}"?`,
      'Set TTL',
      (confirmProd) => runUpdateActiveTTL(secs, confirmProd),
    );
  }

  async function loadServerInfo() {
    if (!activeConn) return;
    const connId = activeConn.id;
    const seq = ++cliSeq;
    errMsg = '';
    try {
      const out = await redisApi.redisInfo(connId, '');
      if (selectedId !== connId || seq !== cliSeq) return;
      cliOut = out;
    } catch (err) {
      if (selectedId === connId && seq === cliSeq) errMsg = String(err);
    }
  }

  async function loadSlowLog() {
    if (!activeConn) return;
    const connId = activeConn.id;
    const seq = ++cliSeq;
    errMsg = '';
    try {
      const entries = await redisApi.redisSlowLog(connId, 32);
      if (selectedId !== connId || seq !== cliSeq) return;
      cliOut = entries.length
        ? entries.map((e) => `#${e.id} [${e.time}] (${e.durationUs}us) ${e.args.join(' ')}`).join('\n')
        : '(slowlog empty)';
    } catch (err) {
      if (selectedId === connId && seq === cliSeq) errMsg = String(err);
    }
  }

  function requestRunCli(explicit?: string) {
    const cmd = (explicit ?? cliCmd).trim();
    if (!activeConn || !cmd || cliRunning) return;
    cliCmd = cmd;
    if (
      !activeConn.readOnly &&
      (activeConn.env === 'staging' || activeConn.env === 'production') &&
      isMutatingCommand(cmd)
    ) {
      pendingCliConfirm = { conn: activeConn, cmd };
      return;
    }
    void executeCli(activeConn.id, cmd);
  }

  function handleCliKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && !cliRunning) {
      e.preventDefault();
      requestRunCli();
      return;
    }
    if (e.key === 'ArrowUp' && cliHistory.length > 0) {
      e.preventDefault();
      const nextIdx = Math.min(cliHistory.length - 1, cliHistIdx + 1);
      cliHistIdx = nextIdx;
      cliCmd = cliHistory[nextIdx];
    } else if (e.key === 'ArrowDown' && cliHistIdx >= 0) {
      e.preventDefault();
      const nextIdx = cliHistIdx - 1;
      cliHistIdx = nextIdx;
      cliCmd = nextIdx >= 0 ? cliHistory[nextIdx] : '';
    }
  }

  onMount(() => {
    void refresh(false);
  });
</script>

<div class="workbench">
  <UiToolbar title="Redis">
    {#snippet meta()}
      {#if activeConn}
        <UiStatusDot tone={activeEnvTone} label={activeConn.label} title={activeConn.env} />
        <span class="mono muted truncate">
          {#if activeMode === 'sentinel'}
            sentinel:{activeConn.masterName || '?'} · db{activeConn.databaseName || '0'}{activeConn.sshHostId ? ' · SSH' : ''}
          {:else if activeMode === 'cluster'}
            cluster ({activeConn.clusterAddrs?.length || 1} seeds) · db0{activeConn.sshHostId ? ' · SSH' : ''}
          {:else}
            {activeConn.host}:{activeConn.port}/db{activeConn.databaseName || '0'}{activeConn.sshHostId ? ' · SSH' : ''}
          {/if}
        </span>
      {:else}
        <span class="muted">No connection</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      <UiTooltip content={safeModeDefault ? 'Safe Mode ON · KEYS * and FLUSH disabled' : 'Safe Mode OFF'} side="bottom">
        {#snippet child({ props })}
          <span {...props} class="safe-icon" class:safe-on={safeModeDefault} class:safe-off={!safeModeDefault}>
            <Icon name={safeModeDefault ? 'shield' : 'alert-triangle'} size={15} />
          </span>
        {/snippet}
      </UiTooltip>
      {#if activeConn && !activeConn.readOnly}
        <UiButton size="sm" icon="plus" onclick={openNewKeyEditor}>Set key</UiButton>
      {/if}
      <UiDropdownMenu
        triggerClass="btn-icon"
        triggerIcon="more-horizontal"
        align="end"
        ariaLabel="Redis actions"
        items={connMenuItems}
      />
    {/snippet}
  </UiToolbar>

  {#if activeConn?.readOnly || activeConn?.env === 'production'}
    <div class="inline-banner {activeConn.env === 'production' ? 'err' : 'warn'}">
      <span>
        {#if activeConn.env === 'production'}
          {activeConn.readOnly
            ? 'Production Redis (read-only locked). Mutating commands are blocked.'
            : 'Production Redis (writes unlocked). Mutating commands require confirmation.'}
        {:else}
          Read-only lock active. Only commands in the read-only allowlist can run.
        {/if}
      </span>
      <span class="mono banner-tag">
        {activeConn.env === 'production' && activeConn.readOnly ? 'PROD · RO' : activeConn.readOnly ? 'RO' : 'PROD'}
      </span>
    </div>
  {/if}

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-text">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <div class="wb-body">
    <UiSplitPane
      storageKey="redisSplit"
      defaultSize={276}
      minFirst={210}
      maxFirst={420}
      minSecond={320}
      ariaLabel="Resize Redis sidebar"
    >
      {#snippet first()}
        <aside class="wb-sidebar redis-sidebar">
          <div class="wb-sidebar-head conn-select-head">
            <div class="flex-1 min-w-0">
              <UiSelect
                fullWidth
                compact
                ariaLabel="Redis connection"
                placeholder={loadingConns ? 'Loading…' : 'No connections…'}
                items={connSelectItems}
                value={selectedId}
                disabled={redisConns.length === 0}
                onValueChange={selectConn}
              />
            </div>
            <UiButton
              variant="icon"
              size="sm"
              icon="plus"
              title="New Redis connection"
              ariaLabel="New Redis connection"
              onclick={openNewConnDialog}
            />
            {#if activeConn}
              <UiButton
                variant="icon"
                size="sm"
                icon="edit"
                title={`Edit ${activeConn.label}`}
                ariaLabel={`Edit connection ${activeConn.label}`}
                onclick={() => activeConn && startEditConn(activeConn)}
              />
            {/if}
          </div>

          <div class="scan-bar">
            <input
              class="ui-input mono flex-1 scan-in"
              aria-label="SCAN key pattern"
              placeholder="Pattern (e.g. session:*)"
              bind:value={pattern}
              onkeydown={(e) => {
                if (e.key === 'Enter' && selectedId && !scanning) {
                  e.preventDefault();
                  void scan(false);
                }
              }}
            />
            <UiButton
              variant="primary"
              size="sm"
              disabled={!selectedId || scanning}
              loading={scanning}
              onclick={() => scan(false)}
            >
              {scanning ? 'Scan…' : 'SCAN'}
            </UiButton>
          </div>

          <div class="filter-bar">
            <div class="filter-search flex-1 min-w-0">
              <span class="search-ico" aria-hidden="true">
                <Icon name="search" size={13} />
              </span>
              <input
                class="search-in"
                aria-label="Filter loaded keys"
                placeholder="Filter keys…"
                bind:value={keyFilter}
              />
            </div>
            <UiSelect
              compact
              ariaLabel="Filter key type"
              items={KEY_TYPE_OPTIONS}
              value={keyTypeFilter}
              onValueChange={(v) => (keyTypeFilter = v)}
            />
          </div>

          <div class="wb-sidebar-list">
            {#if scanning}
              <div class="key-skel-wrap">
                <div class="skel key-skel"></div>
                <div class="skel key-skel"></div>
                <div class="skel key-skel"></div>
                <div class="skel key-skel"></div>
              </div>
            {:else if keys.length === 0}
              <UiEmptyState
                centered
                icon="key"
                title={selectedId ? 'No keys loaded' : 'No connection'}
                description={selectedId ? 'Run SCAN to browse keys.' : 'Add a Redis connection to begin.'}
              >
                {#snippet action()}
                  {#if selectedId}
                    <UiButton size="sm" variant="primary" disabled={scanning} onclick={() => scan(false)}>
                      Run SCAN
                    </UiButton>
                  {:else}
                    <UiButton size="sm" variant="primary" icon="plus" onclick={openNewConnDialog}>
                      Add connection
                    </UiButton>
                  {/if}
                {/snippet}
              </UiEmptyState>
            {:else if filteredKeys.length === 0}
              <div class="sidebar-empty-note muted">No keys match "{keyFilter}".</div>
            {:else}
              {#each filteredKeyRows as { item: k, ttl } (k.key)}
                <button
                  class="list-row key-row"
                  class:sel-row={detail?.key === k.key}
                  type="button"
                  aria-pressed={detail?.key === k.key}
                  onclick={() => inspect(k.key)}
                >
                  <span class="type-tag mono type-{k.type}" title={k.type}>{typeTag(k.type)}</span>
                  <span class="mono key-name" title={k.key}>{k.key}</span>
                  {#if k.ttlMs !== -1}
                    <span class="mono key-ttl ttl-{ttl.cls}">{ttl.text}</span>
                  {/if}
                </button>
              {/each}
            {/if}
          </div>

          {#if hasScanned}
            <div class="scan-foot">
              <span class="mono muted foot-meta">
                {keys.length} loaded · {nextCursor === 0 ? 'complete' : `cursor ${nextCursor}`}
              </span>
              {#if nextCursor !== 0}
                <UiButton size="sm" disabled={loadingMore || scanning} loading={loadingMore} onclick={() => scan(true)}>
                  More
                </UiButton>
              {/if}
            </div>
          {/if}
        </aside>
      {/snippet}

      {#snippet second()}
        <section class="wb-pane redis-main">
          <div class="wb-pane-head redis-tabs-head">
            <UiTabs
              variant="underline"
              size="sm"
              ariaLabel="Redis inspector tabs"
              items={INSPECTOR_TABS}
              value={inspectorTab}
              onValueChange={(v) => (inspectorTab = v as 'value' | 'console' | 'streams' | 'prob' | 'pubsub')}
            />
            {#if inspectorTab === 'value' && detail && detailTTL}
              <div class="row-gap-sm min-w-0">
                <span class="mono muted head-meta">{detail.type} · TTL {detailTTL.text}</span>
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="refresh"
                  disabled={inspecting}
                  title="Refresh key"
                  ariaLabel="Refresh key"
                  onclick={() => detail && inspect(detail.key)}
                />
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="copy"
                  title="Copy value"
                  ariaLabel="Copy value"
                  onclick={() => detail && safeCopy(detail.value, 'Value copied')}
                />
                <UiDropdownMenu
                  triggerClass="btn-icon sm"
                  triggerIcon="more-horizontal"
                  triggerIconSize={14}
                  align="end"
                  ariaLabel="Key actions"
                  items={keyMenuItems}
                />
              </div>
            {:else if inspectorTab === 'console' && cliOut}
              <div class="row-gap-sm">
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="copy"
                  title="Copy output"
                  ariaLabel="Copy CLI output"
                  onclick={() => safeCopy(cliOut, 'CLI output copied')}
                />
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="eraser"
                  title="Clear output"
                  ariaLabel="Clear CLI output"
                  onclick={() => (cliOut = '')}
                />
              </div>
            {/if}
          </div>

          {#if inspectorTab === 'value'}
            {#if detail}
              <div class="key-meta-bar">
                <span class="mono key-meta-name" title={detail.key}>{detail.key}</span>
                {#if activeConn && !activeConn.readOnly}
                  <div class="meta-controls">
                    <form
                      class="inline-ctl"
                      onsubmit={(e) => {
                        e.preventDefault();
                        renameActiveKey();
                      }}
                    >
                      <input
                        class="ui-input mono meta-in rename-in"
                        aria-label="Rename key"
                        placeholder="Rename to…"
                        bind:value={renameVal}
                      />
                      <UiButton
                        variant="icon"
                        size="sm"
                        type="submit"
                        icon="check"
                        disabled={!renameVal.trim() || renameVal.trim() === detail.key}
                        title="Apply rename"
                        ariaLabel="Rename key"
                      />
                    </form>
                    <form
                      class="inline-ctl"
                      onsubmit={(e) => {
                        e.preventDefault();
                        updateActiveTTL();
                      }}
                    >
                      <input
                        class="ui-input mono meta-in ttl-in"
                        type="number"
                        aria-label="TTL seconds"
                        placeholder="TTL (s)"
                        bind:value={ttlVal}
                      />
                      <UiButton
                        variant="icon"
                        size="sm"
                        type="submit"
                        icon="check"
                        disabled={ttlVal.trim() === ''}
                        title="Set TTL (-1 to persist)"
                        ariaLabel="Set TTL"
                      />
                    </form>
                  </div>
                {/if}
              </div>
            {/if}

            {#if inspecting && !detail}
              <div class="viewer-skel-wrap">
                <div class="skel viewer-skel"></div>
              </div>
            {:else if !detail}
              <UiEmptyState
                centered
                icon="key"
                title="No key selected"
                description="Run SCAN and select a key from the sidebar to inspect its value."
              />
            {:else}
              <pre class="redis-viewer">{detailPreview}</pre>
            {/if}
          {:else if inspectorTab === 'console'}
            <div class="cli-quick-bar">
              {#each ['PING', 'DBSIZE'] as qCmd (qCmd)}
                <UiButton
                  size="sm"
                  variant="ghost"
                  disabled={!selectedId || cliRunning}
                  onclick={() => requestRunCli(qCmd)}
                >
                  {qCmd}
                </UiButton>
              {/each}
              <UiButton size="sm" variant="ghost" disabled={!selectedId} onclick={loadServerInfo}>INFO</UiButton>
              <UiButton size="sm" variant="ghost" disabled={!selectedId} onclick={loadSlowLog}>SLOWLOG</UiButton>
            </div>
            <pre class="redis-viewer cli-output">{cliOutPreview || 'Run a safe command below (↑/↓ for history).'}</pre>
            <div class="cli-input-bar">
              <span class="mono muted cli-prompt" aria-hidden="true">&gt;</span>
              <input
                class="ui-input mono flex-1 cli-in"
                aria-label="Redis CLI command"
                placeholder="PING, INFO, GET user:1 (↑/↓ history)"
                bind:value={cliCmd}
                onkeydown={handleCliKeydown}
              />
              <UiButton
                variant="primary"
                size="sm"
                icon="play"
                disabled={!selectedId || cliRunning || !cliCmd.trim()}
                loading={cliRunning}
                onclick={() => requestRunCli()}
              >
                Run
              </UiButton>
            </div>
          {:else if inspectorTab === 'streams'}
            <RedisStreamsPanel
              conn={activeConn}
              initialKey={detail?.type === 'stream' ? detail.key : ''}
              {onLog}
              onGuardMutation={guardProdMutation}
            />
          {:else if inspectorTab === 'prob'}
            <RedisProbabilisticPanel conn={activeConn} {onLog} onGuardMutation={guardProdMutation} />
          {:else if inspectorTab === 'pubsub'}
            <RedisPubSubPanel conn={activeConn} {onLog} />
          {/if}
        </section>
      {/snippet}
    </UiSplitPane>
  </div>
</div>

<UiDialog
  open={formOpen}
  onClose={() => {
    resetForm();
    formOpen = false;
  }}
  title={editingId ? 'Edit Redis connection' : 'New Redis connection'}
  width="500px"
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void saveConn();
    }}
  >
    <div class="form-grid-2">
      <UiFormField label="Label" forId="redis-label" required>
        <input id="redis-label" class="ui-input" placeholder="local-redis" bind:value={label} />
      </UiFormField>
      <UiFormField label="Topology mode" forId="redis-mode">
        <UiSelect
          id="redis-mode"
          fullWidth
          ariaLabel="Redis topology mode"
          items={MODE_OPTIONS}
          value={redisMode}
          onValueChange={(v) => {
            redisMode = v as 'standalone' | 'sentinel' | 'cluster';
            if (redisMode === 'cluster') dbIndex = '0';
          }}
        />
      </UiFormField>
      {#if redisMode === 'standalone'}
        <UiFormField label="Host" forId="redis-host" required>
          <input id="redis-host" class="ui-input mono" placeholder="127.0.0.1" bind:value={host} />
        </UiFormField>
        <UiFormField label="Port" forId="redis-port" required>
          <input id="redis-port" class="ui-input mono" type="number" min="1" max="65535" bind:value={port} />
        </UiFormField>
      {:else if redisMode === 'sentinel'}
        <UiFormField label="Master name" forId="redis-master" required>
          <input id="redis-master" class="ui-input mono" placeholder="mymaster" bind:value={masterName} />
        </UiFormField>
        <div class="span-2">
          <UiFormField label="Sentinel addresses (host:port, comma or newline)" forId="redis-sentinels" required>
            <textarea
              id="redis-sentinels"
              class="ui-textarea mono"
              rows="2"
              placeholder={'127.0.0.1:26379\n127.0.0.1:26380'}
              bind:value={sentinelAddrsText}
            ></textarea>
          </UiFormField>
        </div>
      {:else}
        <div class="span-2">
          <UiFormField label="Cluster seed addresses (host:port, comma or newline)" forId="redis-clusters" required>
            <textarea
              id="redis-clusters"
              class="ui-textarea mono"
              rows="2"
              placeholder={'127.0.0.1:7000\n127.0.0.1:7001'}
              bind:value={clusterAddrsText}
            ></textarea>
          </UiFormField>
        </div>
      {/if}
      <UiFormField label={redisMode === 'cluster' ? 'DB index (fixed 0)' : 'DB index'} forId="redis-db">
        <input
          id="redis-db"
          class="ui-input mono"
          inputmode="numeric"
          placeholder="0"
          disabled={redisMode === 'cluster'}
          bind:value={dbIndex}
        />
      </UiFormField>
      <UiFormField label="Username (ACL, optional)" forId="redis-user">
        <input id="redis-user" class="ui-input mono" placeholder="default" bind:value={username} />
      </UiFormField>
      <UiFormField label="Password (Keyring)" forId="redis-pass">
        <input
          id="redis-pass"
          class="ui-input"
          type="password"
          autocomplete="new-password"
          placeholder={editingId ? 'Leave blank to keep saved' : 'Optional'}
          bind:value={password}
        />
      </UiFormField>
      <UiFormField label="Environment" forId="redis-env">
        <UiSelect
          id="redis-env"
          fullWidth
          ariaLabel="Environment"
          items={ENV_OPTIONS}
          value={env}
          onValueChange={(v) => {
            env = v as 'local' | 'staging' | 'production';
            if (env === 'production') readOnly = true;
          }}
        />
      </UiFormField>
      <UiFormField label="SSH tunnel" forId="redis-ssh">
        <UiSelect
          id="redis-ssh"
          fullWidth
          ariaLabel="SSH tunnel"
          items={sshSelectItems}
          value={sshHostId}
          onValueChange={(v) => (sshHostId = v)}
        />
      </UiFormField>
      <UiFormField label="TLS mode" forId="redis-tls">
        <UiSelect
          id="redis-tls"
          fullWidth
          mono
          ariaLabel="TLS mode"
          items={TLS_OPTIONS}
          value={tlsMode}
          onValueChange={(v) => (tlsMode = v)}
        />
      </UiFormField>
      {#if tlsMode === 'disable'}
        <div class="field-error span-2">Warning: TLS disabled — credentials and values travel in plaintext.</div>
      {/if}
      <div class="chk-wrap span-2">
        <label class="chk">
          <input
            type="checkbox"
            checked={env === 'production' ? true : readOnly}
            disabled={env === 'production'}
            onchange={(e) => (readOnly = (e.currentTarget as HTMLInputElement).checked)}
          />
          <span>Read-only</span>
        </label>
        {#if env === 'production'}
          <span class="form-hint">Locked for production</span>
        {/if}
      </div>
    </div>

    {#if formErr}
      <div class="field-error" role="alert">{formErr}</div>
    {/if}

    <div class="form-actions">
      <UiButton
        onclick={() => {
          resetForm();
          formOpen = false;
        }}
      >
        Cancel
      </UiButton>
      <UiButton variant="primary" type="submit">{editingId ? 'Update connection' : 'Save connection'}</UiButton>
    </div>
  </form>
</UiDialog>

<UiDialog
  open={editKeyOpen && Boolean(activeConn && !activeConn.readOnly)}
  onClose={() => (editKeyOpen = false)}
  title={editKeyName && detail?.key === editKeyName ? 'Edit key' : 'Set key'}
  width="520px"
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void saveKeyEntry();
    }}
  >
    <div class="form-grid-2">
      <UiFormField label="Key name" forId="redis-edit-key" required>
        <input id="redis-edit-key" class="ui-input mono" placeholder="app:feature:flag" bind:value={editKeyName} />
      </UiFormField>
      <UiFormField label="TTL seconds (0 = keep)" forId="redis-edit-ttl">
        <input id="redis-edit-ttl" class="ui-input mono" type="number" bind:value={editKeyTTL} />
      </UiFormField>
    </div>
    <UiFormField label="Value" forId="redis-edit-val">
      <textarea
        id="redis-edit-val"
        class="ui-textarea mono key-val-ta"
        rows="6"
        placeholder="Value"
        bind:value={editKeyValue}></textarea>
    </UiFormField>
    <div class="form-actions">
      <UiButton onclick={() => (editKeyOpen = false)}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" disabled={!editKeyName.trim()}>Save key</UiButton>
    </div>
  </form>
</UiDialog>

<ConfirmModal
  open={deleteConnTarget !== null}
  title={`Delete "${deleteConnTarget?.label ?? ''}"?`}
  message="This removes the Redis connection profile and deletes its stored password from Keyring."
  confirmLabel="Delete connection"
  danger={true}
  onCancel={() => (deleteConnTarget = null)}
  onConfirm={confirmDeleteConn}
/>

<ConfirmModal
  open={pendingCliConfirm !== null}
  title={`Run command on ${pendingCliConfirm?.conn.env ?? ''}?`}
  message={`"${pendingCliConfirm?.cmd ?? ''}" is not in the read-only allowlist. Run it on "${pendingCliConfirm?.conn.label ?? ''}" [${pendingCliConfirm?.conn.env ?? ''}]?`}
  detail={pendingCliConfirm?.cmd ?? ''}
  confirmLabel="Run command"
  danger={true}
  onCancel={() => (pendingCliConfirm = null)}
  onConfirm={() => {
    const tgt = pendingCliConfirm;
    pendingCliConfirm = null;
    if (tgt) void executeCli(tgt.conn.id, tgt.cmd, true);
  }}
/>

<ConfirmModal
  open={pendingDeleteKey !== null}
  title={`Delete key "${pendingDeleteKey ?? ''}"?`}
  message="This permanently removes the Redis key from the active database."
  confirmLabel="Delete key"
  danger={true}
  onCancel={() => (pendingDeleteKey = null)}
  onConfirm={confirmDeleteKey}
/>

<ConfirmModal
  open={pendingProdAction !== null}
  title={pendingProdAction?.title ?? ''}
  message={pendingProdAction?.message ?? ''}
  confirmLabel={pendingProdAction?.confirmLabel ?? 'Confirm'}
  danger={true}
  onCancel={() => (pendingProdAction = null)}
  onConfirm={async () => {
    const fn = pendingProdAction?.run;
    pendingProdAction = null;
    await fn?.();
  }}
/>

<style>
  .safe-icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 26px;
    height: 26px;
  }
  .safe-icon.safe-on {
    color: var(--teal);
  }
  .safe-icon.safe-off {
    color: var(--accent);
  }
  .banner-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
  .redis-sidebar,
  .redis-main {
    height: 100%;
  }
  .conn-select-head {
    gap: 5px;
  }
  .scan-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .scan-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .filter-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
  }
  .filter-search {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .search-ico {
    color: var(--muted);
    display: inline-flex;
    flex: none;
  }
  .search-in {
    flex: 1;
    min-width: 0;
    border: none;
    background: transparent;
    color: var(--text);
    font-size: 0.8571rem;
    padding: 0;
    outline: none;
  }
  .search-in::placeholder {
    color: var(--muted);
  }
  .key-skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px;
  }
  .key-skel {
    height: 28px;
    width: 100%;
  }
  .sidebar-empty-note {
    padding: 12px;
    font-size: 0.8571rem;
  }
  .key-row {
    width: 100%;
    text-align: left;
    gap: 8px;
    padding: 6px 10px;
    cursor: pointer;
    content-visibility: auto;
    contain-intrinsic-size: 0 30px;
  }
  .type-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    text-transform: uppercase;
    min-width: 26px;
    flex: none;
    color: var(--muted);
  }
  .type-tag.type-string {
    color: var(--teal);
  }
  .type-tag.type-hash {
    color: var(--accent);
  }
  .type-tag.type-list,
  .type-tag.type-set,
  .type-tag.type-zset {
    color: var(--text-2);
  }
  .type-tag.type-stream {
    color: var(--red);
  }
  .key-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .key-ttl {
    font-size: 0.7857rem;
    flex: none;
    white-space: nowrap;
    color: var(--muted);
  }
  .key-ttl.ttl-ok {
    color: var(--teal);
  }
  .key-ttl.ttl-warn {
    color: var(--accent);
  }
  .key-ttl.ttl-red {
    color: var(--red);
  }
  .scan-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 10px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .foot-meta,
  .head-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .redis-tabs-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .key-meta-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
    min-width: 0;
  }
  .key-meta-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
    color: var(--text);
  }
  .meta-controls {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .inline-ctl {
    display: inline-flex;
    align-items: center;
    gap: 3px;
  }
  .meta-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 7px;
  }
  .rename-in {
    width: 140px;
  }
  .ttl-in {
    width: 82px;
  }
  .viewer-skel-wrap {
    padding: 14px;
  }
  .viewer-skel {
    height: 160px;
    width: 100%;
  }
  .redis-viewer {
    margin: 0;
    padding: 12px 14px;
    flex: 1;
    min-height: 0;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    overflow: auto;
  }
  .cli-quick-bar {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .cli-input-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .cli-prompt {
    font-weight: 700;
    flex: none;
  }
  .cli-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .span-2 {
    grid-column: 1 / -1;
  }
  .chk-wrap {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.9286rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .chk input {
    margin: 0;
  }
  .key-val-ta {
    width: 100%;
    resize: vertical;
  }
</style>
