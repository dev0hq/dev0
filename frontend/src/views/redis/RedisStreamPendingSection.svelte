<script lang="ts">
  import { UiButton, UiMetaRow } from '../../components/ui';
  import type { RedisStreamPendingEntry } from '../../modules/redis/api';

  interface Props {
    selectedGroup: string;
    pending: RedisStreamPendingEntry[];
    loadingPending: boolean;
    canMutate: boolean;
    busyOp: string;
    onAck: (ids: string[]) => void;
    onClaimSingle: (id: string) => void;
  }

  let { selectedGroup, pending, loadingPending, canMutate, busyOp, onAck, onClaimSingle }: Props = $props();
</script>

<div class="pending-sec">
  <div class="pending-head">
    <span class="sec-title">Pending in <span class="mono">{selectedGroup}</span> ({pending.length})</span>
    {#if canMutate && pending.length > 0}
      <UiButton
        size="sm"
        variant="ghost"
        icon="check"
        disabled={Boolean(busyOp)}
        loading={busyOp === '*'}
        onclick={() => onAck(pending.map((p) => p.id))}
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
              <UiButton size="sm" variant="ghost" disabled={Boolean(busyOp)} onclick={() => onClaimSingle(p.id)}>
                XCLAIM
              </UiButton>
              <UiButton
                size="sm"
                variant="ghost"
                disabled={Boolean(busyOp)}
                loading={busyOp === p.id}
                onclick={() => onAck([p.id])}
              >
                XACK
              </UiButton>
            </div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .pending-sec {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
  .pending-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .sec-title {
    font-size: 0.8571rem;
    font-weight: 600;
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
</style>
