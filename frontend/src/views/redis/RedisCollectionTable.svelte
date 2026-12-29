<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { RedisHashField, RedisListItem, RedisZSetMember } from '../../modules/redis/api';
  import type { RedisCollectionType } from './redisHelpers';

  interface Props {
    keyType: RedisCollectionType;
    canWrite: boolean;
    loading: boolean;
    mutating: boolean;
    hashFields: RedisHashField[];
    listItems: RedisListItem[];
    setMembers: string[];
    zsetMembers: RedisZSetMember[];
    onCopy: (text: string, label: string) => void;
    onUpdateHash: (field: string, value: string) => void;
    onDeleteHash: (field: string) => void;
    onUpdateList: (index: number, value: string) => void;
    onDeleteList: (value: string) => void;
    onDeleteSet: (member: string) => void;
    onUpdateZSet: (member: string, score: number) => void;
    onDeleteZSet: (member: string) => void;
  }

  let {
    keyType,
    canWrite,
    loading,
    mutating,
    hashFields,
    listItems,
    setMembers,
    zsetMembers,
    onCopy,
    onUpdateHash,
    onDeleteHash,
    onUpdateList,
    onDeleteList,
    onDeleteSet,
    onUpdateZSet,
    onDeleteZSet,
  }: Props = $props();

  let editingId = $state<string | null>(null);
  let draftVal = $state('');

  const isEmpty = $derived(
    (keyType === 'hash' && hashFields.length === 0) ||
      (keyType === 'list' && listItems.length === 0) ||
      (keyType === 'set' && setMembers.length === 0) ||
      (keyType === 'zset' && zsetMembers.length === 0),
  );

  function startEdit(id: string, current: string) {
    editingId = id;
    draftVal = current;
  }

  function cancelEdit() {
    editingId = null;
    draftVal = '';
  }

  function commitEdit(apply: (val: string) => void) {
    const val = draftVal;
    cancelEdit();
    apply(val);
  }
</script>

