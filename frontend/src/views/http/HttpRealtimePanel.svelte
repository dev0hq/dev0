<script lang="ts">
  import { onDestroy } from 'svelte';
  import { Stream, type WailsSocket } from '@wailsio/runtime';
  import { UiButton, UiCodeEditor, UiEmptyState, UiStatusDot } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import { httpApi } from '../../modules/http/api';
  import type { GraphQLTypeSummary, HTTPResponseSpec, StreamFrame } from '../../lib/types';

  interface Props {
    mode: 'graphql' | 'ws' | 'sse';
    onLog: (source: string, level: string, message: string) => void;
  }

  const FRAME_CTRL = 0x01;
  const MAX_FRAMES = 400;

  let { mode, onLog }: Props = $props();

  // GraphQL state
  let gqlUrl = $state('http://127.0.0.1:8080/graphql');
  let gqlQuery = $state('query Health {\n  __typename\n}');
  let gqlVars = $state('{}');
  let gqlResp = $state.raw<HTTPResponseSpec | null>(null);
  let gqlTypes = $state.raw<GraphQLTypeSummary[]>([]);
  let gqlBusy = $state(false);
  let gqlErr = $state('');

  // WS / SSE state
  let streamUrl = $state('ws://127.0.0.1:8080/ws');
  let streamSendText = $state('{"type":"ping"}');
  let connState = $state<'idle' | 'connecting' | 'live' | 'error'>('idle');
  let frames = $state.raw<StreamFrame[]>([]);
  let streamErr = $state('');
  type StreamSocket = WailsSocket | WebSocket;
  let lastMode = '';
  let socket: StreamSocket | null = null;
  let gqlSeq = 0;
  const encoder = new TextEncoder();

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
    socket = ws;
    ws.onopen = () => {
      if (socket !== ws) return;
      sendCtrl(ws, { type: 'open', url: streamUrl.trim() });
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
        if (frame.kind === 'closed') {
          connState = 'idle';
        }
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

  async function runGraphQL() {
    const seq = ++gqlSeq;
    gqlBusy = true;
    gqlErr = '';
    try {
      const next = await httpApi.sendGraphQL({
        url: gqlUrl.trim(),
        query: gqlQuery,
        variables: gqlVars.trim(),
      });
      if (seq !== gqlSeq) return;
      gqlResp = next;
      onLog('http', 'ok', `GraphQL ${next.status} (${next.durationMs} ms)`);
    } catch (err) {
      if (seq === gqlSeq) gqlErr = String(err);
    } finally {
      if (seq === gqlSeq) gqlBusy = false;
    }
  }

  async function introspect() {
    const seq = ++gqlSeq;
    gqlBusy = true;
    gqlErr = '';
    try {
      const next = await httpApi.introspectGraphQL(gqlUrl.trim(), {});
      if (seq !== gqlSeq) return;
      gqlTypes = next;
      onLog('http', 'ok', `Introspected ${next.length} GraphQL type(s)`);
    } catch (err) {
      if (seq === gqlSeq) gqlErr = String(err);
    } finally {
      if (seq === gqlSeq) gqlBusy = false;
    }
  }

  onDestroy(disconnect);
</script>

<div class="rt-root">
  {#if mode === 'graphql'}
    <div class="rt-bar">
      <input
        class="ui-input mono rt-url"
        type="text"
        aria-label="GraphQL endpoint URL"
        placeholder="http://127.0.0.1:8080/graphql"
        bind:value={gqlUrl}
      />
      <UiButton size="sm" disabled={gqlBusy || !gqlUrl.trim()} onclick={introspect}>Introspect</UiButton>
      <UiButton
        variant="primary"
        size="sm"
        disabled={gqlBusy || !gqlUrl.trim() || !gqlQuery.trim()}
        onclick={runGraphQL}
      >
        {gqlBusy ? 'Sending…' : 'Send'}
      </UiButton>
    </div>
    {#if gqlErr}
      <div class="inline-banner err" role="alert">{gqlErr}</div>
    {/if}
    <div class="gql-grid">
      <div class="gql-col">
        <div class="pane-cap mono muted">Query</div>
        <UiCodeEditor
          ariaLabel="GraphQL query"
          lang="text"
          minHeight="180px"
          bind:value={gqlQuery}
          onRun={runGraphQL}
        />
        <div class="pane-cap mono muted">Variables (JSON)</div>
        <UiCodeEditor ariaLabel="GraphQL variables" lang="json" minHeight="100px" bind:value={gqlVars} />
      </div>
      <div class="gql-col">
        <div class="pane-cap mono muted">
          {gqlResp ? `Response · HTTP ${gqlResp.status} · ${gqlResp.durationMs} ms` : 'Response'}
        </div>
        {#if gqlResp}
          <UiCodeEditor
            ariaLabel="GraphQL response"
            lang="json"
            readOnly={true}
            minHeight="220px"
            value={gqlResp.body}
          />
        {:else}
          <UiEmptyState
            icon="code"
            title="No response yet"
            description="Run a GraphQL query or introspect schema."
            centered
          />
        {/if}
        {#if gqlTypes.length > 0}
          <div class="schema-box">
            <div class="pane-cap mono muted">Schema ({gqlTypes.length} types)</div>
            <div class="schema-list">
              {#each gqlTypes.slice(0, 30) as t (`${t.kind}:${t.name}`)}
                <div class="schema-item mono">
                  <strong>{t.name}</strong>
                  <span class="muted">{t.kind}{t.fields?.length ? ` · ${t.fields.slice(0, 6).join(', ')}` : ''}</span>
                </div>
              {/each}
            </div>
          </div>
        {/if}
      </div>
    </div>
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
      {#if connState === 'live' || connState === 'connecting'}
        <UiButton size="sm" onclick={disconnect}>Disconnect</UiButton>
      {:else}
        <UiButton variant="primary" size="sm" onclick={connect}>Connect</UiButton>
      {/if}
      <UiButton size="sm" variant="ghost" disabled={frames.length === 0} onclick={() => (frames = [])}>Clear</UiButton>
    </div>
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
    background: var(--bg-ctx);
  }
  .rt-url {
    flex: 1;
    min-width: 0;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .gql-grid {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    overflow: hidden;
  }
  .gql-col {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow-y: auto;
    border-right: 1px solid var(--border);
  }
  .gql-col:last-child {
    border-right: none;
  }
  .pane-cap {
    padding: 6px 12px;
    font-size: 0.7857rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .schema-box {
    border-top: 1px solid var(--border);
  }
  .schema-list {
    padding: 6px 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-height: 160px;
    overflow-y: auto;
    font-size: 0.7857rem;
  }
  .schema-item {
    display: flex;
    gap: 8px;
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
