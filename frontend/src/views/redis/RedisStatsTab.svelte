<script lang="ts">
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { redisApi, type RedisConnection, type RedisModuleInfo } from '../../modules/redis/api';
  import type { RedisMemoryStats, RedisSlowlogV2Entry } from '../../lib/types';
  import { formatRedisBytes } from './redisHelpers';
  import RedisTelemetryBar from './RedisTelemetryBar.svelte';

  interface Props {
    conn: RedisConnection | null;
    modules?: RedisModuleInfo[];
    onInspectKey?: (key: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { conn, modules = [], onInspectKey, onLog }: Props = $props();

  const SAMPLE_OPTIONS: UiSelectItem[] = [
    { value: '100', label: '100 keys' },
    { value: '250', label: '250 keys' },
    { value: '500', label: '500 keys' },
  ];

  const SLOWLOG_OPTIONS: UiSelectItem[] = [
    { value: '32', label: 'Last 32' },
    { value: '64', label: 'Last 64' },
    { value: '128', label: 'Last 128' },
  ];

  let maxKeys = $state('500');
  let slowCount = $state('64');
  let memStats = $state.raw<RedisMemoryStats | null>(null);
  let slowlog = $state.raw<RedisSlowlogV2Entry[]>([]);
  let loadingMem = $state(false);
  let loadingSlow = $state(false);
  let memErr = $state('');
  let slowErr = $state('');
  let loadedConnId = '';
  let memSeq = 0;
  let slowSeq = 0;

  const maxTopBytes = $derived(memStats?.topKeys?.reduce((max, item) => Math.max(max, item.bytes), 0) || 1);

  const formatBytes = formatRedisBytes;

  function formatDurationUs(us: number): string {
    if (us >= 1000) return `${(us / 1000).toFixed(2)} ms`;
    return `${us} µs`;
  }

  async function loadMemory() {
    if (!conn) return;
    const targetId = conn.id;
    const seq = ++memSeq;
    loadingMem = true;
    memErr = '';
    try {
      const stats = await redisApi.redisMemoryStats(targetId, Number(maxKeys) || 500);
      if (seq !== memSeq || conn?.id !== targetId) return;
      memStats = stats;
    } catch (err) {
      if (seq !== memSeq || conn?.id !== targetId) return;
      memErr = String(err);
      onLog('redis', 'err', `Memory stats failed: ${memErr}`);
    } finally {
      if (seq === memSeq) loadingMem = false;
    }
  }

  async function loadSlowlog() {
    if (!conn) return;
    const targetId = conn.id;
    const seq = ++slowSeq;
    loadingSlow = true;
    slowErr = '';
    try {
      const entries = await redisApi.redisSlowlog(targetId, Number(slowCount) || 64);
      if (seq !== slowSeq || conn?.id !== targetId) return;
      slowlog = entries;
    } catch (err) {
      if (seq !== slowSeq || conn?.id !== targetId) return;
      slowErr = String(err);
      onLog('redis', 'err', `Slowlog failed: ${slowErr}`);
    } finally {
      if (seq === slowSeq) loadingSlow = false;
    }
  }

  async function refreshAll() {
    if (!conn) return;
    loadedConnId = conn.id;
    await Promise.all([loadMemory(), loadSlowlog()]);
  }

  $effect(() => {
    const id = conn?.id ?? '';
    if (id && id !== loadedConnId) {
      memSeq++;
      slowSeq++;
      memStats = null;
      slowlog = [];
      memErr = '';
      slowErr = '';
      void refreshAll();
    } else if (!id) {
      memSeq++;
      slowSeq++;
      loadedConnId = '';
      memStats = null;
      slowlog = [];
      memErr = '';
      slowErr = '';
      loadingMem = false;
      loadingSlow = false;
    }
  });
</script>

<div class="rs-wrap">
  {#if !conn}
    <UiEmptyState
      icon="redis"
      title="No Redis connection selected"
      description="Select a Redis connection to sample key memory usage and inspect slowlog entries."
      centered={true}
    />
  {:else}
    {#if memErr}
      <div class="inline-banner err" role="alert">
        <span class="err-text">Memory stats failed: {memErr}</span>
        <UiButton size="sm" onclick={() => void loadMemory()}>Retry</UiButton>
        <UiButton
          variant="icon"
          size="sm"
          icon="close"
          ariaLabel="Dismiss memory error"
          onclick={() => (memErr = '')}
        />
      </div>
    {/if}
    {#if slowErr}
      <div class="inline-banner err" role="alert">
        <span class="err-text">Slowlog failed: {slowErr}</span>
        <UiButton size="sm" onclick={() => void loadSlowlog()}>Retry</UiButton>
        <UiButton
          variant="icon"
          size="sm"
          icon="close"
          ariaLabel="Dismiss slowlog error"
          onclick={() => (slowErr = '')}
        />
      </div>
    {/if}

    <RedisTelemetryBar {conn} {modules} {onLog} />

    <section class="rs-section">
      <div class="rs-head">
        <div class="row-gap">
          <strong class="rs-title">Memory Sampling</strong>
          {#if memStats}
            <span class="badge mono">{memStats.sampledKeys} sampled</span>
            <span class="badge mono">{formatBytes(memStats.totalBytes)}</span>
          {/if}
        </div>
        <div class="row-gap-sm">
          <UiSelect
            ariaLabel="Sample size"
            items={SAMPLE_OPTIONS}
            value={maxKeys}
            onValueChange={(v) => {
              maxKeys = v;
              void loadMemory();
            }}
          />
          <UiButton size="sm" icon="refresh" loading={loadingMem} onclick={() => void loadMemory()}>Sample</UiButton>
        </div>
      </div>

      {#if !memStats || (memStats.topKeys?.length ?? 0) === 0}
        <div class="muted rs-empty">
          {#if loadingMem}
            Sampling keys via SCAN + MEMORY USAGE…
          {:else if memErr}
            Memory sampling failed. Retry above to load key sizes.
          {:else}
            No key memory samples available.
          {/if}
        </div>
      {:else}
        <div class="rs-top-keys">
          {#each memStats.topKeys as item (item.key)}
            <div class="rs-key-row">
              <button
                type="button"
                class="rs-key-name mono truncate"
                title={item.key}
                onclick={() => onInspectKey?.(item.key)}
              >
                {item.key}
              </button>
              <span class="badge mono">{item.type || 'key'}</span>
              <div class="rs-bar-track" aria-hidden="true">
                <div
                  class="rs-bar-fill"
                  style="width: {Math.max(2, Math.round((item.bytes / maxTopBytes) * 100))}%"
                ></div>
              </div>
              <span class="rs-key-bytes mono">{formatBytes(item.bytes)}</span>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <section class="rs-section">
      <div class="rs-head">
        <div class="row-gap">
          <strong class="rs-title">Slowlog</strong>
          <span class="badge mono">{slowlog.length} entries</span>
        </div>
        <div class="row-gap-sm">
          <UiSelect
            ariaLabel="Slowlog count"
            items={SLOWLOG_OPTIONS}
            value={slowCount}
            onValueChange={(v) => {
              slowCount = v;
              void loadSlowlog();
            }}
          />
          <UiButton size="sm" icon="refresh" loading={loadingSlow} onclick={() => void loadSlowlog()}>Refresh</UiButton>
        </div>
      </div>

      {#if slowlog.length === 0}
        <div class="muted rs-empty">
          {#if loadingSlow}
            Loading slowlog…
          {:else if slowErr}
            Slowlog request failed. Retry above to reload entries.
          {:else}
            Slowlog is empty.
          {/if}
        </div>
      {:else}
        <div class="rs-scroll">
          <table class="rs-table">
            <thead>
              <tr><th>ID</th><th>Duration</th><th>Timestamp</th><th>Command</th></tr>
            </thead>
            <tbody>
              {#each slowlog as entry (entry.id)}
                <tr>
                  <td class="mono muted">#{entry.id}</td>
                  <td class={['mono', { 'slow-hi': Boolean(entry.durationUs >= 10000) }]}>
                    {formatDurationUs(entry.durationUs)}
                  </td>
                  <td class="mono muted">{entry.timestamp}</td>
                  <td class="mono rs-cmd">{(entry.args ?? []).join(' ')}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .rs-wrap {
    flex: 1;
    min-height: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .rs-section {
    border-bottom: 1px solid var(--border);
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .rs-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .rs-title {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .rs-empty {
    font-size: 0.8571rem;
    padding: 6px 0;
  }
  .rs-top-keys {
    display: flex;
    flex-direction: column;
    gap: 6px;
    overflow-x: auto;
  }
  .rs-key-row {
    display: grid;
    grid-template-columns: minmax(0, 1.8fr) auto minmax(48px, 1fr) auto;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
  }
  .rs-key-name {
    background: transparent;
    border: none;
    padding: 0;
    text-align: left;
    color: var(--text);
    cursor: pointer;
    min-width: 0;
  }
  .rs-key-name:hover,
  .rs-key-name:focus-visible {
    color: var(--accent);
  }
  .rs-bar-track {
    height: 6px;
    border-radius: var(--radius-full);
    background: var(--bg-deep);
    overflow: hidden;
  }
  .rs-bar-fill {
    height: 100%;
    border-radius: var(--radius-full);
    background: var(--accent);
  }
  .rs-key-bytes {
    text-align: right;
    color: var(--text-2);
    font-size: 0.7857rem;
  }
  .rs-scroll {
    overflow-x: auto;
  }
  .rs-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .rs-table th,
  .rs-table td {
    text-align: left;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
  }
  .rs-table th {
    color: var(--muted);
    font-weight: 600;
  }
  .slow-hi {
    color: var(--red);
    font-weight: 600;
  }
  .rs-cmd {
    overflow-wrap: anywhere;
  }
  .err-text {
    overflow-wrap: anywhere;
    flex: 1;
  }
</style>
