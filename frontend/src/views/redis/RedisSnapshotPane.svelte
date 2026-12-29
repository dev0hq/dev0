<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { isDesktop } from '../../lib/invoke';
  import { isProdEnv } from '../../lib/prodEnv';
  import RedisSnapshotDiffTable from './RedisSnapshotDiffTable.svelte';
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

  interface ShardMonLine {
    seq: number;
    ts: string;
    line: string;
  }

  const MAX_MON_LINES = 120;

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

  let monitoring = $state(false);
  let activeMonConnId = '';
  let lastConnId = '';
  let shardsSeq = 0;
  let monLines = $state.raw<ShardMonLine[]>([]);
  let monSeq = 0;
  let offMonitor: (() => void) | null = null;

  function stopMonSilent(targetId: string) {
    if (targetId) void redisSnapshotApi.stopMonitor(targetId).catch(() => undefined);
  }

  $effect(() => {
    const id = connId;
    if (id !== lastConnId) {
      if (monitoring && activeMonConnId) {
        stopMonSilent(activeMonConnId);
        monitoring = false;
        activeMonConnId = '';
      }
      lastConnId = id;
      shards = []; shardAddr = ''; diff = null; baselineJSONL = ''; candidateJSONL = ''; monLines = []; errMsg = '';
      shardsSeq++;
      if (id) void loadShards(id);
    }
  });

  onMount(() => {
    if (isDesktop('RedisAPI')) {
      offMonitor = Events.On('redis:monitor-line', (ev) => {
        const payload = ev.data as { connId?: string; line?: string; timestamp?: string } | null;
        if (!payload?.line || !activeMonConnId || payload.connId !== activeMonConnId) return;
        const entry: ShardMonLine = {
          seq: ++monSeq,
          ts: payload.timestamp ? payload.timestamp.slice(11, 23) : '',
          line: payload.line,
        };
        const next = [entry, ...monLines];
        monLines = next.length > MAX_MON_LINES ? next.slice(0, MAX_MON_LINES) : next;
      });
    }
  });

  onDestroy(() => {
    offMonitor?.();
    offMonitor = null;
    if (monitoring && activeMonConnId) stopMonSilent(activeMonConnId);
  });

  async function loadShards(targetId = connId) {
    if (!targetId) return;
    const seq = ++shardsSeq;
    errMsg = '';
    try {
      const list = await redisSnapshotApi.listClusterShards(targetId);
      if (seq !== shardsSeq || targetId !== connId) return;
      shards = list ?? [];
      if (!shardAddr && shards.length > 0) shardAddr = shards[0];
    } catch (err) {
      if (seq === shardsSeq && targetId === connId) errMsg = String(err);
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

  async function saveSlot(slot: 'baseline' | 'candidate') {
    const content = slot === 'baseline' ? baselineJSONL : candidateJSONL;
    if (!content) return;
    errMsg = '';
    try {
      const fname = `redis-snapshot-${slot === 'baseline' ? 'a' : 'b'}.jsonl`;
      const saved = await coreApi.saveFileWithDialog(
        `Save snapshot ${slot === 'baseline' ? 'A' : 'B'}`,
        fname,
        'JSONL files',
        '*.jsonl',
        content,
      );
      if (saved) onLog?.('redis', 'ok', `Saved snapshot to ${saved}`);
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function loadSlot(slot: 'baseline' | 'candidate') {
    errMsg = '';
    try {
      const path = await coreApi.pickFile(`Load snapshot ${slot === 'baseline' ? 'A' : 'B'}`, 'JSONL files', '*.jsonl');
      if (!path) return;
      const content = await redisSnapshotApi.loadSnapshotFile(path);
      if (slot === 'baseline') baselineJSONL = content;
      else candidateJSONL = content;
      onLog?.('redis', 'info', `Loaded ${slot} snapshot from ${path}`);
    } catch (err) {
      errMsg = String(err);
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
    const targetConn = connId;
    const targetShard = shardAddr.trim();
    busy = true;
    errMsg = '';
    try {
      await redisSnapshotApi.startShardMonitor(targetConn, targetShard, confirmProd);
      if (connId !== targetConn) {
        stopMonSilent(targetConn);
        return;
      }
      activeMonConnId = targetConn;
      monitoring = true;
      monLines = [];
      onLog?.('redis', 'info', `Started single-shard MONITOR on ${targetShard}`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function stopShardMon() {
    const target = activeMonConnId || connId;
    if (!target || busy) return;
    busy = true;
    errMsg = '';
    try {
      await redisSnapshotApi.stopMonitor(target);
      monitoring = false;
      activeMonConnId = '';
      onLog?.('redis', 'info', 'Stopped single-shard MONITOR');
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  function handleShardMonitor() {
    if (monitoring) {
      void stopShardMon();
      return;
    }
    if (isProdEnv(connEnv) && onGuardMutation) {
      onGuardMutation(
        'Start single-shard MONITOR on production?',
        `Single-shard MONITOR targets "${shardAddr}" on "${connLabel || connId}". Bounded, redacted, and auto-stops after 5 minutes.`,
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
      class="ui-input mono snap-pat"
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
    <UiButton size="sm" variant="ghost" disabled={!connId || busy} onclick={() => void loadShards()}>Shards</UiButton>
    <UiButton size="sm" variant="default" disabled={!connId || busy} onclick={() => capture('baseline')}>
      Capture A
    </UiButton>
    <UiButton size="sm" variant="default" disabled={!connId || busy} onclick={() => capture('candidate')}>
      Capture B
    </UiButton>
    <UiButton size="sm" variant="primary" disabled={busy || !baselineJSONL || !candidateJSONL} onclick={runDiff}>
      Diff
    </UiButton>
    <UiButton
      size="sm"
      variant={monitoring ? 'danger' : 'ghost'}
      icon={monitoring ? 'stop' : 'play'}
      disabled={!connId || (!monitoring && !shardAddr) || busy}
      onclick={handleShardMonitor}
    >
      {monitoring ? 'Stop Monitor' : 'Monitor Shard'}
    </UiButton>
  </div>

  <div class="snap-sub">
    <div class="row-gap-sm">
      <label class="snap-opt">
        <input type="checkbox" bind:checked={ignoreTTL} />
        <span>Ignore TTL drift</span>
      </label>
      <UiButton size="sm" variant="ghost" disabled={!baselineJSONL} onclick={() => void saveSlot('baseline')}>
        Save A
      </UiButton>
      <UiButton size="sm" variant="ghost" onclick={() => void loadSlot('baseline')}>Load A</UiButton>
      <UiButton size="sm" variant="ghost" disabled={!candidateJSONL} onclick={() => void saveSlot('candidate')}>
        Save B
      </UiButton>
      <UiButton size="sm" variant="ghost" onclick={() => void loadSlot('candidate')}>Load B</UiButton>
    </div>
    <span class="muted">Redacted JSONL · cursor SCAN · 5-min MONITOR auto-stop</span>
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  {#if monitoring || monLines.length > 0}
    <div class="snap-mon">
      <div class="snap-mon-head">
        <UiStatusDot tone={monitoring ? 'ok' : 'off'} label="Shard MONITOR" />
        <span class="mono muted">{monLines.length}/{MAX_MON_LINES}</span>
        <UiButton size="sm" variant="ghost" disabled={monLines.length === 0} onclick={() => (monLines = [])}>
          Clear
        </UiButton>
      </div>
      {#if monLines.length > 0}
        <div class="snap-mon-feed mono">
          {#each monLines as item (item.seq)}
            <div class="snap-mon-row">
              <span class="muted">{item.ts}</span>
              <span class="snap-mon-cmd">{item.line}</span>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  {/if}

  <RedisSnapshotDiffTable {diff} />
</div>

<style>
  .snap-root {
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
    flex-wrap: wrap;
  }
  .snap-opt {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--text-2);
  }
  .snap-mon {
    display: flex;
    flex-direction: column;
    max-height: 160px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .snap-mon-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .snap-mon-feed {
    overflow-y: auto;
    font-size: 0.7857rem;
  }
  .snap-mon-row {
    display: flex;
    gap: 8px;
    padding: 2px 10px;
    border-bottom: 1px solid var(--border);
  }
  .snap-mon-cmd {
    overflow-wrap: anywhere;
    min-width: 0;
  }
</style>
