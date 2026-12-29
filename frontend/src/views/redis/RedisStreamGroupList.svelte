<script lang="ts">
  import { UiButton, UiMetaRow } from '../../components/ui';
  import type { RedisStreamGroupInfo } from '../../modules/redis/api';

  interface Props {
    groups: RedisStreamGroupInfo[];
    selectedGroup: string;
    canMutate: boolean;
    busyOp: string;
    onSelectGroup: (name: string) => void;
    onDestroyGroup: (name: string) => void;
  }

  let { groups, selectedGroup, canMutate, busyOp, onSelectGroup, onDestroyGroup }: Props = $props();
</script>

<div class="group-list">
  {#each groups as g (g.name)}
    <div class={['group-row', { 'sel-group': Boolean(selectedGroup === g.name) }]}>
      <button type="button" class="group-sel-btn" onclick={() => onSelectGroup(g.name)}>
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
          onclick={() => onDestroyGroup(g.name)}
        />
      {/if}
    </div>
  {/each}
</div>

<style>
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
    gap: 6px;
    padding: 4px 6px;
    border: 1px solid transparent;
    border-radius: var(--radius-sm);
  }
  .group-row:hover,
  .group-row.sel-group {
    background: var(--surface-2);
  }
  .group-row.sel-group {
    border-color: var(--accent);
  }
  .group-sel-btn {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    border: none;
    background: transparent;
    color: var(--text);
    text-align: left;
    cursor: pointer;
    padding: 2px;
  }
  .group-name {
    font-size: 0.8571rem;
    font-weight: 600;
  }
</style>
