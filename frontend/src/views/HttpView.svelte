<script lang="ts">
  import { onMount } from 'svelte';
  import { backend } from '../lib/backend';
  import { copyText } from '../lib/ui';
  import type { HTTPResponseSpec, Site, WebhookEvent } from '../lib/types';

  interface Props {
    sites: Site[];
    onLog: (source: string, level: string, message: string) => void;
  }

  const BODY_PREVIEW_LIMIT = 64 * 1024;

  let { sites, onLog }: Props = $props();
  let method = $state('GET');
  let url = $state('http://127.0.0.1:8025/api/v1/messages');
  let headersText = $state('Accept: application/json');
  let reqBody = $state('');
  let resp = $state<HTTPResponseSpec | null>(null);
  let respShowFull = $state(false);
  let sending = $state(false);
  let errMsg = $state('');

  let whPort = $state(4040);
  let whRunning = $state(false);
  let whBusy = $state(false);
  let whEvents = $state<WebhookEvent[]>([]);
  let whSelected = $state<WebhookEvent | null>(null);
  let whLoadingEvent = $state(false);
  let whShowFullBody = $state(false);
  let replayURL = $state('');
  let whRefreshSeq = 0;
  let whSelectSeq = 0;

  const respTruncated = $derived(Boolean(resp && resp.body.length > BODY_PREVIEW_LIMIT));
  const respPreview = $derived.by(() => {
    if (!resp) return '';
    if (!resp.body) return '(empty body)';
    if (respShowFull || resp.body.length <= BODY_PREVIEW_LIMIT) return resp.body;
    return `${resp.body.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${resp.body.length} chars)`;
  });
  const whTruncated = $derived(Boolean(whSelected && !whLoadingEvent && whSelected.body.length > BODY_PREVIEW_LIMIT));
  const whPreview = $derived.by(() => {
    if (!whSelected) return '';
    if (whLoadingEvent) return 'Loading payload…';
    if (!whSelected.body) return '(empty body)';
    if (whShowFullBody || whSelected.body.length <= BODY_PREVIEW_LIMIT) return whSelected.body;
    return `${whSelected.body.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${whSelected.body.length} chars)`;
  });

  const BLOCKED_HEADER_KEYS = new Set(['__proto__', 'constructor', 'prototype']);

  function sanitizeLogURL(raw: string): string {
    try {
      const parsed = new URL(raw);
      parsed.username = '';
      parsed.password = '';
      parsed.search = '';
      parsed.hash = '';
      return parsed.toString();
    } catch {
      return raw.replace(/\/\/[^/@\s]+@/, '//').split(/[?#]/)[0];
    }
  }

  function sanitizeURLsInText(text: string): string {
    return text.replace(/https?:\/\/[^\s"'<>]+/gi, (m) => sanitizeLogURL(m));
  }

  function parseHeaders(raw: string): Record<string, string> {
    const out = Object.create(null) as Record<string, string>;
    for (const line of raw.split('\n')) {
      const idx = line.indexOf(':');
      if (idx > 0) {
        const key = line.slice(0, idx).trim();
        if (!key || BLOCKED_HEADER_KEYS.has(key.toLowerCase())) continue;
        out[key] = line.slice(idx + 1).trim();
      }
    }
    return out;
  }

  async function sendReq() {
    if (sending) return;
    sending = true;
    errMsg = '';
    respShowFull = false;
    try {
      resp = await backend.sendHTTPRequest({
        method,
        url,
        headers: parseHeaders(headersText),
        body: reqBody,
      });
      onLog('http', resp.status < 400 ? 'ok' : 'warn', `${method} ${sanitizeLogURL(url)} -> ${resp.status} (${resp.durationMs} ms)`);
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', sanitizeURLsInText(errMsg));
    } finally {
      sending = false;
    }
  }

  async function refreshWH() {
    const seq = ++whRefreshSeq;
    whBusy = true;
    try {
      const snap = await backend.webhookSummaries();
      if (seq !== whRefreshSeq) return;
      whRunning = snap.running;
      if (snap.port) whPort = snap.port;
      whEvents = snap.events;
      if (whSelected && !snap.events.some((ev) => ev.id === whSelected?.id)) {
        whSelectSeq++;
        whSelected = null;
        whLoadingEvent = false;
        whShowFullBody = false;
      }
    } catch (err) {
      if (seq !== whRefreshSeq) return;
      onLog('webhooks', 'err', String(err));
    } finally {
      if (seq === whRefreshSeq) whBusy = false;
    }
  }

  async function selectWebhook(ev: WebhookEvent) {
    const seq = ++whSelectSeq;
    whSelected = ev;
    whShowFullBody = false;
    whLoadingEvent = true;
    try {
      const full = await backend.getWebhookEvent(ev.id);
      if (seq !== whSelectSeq) return;
      whSelected = full;
    } catch (err) {
      if (seq !== whSelectSeq) return;
      onLog('webhooks', 'err', String(err));
    } finally {
      if (seq === whSelectSeq) whLoadingEvent = false;
    }
  }

  async function toggleWH() {
    if (whBusy) return;
    whBusy = true;
    try {
      if (whRunning) {
        await backend.stopWebhookCatcher();
      } else {
        await backend.startWebhookCatcher(Number(whPort));
      }
    } catch (err) {
      onLog('webhooks', 'err', sanitizeURLsInText(String(err)));
    } finally {
      whBusy = false;
    }
    await refreshWH();
  }

  async function clearWH() {
    if (whBusy) return;
    whBusy = true;
    try {
      await backend.clearWebhooks();
      whSelectSeq++;
      whEvents = [];
      whSelected = null;
      whLoadingEvent = false;
      whShowFullBody = false;
      onLog('webhooks', 'ok', 'Cleared captured webhooks');
    } catch (err) {
      onLog('webhooks', 'err', sanitizeURLsInText(String(err)));
    } finally {
      whBusy = false;
    }
  }

  async function replay() {
    if (!whSelected || !replayURL.trim()) return;
    respShowFull = false;
    try {
      resp = await backend.replayWebhook(whSelected.id, replayURL.trim());
      onLog('webhooks', 'ok', `Replayed ${whSelected.id} -> ${resp.status}`);
    } catch (err) {
      onLog('webhooks', 'err', sanitizeURLsInText(String(err)));
    }
  }

  onMount(() => {
    if (sites.length > 0 && !replayURL) {
      replayURL = `${sites[0].tlsEnabled ? 'https' : 'http'}://${sites[0].domain}/api/webhook`;
    }
    refreshWH();
  });
</script>

<div class="page-head">
  <div>
    <h1>HTTP & Webhooks</h1>
    <p class="page-sub">Lightweight local API tester (trusts local .test certs) and loopback webhook catcher/replayer.</p>
  </div>
</div>

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>HTTP Client</span>
      {#if sites.length > 0}
        <select class="site-pick" onchange={(e) => { const v = (e.currentTarget as HTMLSelectElement).value; if (v) url = v; }}>
          <option value="">Fill site URL…</option>
          {#each sites as s (s.domain)}
            <option value={`${s.tlsEnabled ? 'https' : 'http'}://${s.domain}`}>{s.domain}</option>
          {/each}
        </select>
      {/if}
    </div>
    <div class="panel-body stack">
      <div class="req-bar">
        <select bind:value={method}>
          <option>GET</option>
          <option>POST</option>
          <option>PUT</option>
          <option>PATCH</option>
          <option>DELETE</option>
        </select>
        <input type="text" placeholder="https://myapp.test/api/health" bind:value={url} onkeydown={(e) => { if (e.key === 'Enter' && !sending) sendReq(); }} />
        <button class="btn btn-primary" type="button" disabled={sending} onclick={sendReq}>{sending ? 'Sending…' : 'Send'}</button>
      </div>
      <label class="field">
        <span class="mono muted">Headers (Key: Value per line)</span>
        <textarea class="small-ta" bind:value={headersText}></textarea>
      </label>
      {#if method !== 'GET'}
        <label class="field">
          <span class="mono muted">Body</span>
          <textarea class="small-ta" bind:value={reqBody}></textarea>
        </label>
      {/if}
      {#if errMsg}<div class="err">{errMsg}</div>{/if}
      {#if resp}
        <div class="resp-head">
          <span class="badge {resp.status < 400 ? 'ok' : 'red'}">{resp.statusText}</span>
          <span class="mono muted">{resp.durationMs} ms</span>
          <div class="actions" style="margin-left:auto;">
            {#if respTruncated}
              <button class="btn btn-sm" type="button" onclick={() => (respShowFull = !respShowFull)}>
                {respShowFull ? 'Show 64 KiB preview' : 'Show full body'}
              </button>
            {/if}
            <button class="btn btn-sm" type="button" onclick={() => resp && copyText(resp.body).then(() => onLog('http', 'ok', 'Copied response'))}>Copy body</button>
          </div>
        </div>
        <pre class="resp-body">{respPreview}</pre>
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <span>Webhook Catcher</span>
      <div class="actions">
        <input class="port-in" type="number" bind:value={whPort} disabled={whRunning || whBusy} />
        <button class="btn btn-sm" class:btn-primary={!whRunning} type="button" disabled={whBusy} onclick={toggleWH}>{whRunning ? 'Stop' : 'Listen'}</button>
        <button class="btn btn-sm" type="button" disabled={whBusy} onclick={refreshWH}>Refresh</button>
        <button class="btn btn-sm" type="button" disabled={whBusy || whEvents.length === 0} onclick={clearWH}>Clear</button>
      </div>
    </div>
    <div class="panel-body stack">
      <div class="mono muted" style="font-size:12px;">
        {whRunning ? `Listening at http://127.0.0.1:${whPort}/` : 'Start listening to capture inbound POST/GET callbacks.'}
      </div>
      {#if whEvents.length === 0}
        <div class="muted" style="font-size:13px;">No webhooks received yet.</div>
      {:else}
        <div class="wh-list">
          {#each whEvents as ev (ev.id)}
            <button class="wh-row" class:sel={whSelected?.id === ev.id} type="button" onclick={() => selectWebhook(ev)}>
              <span class="badge ok">{ev.method}</span>
              <span class="mono" style="flex:1;overflow:hidden;text-overflow:ellipsis;">{ev.path}</span>
              <span class="mono muted">{ev.time}</span>
            </button>
          {/each}
        </div>
      {/if}
      {#if whSelected}
        {#if whTruncated}
          <div class="resp-head">
            <span class="mono muted">Showing {whShowFullBody ? 'full' : 'first 64 KiB'} payload ({whSelected.body.length} chars)</span>
            <button class="btn btn-sm" style="margin-left:auto;" type="button" onclick={() => (whShowFullBody = !whShowFullBody)}>
              {whShowFullBody ? 'Show 64 KiB preview' : 'Show full body'}
            </button>
          </div>
        {/if}
        <pre class="resp-body">{whPreview}</pre>
        <div class="req-bar">
          <input type="text" placeholder="Replay target URL" bind:value={replayURL} />
          <button class="btn btn-sm btn-primary" type="button" onclick={replay}>Replay</button>
        </div>
      {/if}
    </div>
  </section>
</div>

<style>
  .split-2 { display: grid; grid-template-columns: 1.2fr 1fr; gap: 16px; align-items: start; }
  .stack { display: flex; flex-direction: column; gap: 10px; }
  .req-bar { display: flex; gap: 8px; }
  .req-bar input { flex: 1; min-width: 0; font-family: var(--font-mono); }
  input, select, textarea { padding: 7px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  .site-pick { height: 26px; padding: 0 6px; font-size: 12px; }
  .port-in { width: 76px; height: 26px; padding: 0 6px; font-family: var(--font-mono); font-size: 12px; }
  .field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; }
  .small-ta { min-height: 64px; font-family: var(--font-mono); font-size: 12px; }
  .resp-head { display: flex; align-items: center; gap: 10px; }
  .resp-body { margin: 0; max-height: 280px; overflow: auto; padding: 10px 12px; border-radius: 5px; background: var(--bg-deep); color: var(--term-text); font-family: var(--font-mono); font-size: 12px; white-space: pre-wrap; }
  .err { padding: 8px 10px; border-radius: 5px; background: var(--red-bg); color: var(--red); font-size: 13px; }
  .wh-list { display: flex; flex-direction: column; gap: 4px; max-height: 180px; overflow-y: auto; }
  .wh-row { display: flex; align-items: center; gap: 8px; padding: 7px 10px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); text-align: left; }
  .wh-row.sel { border-color: var(--accent); background: var(--accent-bg); }
  @media (max-width: 1080px) { .split-2 { grid-template-columns: 1fr; } }
</style>
