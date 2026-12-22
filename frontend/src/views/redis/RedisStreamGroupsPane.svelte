<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow } from '../../components/ui';
  import { redisApi, type RedisStreamGroupInfo, type RedisStreamPendingEntry } from '../../modules/redis/api';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    conn: DBConnection | null;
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
  let selectedGroup = $state('');
  let pending = $state.raw<RedisStreamPendingEntry[]>([]);
  let loadingGroups = $state(false);
  let loadingPending = $state(false);
  let ackingId = $state('');
  let errMsg = $state('');
  let lastScope = '';

  $effect(() => {
    const scope = `${conn?.id ?? ''}:${streamKey.trim()}`;
    if (scope !== lastScope) {
      lastScope = scope;
      groups = [];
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
      const list = await redisApi.redisStreamInfoGroups(connId, key);
      if (conn?.id !== connId) return;
      groups = list;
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
        ackingId = ids.length === 1 ? ids[0] : '*';
        errMsg = '';
        try {
          const acked = await redisApi.redisStreamAck(connId, key, group, ids, confirmProd);
          if (conn?.id !== connId) return;
          onLog('redis', 'ok', `XACK ${key} ${group} -> ${acked} acknowledged`);
          await loadGroups();
        } catch (err) {
          if (conn?.id === connId) errMsg = String(err);
        } finally {
          ackingId = '';
        }
      },
    );
  }
</script>

<div class="groups-wrap">
  <div class="groups-head">
    <span class="sec-title">Consumer Groups ({groups.length})</span>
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

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-wrap">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  {#if !conn || !streamKey.trim()}
    <UiEmptyState
      centered
      icon="layers"
      title="No stream selected"
      description="Enter a stream key above to inspect consumer groups."
    />
  {:else if groups.length === 0 && !loadingGroups}
    <UiEmptyState
      centered
      icon="layers"
      title="No consumer groups"
      description={`No XINFO GROUPS found on "${streamKey}".`}
    />
  {:else}
    <div class="group-list">
      {#each groups as g (g.name)}
        <button
          type="button"
          class="group-row"
          class:sel-group={selectedGroup === g.name}
          onclick={() => void loadPending(g.name)}
        >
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
      {/each}
    </div>

    {#if selectedGroup}
      <div class="pending-sec">
        <div class="groups-head">
          <span class="sec-title">Pending in <span class="mono">{selectedGroup}</span> ({pending.length})</span>
          <div class="row-gap-sm">
            {#if conn && !conn.readOnly && pending.length > 0}
              <UiButton
                size="sm"
                variant="ghost"
                icon="check"
                disabled={Boolean(ackingId)}
                loading={ackingId === '*'}
                onclick={() => requestAck(pending.map((p) => p.id))}
              >
                XACK all ({pending.length})
              </UiButton>
            {/if}
          </div>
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
                {#if conn && !conn.readOnly}
                  <UiButton
                    size="sm"
                    variant="ghost"
                    disabled={Boolean(ackingId)}
                    loading={ackingId === p.id}
                    onclick={() => requestAck([p.id])}
                  >
                    XACK
                  </UiButton>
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
  .groups-wrap {
    flex: 1;
    min-height: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .groups-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .sec-title {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .group-list {
    display: flex;
    flex-direction: column;
    padding: 6px 8px;
    gap: 2px;
    border-bottom: 1px solid var(--border);
  }
  .group-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    padding: 6px 8px;
    border: none;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }
  .group-row:hover {
    background: var(--surface-2);
  }
  .group-row.sel-group {
    background: var(--surface-2);
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .group-name {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .pending-sec {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
  .pending-list {
    display: flex;
    flex-direction: column;
    padding: 4px 12px 10px;
  }
  .pending-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 0;
    border-bottom: 1px solid var(--border);
  }
  .pending-id {
    font-size: 0.8571rem;
    color: var(--accent);
    font-weight: 600;
  }
  .pad-msg {
    padding: 12px;
    font-size: 0.8571rem;
  }
  .err-wrap {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
