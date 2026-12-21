<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Stream, type WailsSocket } from '@wailsio/runtime';
  import { UiButton, UiEmptyState, UiStatusDot } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import type { RedisPubSubMessage } from '../../modules/redis/api';
  import type { DBConnection } from '../../lib/types';
  import { decodePubSubFrame, encodePubSubCtrl, parseAddrList } from './redisHelpers';
  import { computeVirtualWindow, MAX_VIRTUAL_ROWS } from './redisVirtualWindow';

  interface Props {
    conn: DBConnection | null;
    onLog: (source: string, level: string, message: string) => void;
  }

  const MAX_MESSAGES = 500;
  const MAX_TARGETS = 32;
  const MSG_ROW_HEIGHT = 68;
  const OVERSCAN = 8;

  let { conn, onLog }: Props = $props();

  let channelsInput = $state('');
  let patternsInput = $state('*');
  let connState = $state<'idle' | 'connecting' | 'live' | 'error'>('idle');
  let paused = $state(false);
  let messages = $state.raw<RedisPubSubMessage[]>([]);
  let droppedTotal = $state(0);
  let pausedCount = $state(0);
  let errMsg = $state('');
  let selectedMsg = $state<RedisPubSubMessage | null>(null);

  let listEl: HTMLDivElement | undefined = $state();
  let scrollTop = $state(0);
  let viewportHeight = $state(420);

  type StreamSocket = WailsSocket | WebSocket;
  let socket: StreamSocket | null = null;
  let lastConnId = '';

  const isActive = $derived(connState === 'live' || connState === 'connecting');
  const statusTone = $derived<'ok' | 'warn' | 'err' | 'off'>(
    connState === 'live'
      ? paused
        ? 'warn'
        : 'ok'
      : connState === 'connecting'
        ? 'warn'
        : connState === 'error'
          ? 'err'
          : 'off',
  );
  const win = $derived(
    computeVirtualWindow(messages.length, scrollTop, viewportHeight, MSG_ROW_HEIGHT, OVERSCAN, MAX_VIRTUAL_ROWS),
  );
  const visibleMessages = $derived(
    messages.slice(win.start, win.end).map((msg, offset) => ({ msg, idx: win.start + offset })),
  );

  $effect(() => {
    const cid = conn?.id ?? '';
    if (cid !== lastConnId) {
      lastConnId = cid;
      stopStream();
      messages = [];
      selectedMsg = null;
      droppedTotal = pausedCount = scrollTop = 0;
      errMsg = '';
      connState = 'idle';
    }
  });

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

  function stopStream() {
    if (socket) {
      const ws = socket;
      socket = null;
      try {
        if (ws.readyState === ws.OPEN) ws.send(encodePubSubCtrl({ type: 'close' }));
        ws.close();
      } catch {
        // Ignore teardown errors.
      }
    }
    if (connState !== 'error') connState = 'idle';
  }

  function startStream() {
    if (!conn) return;
    stopStream();
    connState = 'idle';
    errMsg = '';
    const channels = parseAddrList(channelsInput);
    const patterns = parseAddrList(patternsInput);
    const total = new Set(channels).size + new Set(patterns).size;
    if (total === 0) return void (errMsg = 'Enter at least one channel or pattern.');
    if (total > MAX_TARGETS) return void (errMsg = `Too many channels/patterns (${total}; max ${MAX_TARGETS}).`);
    if (!isDesktop('RedisAPI')) {
      errMsg = 'Live Pub/Sub streaming requires the desktop runtime.';
      connState = 'error';
      return;
    }

    const connId = conn.id;
    connState = 'connecting';
    paused = false;
    pausedCount = 0;

    const ws = Stream('redis:pubsub');
    ws.binaryType = 'arraybuffer';
    socket = ws;

    ws.onopen = () => {
      if (socket !== ws) return void ws.close();
      ws.send(encodePubSubCtrl({ type: 'open', connId, channels, patterns }));
    };

    ws.onmessage = (ev) => {
      if (socket !== ws) return;
      const decoded = decodePubSubFrame(ev.data);
      if (!decoded) return;
      if (decoded.kind === 'ctrl') {
        const { type, count, message } = decoded.ctrl;
        if (type === 'ready') {
          connState = 'live';
          onLog('redis', 'ok', `Pub/Sub subscribed (${channels.length} ch, ${patterns.length} pat)`);
        } else if (type === 'dropped') {
          droppedTotal += count ?? 0;
        } else if (type === 'error') {
          errMsg = message || 'Pub/Sub stream error';
          connState = 'error';
          stopStream();
        } else if (type === 'closed') {
          stopStream();
        }
        return;
      }
      const batch = decoded.batch as RedisPubSubMessage[];
      if (batch.length === 0) return;
      if (paused) return void (pausedCount += batch.length);
      const merged = [...messages, ...batch];
      messages = merged.length > MAX_MESSAGES ? merged.slice(merged.length - MAX_MESSAGES) : merged;
    };

    ws.onerror = () => {
      if (socket !== ws) return;
      errMsg = 'Pub/Sub WebSocket connection error.';
      connState = 'error';
      socket = null;
    };

    ws.onclose = () => {
      if (socket !== ws) return;
      socket = null;
      if (connState === 'live' || connState === 'connecting') connState = 'idle';
    };
  }

  onDestroy(() => stopStream());
