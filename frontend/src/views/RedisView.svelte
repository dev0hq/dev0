<script lang="ts">
  import { onMount } from 'svelte';
  import RedisToolbarHeader from './redis/RedisToolbarHeader.svelte';
  import RedisKeysSidebar from './redis/RedisKeysSidebar.svelte';
  import RedisInspectorPane from './redis/RedisInspectorPane.svelte';
  import RedisStatsTab from './redis/RedisStatsTab.svelte';
  import RedisConnectionDialog from './redis/RedisConnectionDialog.svelte';
  import RedisSetKeyDialog from './redis/RedisSetKeyDialog.svelte';
  import RedisConfirmModals from './redis/RedisConfirmModals.svelte';
  import { UiSplitPane, UiTabs, type UiSelectItem } from '../components/ui';
  import { invalidateCache } from '../lib/ttlCache';
  import { databaseApi } from '../modules/database/api';
  import { redisApi } from '../modules/redis/api';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import type { DBConnection, RedisKeyDetail, RedisKeyInfo, SSHHost } from '../lib/types';
  import { isMutatingCommand, MAX_CLI_HISTORY, type RedisInspectorTab } from './redis/redisHelpers';
  import {
    buildConnMenuItems,
    buildKeyMenuItems,
    deleteRedisConnection,
    fetchRedisConnectionsAndSSH,
    fetchSlowLogFormatted,
    mergeScannedKeys,
    type PendingProdAction,
  } from './redis/redisOps';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
    safeModeDefault?: boolean;
  }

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
  let formOpen = $state(false);
  let editingConn = $state<DBConnection | null>(null);
  let inspectorTab = $state<RedisInspectorTab>('value');
  let mainPaneMode = $state<'explorer' | 'stats'>('explorer');
  let loadingConns = $state(false);
  let testingId = $state('');
  let scanning = $state(false);
  let loadingMore = $state(false);
  let inspecting = $state(false);
  let cliRunning = $state(false);
  let deleteConnTarget = $state<DBConnection | null>(null);
  let pendingCliConfirm = $state<{ conn: DBConnection; cmd: string } | null>(null);
  let pendingDeleteKey = $state<string | null>(null);
  let pendingProdAction = $state<PendingProdAction | null>(null);
  let scanSeq = 0;
  let inspectSeq = 0;
  let cliSeq = 0;

  const MODE_TABS = [
    { id: 'explorer', label: 'Explorer' },
    { id: 'stats', label: 'Stats & Slowlog' },
  ];
  const redisConns = $derived(connections.filter((c) => c.engine === 'redis'));
  const activeConn = $derived(redisConns.find((c) => c.id === selectedId) ?? null);
  const connSelectItems = $derived<UiSelectItem[]>(redisConns.map((c) => ({ value: c.id, label: c.label })));
  const sshSelectItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Direct (no SSH)' },
    ...sshHosts.map((h) => ({ value: h.id, label: `SSH: ${h.label}` })),
  ]);

  const openConnForm = (c: DBConnection | null = null) => ((editingConn = c), (formOpen = true));
  const openKeyEditor = (d?: RedisKeyDetail) => {
    editKeyName = d?.key ?? '';
    editKeyValue = d?.value ?? '';
    editKeyTTL = d && d.ttlMs > 0 ? Math.ceil(d.ttlMs / 1000) : 0;
    editKeyOpen = true;
  };
  const connMenuItems = $derived(
    buildConnMenuItems({
      activeConn,
      testingId,
      onNewConn: () => openConnForm(),
      onTestConn: (c) => void testConn(c),
      onEditConn: openConnForm,
      onDeleteConn: (c) => (deleteConnTarget = c),
      onRefresh: () => void refresh(true),
    }),
  );

  const keyMenuItems = $derived(
    buildKeyMenuItems({
      detail,
      activeConn,
      onCopyKey: (k) => void safeCopy(k, 'Key name copied'),
      onCopyVal: (v) => void safeCopy(v, 'Value copied'),
      onEditKey: openKeyEditor,
      onDeleteKey: (k) => (pendingDeleteKey = k),
    }),
  );

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    onLog('redis', ok ? 'ok' : 'warn', ok ? okMsg : 'Clipboard write failed — copy manually.');
  }

  function selectConn(id: string) {
    selectedId = id;
    savePref('redisConnId', id);
    scanSeq++;
    inspectSeq++;
    cliSeq++;
    scanning = loadingMore = inspecting = cliRunning = false;
    keys = [];
    nextCursor = 0;
    hasScanned = false;
    keyFilter = '';
    detail = null;
    renameVal = '';
    ttlVal = '';
    cliOut = '';
    errMsg = '';
  }

  async function refresh(forceConns = false) {
    loadingConns = true;
    errMsg = '';
    try {
      const data = await fetchRedisConnectionsAndSSH(forceConns);
      connections = data.connections;
      sshHosts = data.sshHosts;
      const nextRedis = data.connections.filter((c) => c.engine === 'redis');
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
      await deleteRedisConnection(tgt.id);
      if (editingConn?.id === tgt.id) editingConn = null;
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
    const seq = ++scanSeq;
    if (append) loadingMore = true;
    else scanning = true;
    errMsg = '';
    try {
      const res = await redisApi.redisScan(selectedId, pattern.trim() || '*', append ? nextCursor : 0, 100);
      if (seq !== scanSeq) return;
      keys = append ? mergeScannedKeys(keys, res.keys) : res.keys;
      nextCursor = res.cursor;
      hasScanned = true;
    } catch (err) {
      if (seq === scanSeq) errMsg = String(err);
    } finally {
      if (seq === scanSeq) scanning = loadingMore = false;
    }
  }

  async function inspect(k: string) {
    if (!selectedId) return;
    const seq = ++inspectSeq;
    inspecting = true;
    errMsg = '';
    try {
      const res = await redisApi.redisGetKey(selectedId, k);
      if (seq !== inspectSeq) return;
      detail = res;
      inspectorTab = 'value';
    } catch (err) {
      if (seq === inspectSeq) errMsg = String(err);
    } finally {
      if (seq === inspectSeq) inspecting = false;
    }
  }

  async function runCliCall(fn: () => Promise<string>, connId?: string, saveCmd?: string) {
    const seq = ++cliSeq;
    if (saveCmd) cliRunning = true;
    errMsg = '';
    try {
      const out = await fn();
      if (seq !== cliSeq || (connId && selectedId !== connId)) return;
      cliOut = out;
      if (saveCmd) {
        if (cliHistory[0] !== saveCmd) cliHistory = [saveCmd, ...cliHistory].slice(0, MAX_CLI_HISTORY);
        cliHistIdx = -1;
      }
    } catch (err) {
      if (seq === cliSeq && (!connId || selectedId === connId)) errMsg = String(err);
    } finally {
      if (saveCmd && seq === cliSeq) cliRunning = false;
    }
  }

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

  async function runMutateKey(connId: string, fn: () => Promise<unknown>, onDone?: () => Promise<void> | void) {
    errMsg = '';
    try {
      await fn();
      if (selectedId === connId) await onDone?.();
    } catch (err) {
      if (selectedId === connId) errMsg = String(err);
    }
  }

  function saveKeyEntry() {
    if (!activeConn || !editKeyName.trim()) return;
    const connId = activeConn.id;
    const keyName = editKeyName.trim();
    guardProdMutation(
      `Save key "${keyName}" on production?`,
      `Overwrite "${keyName}" on production Redis "${activeConn.label}"?`,
      'Save key',
      (confirmProd) =>
        runMutateKey(
          connId,
          () => redisApi.redisSetKey(connId, keyName, editKeyValue, Number(editKeyTTL) || 0, confirmProd),
          async () => {
            onLog('redis', 'ok', `Saved key "${keyName}"`);
            editKeyOpen = false;
            await scan(false);
            if (selectedId === connId) await inspect(keyName);
          },
        ),
    );
  }

  function renameActiveKey() {
    if (!activeConn || !detail || !renameVal.trim() || renameVal.trim() === detail.key) return;
    const connId = activeConn.id;
    const oldKey = detail.key;
    const nextName = renameVal.trim();
    guardProdMutation(
      `Rename "${oldKey}" on production?`,
      `Rename "${oldKey}" to "${nextName}" on production Redis "${activeConn.label}"?`,
      'Rename key',
      (confirmProd) =>
        runMutateKey(
          connId,
          () => redisApi.redisRenameKey(connId, oldKey, nextName, confirmProd),
          async () => {
            onLog('redis', 'ok', `Renamed key to "${nextName}"`);
            renameVal = '';
            await scan(false);
            if (selectedId === connId) await inspect(nextName);
          },
        ),
    );
  }

  function updateActiveTTL() {
    if (!activeConn || !detail || ttlVal.trim() === '') return;
    const secs = Number(ttlVal);
    if (!Number.isInteger(secs) || secs < -1) return void (errMsg = 'TTL must be -1 (persist) or >= 0 seconds.');
    const connId = activeConn.id;
    const targetKey = detail.key;
    guardProdMutation(
      'Update TTL on production?',
      `Set TTL for "${targetKey}" to ${secs}s on production Redis "${activeConn.label}"?`,
      'Set TTL',
      (confirmProd) =>
        runMutateKey(
          connId,
          () => redisApi.redisSetTTL(connId, targetKey, secs, confirmProd),
          async () => {
            onLog('redis', 'ok', `Updated TTL for "${targetKey}" to ${secs}s`);
            ttlVal = '';
            await inspect(targetKey);
          },
        ),
    );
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
    void runCliCall(() => redisApi.redisExecConfirmed(activeConn.id, cmd, false), activeConn.id, cmd);
  }

  function handleCliKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && !cliRunning) {
      e.preventDefault();
      requestRunCli();
    } else if (e.key === 'ArrowUp' && cliHistory.length > 0) {
      e.preventDefault();
      cliHistIdx = Math.min(cliHistory.length - 1, cliHistIdx + 1);
      cliCmd = cliHistory[cliHistIdx];
    } else if (e.key === 'ArrowDown' && cliHistIdx >= 0) {
      e.preventDefault();
      cliHistIdx = cliHistIdx - 1;
      cliCmd = cliHistIdx >= 0 ? cliHistory[cliHistIdx] : '';
    }
  }

  onMount(() => void refresh(false));
