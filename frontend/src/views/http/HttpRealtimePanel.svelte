<script lang="ts">
  import { onDestroy } from 'svelte';
  import { Stream, type WailsSocket } from '@wailsio/runtime';
  import { UiButton, UiEmptyState, UiStatusDot } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import type { StreamFrame } from '../../lib/types';
  import HttpGraphqlPane from './HttpGraphqlPane.svelte';
  import HttpRealtimeHeadersDrawer from './HttpRealtimeHeadersDrawer.svelte';
  import HttpRealtimeTemplatesBar from './HttpRealtimeTemplatesBar.svelte';
  import { buildAuthHeaders, kvRowsToRecord, type HttpAuthType, type KvRow } from './httpHelpers';

  interface Props {
    mode: 'graphql' | 'ws' | 'sse';
    onLog: (source: string, level: string, message: string) => void;
  }

  const FRAME_CTRL = 0x01;
  const MAX_FRAMES = 400;

  let { mode, onLog }: Props = $props();

  let drawerOpen = $state(false);
  let authType = $state<HttpAuthType>('none');
  let authUser = $state('');
  let authToken = $state('');
  let authHeader = $state('X-Api-Key');
  let headerRows = $state.raw<KvRow[]>([]);

  let streamUrl = $state('ws://127.0.0.1:8080/ws');
  let streamSendText = $state('{"type":"ping"}');
  let connState = $state<'idle' | 'connecting' | 'live' | 'error'>('idle');
  let frames = $state.raw<StreamFrame[]>([]);
  let streamErr = $state('');
  type StreamSocket = WailsSocket | WebSocket;
  let lastMode = '';
  let socket: StreamSocket | null = null;
  const encoder = new TextEncoder();

  const configuredHeaderCount = $derived(
    headerRows.filter((r) => r.enabled && r.key.trim()).length + (authType !== 'none' ? 1 : 0),
  );

  $effect(() => {
    if (mode !== lastMode) {
      lastMode = mode;
      disconnect();
      frames = [];
      streamErr = '';
      connState = 'idle';
      if (mode === 'ws' && !streamUrl.startsWith('ws')) {
        streamUrl = 'ws://127.0.0.1:8080/ws';
      } else if (mode === 'sse' && streamUrl.startsWith('ws')) {
        streamUrl = 'http://127.0.0.1:8080/events';
      }
    }
  });

  function sendCtrl(ws: StreamSocket, payload: Record<string, unknown>) {
    const body = encoder.encode(JSON.stringify(payload));
    const buf = new Uint8Array(1 + body.byteLength);
    buf[0] = FRAME_CTRL;
    buf.set(body, 1);
    ws.send(buf.buffer);
  }

  function appendFrame(frame: StreamFrame) {
    const next = [...frames, frame];
    frames = next.length > MAX_FRAMES ? next.slice(next.length - MAX_FRAMES) : next;
  }

  function disconnect() {
    if (socket) {
      const ws = socket;
      socket = null;
      try {
        if (ws.readyState === ws.OPEN) sendCtrl(ws, { type: 'close' });
        ws.close();
      } catch {
        // Ignore teardown errors
      }
    }
    if (connState !== 'error') connState = 'idle';
  }

  function connect() {
    disconnect();
    connState = 'idle';
    streamErr = '';
    if (!streamUrl.trim()) {
      streamErr = 'Enter a target URL.';
      return;
    }
    if (!isDesktop('HTTPAPI')) {
      streamErr = 'Realtime WS/SSE streaming requires the desktop runtime.';
      connState = 'error';
      return;
    }
    connState = 'connecting';
    const endpoint = mode === 'ws' ? 'http:ws' : 'http:sse';
    const ws = Stream(endpoint);
    const headers = buildAuthHeaders(kvRowsToRecord(headerRows), authType, authUser, authToken, authHeader);
    socket = ws;
    ws.onopen = () => {
      if (socket !== ws) return;
      sendCtrl(ws, { type: 'open', url: streamUrl.trim(), headers });
    };
    ws.onmessage = (ev) => {
      if (socket !== ws) return;
      try {
        const raw = typeof ev.data === 'string' ? ev.data : new TextDecoder().decode(ev.data as ArrayBuffer);
        const frame = JSON.parse(raw) as StreamFrame;
        if (frame.kind === 'open') connState = 'live';
        if (frame.kind === 'error') {
          connState = 'error';
          streamErr = frame.data ?? 'stream error';
        }
        if (frame.kind === 'closed') connState = 'idle';
        appendFrame(frame);
      } catch {
        // Ignore malformed frame
      }
    };
    ws.onerror = () => {
      if (socket !== ws) return;
      socket = null;
      connState = 'error';
      streamErr = 'Stream connection error.';
    };
    ws.onclose = () => {
      if (socket === ws) {
        socket = null;
        if (connState === 'live' || connState === 'connecting') connState = 'idle';
      }
    };
  }

  function sendWSMessage() {
    if (!socket || socket.readyState !== socket.OPEN) return;
    sendCtrl(socket, { type: 'send', data: streamSendText });
  }

  onDestroy(disconnect);