</script>

<div class="pubsub-pane">
  <form
    class="pubsub-bar"
    onsubmit={(e) => {
      e.preventDefault();
      if (isActive) stopStream();
      else startStream();
    }}
  >
    <UiStatusDot tone={statusTone} label={connState} title={`Pub/Sub: ${connState}`} />
    <input
      class="ui-input mono target-in"
      aria-label="Pub/Sub channels"
      placeholder="Channels (comma-sep)"
      bind:value={channelsInput}
      disabled={isActive}
    />
    <input
      class="ui-input mono target-in"
      aria-label="Pub/Sub patterns"
      placeholder="Patterns (e.g. events.*)"
      bind:value={patternsInput}
      disabled={isActive}
    />
    <UiButton
      variant={isActive ? 'danger' : 'primary'}
      size="sm"
      type="submit"
      icon={isActive ? 'stop' : 'play'}
      disabled={!conn}
    >
      {isActive ? 'Stop' : 'Subscribe'}
    </UiButton>
    <UiButton
      size="sm"
      icon={paused ? 'play' : 'pause'}
      disabled={connState !== 'live'}
      onclick={() => {
        paused = !paused;
        if (!paused) pausedCount = 0;
      }}
    >
      {paused ? `Resume${pausedCount ? ` (${pausedCount})` : ''}` : 'Pause'}
    </UiButton>
    <UiButton
      variant="icon"
      size="sm"
      icon="eraser"
      title="Clear messages"
      ariaLabel="Clear Pub/Sub messages"
      disabled={messages.length === 0}
      onclick={() => {
        messages = [];
        selectedMsg = null;
        droppedTotal = pausedCount = scrollTop = 0;
      }}
    />
  </form>

  <div class="pubsub-meta">
    <span class="mono muted meta-text">
      {messages.length} / {MAX_MESSAGES} buffered · max {MAX_TARGETS} channels/patterns
    </span>
    {#if droppedTotal > 0}
      <span class="mono drop-warn">{droppedTotal} dropped (backpressure)</span>
    {/if}
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-wrap">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss Pub/Sub error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <div
    class="msg-list"
    bind:this={listEl}
    onscroll={(e) => {
      scrollTop = (e.currentTarget as HTMLDivElement).scrollTop;
    }}
  >
    {#if !conn}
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
            class="msg-row"
            class:sel-msg={selectedMsg === msg}
            onclick={() => (selectedMsg = selectedMsg === msg ? null : msg)}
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
        <span class="mono muted">{selectedMsg.channel} · {selectedMsg.timestamp}</span>
        <UiButton
          variant="icon"
          size="sm"
          icon="close"
          ariaLabel="Close message detail"
          onclick={() => (selectedMsg = null)}
        />
      </div>
      <pre class="msg-detail-body">{selectedMsg.payload}</pre>
    </div>
  {/if}
</div>

<style>
  .pubsub-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    background: var(--bg-deep);
  }
  .pubsub-bar,
  .pubsub-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .pubsub-bar {
    flex-wrap: wrap;
    padding: 8px 12px;
  }
  .pubsub-meta {
    justify-content: space-between;
    padding: 4px 12px;
  }
  .target-in {
    flex: 1;
    min-width: 140px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .meta-text,
  .drop-warn {
    font-size: 0.7857rem;
  }
  .drop-warn {
    color: var(--accent);
  }
  .err-wrap {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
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
    max-height: 180px;
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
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
