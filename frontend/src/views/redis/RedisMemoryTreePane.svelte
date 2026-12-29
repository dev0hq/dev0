<script lang="ts">
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { redisApi, type RedisConnection, type RedisPrefixMemReport } from '../../modules/redis/api';
  import { formatRedisBytes } from './redisHelpers';
  import { flattenPrefixTree } from './redisV2Helpers';
  import RedisMonitorStream from './RedisMonitorStream.svelte';

  interface Props {
    conn: RedisConnection | null;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
      includeReadOnly?: boolean,
    ) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const SAMPLE_ITEMS: UiSelectItem[] = [
    { value: '500', label: '500 keys' },
    { value: '1000', label: '1,000 keys' },
    { value: '2000', label: '2,000 keys' },
  ];

  let { conn, onGuardMutation, onLog }: Props = $props();

  let pattern = $state('*');
  let sep = $state(':');
  let maxKeys = $state('2000');
  let report = $state.raw<RedisPrefixMemReport | null>(null);
  let expanded = $state<Set<string>>(new Set());
  let analyzing = $state(false);
  let memErr = $state('');
  let memSeq = 0;
  let lastConnId = '';

  const tree = $derived(report?.nodes ?? []);
  const totalBytes = $derived(report?.sampledBytes ?? 0);
  const totalKeys = $derived(report?.sampledKeys ?? 0);
  const maxRootBytes = $derived(tree.reduce((m, n) => Math.max(m, n.memoryBytes), 0) || 1);
  const flatRows = $derived(flattenPrefixTree(tree, expanded));

  $effect(() => {
    const id = conn?.id ?? '';
    if (id !== lastConnId) {
      lastConnId = id;
      memSeq++;
      report = null;
      expanded = new Set();
      memErr = '';
      analyzing = false;
    }
  });

  async function analyzeMemory() {
    if (!conn || analyzing) return;
    const connId = conn.id;
    const seq = ++memSeq;
    analyzing = true;
    memErr = '';
    try {
      const res = await redisApi.redisAnalyzePrefixMemoryFiltered(
        connId,
        sep || ':',
        pattern.trim() || '*',
        Number(maxKeys) || 2000,
      );
      if (seq !== memSeq || conn?.id !== connId) return;
      report = res;
      expanded = new Set();
      onLog(
        'redis',
        'ok',
        `Analyzed ${res.sampledKeys} key(s) matching ${res.pattern} (${res.scanIterations} SCAN iters)`,
      );
    } catch (err) {
      if (seq !== memSeq || conn?.id !== connId) return;
      memErr = String(err);
      onLog('redis', 'err', `Prefix memory analysis failed: ${memErr}`);
    } finally {
      if (seq === memSeq) analyzing = false;
    }
  }

  function toggleExpand(path: string) {
    const next = new Set(expanded);
    if (next.has(path)) next.delete(path);
    else next.add(path);
    expanded = next;
  }
</script>

