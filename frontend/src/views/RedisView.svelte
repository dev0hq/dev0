<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { databaseApi } from '../modules/database/api';
  import { redisApi } from '../modules/redis/api';
  import { sshApi } from '../modules/ssh/api';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import type { DBConnection, RedisKeyDetail, RedisKeyInfo, SSHHost } from '../lib/types';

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
  let editingId = $state('');
  let label = $state('');
  let host = $state('127.0.0.1');
  let port = $state(6379);
  let username = $state('');
  let dbIndex = $state('0');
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

  const redisConns = $derived(connections.filter((c) => c.engine === 'redis'));
  const activeConn = $derived(redisConns.find((c) => c.id === selectedId) ?? null);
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

  function connBadge(c: DBConnection): { cls: string; text: string } {
    if (c.env === 'production') {
      return { cls: 'red', text: c.readOnly ? 'prod · ro' : 'production' };
    }
    if (c.env === 'staging') {
      return { cls: 'warn', text: c.readOnly ? 'staging · ro' : 'staging' };
    }
    return { cls: c.readOnly ? 'off' : 'ok', text: c.readOnly ? 'local · ro' : c.env || 'local' };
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

  function resetForm() {
    editingId = '';
    label = '';
    host = '127.0.0.1';
    port = 6379;
    username = '';
    dbIndex = '0';
    sshHostId = '';
    tlsMode = '';
    env = 'local';
    readOnly = false;
    password = '';
    formErr = '';
  }

  function startEditConn(c: DBConnection) {
    editingId = c.id;
    label = c.label;
    host = c.host;
    port = c.port || 6379;
    username = c.username || '';
    dbIndex = c.databaseName || '0';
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
        formOpen = true;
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
    if (!label.trim() || !host.trim()) {
      formErr = 'Enter both a label and host for the Redis connection.';
      return;
    }
    const p = Number(port);
    if (!Number.isInteger(p) || p < 1 || p > 65535) {
      formErr = 'Enter a valid port (1–65535).';
      return;
    }
    const cleanDB = dbIndex.trim() || '0';
    if (!/^\d+$/.test(cleanDB)) {
      formErr = 'Database index must be a non-negative integer.';
      return;
    }
    const pw = password;
    const targetEnv = env;
    const targetReadOnly = targetEnv === 'production' ? true : readOnly;
    try {
      const saved = await databaseApi.saveDBConnection(
        {
          id: editingId || '',
          label: label.trim(),
          engine: 'redis',
          host: host.trim(),
          port: p,
          username: username.trim(),
          databaseName: cleanDB,
          filePath: '',
          secretRef: '',
          sshHostId,
          env: targetEnv,
          readOnly: targetReadOnly,
          tlsMode: tlsMode || '',
        },
        pw,
      );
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

<div class="page-head">
  <div>
    <h1>Redis</h1>
    <p class="page-sub">
      Cursor-based SCAN browser with typed value preview, TTL inspection, and Safe Mode console (KEYS * and FLUSH
      disabled).
    </p>
  </div>
  <div class="actions">
    <span class="badge {safeModeDefault ? 'ok' : 'warn'}">
      {safeModeDefault ? 'Safe Mode ON' : 'Safe Mode OFF'}
    </span>
    <input
      class="in"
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
    <button class="btn btn-primary" type="button" disabled={!selectedId || scanning} onclick={() => scan(false)}>
      {scanning ? 'Scanning…' : 'SCAN'}
    </button>
  </div>
</div>

{#if activeConn?.readOnly || activeConn?.env === 'production'}
  <div class="banner prod">
    <span>
      {#if activeConn.env === 'production'}
        {activeConn.readOnly
          ? 'Production Redis (read-only locked). Mutating commands are blocked.'
          : 'Production Redis (writes UNLOCKED). Mutating commands require confirmation.'}
      {:else}
        Read-only lock active. Only commands in the read-only allowlist can run.
      {/if}
    </span>
    <span class="badge red">
      {activeConn.env === 'production' && activeConn.readOnly
        ? 'PRODUCTION · READ-ONLY'
        : activeConn.readOnly
          ? 'READ-ONLY'
          : 'PRODUCTION'}
    </span>
  </div>
{/if}

{#if errMsg}
  <div class="err-box" role="alert">{errMsg}</div>
{/if}

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>Connections & keys</span>
      <div class="head-actions">
        <span class="mono muted" style="font-size:0.8571rem;">{keys.length} loaded</span>
        {#if redisConns.length > 0}
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => {
              if (formOpen && editingId) resetForm();
              formOpen = !formOpen;
            }}
          >
            {formOpen ? 'Hide form' : '+ New connection'}
          </button>
        {/if}
      </div>
    </div>
    <div class="panel-body stack">
      {#if loadingConns && redisConns.length === 0}
        <div class="skel row-skel"></div>
        <div class="skel row-skel"></div>
      {:else if redisConns.length > 0}
        <div class="conn-list">
          {#each redisConns as c (c.id)}
            {@const badge = connBadge(c)}
            <div class="conn-card" class:sel={c.id === selectedId}>
              <button
                class="conn-main"
                type="button"
                aria-pressed={c.id === selectedId}
                onclick={() => selectConn(c.id)}
              >
                <div class="conn-title">
                  <strong>{c.label}</strong>
                  <span class="badge {badge.cls}">{badge.text}</span>
                </div>
                <div class="mono muted conn-sub">
                  {c.host}:{c.port}/db{c.databaseName || '0'}{c.sshHostId ? ' via SSH' : ''}{c.tlsMode
                    ? ` · TLS:${c.tlsMode}`
                    : ''}
                </div>
              </button>
              <div class="conn-btns">
                <button class="btn btn-sm" type="button" disabled={testingId === c.id} onclick={() => testConn(c)}>
                  {testingId === c.id ? 'Testing…' : 'Test'}
                </button>
                <button class="btn btn-sm" type="button" onclick={() => startEditConn(c)}>Edit</button>
                <button class="btn btn-sm btn-danger" type="button" onclick={() => (deleteConnTarget = c)}>
                  Delete
                </button>
              </div>
            </div>
          {/each}
        </div>
      {/if}

      {#if formOpen || redisConns.length === 0}
        <form
          class="conn-grid"
          class:has-divider={redisConns.length > 0}
          onsubmit={(e) => {
            e.preventDefault();
            void saveConn();
          }}
        >
          <div class="form-title span-2">
            <span>{editingId ? 'Edit Redis connection' : 'New Redis connection'}</span>
            {#if editingId}
              <button class="btn btn-sm" type="button" onclick={resetForm}>Cancel edit</button>
            {/if}
          </div>
          <label class="field">
            <span>Label</span>
            <input class="in" placeholder="local-redis" bind:value={label} />
          </label>
          <label class="field">
            <span>Host</span>
            <input class="in" placeholder="127.0.0.1" bind:value={host} />
          </label>
          <label class="field">
            <span>Port</span>
            <input class="in" type="number" min="1" max="65535" bind:value={port} />
          </label>
          <label class="field">
            <span>DB index</span>
            <input class="in" inputmode="numeric" placeholder="0" bind:value={dbIndex} />
          </label>
          <label class="field">
            <span>Password (Keyring)</span>
            <input
              class="in"
              type="password"
              autocomplete="new-password"
              placeholder={editingId ? 'Leave blank to keep saved' : 'Optional'}
              bind:value={password}
            />
          </label>
          <label class="field">
            <span>Environment</span>
            <select
              class="in"
              bind:value={env}
              onchange={() => {
                if (env === 'production') readOnly = true;
              }}
            >
              <option value="local">local</option>
              <option value="staging">staging</option>
              <option value="production">production</option>
            </select>
          </label>
          <label class="field">
            <span>SSH tunnel</span>
            <select class="in" bind:value={sshHostId}>
              <option value="">Direct (no SSH)</option>
              {#each sshHosts as h (h.id)}
                <option value={h.id}>SSH: {h.label}</option>
              {/each}
            </select>
          </label>
          <label class="field">
            <span>TLS mode</span>
            <select class="in" bind:value={tlsMode}>
              <option value="">auto</option>
              <option value="disable">disable</option>
              <option value="require">require</option>
              <option value="verify-full">verify-full</option>
            </select>
          </label>
          {#if tlsMode === 'disable'}
            <div class="err-inline span-2">Warning: TLS disabled — credentials and values travel in plaintext.</div>
          {/if}
          {#if formErr}
            <div class="err-inline span-2">{formErr}</div>
          {/if}
          <div class="conn-actions span-2">
            <div class="chk-wrap">
              <label class="chk">
                <input
                  type="checkbox"
                  checked={env === 'production' ? true : readOnly}
                  disabled={env === 'production'}
                  onchange={(e) => (readOnly = (e.currentTarget as HTMLInputElement).checked)}
                />
                Read-only
              </label>
              {#if env === 'production'}
                <span class="muted hint">Locked for production</span>
              {/if}
            </div>
            <button class="btn btn-sm btn-primary" type="submit">{editingId ? 'Update' : 'Add'}</button>
          </div>
        </form>
      {/if}

      <div class="scan-status">
        <input
          class="in filter-in"
          aria-label="Filter loaded keys"
          placeholder="Filter loaded keys…"
          bind:value={keyFilter}
        />
        <select aria-label="Filter key type" bind:value={keyTypeFilter} class="in" style="width:auto;">
          <option value="all">All types</option>
          <option value="string">string</option>
          <option value="hash">hash</option>
          <option value="list">list</option>
          <option value="set">set</option>
          <option value="zset">zset</option>
        </select>
        {#if hasScanned}
          <span class="badge {nextCursor === 0 ? 'ok' : 'warn'}">
            {nextCursor === 0 ? 'Scan complete' : 'More keys available'}
          </span>
        {/if}
      </div>

      <div class="key-list">
        {#if scanning}
          <div class="skel key-skel"></div>
          <div class="skel key-skel"></div>
          <div class="skel key-skel"></div>
        {:else if keys.length === 0}
          <div class="empty-state">
            <p>{selectedId ? 'No keys loaded for this pattern.' : 'Add a Redis connection above, then run SCAN.'}</p>
            {#if selectedId}
              <button class="btn btn-sm" type="button" disabled={scanning} onclick={() => scan(false)}>
                Run SCAN
              </button>
            {/if}
          </div>
        {:else if filteredKeys.length === 0}
          <div class="muted" style="padding:10px;font-size:0.9286rem;">No loaded keys match "{keyFilter}".</div>
        {:else}
          {#each filteredKeyRows as { item: k, ttl } (k.key)}
            <button
              class="key-row"
              class:sel={detail?.key === k.key}
              type="button"
              aria-pressed={detail?.key === k.key}
              onclick={() => inspect(k.key)}
            >
              <span class="mono key-name" title={k.key}>{k.key}</span>
              <span class="key-badges">
                <span class="badge {ttl.cls}">{ttl.text}</span>
                <span class="badge off">{k.type}</span>
              </span>
            </button>
          {/each}
        {/if}
      </div>

      {#if hasScanned && nextCursor !== 0}
        <button class="btn btn-sm" type="button" disabled={loadingMore || scanning} onclick={() => scan(true)}>
          {loadingMore ? 'Loading more…' : `Load more (cursor ${nextCursor})`}
        </button>
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head inspector-head">
      <span class="inspector-title" title={detail?.key ?? 'Key inspector'}>
        {detail ? detail.key : 'Key inspector'}{inspecting ? ' (loading…)' : ''}
      </span>
      {#if detail && detailTTL}
        <div class="actions" style="flex:none;">
          <span class="badge {detailTTL.cls}">{detail.type} | TTL {detailTTL.text}</span>
          <button class="btn btn-sm" type="button" disabled={inspecting} onclick={() => detail && inspect(detail.key)}>
            Refresh
          </button>
          <button class="btn btn-sm" type="button" onclick={() => detail && safeCopy(detail.key, 'Key name copied')}>
            Copy key
          </button>
          <button class="btn btn-sm" type="button" onclick={() => detail && safeCopy(detail.value, 'Value copied')}>
            Copy value
          </button>
          {#if activeConn && !activeConn.readOnly}
            {#if detail.type === 'string'}
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => {
                  if (!detail) return;
                  editKeyName = detail.key;
                  editKeyValue = detail.value;
                  editKeyTTL = detail.ttlMs > 0 ? Math.ceil(detail.ttlMs / 1000) : 0;
                  editKeyOpen = true;
                }}
              >
                Edit
              </button>
            {/if}
            <button
              class="btn btn-sm btn-danger"
              type="button"
              onclick={() => (pendingDeleteKey = detail?.key ?? null)}
            >
              Delete
            </button>
          {/if}
        </div>
      {/if}
    </div>

    {#if activeConn && !activeConn.readOnly}
      <div
        style="display:flex;gap:6px;flex-wrap:wrap;padding:8px 14px;border-bottom:1px solid var(--border);background:var(--bg-ctx);"
      >
        <button
          class="btn btn-sm"
          type="button"
          onclick={() => {
            editKeyName = '';
            editKeyValue = '';
            editKeyTTL = 0;
            editKeyOpen = !editKeyOpen;
          }}
        >
          {editKeyOpen ? 'Close editor' : '+ Set key'}
        </button>
        {#if detail}
          <input
            class="in"
            placeholder="Rename to…"
            bind:value={renameVal}
            style="width:140px;height:var(--input-h-sm);"
          />
          <button class="btn btn-sm" type="button" disabled={!renameVal.trim()} onclick={renameActiveKey}>
            Rename
          </button>
          <input
            class="in"
            type="number"
            placeholder="TTL sec (-1)"
            bind:value={ttlVal}
            style="width:100px;height:var(--input-h-sm);"
          />
          <button class="btn btn-sm" type="button" disabled={ttlVal.trim() === ''} onclick={updateActiveTTL}>
            Set TTL
          </button>
        {/if}
      </div>
    {/if}

    {#if editKeyOpen && activeConn && !activeConn.readOnly}
      <form
        style="display:flex;flex-direction:column;gap:8px;padding:10px 14px;border-bottom:1px solid var(--border);background:var(--surface);"
        onsubmit={(e) => {
          e.preventDefault();
          void saveKeyEntry();
        }}
      >
        <div style="display:flex;gap:8px;flex-wrap:wrap;">
          <input class="in" style="flex:1;min-width:140px;" placeholder="Key name" bind:value={editKeyName} />
          <input class="in" type="number" style="width:120px;" placeholder="TTL sec (0=keep)" bind:value={editKeyTTL} />
        </div>
        <textarea
          class="in"
          rows="4"
          style="width:100%;font-family:var(--font-mono);height:auto;padding:8px;"
          placeholder="Value"
          bind:value={editKeyValue}></textarea>
        <div class="actions" style="justify-content:flex-end;">
          <button class="btn btn-sm" type="button" onclick={() => (editKeyOpen = false)}>Cancel</button>
          <button class="btn btn-sm btn-primary" type="submit" disabled={!editKeyName.trim()}>Save key</button>
        </div>
      </form>
    {/if}

    {#if inspecting && !detail}
      <div style="padding:14px;display:flex;flex-direction:column;gap:8px;">
        <div class="skel viewer-skel"></div>
      </div>
    {:else}
      <pre class="viewer">{detailPreview}</pre>
    {/if}

    <div class="cli-chips">
      {#each ['PING', 'DBSIZE'] as qCmd (qCmd)}
        <button
          class="btn btn-sm"
          type="button"
          disabled={!selectedId || cliRunning}
          onclick={() => requestRunCli(qCmd)}
        >
          {qCmd}
        </button>
      {/each}
      <button class="btn btn-sm" type="button" disabled={!selectedId} onclick={loadServerInfo}>INFO</button>
      <button class="btn btn-sm" type="button" disabled={!selectedId} onclick={loadSlowLog}>SLOWLOG</button>
      {#if cliOut}
        <div class="cli-out-actions">
          <button class="btn btn-sm" type="button" onclick={() => safeCopy(cliOut, 'CLI output copied')}>
            Copy output
          </button>
          <button class="btn btn-sm" type="button" onclick={() => (cliOut = '')}>Clear</button>
        </div>
      {/if}
    </div>

    <div class="cli">
      <input
        class="in"
        aria-label="Redis CLI command"
        style="flex:1;min-width:0;font-family:var(--font-mono);"
        placeholder="e.g. PING, INFO, GET user:1 (↑/↓ history)"
        bind:value={cliCmd}
        onkeydown={handleCliKeydown}
      />
      <button
        class="btn btn-sm"
        type="button"
        disabled={!selectedId || cliRunning || !cliCmd.trim()}
        onclick={() => requestRunCli()}
      >
        {cliRunning ? 'Running…' : 'Run CLI'}
      </button>
    </div>
    {#if cliOut}
      <pre class="viewer cli-out">{cliOutPreview}</pre>
    {/if}
  </section>
</div>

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
  .split-2 {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.2fr);
    gap: 16px;
    align-items: start;
  }
  .head-actions {
    display: flex;
    align-items: center;
    gap: var(--control-gap);
  }
  .stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    padding: var(--panel-pad);
  }
  .conn-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .conn-card {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    min-width: 0;
  }
  .conn-card.sel {
    border-color: var(--accent);
    background: var(--accent-bg);
  }
  .conn-main {
    display: flex;
    flex-direction: column;
    gap: 2px;
    text-align: left;
    min-width: 0;
  }
  .conn-title {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .conn-title strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .conn-title .badge {
    flex: none;
    white-space: nowrap;
  }
  .conn-sub {
    font-size: 0.8571rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .conn-btns {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .conn-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--control-gap);
  }
  .conn-grid.has-divider {
    padding-top: 10px;
    border-top: 1px solid var(--border);
  }
  .form-title {
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .span-2 {
    grid-column: 1 / -1;
  }
  .conn-actions {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .chk-wrap {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .hint {
    font-size: 0.7857rem;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.8571rem;
    color: var(--text-2);
    min-width: 0;
  }
  .in {
    min-width: 0;
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
  }
  .scan-status {
    display: flex;
    align-items: center;
    gap: var(--control-gap);
    flex-wrap: wrap;
  }
  .filter-in {
    flex: 1;
    min-width: 140px;
    padding: 5px 10px;
    font-size: 0.8571rem;
  }
  .row-skel {
    height: 54px;
    width: 100%;
  }
  .key-skel {
    height: 36px;
    width: 100%;
  }
  .viewer-skel {
    height: 160px;
    width: 100%;
  }
  .key-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-height: 360px;
    overflow-y: auto;
  }
  .key-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    text-align: left;
    min-width: 0;
    content-visibility: auto;
    contain-intrinsic-size: 0 30px;
  }
  .key-row.sel {
    border-color: var(--accent);
    background: var(--accent-bg);
  }
  .key-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .key-badges {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
    white-space: nowrap;
  }
  .inspector-head {
    min-width: 0;
    flex-wrap: wrap;
  }
  .inspector-title {
    min-width: 0;
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-family: var(--font-mono);
    font-size: 0.9286rem;
  }
  .viewer {
    margin: 0;
    padding: 14px;
    min-height: 200px;
    max-height: 360px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    overflow: auto;
  }
  .cli-chips {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 14px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .cli-out-actions {
    display: inline-flex;
    gap: 6px;
    margin-left: auto;
  }
  .cli {
    display: flex;
    gap: 8px;
    align-items: center;
    padding: 10px 14px;
    border-top: 1px solid var(--border);
  }
  .cli-out {
    min-height: 80px;
    max-height: 240px;
    border-top: 1px solid var(--border);
  }
  .banner.prod {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    border-radius: 5px;
    background: var(--red-bg);
    border: 1px solid var(--banner-prod-border);
    color: var(--banner-prod-fg);
  }
  .err-inline {
    font-size: 0.8571rem;
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .err-box {
    padding: 10px 14px;
    border-radius: 5px;
    background: var(--red-bg);
    color: var(--red);
    border: 1px solid var(--red-border);
    overflow-wrap: anywhere;
  }
  @media (max-width: 1080px) {
    .split-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
