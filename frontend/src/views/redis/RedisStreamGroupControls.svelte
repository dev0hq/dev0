<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { RedisStreamLagAlert } from '../../modules/redis/api';

  interface Props {
    canMutate: boolean;
    lagAlerts: RedisStreamLagAlert[];
    lagThreshold: number;
    selectedGroup: string;
    createOpen: boolean;
    claimOpen: boolean;
    busy: boolean;
    onLagThresholdChange: (next: number) => void;
    onCreateGroup: (group: string, startId: string, mkStream: boolean) => void;
    onAutoClaim: (consumer: string, minIdleMs: number, count: number) => void;
  }

  let {
    canMutate,
    lagAlerts,
    lagThreshold,
    selectedGroup,
    createOpen,
    claimOpen,
    busy,
    onLagThresholdChange,
    onCreateGroup,
    onAutoClaim,
  }: Props = $props();

  let newGroupName = $state('');
  let newGroupStart = $state('$');
  let mkStream = $state(true);

  let claimConsumer = $state('dev0-worker');
  let claimMinIdle = $state(60000);
  let claimCount = $state(25);
</script>

{#if lagAlerts.length > 0}
  <div class="lag-banner" role="status">
    {#each lagAlerts as a (a.group)}
      <div class={['lag-item', { 'lag-err': Boolean(a.severity === 'err') }]}>
        <span class="mono">{a.message}</span>
      </div>
    {/each}
    <label class="lag-thresh mono muted">
      Alert &gt;=
      <input
        class="ui-input mono num-in"
        type="number"
        min="1"
        value={lagThreshold}
        onchange={(e) => onLagThresholdChange(Math.max(1, Number((e.currentTarget as HTMLInputElement).value) || 100))}
      />
    </label>
  </div>
{/if}

{#if createOpen && canMutate}
  <form
    class="ctrl-bar"
    onsubmit={(e) => {
      e.preventDefault();
      if (newGroupName.trim()) {
        onCreateGroup(newGroupName.trim(), newGroupStart.trim() || '$', mkStream);
        newGroupName = '';
      }
    }}
  >
    <span class="mono muted ctrl-lbl">XGROUP CREATE</span>
    <input
      class="ui-input mono txt-in"
      placeholder="group-name"
      aria-label="New group name"
      bind:value={newGroupName}
    />
    <input class="ui-input mono id-in" placeholder="$" aria-label="Start ID" bind:value={newGroupStart} />
    <label class="chk-lbl mono">
      <input type="checkbox" bind:checked={mkStream} />
      <span>MKSTREAM</span>
    </label>
    <UiButton size="sm" variant="primary" type="submit" disabled={!newGroupName.trim() || busy}>Create</UiButton>
  </form>
{/if}

{#if claimOpen && canMutate && selectedGroup}
  <form
    class="ctrl-bar"
    onsubmit={(e) => {
      e.preventDefault();
      if (claimConsumer.trim()) {
        onAutoClaim(
          claimConsumer.trim(),
          Math.max(0, Number(claimMinIdle) || 0),
          Math.max(1, Number(claimCount) || 25),
        );
      }
    }}
  >
    <span class="mono muted ctrl-lbl">XAUTOCLAIM</span>
    <input
      class="ui-input mono txt-in"
      placeholder="consumer"
      aria-label="Target consumer"
      bind:value={claimConsumer}
    />
    <label class="chk-lbl mono muted">
      idle ms
      <input class="ui-input mono num-in" type="number" min="0" bind:value={claimMinIdle} />
    </label>
    <label class="chk-lbl mono muted">
      count
      <input class="ui-input mono sm-num" type="number" min="1" max="200" bind:value={claimCount} />
    </label>
    <UiButton size="sm" variant="primary" type="submit" disabled={!claimConsumer.trim() || busy}>Auto-claim</UiButton>
  </form>
{/if}

<style>
  .lag-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--surface-2);
    font-size: 0.7857rem;
  }
  .lag-item {
    color: var(--warn);
  }
  .lag-item.lag-err {
    color: var(--red);
  }
  .lag-thresh,
  .chk-lbl {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
  }
  .ctrl-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .ctrl-lbl {
    font-size: 0.7857rem;
  }
  .txt-in {
    width: 120px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .id-in,
  .sm-num {
    width: 58px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 6px;
  }
  .num-in {
    width: 78px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 6px;
  }
</style>