<section class="wb-pane mm-pane">
  {#if !conn}
    <UiEmptyState
      centered
      icon="layers"
      title="No Redis connection selected"
      description="Select a connection to inspect prefix memory usage or stream live MONITOR commands."
    />
  {:else}
    <div class="mm-grid">
      <div class="mm-col">
        <div class="wb-pane-head mm-head">
          <div class="row-gap-sm">
            <span class="pane-title">Prefix memory</span>
            {#if report}
              <span class="mono muted meta-sm">{totalKeys} keys · {formatRedisBytes(totalBytes)}</span>
            {/if}
          </div>
          <div class="row-gap-sm">
            <input
              class="ui-input mono pat-in"
              aria-label="Key pattern filter"
              placeholder="Pattern *"
              bind:value={pattern}
            />
            <input class="ui-input mono sep-in" aria-label="Prefix separator" placeholder=":" bind:value={sep} />
            <UiSelect
              compact
              ariaLabel="Sample limit"
              items={SAMPLE_ITEMS}
              value={maxKeys}
              onValueChange={(v) => (maxKeys = v)}
            />
            <UiButton size="sm" variant="primary" loading={analyzing} disabled={analyzing} onclick={analyzeMemory}>
              Analyze
            </UiButton>
          </div>
        </div>
        {#if report && (report.truncated || report.totalDbKeys > 0)}
          <div class="est-strip mono muted">
            <span>
              Est. total: <strong>{formatRedisBytes(report.estimatedTotalBytes)}</strong>
              {#if report.estimatedExact}(exact){:else}(est){/if}
            </span>
            <span>DBSIZE {report.totalDbKeys} · {report.scanIterations}/64 SCAN</span>
            {#if report.estimationNote}
              <span class="est-note">{report.estimationNote}</span>
            {/if}
          </div>
        {/if}
        {#if memErr}
          <div class="inline-banner err" role="alert">{memErr}</div>
        {/if}
        {#if flatRows.length === 0 && !memErr}
          <UiEmptyState
            centered
            icon="layers"
            title="No prefix data yet"
            description="Samples keys via SCAN MATCH + MEMORY USAGE grouped by prefix separator."
          />
        {:else}
          <div class="tree-list">
            {#each flatRows as row (row.path)}
              {const pct = $derived(Math.max(2, Math.round((row.memoryBytes / maxRootBytes) * 100)))}
              <div class="tree-row" style:padding-left={`${10 + row.depth * 14}px`}>
                <div class="tree-name-cell min-w-0">
                  {#if row.hasChildren}
                    <button
                      type="button"
                      class="exp-btn mono"
                      aria-expanded={expanded.has(row.path)}
                      aria-label={expanded.has(row.path) ? `Collapse ${row.label}` : `Expand ${row.label}`}
                      onclick={() => toggleExpand(row.path)}
                    >
                      {expanded.has(row.path) ? '▾' : '▸'}
                    </button>
                  {:else}
                    <span class="exp-spacer"></span>
                  {/if}
                  <span class="mono truncate" title={row.path}>{row.label}</span>
                </div>
                <div class="bar-track" aria-hidden="true">
                  <div class="bar-fill" style:width={`${Math.min(100, pct)}%`}></div>
                </div>
                <span class="mono muted num-col">{row.keyCount}</span>
                <span class="mono num-col bytes-col">{formatRedisBytes(row.memoryBytes)}</span>
              </div>
            {/each}
          </div>
        {/if}
      </div>
      <RedisMonitorStream {conn} {onGuardMutation} {onLog} />
    </div>
  {/if}
</section>

<style>
  .mm-pane {
    height: 100%;
  }
  .mm-grid {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    overflow: hidden;
  }
  .mm-col {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow: hidden;
    border-right: 1px solid var(--border);
    background: var(--bg);
  }
  .mm-head {
    padding: 4px 10px;
    gap: 8px;
    min-height: 36px;
    flex-wrap: wrap;
  }
  .est-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
    padding: 4px 10px;
    font-size: 0.7857rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .est-note {
    color: var(--warn);
  }
  .pane-title {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .meta-sm {
    font-size: 0.7857rem;
  }
  .pat-in {
    width: 96px;
    height: var(--input-h-sm);
    padding: 0 6px;
    font-size: 0.8571rem;
  }
  .sep-in {
    width: 32px;
    height: var(--input-h-sm);
    text-align: center;
    padding: 0 4px;
    font-size: 0.8571rem;
  }
  .tree-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .tree-row {
    display: grid;
    grid-template-columns: minmax(110px, 1.4fr) minmax(60px, 1fr) 48px 72px;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .tree-name-cell {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .exp-btn {
    border: none;
    background: transparent;
    color: var(--text-2);
    width: 16px;
    padding: 0;
    cursor: pointer;
    flex: none;
  }
  .exp-spacer {
    width: 16px;
    flex: none;
  }
  .bar-track {
    height: 6px;
    border-radius: var(--radius-full);
    background: var(--surface-2);
    overflow: hidden;
  }
  .bar-fill {
    height: 100%;
    background: var(--accent);
    border-radius: var(--radius-full);
  }
  .num-col {
    text-align: right;
    white-space: nowrap;
  }
  .bytes-col {
    color: var(--text);
  }
</style>
