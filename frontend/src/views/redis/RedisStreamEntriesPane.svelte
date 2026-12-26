<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow } from '../../components/ui';
  import type { RedisConnection, RedisStreamRangeResult } from '../../modules/redis/api';
  import { copyText } from '../../lib/ui';
  import RedisStreamAddForm from './RedisStreamAddForm.svelte';

  interface Props {
    conn: RedisConnection | null;
    streamKey: string;
    result: RedisStreamRangeResult | null;
    reverseOrder: boolean;
    trimOpen: boolean;
    trimMaxLen: number;
    trimApprox: boolean;
    trimming: boolean;
    addOpen: boolean;
    adding: boolean;
    onTrimSubmit: () => void;
    onTrimCancel: () => void;
    onDeleteEntry: (entryId: string) => void;
    onAddEntry: (rawId: string, rawFieldsText: string) => void;
  }

  let {
    conn,
    streamKey,
    result,
    reverseOrder,
    trimOpen,
    trimMaxLen = $bindable(),
    trimApprox = $bindable(),
    trimming,
    addOpen,
    adding,
    onTrimSubmit,
    onTrimCancel,
    onDeleteEntry,
    onAddEntry,
  }: Props = $props();
</script>

{#if result}
  <div class="meta-strip">
    <UiMetaRow
      mono
      items={[`XLEN ${result.length}`, `${result.entries.length} shown`, reverseOrder ? 'XREVRANGE' : 'XRANGE']}
    />
  </div>
{/if}

{#if trimOpen && conn && !conn.readOnly}
  <form
    class="trim-bar"
    onsubmit={(e) => {
      e.preventDefault();
      onTrimSubmit();
    }}
  >
    <span class="mono muted trim-lbl">XTRIM MAXLEN</span>
    <label class="approx-chk">
      <input type="checkbox" bind:checked={trimApprox} />
      <span class="mono">~</span>
    </label>
    <input
      class="ui-input mono count-in"
      type="number"
      min="0"
      aria-label="Trim max length"
      bind:value={trimMaxLen}
    />
    <UiButton size="sm" type="submit" disabled={!streamKey.trim() || trimming} loading={trimming}>
      Apply trim
    </UiButton>
    <UiButton size="sm" variant="ghost" onclick={onTrimCancel}>Cancel</UiButton>
  </form>
{/if}

<div class="stream-list">
  {#if !conn}
    <UiEmptyState
      centered
      icon="layers"
      title="No connection"
      description="Select a Redis connection to inspect streams."
    />
  {:else if !result}
    <UiEmptyState
      centered
      icon="layers"
      title="Inspect a Redis Stream"
      description="Enter a stream key and click Load to run XREVRANGE or XRANGE."
    />
  {:else if result.entries.length === 0}
    <UiEmptyState
      centered
      icon="layers"
      title="No entries returned"
      description={`Stream "${result.key}" has ${result.length} entries in total.`}
    />
  {:else}
    {#each result.entries as entry (entry.id)}
      <div class="entry-row">
        <div class="entry-head">
          <span class="mono entry-id">{entry.id}</span>
          <div class="entry-actions">
            <UiButton
              variant="icon"
              size="sm"
              icon="copy"
              title="Copy entry JSON"
              ariaLabel={`Copy stream entry ${entry.id}`}
              onclick={() => void copyText(JSON.stringify(entry, null, 2))}
            />
            {#if !conn.readOnly}
              <UiButton
                variant="icon"
                size="sm"
                icon="trash"
                title="Delete entry (XDEL)"
                ariaLabel={`Delete stream entry ${entry.id}`}
                onclick={() => onDeleteEntry(entry.id)}
              />
            {/if}
          </div>
        </div>
        <pre class="entry-json">{JSON.stringify(entry.values, null, 2)}</pre>
      </div>
    {/each}
  {/if}
</div>

{#if addOpen && conn && !conn.readOnly}
  <RedisStreamAddForm {streamKey} {adding} onSubmit={onAddEntry} />
{/if}

<style>
  .trim-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .meta-strip {
    padding: 4px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .count-in {
    width: 66px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .trim-lbl,
  .approx-chk {
    font-size: 0.7857rem;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .stream-list {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 6px 12px;
    display: flex;
    flex-direction: column;
  }
  .entry-row {
    border-bottom: 1px solid var(--border);
    padding: 8px 2px;
  }
  .entry-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 4px;
  }
  .entry-id {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--accent);
  }
  .entry-actions {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .entry-json {
    margin: 0;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.45;
    color: var(--term-text);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