</script>

<div class="rt-root">
  {#if mode === 'graphql'}
    <HttpGraphqlPane
      {drawerOpen}
      {authType}
      {authUser}
      {authToken}
      {authHeader}
      {headerRows}
      {configuredHeaderCount}
      onToggleDrawer={() => (drawerOpen = !drawerOpen)}
      onAuthTypeChange={(v) => (authType = v)}
      onAuthUserChange={(v) => (authUser = v)}
      onAuthTokenChange={(v) => (authToken = v)}
      onAuthHeaderChange={(v) => (authHeader = v)}
      onHeaderRowsChange={(rows) => (headerRows = rows)}
      {onLog}
    />
  {:else}
    <div class="rt-bar">
      <UiStatusDot
        tone={connState === 'live' ? 'ok' : connState === 'connecting' ? 'warn' : connState === 'error' ? 'err' : 'off'}
        label={connState}
        mono={true}
      />
      <input
        class="ui-input mono rt-url"
        type="text"
        aria-label={mode === 'ws' ? 'WebSocket URL' : 'SSE URL'}
        placeholder={mode === 'ws' ? 'ws://127.0.0.1:8080/ws' : 'http://127.0.0.1:8080/events'}
        bind:value={streamUrl}
      />
      <UiButton
        size="sm"
        variant="ghost"
        icon="key"
        ariaPressed={drawerOpen}
        onclick={() => (drawerOpen = !drawerOpen)}
      >
        Headers / Auth{configuredHeaderCount > 0 ? ` (${configuredHeaderCount})` : ''}
      </UiButton>
      {#if connState === 'live' || connState === 'connecting'}
        <UiButton size="sm" onclick={disconnect}>Disconnect</UiButton>
      {:else}
        <UiButton variant="primary" size="sm" onclick={connect}>Connect</UiButton>
      {/if}
      <UiButton size="sm" variant="ghost" disabled={frames.length === 0} onclick={() => (frames = [])}>Clear</UiButton>
    </div>
    <HttpRealtimeTemplatesBar
      {mode}
      currentUrl={streamUrl}
      currentPayload={streamSendText}
      onLoadTemplate={(tpl) => {
        streamUrl = tpl.url;
        if (mode === 'ws' && tpl.payload !== undefined) streamSendText = tpl.payload;
      }}
      {onLog}
    />
    {#if drawerOpen}
      <HttpRealtimeHeadersDrawer
        {authType}
        {authUser}
        {authToken}
        {authHeader}
        {headerRows}
        onAuthTypeChange={(v) => (authType = v)}
        onAuthUserChange={(v) => (authUser = v)}
        onAuthTokenChange={(v) => (authToken = v)}
        onAuthHeaderChange={(v) => (authHeader = v)}
        onHeaderRowsChange={(rows) => (headerRows = rows)}
      />
    {/if}
    {#if streamErr}
      <div class="inline-banner err" role="alert">{streamErr}</div>
    {/if}
    {#if mode === 'ws'}
      <div class="rt-send">
        <input
          class="ui-input mono rt-url"
          type="text"
          aria-label="WebSocket message"
          placeholder="Message payload…"
          bind:value={streamSendText}
          onkeydown={(e) => {
            if (e.key === 'Enter' && connState === 'live') sendWSMessage();
          }}
        />
        <UiButton size="sm" disabled={connState !== 'live'} onclick={sendWSMessage}>Send</UiButton>
      </div>
    {/if}
    <div class="rt-timeline">
      {#if frames.length === 0}
        <UiEmptyState
          icon="activity"
          title="No frames yet"
          description={mode === 'ws'
            ? 'Connect to send and inspect WebSocket messages.'
            : 'Connect to listen to Server-Sent Events.'}
          centered
        />
      {:else}
        {#each frames as f, i (i)}
          <div class="rt-frame mono">
            <span class="muted rt-ts">{f.timestamp}</span>
            <span class="rt-kind kind-{f.kind}">{f.event || f.kind}</span>
            <span class="rt-data">{f.data ?? ''}</span>
          </div>
        {/each}
      {/if}
    </div>
  {/if}
</div>

<style>
  .rt-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }
  .rt-bar,
  .rt-send {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .rt-url {
    flex: 1;
    min-width: 0;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .rt-timeline {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 6px 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .rt-frame {
    display: flex;
    align-items: baseline;
    gap: 10px;
    padding: 4px 6px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .rt-ts {
    flex: none;
  }
  .rt-kind {
    flex: none;
    min-width: 64px;
    font-weight: 600;
    color: var(--text-2);
  }
  .kind-sent {
    color: var(--accent);
  }
  .kind-message,
  .kind-event,
  .kind-open {
    color: var(--teal);
  }
  .kind-error {
    color: var(--red);
  }
  .rt-data {
    min-width: 0;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
