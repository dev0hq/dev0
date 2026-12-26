<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow } from '../../components/ui';
  import {
    redisApi,
    type RedisConnection,
    type RedisStreamGroupInfo,
    type RedisStreamLagAlert,
    type RedisStreamPendingEntry,
  } from '../../modules/redis/api';
  import RedisStreamGroupControls from './RedisStreamGroupControls.svelte';

  interface Props {
    conn: RedisConnection | null;
    streamKey: string;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
  }

  let { conn, streamKey, onLog, onGuardMutation }: Props = $props();

  let groups = $state.raw<RedisStreamGroupInfo[]>([]);
  let lagAlerts = $state.raw<RedisStreamLagAlert[]>([]);
  let lagThreshold = $state(100);
  let selectedGroup = $state('');
  let pending = $state.raw<RedisStreamPendingEntry[]>([]);
  let loadingGroups = $state(false);
  let loadingPending = $state(false);
  let busyOp = $state('');
  let createOpen = $state(false);
  let claimOpen = $state(false);
  let errMsg = $state('');
  let lastScope = '';

  const canMutate = $derived(Boolean(conn && !conn.readOnly && streamKey.trim()));

  $effect(() => {
    const scope = `${conn?.id ?? ''}:${streamKey.trim()}`;
    if (scope !== lastScope) {
      lastScope = scope;
      groups = [];
      lagAlerts = [];
      selectedGroup = '';
      pending = [];
      errMsg = '';
      if (conn && streamKey.trim()) void loadGroups();
    }
  });

  export async function loadGroups() {
    if (!conn || !streamKey.trim()) return;
    const connId = conn.id;
    const key = streamKey.trim();
    loadingGroups = true;
    errMsg = '';
    try {
      const [list, alerts] = await Promise.all([
        redisApi.redisStreamInfoGroups(connId, key),
        redisApi.redisStreamLagAlerts(connId, key, lagThreshold).catch(() => [] as RedisStreamLagAlert[]),
      ]);
      if (conn?.id !== connId) return;
      groups = list;
      lagAlerts = alerts;
      if (selectedGroup && list.some((g) => g.name === selectedGroup)) {
        await loadPending(selectedGroup);
      } else if (list.length > 0) {
        selectedGroup = list[0].name;
        await loadPending(list[0].name);
      } else {
        selectedGroup = '';
        pending = [];
      }
    } catch (err) {
      if (conn?.id === connId) errMsg = String(err);
    } finally {
      loadingGroups = false;
    }
  }

  async function loadPending(groupName: string) {
    if (!conn || !streamKey.trim() || !groupName) return;
    const connId = conn.id;
    const key = streamKey.trim();
    selectedGroup = groupName;
    loadingPending = true;
    errMsg = '';
    try {
      const list = await redisApi.redisStreamPending(connId, key, groupName, 50);
      if (conn?.id !== connId || selectedGroup !== groupName) return;
      pending = list;
    } catch (err) {
      if (conn?.id === connId) errMsg = String(err);
    } finally {
      loadingPending = false;
    }
  }

  function requestAck(ids: string[]) {
    if (!conn || conn.readOnly || !streamKey.trim() || !selectedGroup || ids.length === 0) return;
    const connId = conn.id;
    const key = streamKey.trim();
    const group = selectedGroup;
    onGuardMutation(
      `Acknowledge ${ids.length} pending ${ids.length === 1 ? 'entry' : 'entries'}?`,
      `Run XACK on "${key}" group "${group}" for ${ids.length} ID(s) on "${conn.label}" [${conn.env}]?`,
      'XACK',
      async (confirmProd) => {
        busyOp = ids.length === 1 ? ids[0] : '*';
        errMsg = '';
        try {
          const acked = await redisApi.redisStreamAck(connId, key, group, ids, confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XACK ${key} ${group} -> ${acked} acknowledged`);
          await loadGroups();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          busyOp = '';
        }
      },
    );
  }

  function requestCreateGroup(group: string, startId: string, mkStream: boolean) {
    if (!conn || conn.readOnly || !streamKey.trim()) return;
    const connId = conn.id;
    const key = streamKey.trim();
    onGuardMutation(
      `Create consumer group "${group}"?`,
      `Run XGROUP CREATE "${key}" "${group}" ${startId}${mkStream ? ' MKSTREAM' : ''} on "${conn.label}" [${conn.env}]?`,
      'Create group',
      async (confirmProd) => {
        busyOp = 'create';
        errMsg = '';
        try {
          await redisApi.redisStreamGroupCreate(connId, key, group, startId, mkStream, confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XGROUP CREATE ${key} ${group}`);
          createOpen = false;
          selectedGroup = group;
          await loadGroups();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          busyOp = '';
        }
      },
    );
  }

  function requestDestroyGroup(group: string) {
    if (!conn || conn.readOnly || !streamKey.trim() || !group) return;
    const connId = conn.id;
    const key = streamKey.trim();
    onGuardMutation(
      `Destroy consumer group "${group}"?`,
      `Run XGROUP DESTROY "${key}" "${group}" on "${conn.label}" [${conn.env}]? Pending state will be lost.`,
      'Destroy group',
      async (confirmProd) => {
        busyOp = `destroy:${group}`;
        errMsg = '';
        try {
          const n = await redisApi.redisStreamGroupDestroy(connId, key, group, confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XGROUP DESTROY ${key} ${group} -> ${n}`);
          if (selectedGroup === group) selectedGroup = '';
          await loadGroups();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          busyOp = '';
        }
      },
    );
  }

  function requestClaimSingle(id: string) {
    if (!conn || conn.readOnly || !streamKey.trim() || !selectedGroup) return;
    const connId = conn.id;
    const key = streamKey.trim();
    const group = selectedGroup;
    onGuardMutation(
      `Claim entry "${id}"?`,
      `Run XCLAIM on "${key}" group "${group}" -> consumer "dev0-worker" on "${conn.label}" [${conn.env}]?`,
      'XCLAIM',
      async (confirmProd) => {
        busyOp = `claim:${id}`;
        errMsg = '';
        try {
          const claimed = await redisApi.redisStreamClaim(connId, key, group, 'dev0-worker', 0, [id], confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XCLAIM ${key} ${group} ${id} -> ${claimed.length} claimed`);
          await loadPending(group);
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          busyOp = '';
        }
      },
    );
  }

  function requestAutoClaim(consumer: string, minIdleMs: number, count: number) {
    if (!conn || conn.readOnly || !streamKey.trim() || !selectedGroup) return;
    const connId = conn.id;
    const key = streamKey.trim();
    const group = selectedGroup;
    onGuardMutation(
      `Auto-claim idle entries for "${consumer}"?`,
      `Run XAUTOCLAIM on "${key}" group "${group}" (min-idle ${minIdleMs}ms, count ${count}) on "${conn.label}" [${conn.env}]?`,
      'XAUTOCLAIM',
      async (confirmProd) => {
        busyOp = 'autoclaim';
        errMsg = '';
        try {
          const res = await redisApi.redisStreamAutoClaim(
            connId,
            key,
            group,
            consumer,
            minIdleMs,
            '0-0',
            count,
            confirmProd,
          );
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XAUTOCLAIM ${key} ${group} -> ${res.entries.length} claimed (next ${res.nextStart})`);
          await loadGroups();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          busyOp = '';
        }
      },
    );
  }
</script>

<div class="groups-wrap">
  <div class="groups-head">
    <span class="sec-title">Consumer Groups ({groups.length})</span>
    <div class="row-gap-sm">
      {#if canMutate}
        <UiButton size="sm" variant="ghost" icon="plus" ariaPressed={createOpen} onclick={() => (createOpen = !createOpen)}>
          New group
        </UiButton>
        {#if selectedGroup}
          <UiButton size="sm" variant="ghost" ariaPressed={claimOpen} onclick={() => (claimOpen = !claimOpen)}>
            XAUTOCLAIM
          </UiButton>
        {/if}
      {/if}
      <UiButton
        size="sm"
        variant="ghost"
        icon="refresh"
        disabled={!conn || !streamKey.trim() || loadingGroups}
        loading={loadingGroups}
        onclick={() => void loadGroups()}
      >
        Refresh
      </UiButton>
    </div>
  </div>

  <RedisStreamGroupControls
    {canMutate}
    {lagAlerts}
    {lagThreshold}
    {selectedGroup}
    {createOpen}
    {claimOpen}
    busy={Boolean(busyOp)}
    onLagThresholdChange={(n) => {
      lagThreshold = n;
      void loadGroups();
    }}
    onCreateGroup={requestCreateGroup}
    onAutoClaim={requestAutoClaim}
  />

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-wrap">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  {#if !conn || !streamKey.trim()}
    <UiEmptyState centered icon="layers" title="No stream selected" description="Select a stream key to inspect consumer groups." />
  {:else if groups.length === 0 && !loadingGroups}
    <UiEmptyState centered icon="layers" title="No consumer groups" description={`No XINFO GROUPS found on "${streamKey}".`} />
  {:else}
    <div class="group-list">
      {#each groups as g (g.name)}
        <div class="group-row" class:sel-group={selectedGroup === g.name}>
          <button type="button" class="group-sel-btn" onclick={() => void loadPending(g.name)}>
            <span class="mono group-name">{g.name}</span>
            <UiMetaRow
              mono
              items={[
                `${g.consumers} consumers`,
                `${g.pending} pending`,
                g.lag > 0 ? `lag ${g.lag}` : null,
                g.lastDeliveredId ? `last ${g.lastDeliveredId}` : null,
              ]}
            />
          </button>
          {#if canMutate}
            <UiButton
              variant="icon"
              size="sm"
              icon="trash"
              title={`Destroy group ${g.name}`}
              ariaLabel={`Destroy consumer group ${g.name}`}
              disabled={Boolean(busyOp)}
              onclick={() => requestDestroyGroup(g.name)}
            />
          {/if}
        </div>
      {/each}
    </div>

    {#if selectedGroup}
      <div class="pending-sec">
        <div class="groups-head">
          <span class="sec-title">Pending in <span class="mono">{selectedGroup}</span> ({pending.length})</span>
          {#if canMutate && pending.length > 0}
            <UiButton
              size="sm"
              variant="ghost"
              icon="check"
              disabled={Boolean(busyOp)}
              loading={busyOp === '*'}
              onclick={() => requestAck(pending.map((p) => p.id))}
            >
              XACK all ({pending.length})
            </UiButton>
          {/if}
        </div>

        {#if loadingPending}
          <div class="muted pad-msg">Loading XPENDING…</div>
        {:else if pending.length === 0}
          <div class="muted pad-msg">No pending unacknowledged entries.</div>
        {:else}
          <div class="pending-list">
            {#each pending as p (p.id)}
              <div class="pending-row">
                <span class="mono pending-id">{p.id}</span>
                <UiMetaRow mono items={[p.consumer, `${p.idleMs} ms idle`, `${p.retryCount}x`]} />
                {#if canMutate}
                  <div class="row-gap-sm">
                    <UiButton size="sm" variant="ghost" disabled={Boolean(busyOp)} onclick={() => requestClaimSingle(p.id)}>
                      XCLAIM
                    </UiButton>
                    <UiButton size="sm" variant="ghost" disabled={Boolean(busyOp)} loading={busyOp === p.id} onclick={() => requestAck([p.id])}>
                      XACK
                    </UiButton>
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .groups-wrap { flex: 1; min-height: 0; overflow: auto; display: flex; flex-direction: column; background: var(--bg); }
  .groups-head { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; padding: 6px 12px; border-bottom: 1px solid var(--border); flex: none; }
  .sec-title { font-size: 0.8571rem; font-weight: 600; }
  .group-list { display: flex; flex-direction: column; padding: 6px 8px; gap: 2px; border-bottom: 1px solid var(--border); }
  .group-row { display: flex; align-items: center; gap: 6px; padding: 4px 6px; border: 1px solid transparent; border-radius: var(--radius-sm); }
  .group-row:hover, .group-row.sel-group { background: var(--surface-2); }
  .group-row.sel-group { border-color: var(--accent); }
  .group-sel-btn { flex: 1; min-width: 0; display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; border: none; background: transparent; color: var(--text); text-align: left; cursor: pointer; padding: 2px; }
  .group-name { font-size: 0.8571rem; font-weight: 600; }
  .pending-sec { display: flex; flex-direction: column; flex: 1; min-height: 0; }
  .pending-list { display: flex; flex-direction: column; padding: 4px 12px 10px; }
  .pending-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 5px 0; border-bottom: 1px solid var(--border); }
  .pending-id { font-size: 0.8571rem; color: var(--accent); font-weight: 600; }
  .pad-msg { padding: 12px; font-size: 0.8571rem; }
  .err-wrap { flex: 1; min-width: 0; overflow-wrap: anywhere; }
</style>
