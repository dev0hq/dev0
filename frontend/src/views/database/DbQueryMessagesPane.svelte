<script lang="ts">
  import { UiEmptyState, UiStatusDot } from '../../components/ui';
  import type { QueryMessageItem } from './dbQueryStore.svelte';

  interface Props {
    messages: QueryMessageItem[];
  }

  let { messages }: Props = $props();
</script>

{#if messages.length === 0}
  <UiEmptyState
    centered
    icon="logs"
    title="No messages yet"
    description="Run a query to record row counts, timings, warnings, and errors."
  />
{:else}
  <div class="wb-scroll" role="log" aria-label="Query execution messages">
    {#each messages as msg (msg.id)}
      <div class="msg-row">
        <span class="qw-sub mono muted">{msg.ts}</span>
        <UiStatusDot tone={msg.kind === 'info' ? 'idle' : msg.kind} />
        <div class="msg-main min-w-0 flex-1">
          <span
            class={['msg-text', { 'msg-err': Boolean(msg.kind === 'err'), 'msg-warn': Boolean(msg.kind === 'warn') }]}
          >
            {msg.text}
          </span>
          {#if msg.sql}<span class="msg-sql qw-sub mono muted">{msg.sql}</span>{/if}
        </div>
        <div class="msg-meta qw-sub mono muted">
          {#if msg.rowCount !== undefined}<span>{msg.rowCount} rows</span>{/if}
          {#if msg.durationMs !== undefined}<span>{msg.durationMs} ms</span>{/if}
        </div>
      </div>
    {/each}
  </div>
{/if}

<style>
  .msg-row {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 7px 12px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .msg-row:hover {
    background: var(--row-hover);
  }
  .msg-main {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .msg-text {
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .msg-err {
    color: var(--red);
  }
  .msg-warn {
    color: var(--accent);
  }
  .msg-sql {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .msg-meta {
    display: inline-flex;
    gap: 8px;
    flex: none;
    white-space: nowrap;
  }
  .qw-sub {
    font-size: 0.7857rem;
  }
</style>
