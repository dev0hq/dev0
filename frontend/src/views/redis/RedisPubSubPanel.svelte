<script lang="ts">
  import { onDestroy } from 'svelte';
  import { Stream, type WailsSocket } from '@wailsio/runtime';
  import { UiButton, UiMetaRow, UiStatusDot } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import type { RedisPubSubMessage } from '../../modules/redis/api';
  import type { RedisConnection } from '../../modules/redis/api';
  import RedisPubSubFeed from './RedisPubSubFeed.svelte';
  import RedisPubSubPublishBar from './RedisPubSubPublishBar.svelte';
  import { decodePubSubFrame, encodePubSubCtrl, parseAddrList } from './redisHelpers';

  interface Props {
    conn: RedisConnection | null;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
  }

  const MAX_MESSAGES = 500;
  const MAX_TARGETS = 32;

  let { conn, onLog, onGuardMutation }: Props = $props();

  let channelsInput = $state('');
  let patternsInput = $state('*');
  let connState = $state<'idle' | 'connecting' | 'live' | 'error'>('idle');
  let paused = $state(false);
  let publishOpen = $state(false);
  let messages = $state.raw<RedisPubSubMessage[]>([]);
  let droppedTotal = $state(0);
  let pausedCount = $state(0);
  let errMsg = $state('');
  let selectedMsg = $state<RedisPubSubMessage | null>(null);
  let scrollTop = $state(0);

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
      variant="ghost"
      icon={paused ? 'play' : 'pause'}
      disabled={connState !== 'live'}
      onclick={() => {
        paused = !paused;
        if (!paused) pausedCount = 0;
      }}
    >
      {paused ? `Resume${pausedCount ? ` (${pausedCount})` : ''}` : 'Pause'}
    </UiButton>
    {#if conn && !conn.readOnly}
      <UiButton
        size="sm"
        variant="ghost"
        icon="send"
        ariaPressed={publishOpen}
        onclick={() => (publishOpen = !publishOpen)}
      >
        Publish
      </UiButton>
    {/if}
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
    <UiMetaRow mono items={[`${messages.length} / ${MAX_MESSAGES} buffered`, `max ${MAX_TARGETS} targets`]} />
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

  <RedisPubSubFeed
    hasConn={Boolean(conn)}
    {connState}
    {messages}
    {selectedMsg}
    {scrollTop}
    onSelectMsg={(m) => (selectedMsg = m)}
    onScrollTopChange={(v) => (scrollTop = v)}
  />

  {#if publishOpen && conn && !conn.readOnly}
    <RedisPubSubPublishBar {conn} {onLog} {onGuardMutation} onError={(msg) => (errMsg = msg)} />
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
    background: var(--bg);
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
    min-width: 130px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .drop-warn {
    font-size: 0.7857rem;
    color: var(--accent);
  }
  .err-wrap {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
