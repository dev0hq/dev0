<script lang="ts">
  import { onDestroy } from 'svelte';
  import { Stream, type WailsSocket } from '@wailsio/runtime';
  import { UiButton, UiEmptyState, UiStatusDot } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import type { RedisPubSubMessage } from '../../modules/redis/api';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    conn: DBConnection | null;
    onLog: (source: string, level: string, message: string) => void;
  }

  const FRAME_DATA = 0x00;
  const FRAME_CTRL = 0x01;
  const MAX_MESSAGES = 500;
  const MAX_TARGETS = 32;

  let { conn, onLog }: Props = $props();

  let channelsInput = $state('');
  let patternsInput = $state('*');
  let connState = $state<'idle' | 'connecting' | 'live' | 'error'>('idle');
  let paused = $state(false);
  let messages = $state.raw<RedisPubSubMessage[]>([]);
  let droppedTotal = $state(0);
  let pausedCount = $state(0);
  let errMsg = $state('');

  type StreamSocket = WailsSocket | WebSocket;
  let socket: StreamSocket | null = null;
  let lastConnId = '';
  const textEncoder = new TextEncoder();
  const textDecoder = new TextDecoder();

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

  $effect(() => {
    const cid = conn?.id ?? '';
    if (cid !== lastConnId) {
      lastConnId = cid;
      stopStream();
      messages = [];
      droppedTotal = 0;
      pausedCount = 0;
      errMsg = '';
      connState = 'idle';
    }
  });

  function splitTargets(raw: string): string[] {
    return raw
      .split(/[\s,]+/)
      .map((s) => s.trim())
      .filter(Boolean);
  }

  function sendCtrl(ws: StreamSocket, payload: Record<string, unknown>) {
    const body = textEncoder.encode(JSON.stringify(payload));
    const frame = new Uint8Array(1 + body.byteLength);
    frame[0] = FRAME_CTRL;
    frame.set(body, 1);
    ws.send(frame.buffer);
  }

  function stopStream() {
    if (socket) {
      const ws = socket;
      socket = null;
      try {
        if (ws.readyState === ws.OPEN) {
          sendCtrl(ws, { type: 'close' });
        }
        ws.close();
      } catch {
        // Ignore teardown errors.
      }
    }
    if (connState !== 'error') {
      connState = 'idle';
    }
  }

  function startStream() {
    if (!conn) return;
    stopStream();
    connState = 'idle';
    errMsg = '';
    const channels = splitTargets(channelsInput);
    const patterns = splitTargets(patternsInput);
    const total = new Set(channels).size + new Set(patterns).size;
    if (total === 0) {
      errMsg = 'Enter at least one channel or pattern.';
      return;
    }
    if (total > MAX_TARGETS) {
      errMsg = `Too many channels/patterns (${total}; max ${MAX_TARGETS}).`;
      return;
    }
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
      if (socket !== ws) {
        ws.close();
        return;
      }
      sendCtrl(ws, { type: 'open', connId, channels, patterns });
    };

    ws.onmessage = (ev) => {
      if (socket !== ws || !(ev.data instanceof ArrayBuffer)) return;
      const bytes = new Uint8Array(ev.data);
      if (bytes.byteLength < 2) return;
      if (bytes[0] === FRAME_CTRL) {
        let ctrl: { type?: string; count?: number; message?: string };
        try {
          ctrl = JSON.parse(textDecoder.decode(bytes.subarray(1)));
        } catch {
          return;
        }
        if (ctrl.type === 'ready') {
          connState = 'live';
          onLog('redis', 'ok', `Pub/Sub subscribed (${channels.length} ch, ${patterns.length} pat)`);
        } else if (ctrl.type === 'dropped') {
          droppedTotal += ctrl.count ?? 0;
        } else if (ctrl.type === 'error') {
          errMsg = ctrl.message || 'Pub/Sub stream error';
          connState = 'error';
          stopStream();
        } else if (ctrl.type === 'closed') {
          stopStream();
        }
        return;
      }
      if (bytes[0] === FRAME_DATA) {
        let batch: RedisPubSubMessage[];
        try {
          batch = JSON.parse(textDecoder.decode(bytes.subarray(1)));
        } catch {
          return;
        }
        if (!Array.isArray(batch) || batch.length === 0) return;
        if (paused) {
          pausedCount += batch.length;
          return;
        }
        const merged = [...messages, ...batch];
        messages = merged.length > MAX_MESSAGES ? merged.slice(merged.length - MAX_MESSAGES) : merged;
      }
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
      if (connState === 'live' || connState === 'connecting') {
        connState = 'idle';
      }
    };
  }

  onDestroy(() => {
    stopStream();
  });
</script>

<div class="pubsub-pane">
  <form
    class="pubsub-bar"
    onsubmit={(e) => {
      e.preventDefault();
      if (connState === 'live' || connState === 'connecting') {
        stopStream();
      } else {
        startStream();
      }
    }}
  >
    <UiStatusDot tone={statusTone} label={connState} title={`Pub/Sub: ${connState}`} />
    <input
      class="ui-input mono target-in"
      aria-label="Pub/Sub channels"
      placeholder="Channels (comma-sep)"
      bind:value={channelsInput}
      disabled={connState === 'live' || connState === 'connecting'}
    />
    <input
      class="ui-input mono target-in"
      aria-label="Pub/Sub patterns"
      placeholder="Patterns (e.g. events.*)"
      bind:value={patternsInput}
      disabled={connState === 'live' || connState === 'connecting'}
    />
    <UiButton
      variant={connState === 'live' || connState === 'connecting' ? 'danger' : 'primary'}
      size="sm"
      type="submit"
      icon={connState === 'live' || connState === 'connecting' ? 'stop' : 'play'}
      disabled={!conn}
    >
      {connState === 'live' || connState === 'connecting' ? 'Stop' : 'Subscribe'}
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
        droppedTotal = 0;
        pausedCount = 0;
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

  <div class="msg-list">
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
      {#each messages as msg, i (`${msg.timestamp}-${i}`)}
        <div class="msg-row">
          <div class="msg-head">
            <span class="mono msg-kind">{msg.kind === 'pmessage' ? 'PM' : 'CH'}</span>
            <span class="mono msg-ch">{msg.channel}</span>
            {#if msg.pattern}
              <span class="mono muted msg-pat">({msg.pattern})</span>
            {/if}
            <span class="mono muted msg-ts">{msg.timestamp.slice(11, 23)}</span>
          </div>
          <pre class="msg-payload">{msg.payload}</pre>
        </div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .pubsub-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    background: var(--bg-deep);
  }
  .pubsub-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .target-in {
    flex: 1;
    min-width: 140px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .pubsub-meta {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 4px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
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
    gap: 6px;
  }
  .msg-row {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 6px 10px;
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
    margin: 0;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.4;
    color: var(--term-text);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
