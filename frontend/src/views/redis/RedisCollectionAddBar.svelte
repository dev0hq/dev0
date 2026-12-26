<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { RedisCollectionType } from './redisHelpers';

  interface Props {
    keyType: RedisCollectionType;
    mutating: boolean;
    addPrimary: string;
    addSecondary: string;
    addScore: string;
    onSubmit: () => void;
    onPushList: (left: boolean) => void;
  }

  let {
    keyType,
    mutating,
    addPrimary = $bindable(),
    addSecondary = $bindable(),
    addScore = $bindable(),
    onSubmit,
    onPushList,
  }: Props = $props();
</script>

<form
  class="col-add-bar"
  onsubmit={(e) => {
    e.preventDefault();
    onSubmit();
  }}
>
  {#if keyType === 'hash'}
    <input
      class="ui-input mono bar-in add-field"
      aria-label="New hash field"
      placeholder="Field"
      bind:value={addPrimary}
    />
    <input
      class="ui-input mono bar-in flex-1"
      aria-label="New hash value"
      placeholder="Value"
      bind:value={addSecondary}
    />
    <UiButton size="sm" variant="primary" type="submit" icon="plus" disabled={mutating || !addPrimary}>HSET</UiButton>
  {:else if keyType === 'list'}
    <input
      class="ui-input mono bar-in flex-1"
      aria-label="New list value"
      placeholder="Element value"
      bind:value={addPrimary}
    />
    <UiButton size="sm" disabled={mutating || addPrimary === ''} onclick={() => onPushList(true)}>LPUSH</UiButton>
    <UiButton size="sm" variant="primary" type="submit" disabled={mutating || addPrimary === ''}>RPUSH</UiButton>
  {:else if keyType === 'set'}
    <input
      class="ui-input mono bar-in flex-1"
      aria-label="New set member"
      placeholder="Member value"
      bind:value={addPrimary}
    />
    <UiButton size="sm" variant="primary" type="submit" icon="plus" disabled={mutating || addPrimary === ''}>
      SADD
    </UiButton>
  {:else}
    <input
      class="ui-input mono bar-in add-score"
      type="number"
      step="any"
      aria-label="Sorted set score"
      placeholder="Score"
      bind:value={addScore}
    />
    <input
      class="ui-input mono bar-in flex-1"
      aria-label="New sorted set member"
      placeholder="Member"
      bind:value={addPrimary}
    />
    <UiButton size="sm" variant="primary" type="submit" icon="plus" disabled={mutating || addPrimary === ''}>
      ZADD
    </UiButton>
  {/if}
</form>

<style>
  .col-add-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    flex: none;
    flex-wrap: wrap;
  }
  .bar-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .add-field {
    width: 160px;
  }
  .add-score {
    width: 96px;
  }
</style>
