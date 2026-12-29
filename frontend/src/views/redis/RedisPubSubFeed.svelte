<script lang="ts">
  import { onMount } from 'svelte';
  import { UiButton, UiEmptyState, UiMetaRow } from '../../components/ui';
  import type { RedisPubSubMessage } from '../../modules/redis/api';
  import { computeVirtualWindow, MAX_VIRTUAL_ROWS } from './redisVirtualWindow';

  interface Props {
    hasConn: boolean;
    connState: 'idle' | 'connecting' | 'live' | 'error';
    messages: RedisPubSubMessage[];
    selectedMsg: RedisPubSubMessage | null;
    scrollTop: number;
    onSelectMsg: (msg: RedisPubSubMessage | null) => void;
    onScrollTopChange: (v: number) => void;
  }

  const MSG_ROW_HEIGHT = 68;
  const OVERSCAN = 8;

  let { hasConn, connState, messages, selectedMsg, scrollTop, onSelectMsg, onScrollTopChange }: Props = $props();

  let listEl: HTMLDivElement | undefined = $state();
  let viewportHeight = $state(420);

  const win = $derived(
    computeVirtualWindow(messages.length, scrollTop, viewportHeight, MSG_ROW_HEIGHT, OVERSCAN, MAX_VIRTUAL_ROWS),
  );
  const visibleMessages = $derived(
    messages.slice(win.start, win.end).map((msg, offset) => ({ msg, idx: win.start + offset })),
  );

  onMount(() => {
    if (!listEl) return;
    viewportHeight = listEl.clientHeight || 420;
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) viewportHeight = entry.contentRect.height || 420;
    });
    ro.observe(listEl);
    return () => ro.disconnect();
  });
</script>

<div
  class="msg-list"
  bind:this={listEl}
  onscroll={(e) => onScrollTopChange((e.currentTarget as HTMLDivElement).scrollTop)}
>
  {#if !hasConn}
    <UiEmptyState centered icon="zap" title="No connection" description="Select a Redis connection to subscribe." />
  {:else if messages.length === 0}
    <UiEmptyState
      centered
      icon="zap"
      title={connState === 'live' ? 'Listening for messages…' : 'Not subscribed'}
      description="Enter channels or glob patterns (max 32 total) and click Subscribe."
    />
  {:else}
    {#if win.padTop > 0}
      <div class="v-spacer" style:height={`${win.padTop}px`} aria-hidden="true"></div>
    {/if}
    {#each visibleMessages as { msg, idx } (`${msg.timestamp}-${idx}`)}
      <div class="msg-slot">
        <button
          type="button"
          class={['msg-row', { 'sel-msg': Boolean(selectedMsg === msg) }]}
          onclick={() => onSelectMsg(selectedMsg === msg ? null : msg)}
        >
          <div class="msg-head">
            <span class="mono msg-kind">{msg.kind === 'pmessage' ? 'PM' : 'CH'}</span>
            <span class="mono msg-ch">{msg.channel}</span>
            {#if msg.pattern}
              <span class="mono muted msg-pat">({msg.pattern})</span>
            {/if}
            <span class="mono muted msg-ts">{msg.timestamp.slice(11, 23)}</span>
          </div>
          <div class="mono msg-payload" title={msg.payload}>{msg.payload}</div>
        </button>
      </div>
    {/each}
    {#if win.padBottom > 0}
      <div class="v-spacer" style:height={`${win.padBottom}px`} aria-hidden="true"></div>
    {/if}
  {/if}
</div>

{#if selectedMsg}
  <div class="msg-detail">
    <div class="msg-detail-head">
      <UiMetaRow mono items={[selectedMsg.channel, selectedMsg.timestamp]} />
      <UiButton
        variant="icon"
        size="sm"
        icon="close"
        ariaLabel="Close message detail"
        onclick={() => onSelectMsg(null)}
      />
    </div>
    <pre class="msg-detail-body">{selectedMsg.payload}</pre>
  </div>
{/if}

<style>
  .msg-list {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 8px 12px;
    display: flex;
    flex-direction: column;
  }
  .v-spacer {
    flex: none;
    width: 100%;
    pointer-events: none;
  }
  .msg-slot {
    height: 68px;
    padding-bottom: 6px;
    flex: none;
  }
  .msg-row {
    width: 100%;
    height: 100%;
    text-align: left;
    display: flex;
    flex-direction: column;
    justify-content: center;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 6px 10px;
  }
  .msg-row:hover {
    background: var(--surface-hover);
  }
  .msg-row.sel-msg {
    border-color: var(--accent);
  }
  .msg-head {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-bottom: 4px;
    min-width: 0;
  }
  .msg-kind {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--teal);
    flex: none;
  }
  .msg-ch {
    font-size: 0.8571rem;
    color: var(--text);
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .msg-pat,
  .msg-ts {
    font-size: 0.7857rem;
    flex: none;
  }
  .msg-ts {
    margin-left: auto;
  }
  .msg-payload {
    font-size: 0.8571rem;
    line-height: 1.4;
    color: var(--term-text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .msg-detail {
    flex: none;
    max-height: 160px;
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border);
    background: var(--bg);
  }
  .msg-detail-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 12px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .msg-detail-body {
    margin: 0;
    padding: 8px 12px;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.45;
    color: var(--term-text);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
