<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow, UiSelect, type UiSelectItem } from '../../components/ui';
  import { isProdEnv } from '../../modules/database/api';
  import { redisSnapshotApi, type RedisSnapshotDiffResult } from './redisSnapshotApi';

  interface Props {
    connId: string;
    connEnv?: string;
    connLabel?: string;
    onGuardMutation?: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
      includeReadOnly?: boolean,
    ) => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { connId, connEnv = '', connLabel = '', onGuardMutation, onLog }: Props = $props();

  let pattern = $state('*');
  let maxKeys = $state(500);
  let shards = $state.raw<string[]>([]);
  let shardAddr = $state('');
  const shardItems = $derived<UiSelectItem[]>([
    { value: '', label: 'All shards' },
    ...shards.map((s) => ({ value: s, label: s })),
  ]);
  let baselineJSONL = $state('');
  let candidateJSONL = $state('');
  let ignoreTTL = $state(true);
  let busy = $state(false);
  let errMsg = $state('');
  let diff = $state.raw<RedisSnapshotDiffResult | null>(null);

  async function loadShards() {
    if (!connId) return;
    errMsg = '';
    try {
      const list = await redisSnapshotApi.listClusterShards(connId);
      shards = list ?? [];
      if (!shardAddr && shards.length > 0) shardAddr = shards[0];
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function capture(slot: 'baseline' | 'candidate') {
    if (!connId || busy) return;
    busy = true;
    errMsg = '';
    try {
      const res = await redisSnapshotApi.captureSnapshot(connId, {
        pattern: pattern.trim() || '*',
        shardAddr: shardAddr.trim() || undefined,
        maxKeys,
      });
      if (slot === 'baseline') baselineJSONL = res.jsonl;
      else candidateJSONL = res.jsonl;
      onLog?.(
        'redis',
        'info',
        `Captured ${slot} snapshot: ${res.keyCount} key(s)${res.truncated ? ' (truncated)' : ''}`,
      );
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function runDiff() {
    if (!baselineJSONL.trim() || !candidateJSONL.trim() || busy) return;
    busy = true;
    errMsg = '';
    try {
      const res = await redisSnapshotApi.diffSnapshots(baselineJSONL, candidateJSONL, ignoreTTL);
      diff = res;
      onLog?.('redis', 'info', `Snapshot diff: ${res.summary}`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function startShardMon(confirmProd: boolean) {
    if (!connId || !shardAddr.trim() || busy) return;
    busy = true;
    errMsg = '';
    try {
      await redisSnapshotApi.startShardMonitor(connId, shardAddr.trim(), confirmProd);
      onLog?.('redis', 'info', `Started single-shard MONITOR on ${shardAddr}`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  function handleShardMonitor() {
    if (isProdEnv(connEnv) && onGuardMutation) {
      onGuardMutation(
        'Start single-shard MONITOR on production?',
        `Single-shard MONITOR targets "${shardAddr}" on "${connLabel || connId}". Strictly gated by Safe Mode and auto-stops after 5 minutes.`,
        'Start MONITOR',
        startShardMon,
        true,
      );
      return;
    }
    void startShardMon(false);
  }
</script>

<div class="snap-root">
  <div class="snap-bar">
    <input
      class="input mono snap-pat"
      type="text"
      aria-label="Snapshot key pattern"
      placeholder="*"
      bind:value={pattern}
    />
    <UiSelect
      compact
      ariaLabel="Cluster shard"
      items={shardItems}
      value={shardAddr}
      onValueChange={(v) => (shardAddr = v)}
      className="snap-shard"
    />
    <UiButton size="sm" variant="ghost" disabled={!connId || busy} onclick={loadShards}>Shards</UiButton>
    <UiButton size="sm" variant="default" disabled={!connId || busy} onclick={() => capture('baseline')}>
      Capture A
    </UiButton>
    <UiButton size="sm" variant="default" disabled={!connId || busy} onclick={() => capture('candidate')}>
      Capture B
    </UiButton>
    <UiButton size="sm" variant="primary" disabled={busy || !baselineJSONL || !candidateJSONL} onclick={runDiff}>
      Diff
    </UiButton>
    <UiButton size="sm" variant="ghost" disabled={!connId || !shardAddr || busy} onclick={handleShardMonitor}>
      Monitor Shard
    </UiButton>
  </div>

  <div class="snap-sub">
    <label class="snap-opt">
      <input type="checkbox" bind:checked={ignoreTTL} />
      <span>Ignore TTL drift</span>
    </label>
    <span class="muted">Redacted JSONL snapshots · cursor SCAN only · Safe Mode + confirmProd enforced</span>
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  <div class="snap-body">
    {#if !diff}
      <UiEmptyState
        centered
        icon="layers"
        title="Keyspace snapshot diff"
        description="Capture snapshot A and snapshot B (redacted JSONL), then click Diff to inspect added, removed, and changed keys."
      />
    {:else}
      <div class="snap-summary">
        <UiMetaRow mono items={[diff.summary, diff.truncated ? 'truncated' : null]} />
      </div>
      <table class="snap-table mono">
        <thead>
          <tr>
            <th>Change</th>
            <th>Key</th>
            <th>Type</th>
            <th>Note</th>
          </tr>
        </thead>
        <tbody>
          {#each diff.entries as e (e.key + e.change)}
            <tr>
              <td><span class="badge">{e.change}</span></td>
              <td class="truncate">{e.key}</td>
              <td>{e.typeAfter || e.typeBefore || '—'}</td>
              <td>{e.note || '—'}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
</div>

<style>
  .snap-root,
  .snap-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .snap-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex-wrap: wrap;
  }
  .snap-pat {
    width: 120px;
  }
  :global(.snap-shard) {
    min-width: 150px;
  }
  .snap-sub {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 4px 10px;
    font-size: 0.7143rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
  }
  .snap-opt {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--text-2);
  }
  .snap-summary {
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .snap-body {
    overflow: auto;
    background: var(--bg-deep);
  }
  .snap-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.7857rem;
  }
  .snap-table th,
  .snap-table td {
    text-align: left;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
  }
  .snap-table th {
    background: var(--bg);
    color: var(--text-2);
    font-weight: 600;
    position: sticky;
    top: 0;
  }
</style>
