<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiStatusDot } from '../../components/ui';
  import type { PHPPoolStatus } from '../../lib/types';

  interface Props {
    phpPools: PHPPoolStatus[];
    busy: string;
    onSyncPools: () => void;
    onTogglePool: (pool: PHPPoolStatus) => void;
  }

  let { phpPools, busy, onSyncPools, onTogglePool }: Props = $props();
</script>

{#if phpPools.length > 0}
  <section class="pools-strip" aria-label="Concurrent PHP pools">
    <div class="pools-head">
      <strong class="pools-title">PHP Pools</strong>
      <span class="mono muted pools-meta">
        {phpPools.filter((p) => p.status === 'running').length}/{phpPools.length} active
      </span>
      <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={onSyncPools}>Sync pools</button>
    </div>
    <div class="pools-list">
      {#each phpPools as pool (pool.version)}
        <div class="pool-row">
          <UiStatusDot
            tone={pool.status === 'running'
              ? 'ok'
              : pool.status === 'conflict' || pool.status === 'error'
                ? 'err'
                : 'idle'}
            label="PHP {pool.version}"
            mono={true}
          />
          <span class="mono muted">:{pool.port}</span>
          <span class="mono muted">{pool.siteCount} site{pool.siteCount === 1 ? '' : 's'}</span>
          {#if pool.status === 'running' && pool.memoryMb}
            <span class="mono muted">{pool.memoryMb.toFixed(1)} MB</span>
          {/if}
          {#if pool.status !== 'missing'}
            <button
              class="btn-icon sm pool-btn"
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
      {/each}
    </div>
  </section>
{/if}

<style>
  .pools-strip {
    border-top: 1px solid var(--border);
    padding: 10px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pools-head {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .pools-title {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .pools-meta {
    font-size: 0.7857rem;
    margin-right: auto;
  }
  .pools-list {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pool-row {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 4px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
    font-size: 0.7857rem;
  }
  .pool-btn {
    margin-left: 2px;
  }
</style>
