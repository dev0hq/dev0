<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiSelect, UiStatusDot } from '../../components/ui';
  import type { PHPPoolStatus } from '../../lib/types';

  type PoolWithWorkers = PHPPoolStatus & { workers?: number };

  interface Props {
    phpPools: PHPPoolStatus[];
    busy: string;
    onSyncPools: () => void;
    onTogglePool: (pool: PHPPoolStatus) => void;
    onSetPoolWorkers?: (version: string, workers: number) => void;
  }

  let { phpPools, busy, onSyncPools, onTogglePool, onSetPoolWorkers }: Props = $props();

  const workerOptions = [
    { value: '1', label: '1w' },
    { value: '2', label: '2w' },
    { value: '3', label: '3w' },
    { value: '4', label: '4w' },
  ];

  function poolWorkers(pool: PHPPoolStatus): number {
    const w = (pool as PoolWithWorkers).workers;
    return typeof w === 'number' && w >= 1 && w <= 4 ? w : 1;
  }
</script>

{#if phpPools.length > 0}
  <section class="pools-strip" aria-label="Concurrent PHP pools">
    <div class="pools-head">
      <strong class="pools-title">PHP Pools</strong>
      <span class="mono muted pools-meta">
        {phpPools.filter((p) => p.status === 'running').length}/{phpPools.length} active
      </span>
      <button class="btn btn-sm btn-ghost" type="button" disabled={busy !== ''} onclick={onSyncPools}>
        Sync pools
      </button>
    </div>
    <div class="pools-rows">
      {#each phpPools as pool (pool.version)}
        {const workers = $derived(poolWorkers(pool))}
        <div class="pool-row">
          <div class="pool-main">
            {#if pool.status === 'running'}
              <UiStatusDot tone="ok" label="PHP {pool.version}" mono={true} />
            {:else if pool.status === 'conflict' || pool.status === 'error'}
              <UiStatusDot tone="err" label="PHP {pool.version}" mono={true} title={pool.lastError || pool.status} />
            {:else}
              <span class="mono pool-ver-idle">PHP {pool.version}</span>
            {/if}
            <span class="mono muted">:{pool.port}</span>
            <span class="mono muted">{pool.siteCount} site{pool.siteCount === 1 ? '' : 's'}</span>
            <span class="mono muted pool-status">{pool.status}</span>
            {#if pool.status === 'running' && pool.memoryMb}
              <span class="mono muted">{pool.memoryMb.toFixed(1)} MB</span>
            {/if}
          </div>
          <div class="pool-actions">
            {#if onSetPoolWorkers && pool.status !== 'missing'}
              <UiSelect
                compact={true}
                mono={true}
                maxWidth="64px"
                disabled={busy !== ''}
                ariaLabel="PHP {pool.version} worker count"
                value={String(workers)}
                items={workerOptions}
                onValueChange={(next) => onSetPoolWorkers(pool.version, Number(next))}
              />
            {/if}
            {#if pool.status !== 'missing'}
              <button
                class="btn-icon sm"
                type="button"
                disabled={busy !== ''}
                title={pool.status === 'running' ? `Stop PHP ${pool.version} pool` : `Start PHP ${pool.version} pool`}
                aria-label={pool.status === 'running'
                  ? `Stop PHP ${pool.version} pool`
                  : `Start PHP ${pool.version} pool`}
                onclick={() => onTogglePool(pool)}
              >
                <Icon name={pool.status === 'running' ? 'stop' : 'play'} size={12} />
              </button>
            {/if}
          </div>
        </div>
      {/each}
    </div>
  </section>
{/if}

<style>
  .pools-strip {
    border-top: 1px solid var(--border);
    background: var(--bg);
    display: flex;
    flex-direction: column;
  }
  .pools-head {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
  }
  .pools-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
  }
  .pools-meta {
    font-size: 0.7857rem;
    margin-right: auto;
  }
  .pools-rows {
    display: flex;
    flex-direction: column;
  }
  .pool-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 7px 14px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
    min-width: 0;
  }
  .pool-row:hover {
    background: var(--surface-hover);
  }
  .pool-main {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 12px;
    min-width: 0;
  }
  .pool-ver-idle {
    color: var(--text-2);
  }
  .pool-status {
    font-size: 0.7857rem;
  }
  .pool-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
</style>