</script>

<div class="workbench">
  <RedisToolbarHeader
    {activeConn}
    {safeModeDefault}
    {connMenuItems}
    {errMsg}
    onNewKey={() => openKeyEditor()}
    onDismissErr={() => (errMsg = '')}
  />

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
        <RedisKeysSidebar
          {redisConns}
          {connSelectItems}
          {activeConn}
          {selectedId}
          {loadingConns}
          {pattern}
          {keyFilter}
          {keyTypeFilter}
          {keys}
          {nextCursor}
          {hasScanned}
          {scanning}
          {loadingMore}
          {detail}
          onSelectConn={selectConn}
          onNewConn={() => openConnForm()}
          onEditConn={openConnForm}
          onPatternChange={(v) => (pattern = v)}
          onKeyFilterChange={(v) => (keyFilter = v)}
          onKeyTypeFilterChange={(v) => (keyTypeFilter = v)}
          onScan={scan}
          onInspect={inspect}
        />
      {/snippet}
      {#snippet second()}
        <div class="wb-pane" style="height: 100%">
          <div class="wb-pane-head">
            <UiTabs
              variant="segmented"
              size="sm"
              ariaLabel="Redis pane mode"
              items={MODE_TABS}
              value={mainPaneMode}
              onValueChange={(v) => (mainPaneMode = v as 'explorer' | 'stats')}
            />
          </div>
          {#if mainPaneMode === 'stats'}
            <RedisStatsTab
              conn={activeConn}
              onInspectKey={(k) => {
                mainPaneMode = 'explorer';
                void inspect(k);
              }}
              {onLog}
            />
          {:else}
            <RedisInspectorPane
              {inspectorTab}
              {activeConn}
              {selectedId}
              {detail}
              {inspecting}
              {renameVal}
              {ttlVal}
              {cliCmd}
              {cliOut}
              {cliRunning}
              {keyMenuItems}
              onTabChange={(t) => (inspectorTab = t)}
              onRefreshKey={inspect}
              onCopy={(text, msg) => void safeCopy(text, msg)}
              onClearCliOut={() => (cliOut = '')}
              onRenameValChange={(v) => (renameVal = v)}
              onTtlValChange={(v) => (ttlVal = v)}
              onRename={renameActiveKey}
              onUpdateTTL={updateActiveTTL}
              onCliCmdChange={(v) => (cliCmd = v)}
              onRunCli={requestRunCli}
              onLoadServerInfo={() =>
                activeConn && void runCliCall(() => redisApi.redisInfo(activeConn.id, ''), activeConn.id)}
              onLoadSlowLog={() =>
                activeConn && void runCliCall(() => fetchSlowLogFormatted(activeConn.id), activeConn.id)}
              onCliKeydown={handleCliKeydown}
              onGuardMutation={guardProdMutation}
              {onLog}
            />
          {/if}
        </div>
      {/snippet}
    </UiSplitPane>
  </div>
</div>

<RedisConnectionDialog
  open={formOpen}
  {editingConn}
  {sshSelectItems}
  onClose={() => {
    editingConn = null;
    formOpen = false;
  }}
  onSaved={async (saved) => {
    editingConn = null;
    formOpen = false;
    onLog('redis', 'ok', `Saved Redis connection "${saved.label}"`);
    invalidateCache('db:connections');
    selectConn(saved.id);
    await refresh(true);
  }}
/>

<RedisSetKeyDialog
  open={editKeyOpen && Boolean(activeConn && !activeConn.readOnly)}
  title={editKeyName && detail?.key === editKeyName ? 'Edit key' : 'Set key'}
  keyName={editKeyName}
  keyValue={editKeyValue}
  keyTTL={editKeyTTL}
  onKeyNameChange={(v) => (editKeyName = v)}
  onKeyValueChange={(v) => (editKeyValue = v)}
  onKeyTTLChange={(v) => (editKeyTTL = v)}
  onClose={() => (editKeyOpen = false)}
  onSave={saveKeyEntry}
/>

<RedisConfirmModals
  {deleteConnTarget}
  {pendingCliConfirm}
  {pendingDeleteKey}
  {pendingProdAction}
  onCancelDeleteConn={() => (deleteConnTarget = null)}
  onConfirmDeleteConn={confirmDeleteConn}
  onCancelCliConfirm={() => (pendingCliConfirm = null)}
  onConfirmCli={() => {
    const tgt = pendingCliConfirm;
    pendingCliConfirm = null;
    if (tgt) void runCliCall(() => redisApi.redisExecConfirmed(tgt.conn.id, tgt.cmd, true), tgt.conn.id, tgt.cmd);
  }}
  onCancelDeleteKey={() => (pendingDeleteKey = null)}
  onConfirmDeleteKey={() => {
    const k = pendingDeleteKey;
    pendingDeleteKey = null;
    if (!activeConn || !k) return;
    const connId = activeConn.id;
    void runMutateKey(
      connId,
      () => redisApi.redisDeleteKeys(connId, [k], activeConn.env === 'production' && !activeConn.readOnly),
      () => {
        onLog('redis', 'ok', `Deleted key "${k}"`);
        if (detail?.key === k) detail = null;
        keys = keys.filter((item) => item.key !== k);
      },
    );
  }}
  onCancelProdAction={() => (pendingProdAction = null)}
  onConfirmProdAction={async () => {
    const fn = pendingProdAction?.run;
    pendingProdAction = null;
    await fn?.();
  }}
/>