{#snippet editActions(onSave: () => void, saveDisabled = false)}
  <UiButton
    variant="icon"
    size="sm"
    icon="check"
    title="Save"
    ariaLabel="Save change"
    disabled={mutating || saveDisabled}
    onclick={onSave}
  />
  <UiButton variant="icon" size="sm" icon="close" title="Cancel" ariaLabel="Cancel edit" onclick={cancelEdit} />
{/snippet}

{#snippet viewActions(
  copyTextVal: string,
  copyMsg: string,
  delTitle: string,
  onDelete: () => void,
  onEdit?: () => void,
)}
  <UiButton
    variant="icon"
    size="sm"
    icon="copy"
    title="Copy"
    ariaLabel="Copy value"
    onclick={() => onCopy(copyTextVal, copyMsg)}
  />
  {#if canWrite}
    {#if onEdit}
      <UiButton
        variant="icon"
        size="sm"
        icon="edit"
        title="Edit"
        ariaLabel="Edit item"
        disabled={mutating}
        onclick={onEdit}
      />
    {/if}
    <UiButton
      variant="icon"
      size="sm"
      icon="trash"
      className="danger"
      title={delTitle}
      ariaLabel={delTitle}
      disabled={mutating}
      onclick={onDelete}
    />
  {/if}
{/snippet}

<div class="col-grid-scroll">
  {#if loading && isEmpty}
    <div class="col-skel-wrap">
      <div class="skel col-skel"></div>
      <div class="skel col-skel"></div>
      <div class="skel col-skel"></div>
    </div>
  {:else if isEmpty}
    <UiEmptyState
      centered
      icon="layers"
      title={`Empty ${keyType}`}
      description={canWrite ? 'Add an entry above to populate this page.' : 'No entries on this page.'}
    />
  {:else}
    <table class="col-table">
      <thead>
        <tr>
          {#if keyType === 'hash'}
            <th class="col-key">Field</th>
            <th>Value</th>
          {:else if keyType === 'list'}
            <th class="col-idx">#</th>
            <th>Value</th>
          {:else if keyType === 'set'}
            <th>Member</th>
          {:else}
            <th class="col-idx">#</th>
            <th class="col-score">Score</th>
            <th>Member</th>
          {/if}
          <th class="col-acts">Actions</th>
        </tr>
      </thead>
      <tbody>
        {#if keyType === 'hash'}
          {#each hashFields as row (row.field)}
            {const rowId = $derived(`h:${row.field}`)}
            <tr>
              <td class="mono col-key cell-trunc" title={row.field}>{row.field}</td>
              <td class="mono cell-val">
                {#if editingId === rowId}
                  <input
                    class="ui-input mono edit-in"
                    aria-label={`Edit value for ${row.field}`}
                    bind:value={draftVal}
                    onkeydown={(e) => {
                      if (e.key === 'Enter') commitEdit((v) => onUpdateHash(row.field, v));
                      if (e.key === 'Escape') cancelEdit();
                    }}
                  />
                {:else}
                  <span class="val-text" title={row.value}>{row.value}</span>
                {/if}
              </td>
              <td class="col-acts">
                <div class="act-group">
                  {#if editingId === rowId}
                    {@render editActions(() => commitEdit((v) => onUpdateHash(row.field, v)))}
                  {:else}
                    {@render viewActions(
                      row.value,
                      `Copied "${row.field}"`,
                      'Delete field (HDEL)',
                      () => onDeleteHash(row.field),
                      () => startEdit(rowId, row.value),
                    )}
                  {/if}
                </div>
              </td>
            </tr>
          {/each}
        {:else if keyType === 'list'}
          {#each listItems as row (row.index)}
            {const rowId = $derived(`l:${row.index}`)}
            <tr>
              <td class="mono muted col-idx">{row.index}</td>
              <td class="mono cell-val">
                {#if editingId === rowId}
                  <input
                    class="ui-input mono edit-in"
                    aria-label={`Edit item ${row.index}`}
                    bind:value={draftVal}
                    onkeydown={(e) => {
                      if (e.key === 'Enter') commitEdit((v) => onUpdateList(row.index, v));
                      if (e.key === 'Escape') cancelEdit();
                    }}
                  />
                {:else}
                  <span class="val-text" title={row.value}>{row.value}</span>
                {/if}
              </td>
              <td class="col-acts">
                <div class="act-group">
                  {#if editingId === rowId}
                    {@render editActions(() => commitEdit((v) => onUpdateList(row.index, v)))}
                  {:else}
                    {@render viewActions(
                      row.value,
                      `Copied item #${row.index}`,
                      'Remove one occurrence (LREM)',
                      () => onDeleteList(row.value),
                      () => startEdit(rowId, row.value),
                    )}
                  {/if}
                </div>
              </td>
            </tr>
          {/each}
        {:else if keyType === 'set'}
          {#each setMembers as member (member)}
            <tr>
              <td class="mono cell-val"><span class="val-text" title={member}>{member}</span></td>
              <td class="col-acts">
                <div class="act-group">
                  {@render viewActions(member, 'Member copied', 'Remove member (SREM)', () => onDeleteSet(member))}
                </div>
              </td>
            </tr>
          {/each}
        {:else}
          {#each zsetMembers as row (row.member)}
            {const rowId = $derived(`z:${row.member}`)}
            <tr>
              <td class="mono muted col-idx">{row.rank}</td>
              <td class="mono col-score">
                {#if editingId === rowId}
                  <input
                    class="ui-input mono score-in"
                    type="number"
                    step="any"
                    aria-label={`Edit score for ${row.member}`}
                    bind:value={draftVal}
                    onkeydown={(e) => {
                      if (e.key === 'Enter' && Number.isFinite(Number(draftVal))) {
                        commitEdit((v) => onUpdateZSet(row.member, Number(v)));
                      }
                      if (e.key === 'Escape') cancelEdit();
                    }}
                  />
                {:else}
                  {row.score}
                {/if}
              </td>
              <td class="mono cell-val"><span class="val-text" title={row.member}>{row.member}</span></td>
              <td class="col-acts">
                <div class="act-group">
                  {#if editingId === rowId}
                    {@render editActions(
                      () => commitEdit((v) => onUpdateZSet(row.member, Number(v))),
                      !Number.isFinite(Number(draftVal)),
                    )}
                  {:else}
                    {@render viewActions(
                      row.member,
                      'Member copied',
                      'Remove member (ZREM)',
                      () => onDeleteZSet(row.member),
                      () => startEdit(rowId, String(row.score)),
                    )}
                  {/if}
                </div>
              </td>
            </tr>
          {/each}
        {/if}
      </tbody>
    </table>
  {/if}
</div>

<style>
  .col-grid-scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
    background: var(--bg-deep);
  }
  .col-skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 12px;
  }
  .col-skel {
    height: 28px;
    width: 100%;
  }
  .col-table {
    width: 100%;
    border-collapse: collapse;
    table-layout: fixed;
    font-size: 0.8571rem;
  }
  .col-table th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    text-align: left;
    padding: 6px 10px;
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    background: var(--bg);
    border-bottom: 1px solid var(--border);
  }
  .col-table td {
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }
  .col-table tbody tr:hover {
    background: var(--row-hover);
  }
  .col-idx {
    width: 56px;
  }
  .col-key {
    width: 30%;
  }
  .col-score {
    width: 108px;
  }
  .col-acts {
    width: 96px;
    text-align: right;
  }
  .cell-trunc {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .cell-val {
    min-width: 0;
  }
  .val-text {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .edit-in,
  .score-in {
    width: 100%;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 7px;
  }
  .act-group {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    gap: 2px;
  }
</style>
