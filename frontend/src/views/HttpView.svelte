<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { httpApi } from '../modules/http/api';
  import { UiDialog } from '../components/ui';
  import { copyText } from '../lib/ui';
  import type { HTTPResponseSpec, Site, WebhookEvent } from '../lib/types';

  interface HttpPrefillPayload {
    seq: number;
    method?: string;
    url?: string;
    headers?: Record<string, string> | string;
    body?: string;
  }

  interface Props {
    sites: Site[];
    prefill?: HttpPrefillPayload | null;
    onLog: (source: string, level: string, message: string) => void;
  }

  const BODY_PREVIEW_LIMIT = 64 * 1024;
  const MAX_JSON_DETECT_BYTES = 64 * 1024;
  const ALLOWED_METHODS = new Set(['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS']);
  const BLOCKED_HEADER_KEYS = new Set(['__proto__', 'constructor', 'prototype']);

  let { sites, prefill = null, onLog }: Props = $props();
  let method = $state('GET');
  let url = $state('http://127.0.0.1:8025/api/v1/messages');
  let headersText = $state('Accept: application/json');
  let reqBody = $state('');
  let resp = $state.raw<HTTPResponseSpec | null>(null);
  let respTab = $state<'body' | 'headers'>('body');
  let respShowFull = $state(false);
  let respFormatted = $state('');
  let sending = $state(false);
  let activeReqId = $state('');
  let timeoutSec = $state(30);
  let authType = $state<'none' | 'bearer' | 'basic' | 'api-key'>('none');
  let authUser = $state('');
  let authToken = $state('');
  let authHeader = $state('X-Api-Key');
  let errMsg = $state('');
  let jsonHintErr = $state('');
  let pasteCurlOpen = $state(false);
  let pasteCurlText = $state('');
  let pasteCurlErr = $state('');

  let whPort = $state(4040);
  let whRunning = $state(false);
  let whBusy = $state(false);
  let whErr = $state('');
  let whEvents = $state.raw<WebhookEvent[]>([]);
  let whSelected = $state.raw<WebhookEvent | null>(null);
  let whTab = $state<'body' | 'headers'>('body');
  let whLoadingEvent = $state(false);
  let whShowFullBody = $state(false);
  let whFormatted = $state('');
  let replayURL = $state('');
  let replaySeeded = false;
  let replayTouched = false;
  let replaying = $state(false);
  let replayErr = $state('');
  let replayResp = $state.raw<HTTPResponseSpec | null>(null);
  let replayTab = $state<'body' | 'headers'>('body');
  let clearConfirmOpen = $state(false);
  let replayConfirmTarget = $state<string | null>(null);

  let whRefreshSeq = 0;
  let whSelectSeq = 0;
  let lastPrefillSeq = 0;
  let pollTimer: ReturnType<typeof setInterval> | null = null;
  const encoder = new TextEncoder();

  function formatStatusLabel(r: HTTPResponseSpec): string {
    const text = (r.statusText || '').trim();
    if (!text) return String(r.status);
    if (text.startsWith(`${r.status}`)) return text;
    return `${r.status} ${text}`;
  }

  function formatBytes(text: string): string {
    const bytes = encoder.encode(text).length;
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
    return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
  }

  function statusTone(status: number): string {
    if (status >= 200 && status < 300) return 'ok';
    if (status >= 300 && status < 400) return 'warn';
    return 'red';
  }

  function methodBadgeTone(m: string): string {
    const up = m.toUpperCase();
    if (up === 'DELETE') return 'red';
    if (up === 'POST' || up === 'PUT' || up === 'PATCH') return 'warn';
    if (up === 'GET' || up === 'HEAD') return 'ok';
    return 'off';
  }

  function headerEntries(headers: Record<string, string> | undefined): Array<[string, string]> {
    if (!headers) return [];
    return Object.entries(headers);
  }

  function headersToText(headers: Record<string, string> | undefined): string {
    return headerEntries(headers)
      .map(([k, v]) => `${k}: ${v}`)
      .join('\n');
  }

  function isLocalOrTestURL(raw: string): boolean {
    try {
      const parsed = new URL(raw.trim());
      const host = parsed.hostname.toLowerCase();
      return (
        host === '127.0.0.1' ||
        host === 'localhost' ||
        host === '::1' ||
        host === '[::1]' ||
        host.endsWith('.test') ||
        host.endsWith('.localhost')
      );
    } catch {
      return false;
    }
  }

  const respHeadersList = $derived(headerEntries(resp?.headers));
  const whHeadersList = $derived(headerEntries(whSelected?.headers));
  const replayHeadersList = $derived(headerEntries(replayResp?.headers));
  const respActiveBody = $derived(respFormatted || resp?.body || '');
  const whActiveBody = $derived(whFormatted || whSelected?.body || '');

  const respTruncated = $derived(respActiveBody.length > BODY_PREVIEW_LIMIT);
  const respPreview = $derived.by(() => {
    if (!resp) return '';
    if (!respActiveBody) return '(empty body)';
    if (respShowFull || respActiveBody.length <= BODY_PREVIEW_LIMIT) return respActiveBody;
    return `${respActiveBody.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${respActiveBody.length} chars)`;
  });
  const whTruncated = $derived(Boolean(whSelected && !whLoadingEvent && whActiveBody.length > BODY_PREVIEW_LIMIT));
  const whPreview = $derived.by(() => {
    if (!whSelected) return '';
    if (whLoadingEvent) return 'Loading payload…';
    if (!whActiveBody) return '(empty body)';
    if (whShowFullBody || whActiveBody.length <= BODY_PREVIEW_LIMIT) return whActiveBody;
    return `${whActiveBody.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${whActiveBody.length} chars)`;
  });

  let suggestJsonContentType = $state(false);
  let jsonSuggestTimer: ReturnType<typeof setTimeout> | undefined;

  function hasContentTypeHeader(raw: string): boolean {
    for (const line of raw.split('\n')) {
      const idx = line.indexOf(':');
      if (idx > 0 && line.slice(0, idx).trim().toLowerCase() === 'content-type') return true;
    }
    return false;
  }

  function firstNonWsChar(s: string): string {
    for (let i = 0; i < s.length; i++) {
      if (s.charCodeAt(i) > 32) return s[i];
    }
    return '';
  }

  $effect(() => {
    if (jsonSuggestTimer) {
      clearTimeout(jsonSuggestTimer);
      jsonSuggestTimer = undefined;
    }
    const m = method;
    const body = reqBody;
    const hdrs = headersText;
    if (m === 'GET' || m === 'HEAD' || !body || body.length > MAX_JSON_DETECT_BYTES) {
      suggestJsonContentType = false;
      return;
    }
    const first = firstNonWsChar(body);
    if (first !== '{' && first !== '[') {
      suggestJsonContentType = false;
      return;
    }
    if (hasContentTypeHeader(hdrs)) {
      suggestJsonContentType = false;
      return;
    }
    jsonSuggestTimer = setTimeout(() => {
      jsonSuggestTimer = undefined;
      try {
        JSON.parse(body);
        suggestJsonContentType = true;
      } catch {
        suggestJsonContentType = false;
      }
    }, 180);
    return () => {
      if (jsonSuggestTimer) {
        clearTimeout(jsonSuggestTimer);
        jsonSuggestTimer = undefined;
      }
    };
  });

  $effect(() => {
    if (!replaySeeded && !replayTouched && !replayURL && sites.length > 0) {
      replayURL = `${sites[0].tlsEnabled ? 'https' : 'http'}://${sites[0].domain}/api/webhook`;
      replaySeeded = true;
    }
  });

  $effect(() => {
    if (prefill && prefill.seq !== lastPrefillSeq) {
      lastPrefillSeq = prefill.seq;
      if (prefill.method && ALLOWED_METHODS.has(prefill.method.toUpperCase())) {
        method = prefill.method.toUpperCase();
      }
      if (prefill.url) url = prefill.url;
      if (typeof prefill.headers === 'string') {
        headersText = prefill.headers;
      } else if (prefill.headers && typeof prefill.headers === 'object') {
        headersText = headersToText(prefill.headers);
      }
      if (typeof prefill.body === 'string') reqBody = prefill.body;
      errMsg = '';
    }
  });

  $effect(() => {
    if (whRunning) {
      startPolling();
      return () => stopPolling();
    }
    stopPolling();
  });

  function startPolling() {
    if (pollTimer !== null) return;
    pollTimer = setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      if (whRunning && !whBusy) void refreshWH(true);
    }, 2000);
  }

  function stopPolling() {
    if (pollTimer !== null) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  function handleVisibilityChange() {
    if (!document.hidden && whRunning && !whBusy) {
      void refreshWH(true);
    }
  }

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

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    if (ok) {
      onLog('http', 'ok', okMsg);
    } else {
      onLog('http', 'warn', 'Clipboard write failed — copy manually.');
    }
  }

  function addJsonContentType() {
    const trimmed = headersText.trim();
    headersText = trimmed ? `${trimmed}\nContent-Type: application/json` : 'Content-Type: application/json';
  }

  function formatJson(raw: string, mode: 'pretty' | 'minify'): string | null {
    try {
      const parsed = JSON.parse(raw);
      return mode === 'pretty' ? JSON.stringify(parsed, null, 2) : JSON.stringify(parsed);
    } catch {
      return null;
    }
  }

  function formatReqBody(mode: 'pretty' | 'minify') {
    jsonHintErr = '';
    if (!reqBody.trim()) return;
    const out = formatJson(reqBody, mode);
    if (out === null) {
      jsonHintErr = 'Request body is not valid JSON.';
      return;
    }
    reqBody = out;
  }

  function formatRespBody(mode: 'pretty' | 'minify') {
    if (!resp?.body) return;
    const out = formatJson(resp.body, mode);
    if (out === null) {
      errMsg = 'Response body is not valid JSON.';
      return;
    }
    respFormatted = out;
    errMsg = '';
  }

  function formatWhBody(mode: 'pretty' | 'minify') {
    if (!whSelected?.body) return;
    const out = formatJson(whSelected.body, mode);
    if (out === null) {
      whErr = 'Webhook body is not valid JSON.';
      return;
    }
    whFormatted = out;
    whErr = '';
  }

  function shellQuote(s: string): string {
    return `'${s.replace(/'/g, `'\\''`)}'`;
  }

  function copyAsCurl() {
    const parts = ['curl', '-X', method, shellQuote(url.trim())];
    const hdrs = parseHeaders(headersText);
    for (const [k, v] of Object.entries(hdrs)) {
      parts.push('-H', shellQuote(`${k}: ${v}`));
    }
    if (method !== 'GET' && method !== 'HEAD' && reqBody) {
      parts.push('--data-raw', shellQuote(reqBody));
    }
    void safeCopy(parts.join(' '), 'Copied request as cURL');
  }

  function tokenizeShell(input: string): string[] {
    const tokens: string[] = [];
    let cur = '';
    let inSingle = false;
    let inDouble = false;
    let escaped = false;
    const normalized = input.replace(/\\\r?\n/g, ' ');
    for (let i = 0; i < normalized.length; i++) {
      const ch = normalized[i];
      if (escaped) {
        cur += ch;
        escaped = false;
        continue;
      }
      if (ch === '\\' && !inSingle) {
        escaped = true;
        continue;
      }
      if (ch === "'" && !inDouble) {
        inSingle = !inSingle;
        continue;
      }
      if (ch === '"' && !inSingle) {
        inDouble = !inDouble;
        continue;
      }
      if (/\s/.test(ch) && !inSingle && !inDouble) {
        if (cur) {
          tokens.push(cur);
          cur = '';
        }
        continue;
      }
      cur += ch;
    }
    if (cur) tokens.push(cur);
    return tokens;
  }

  function applyPasteCurl() {
    pasteCurlErr = '';
    const tokens = tokenizeShell(pasteCurlText.trim());
    if (tokens.length === 0) {
      pasteCurlErr = 'Paste a cURL command first.';
      return;
    }
    let idx = tokens[0].toLowerCase() === 'curl' ? 1 : 0;
    let nextMethod = '';
    let nextURL = '';
    const nextHeaders: string[] = [];
    let nextBody = '';

    for (; idx < tokens.length; idx++) {
      const tok = tokens[idx];
      if ((tok === '-X' || tok === '--request') && tokens[idx + 1]) {
        nextMethod = tokens[++idx].toUpperCase();
      } else if ((tok === '-H' || tok === '--header') && tokens[idx + 1]) {
        nextHeaders.push(tokens[++idx]);
      } else if (
        (tok === '-d' || tok === '--data' || tok === '--data-raw' || tok === '--data-binary') &&
        tokens[idx + 1]
      ) {
        nextBody = tokens[++idx];
      } else if (tok === '--url' && tokens[idx + 1]) {
        nextURL = tokens[++idx];
      } else if (!tok.startsWith('-') && !nextURL && /^https?:\/\//i.test(tok)) {
        nextURL = tok;
      }
    }
    if (!nextURL) {
      pasteCurlErr = 'No http:// or https:// URL found in cURL command.';
      return;
    }
    method = nextMethod && ALLOWED_METHODS.has(nextMethod) ? nextMethod : nextBody ? 'POST' : 'GET';
    url = nextURL;
    if (nextHeaders.length > 0) headersText = nextHeaders.join('\n');
    reqBody = nextBody;
    pasteCurlOpen = false;
    pasteCurlText = '';
    onLog('http', 'ok', 'Imported cURL command');
  }

  function applySiteOrigin(origin: string) {
    if (!origin) return;
    try {
      const picked = new URL(origin);
      const current = new URL(url);
      picked.pathname = current.pathname;
      picked.search = current.search;
      picked.hash = current.hash;
      url = picked.toString();
    } catch {
      url = `${origin}/api/health`;
    }
  }

  async function sendReq() {
    if (sending) return;
    sending = true;
    const reqId = `http-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
    activeReqId = reqId;
    errMsg = '';
    jsonHintErr = '';
    respShowFull = false;
    respFormatted = '';
    try {
      resp = await httpApi.sendHTTPRequestTracked(reqId, {
        method,
        url,
        headers: parseHeaders(headersText),
        body: method === 'GET' || method === 'HEAD' ? '' : reqBody,
        timeoutSec: Number(timeoutSec) || 30,
        authType: authType === 'none' ? '' : authType,
        authUser: authType === 'basic' ? authUser : undefined,
        authToken: authType !== 'none' ? authToken : undefined,
        authHeader: authType === 'api-key' ? authHeader : undefined,
      });
      respTab = 'body';
      onLog(
        'http',
        resp.status >= 200 && resp.status < 400 ? 'ok' : 'warn',
        `${method} ${sanitizeLogURL(url)} → ${resp.status} (${resp.durationMs} ms)`,
      );
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', sanitizeURLsInText(errMsg));
    } finally {
      if (activeReqId === reqId) {
        sending = false;
        activeReqId = '';
      }
    }
  }

  async function cancelReq() {
    if (!activeReqId) return;
    try {
      await httpApi.cancelHTTPRequest(activeReqId);
      onLog('http', 'info', 'Cancelled HTTP request');
    } catch (err) {
      errMsg = String(err);
    }
  }

  function handleSendShortcut(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && !sending) {
      e.preventDefault();
      void sendReq();
    }
  }

  async function refreshWH(silent = false) {
    const seq = ++whRefreshSeq;
    if (!silent) whBusy = true;
    try {
      const snap = await httpApi.webhookSummaries();
      if (seq !== whRefreshSeq) return;
      whRunning = snap.running;
      if (snap.port) whPort = snap.port;
      whEvents = snap.events;
      if (whSelected && !snap.events.some((ev) => ev.id === whSelected?.id)) {
        whSelectSeq++;
        whSelected = null;
        whLoadingEvent = false;
        whShowFullBody = false;
        whFormatted = '';
      }
      if (!silent) whErr = '';
    } catch (err) {
      if (seq !== whRefreshSeq) return;
      whErr = String(err);
      onLog('webhooks', 'err', whErr);
    } finally {
      if (seq === whRefreshSeq && !silent) whBusy = false;
    }
  }

  async function selectWebhook(ev: WebhookEvent) {
    const seq = ++whSelectSeq;
    whSelected = ev;
    whShowFullBody = false;
    whFormatted = '';
    whTab = 'body';
    whLoadingEvent = true;
    whErr = '';
    replayErr = '';
    try {
      const full = await httpApi.getWebhookEvent(ev.id);
      if (seq !== whSelectSeq) return;
      whSelected = full;
    } catch (err) {
      if (seq !== whSelectSeq) return;
      whErr = String(err);
      onLog('webhooks', 'err', whErr);
    } finally {
      if (seq === whSelectSeq) whLoadingEvent = false;
    }
  }

  async function toggleWH() {
    if (whBusy) return;
    whErr = '';
    if (!whRunning) {
      const p = Number(whPort);
      if (!Number.isInteger(p) || p < 1 || p > 65535) {
        whErr = 'Enter a valid webhook port (1–65535).';
        return;
      }
    }
    whBusy = true;
    try {
      if (whRunning) {
        await httpApi.stopWebhookCatcher();
      } else {
        await httpApi.startWebhookCatcher(Number(whPort));
      }
    } catch (err) {
      whErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', whErr);
    } finally {
      whBusy = false;
    }
    await refreshWH();
  }

  async function confirmClearWH() {
    clearConfirmOpen = false;
    if (whBusy) return;
    whBusy = true;
    whErr = '';
    try {
      await httpApi.clearWebhooks();
      whSelectSeq++;
      whEvents = [];
      whSelected = null;
      whLoadingEvent = false;
      whShowFullBody = false;
      whFormatted = '';
      replayResp = null;
      replayErr = '';
      onLog('webhooks', 'ok', 'Cleared captured webhooks');
    } catch (err) {
      whErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', whErr);
    } finally {
      whBusy = false;
    }
  }

  function requestReplay() {
    if (!whSelected || replaying) return;
    const target = replayURL.trim();
    if (!target) {
      replayErr = 'Enter a replay target URL.';
      return;
    }
    replayErr = '';
    if (!isLocalOrTestURL(target)) {
      replayConfirmTarget = target;
      return;
    }
    void runReplay(target);
  }

  async function runReplay(target: string) {
    if (!whSelected || replaying) return;
    replaying = true;
    replayErr = '';
    replayResp = null;
    try {
      replayResp = await httpApi.replayWebhook(whSelected.id, target);
      replayTab = 'body';
      onLog(
        'webhooks',
        replayResp.status >= 200 && replayResp.status < 400 ? 'ok' : 'warn',
        `Replayed ${whSelected.id} -> ${replayResp.status}`,
      );
    } catch (err) {
      replayErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', replayErr);
    } finally {
      replaying = false;
    }
  }

  onMount(() => {
    void refreshWH();
    document.addEventListener('visibilitychange', handleVisibilityChange);
  });

  onDestroy(() => {
    stopPolling();
    document.removeEventListener('visibilitychange', handleVisibilityChange);
  });
</script>

<div class="page-head">
  <div>
    <h1>HTTP & Webhooks</h1>
    <p class="page-sub">
      Lightweight local API tester (trusts local .test certs) and loopback webhook catcher/replayer.
    </p>
  </div>
  <div class="actions">
    <button class="btn btn-sm" type="button" onclick={copyAsCurl}>Copy as cURL</button>
    <button
      class="btn btn-sm"
      type="button"
      onclick={() => {
        pasteCurlErr = '';
        pasteCurlOpen = true;
      }}
    >
      Paste cURL
    </button>
  </div>
</div>

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>HTTP Client</span>
      {#if sites.length > 0}
        <select
          class="site-pick"
          aria-label="Fill site URL"
          value=""
          onchange={(e) => {
            const el = e.currentTarget as HTMLSelectElement;
            applySiteOrigin(el.value);
            el.value = '';
          }}
        >
          <option value="">Fill site origin…</option>
          {#each sites as s (s.domain)}
            <option value={`${s.tlsEnabled ? 'https' : 'http'}://${s.domain}`}>{s.domain}</option>
          {/each}
        </select>
      {/if}
    </div>
    <div class="panel-body stack">
      <div class="req-bar">
        <select aria-label="HTTP method" bind:value={method}>
          <option>GET</option>
          <option>POST</option>
          <option>PUT</option>
          <option>PATCH</option>
          <option>DELETE</option>
          <option>HEAD</option>
          <option>OPTIONS</option>
        </select>
        <input
          type="text"
          aria-label="Request URL"
          placeholder="https://myapp.test/api/health"
          bind:value={url}
          onkeydown={(e) => {
            if (e.key === 'Enter' && !sending) {
              e.preventDefault();
              void sendReq();
            }
          }}
        />
        <button class="btn btn-primary" type="button" disabled={sending} onclick={sendReq}>
          {sending ? 'Sending…' : 'Send'}
        </button>
        {#if sending}
          <button class="btn" type="button" onclick={() => void cancelReq()}>Cancel</button>
        {/if}
      </div>
      <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;">
        <select
          aria-label="Auth type"
          bind:value={authType}
          style="height:var(--input-h-sm);padding:0 8px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
        >
          <option value="none">No Auth</option>
          <option value="bearer">Bearer Token</option>
          <option value="basic">Basic Auth</option>
          <option value="api-key">API Key</option>
        </select>
        {#if authType === 'basic'}
          <input
            type="text"
            aria-label="Auth username"
            placeholder="Username"
            bind:value={authUser}
            style="width:120px;height:var(--input-h-sm);padding:0 8px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
          />
        {/if}
        {#if authType === 'api-key'}
          <input
            type="text"
            aria-label="API key header name"
            placeholder="Header (X-Api-Key)"
            bind:value={authHeader}
            style="width:130px;height:var(--input-h-sm);padding:0 8px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
          />
        {/if}
        {#if authType !== 'none'}
          <input
            type="password"
            aria-label={authType === 'bearer' ? 'Bearer token' : 'Auth secret or password'}
            placeholder={authType === 'bearer' ? 'Bearer token' : 'Secret / password'}
            bind:value={authToken}
            style="flex:1;min-width:140px;height:var(--input-h-sm);padding:0 8px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
          />
        {/if}
        <label style="display:inline-flex;align-items:center;gap:4px;font-size:0.8571rem;margin-left:auto;">
          <span class="muted">Timeout (s)</span>
          <input
            type="number"
            min="1"
            max="300"
            bind:value={timeoutSec}
            style="width:62px;height:var(--input-h-sm);padding:0 6px;border-radius:var(--radius-sm);border:1px solid var(--border-strong);background:var(--bg-deep);"
          />
        </label>
      </div>
      <label class="field">
        <span class="mono muted">Headers (Key: Value per line · Ctrl+Enter to send)</span>
        <textarea class="small-ta" bind:value={headersText} onkeydown={handleSendShortcut}></textarea>
      </label>
      {#if method !== 'GET' && method !== 'HEAD'}
        <div class="field">
          <div class="field-head">
            <label for="http-req-body" class="mono muted">Body</label>
            <div class="inline">
              {#if suggestJsonContentType}
                <button class="btn btn-sm" type="button" onclick={addJsonContentType}>
                  + Content-Type: application/json
                </button>
              {/if}
              <button class="btn btn-sm" type="button" onclick={() => formatReqBody('pretty')}>Pretty</button>
              <button class="btn btn-sm" type="button" onclick={() => formatReqBody('minify')}>Minify</button>
            </div>
          </div>
          <textarea id="http-req-body" class="small-ta" bind:value={reqBody} onkeydown={handleSendShortcut}></textarea>
          {#if jsonHintErr}<div class="err-inline">{jsonHintErr}</div>{/if}
        </div>
      {/if}
      {#if errMsg}<div class="err" role="alert">{errMsg}</div>{/if}
      {#if resp}
        <div class="resp-head">
          <span class="badge {statusTone(resp.status)}">{formatStatusLabel(resp)}</span>
          <span class="mono muted" style="white-space:nowrap;">{resp.durationMs} ms · {formatBytes(resp.body)}</span>
          <div class="actions" style="margin-left:auto;">
            {#if respTab === 'body'}
              <button class="btn btn-sm" type="button" onclick={() => formatRespBody('pretty')}>Pretty</button>
              <button class="btn btn-sm" type="button" onclick={() => formatRespBody('minify')}>Minify</button>
              {#if respTruncated}
                <button class="btn btn-sm" type="button" onclick={() => (respShowFull = !respShowFull)}>
                  {respShowFull ? 'Preview' : 'Full'}
                </button>
              {/if}
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => resp && safeCopy(respActiveBody, 'Copied response body')}
              >
                Copy body
              </button>
            {:else}
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => resp && safeCopy(headersToText(resp.headers), 'Copied response headers')}
              >
                Copy headers
              </button>
            {/if}
          </div>
        </div>
        <div class="tabs" role="tablist" aria-label="Response view">
          <button
            class="btn btn-sm"
            class:btn-primary={respTab === 'body'}
            role="tab"
            type="button"
            aria-selected={respTab === 'body'}
            onclick={() => (respTab = 'body')}
          >
            Body
          </button>
          <button
            class="btn btn-sm"
            class:btn-primary={respTab === 'headers'}
            role="tab"
            type="button"
            aria-selected={respTab === 'headers'}
            onclick={() => (respTab = 'headers')}
          >
            Headers ({respHeadersList.length})
          </button>
        </div>
        {#if respTab === 'body'}
          <pre class="resp-body">{respPreview}</pre>
        {:else}
          <div class="hdr-table">
            {#if respHeadersList.length === 0}
              <div class="muted" style="font-size:0.8571rem;">No response headers.</div>
            {:else}
              {#each respHeadersList as [k, v] (k)}
                <div class="hdr-row mono">
                  <span class="hdr-key">{k}</span>
                  <span class="hdr-val">{v}</span>
                </div>
              {/each}
            {/if}
          </div>
        {/if}
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <span>Webhook Catcher</span>
      <div class="actions">
        <input
          class="port-in"
          type="number"
          min="1"
          max="65535"
          aria-label="Webhook listener port"
          bind:value={whPort}
          disabled={whRunning || whBusy}
        />
        <button class="btn btn-sm" class:btn-primary={!whRunning} type="button" disabled={whBusy} onclick={toggleWH}>
          {whRunning ? 'Stop' : 'Listen'}
        </button>
        <button class="btn btn-sm" type="button" disabled={whBusy} onclick={() => refreshWH(false)}>Refresh</button>
        <button
          class="btn btn-sm btn-danger"
          type="button"
          disabled={whBusy || whEvents.length === 0}
          onclick={() => (clearConfirmOpen = true)}
        >
          Clear
        </button>
      </div>
    </div>
    <div class="panel-body stack">
      <div class="listen-row">
        <span class="mono muted" style="font-size:0.8571rem;overflow-wrap:anywhere;">
          {whRunning
            ? `Listening at http://127.0.0.1:${whPort}/`
            : 'Start listening to capture inbound POST/GET callbacks.'}
        </span>
        {#if whRunning}
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => safeCopy(`http://127.0.0.1:${whPort}/`, 'Copied listener URL')}
          >
            Copy listener URL
          </button>
        {/if}
      </div>

      {#if whErr}<div class="err">{whErr}</div>{/if}

      {#if whEvents.length === 0}
        <div class="empty-state" style="padding:12px 0;">
          <p>{whRunning ? 'Waiting for inbound webhooks…' : 'No webhooks received yet.'}</p>
          {#if !whRunning}
            <button class="btn btn-sm btn-primary" type="button" disabled={whBusy} onclick={toggleWH}>
              Start listening
            </button>
          {/if}
        </div>
      {:else}
        <div class="wh-list">
          {#each whEvents as ev (ev.id)}
            <button class="wh-row" class:sel={whSelected?.id === ev.id} type="button" onclick={() => selectWebhook(ev)}>
              <span class="badge {methodBadgeTone(ev.method)}">{ev.method}</span>
              <span class="mono wh-path" title={ev.path}>{ev.path}</span>
              <span class="mono muted wh-time">{ev.time}</span>
            </button>
          {/each}
        </div>
      {/if}

      {#if whSelected}
        <div class="tabs" role="tablist" aria-label="Webhook payload view">
          <button
            class="btn btn-sm"
            class:btn-primary={whTab === 'body'}
            role="tab"
            type="button"
            aria-selected={whTab === 'body'}
            onclick={() => (whTab = 'body')}
          >
            Body
          </button>
          <button
            class="btn btn-sm"
            class:btn-primary={whTab === 'headers'}
            role="tab"
            type="button"
            aria-selected={whTab === 'headers'}
            onclick={() => (whTab = 'headers')}
          >
            Headers ({whHeadersList.length})
          </button>
          <div class="actions" style="margin-left:auto;">
            {#if whTab === 'body'}
              <button class="btn btn-sm" type="button" onclick={() => formatWhBody('pretty')}>Pretty</button>
              <button class="btn btn-sm" type="button" onclick={() => formatWhBody('minify')}>Minify</button>
              {#if whTruncated}
                <button class="btn btn-sm" type="button" onclick={() => (whShowFullBody = !whShowFullBody)}>
                  {whShowFullBody ? 'Preview' : 'Full'}
                </button>
              {/if}
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => whSelected && safeCopy(whActiveBody, 'Copied webhook body')}
              >
                Copy
              </button>
            {:else}
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => whSelected && safeCopy(headersToText(whSelected.headers), 'Copied webhook headers')}
              >
                Copy headers
              </button>
            {/if}
          </div>
        </div>
        {#if whTab === 'body'}
          <pre class="resp-body">{whPreview}</pre>
        {:else}
          <div class="hdr-table">
            {#if whHeadersList.length === 0}
              <div class="muted" style="font-size:0.8571rem;">No captured headers.</div>
            {:else}
              {#each whHeadersList as [k, v] (k)}
                <div class="hdr-row mono">
                  <span class="hdr-key">{k}</span>
                  <span class="hdr-val">{v}</span>
                </div>
              {/each}
            {/if}
          </div>
        {/if}

        <div class="req-bar">
          <input
            type="text"
            aria-label="Replay target URL"
            placeholder="Replay target URL"
            value={replayURL}
            oninput={(e) => {
              replayTouched = true;
              replayURL = (e.currentTarget as HTMLInputElement).value;
            }}
            onkeydown={(e) => {
              if (e.key === 'Enter' && !replaying) {
                e.preventDefault();
                requestReplay();
              }
            }}
          />
          <button class="btn btn-sm btn-primary" type="button" disabled={replaying} onclick={requestReplay}>
            {replaying ? 'Replaying…' : 'Replay'}
          </button>
        </div>
        {#if replayErr}<div class="err">{replayErr}</div>{/if}
        {#if replayResp}
          <div class="replay-box">
            <div class="resp-head">
              <span class="badge {statusTone(replayResp.status)}">
                Replay: {formatStatusLabel(replayResp)}
              </span>
              <span class="mono muted" style="white-space:nowrap;">
                {replayResp.durationMs} ms · {formatBytes(replayResp.body)}
              </span>
              <div class="tabs" style="margin-left:auto;">
                <button
                  class="btn btn-sm"
                  class:btn-primary={replayTab === 'body'}
                  type="button"
                  onclick={() => (replayTab = 'body')}
                >
                  Body
                </button>
                <button
                  class="btn btn-sm"
                  class:btn-primary={replayTab === 'headers'}
                  type="button"
                  onclick={() => (replayTab = 'headers')}
                >
                  Headers ({replayHeadersList.length})
                </button>
              </div>
            </div>
            {#if replayTab === 'body'}
              <pre class="resp-body replay-body">{replayResp.body || '(empty body)'}</pre>
            {:else}
              <div class="hdr-table">
                {#each replayHeadersList as [k, v] (k)}
                  <div class="hdr-row mono">
                    <span class="hdr-key">{k}</span>
                    <span class="hdr-val">{v}</span>
                  </div>
                {/each}
              </div>
            {/if}
          </div>
        {/if}
      {/if}
    </div>
  </section>
</div>

<UiDialog
  open={pasteCurlOpen}
  onClose={() => (pasteCurlOpen = false)}
  ariaLabel="Paste cURL command"
  level="modal"
  width="560px"
  padding="18px"
  initialFocus="textarea"
>
  <form
    class="stack"
    style="padding:0;"
    onsubmit={(e) => {
      e.preventDefault();
      applyPasteCurl();
    }}
  >
    <h2>Paste cURL</h2>
    <textarea
      class="small-ta"
      style="min-height:110px;"
      aria-label="cURL command text"
      placeholder={'curl -X POST https://myapp.test/api -H "Content-Type: application/json" -d \'{"ok":true}\''}
      bind:value={pasteCurlText}></textarea>
    {#if pasteCurlErr}<div class="err-inline" role="alert">{pasteCurlErr}</div>{/if}
    <div class="actions" style="justify-content:flex-end;">
      <button class="btn" type="button" onclick={() => (pasteCurlOpen = false)}>Cancel</button>
      <button class="btn btn-primary" type="submit">Import cURL</button>
    </div>
  </form>
</UiDialog>

<ConfirmModal
  open={clearConfirmOpen}
  title="Clear captured webhooks?"
  message={`Remove all ${whEvents.length} captured webhook event${whEvents.length === 1 ? '' : 's'} from memory?`}
  confirmLabel="Clear webhooks"
  danger={true}
  onCancel={() => (clearConfirmOpen = false)}
  onConfirm={confirmClearWH}
/>

<ConfirmModal
  open={replayConfirmTarget !== null}
  title="Replay to external host?"
  message={`"${replayConfirmTarget ?? ''}" is not a loopback or .test URL. Replay the captured webhook payload to this destination?`}
  confirmLabel="Replay anyway"
  danger={true}
  onCancel={() => (replayConfirmTarget = null)}
  onConfirm={() => {
    const tgt = replayConfirmTarget;
    replayConfirmTarget = null;
    if (tgt) void runReplay(tgt);
  }}
/>

<style>
  .split-2 {
    display: grid;
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
    gap: 16px;
    align-items: start;
  }
  .stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    padding: var(--panel-pad);
  }
  .inline {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .req-bar {
    display: flex;
    gap: var(--control-gap);
    min-width: 0;
  }
  .req-bar input {
    flex: 1;
    min-width: 0;
    font-family: var(--font-mono);
  }
  input,
  select,
  textarea {
    min-width: 0;
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
  }
  .site-pick {
    height: 26px;
    padding: 0 6px;
    font-size: 0.8571rem;
  }
  .port-in {
    width: 76px;
    height: 26px;
    padding: 0 6px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.8571rem;
  }
  .field-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .small-ta {
    min-height: 68px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    resize: vertical;
  }
  .listen-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }
  .resp-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .tabs {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .resp-body {
    margin: 0;
    max-height: 280px;
    overflow: auto;
    padding: 10px 12px;
    border-radius: 5px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .replay-box {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px;
    border-radius: 5px;
    border: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .replay-body {
    max-height: 160px;
  }
  .hdr-table {
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-height: 220px;
    overflow-y: auto;
    padding: 8px 10px;
    border-radius: 5px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
  }
  .hdr-row {
    display: grid;
    grid-template-columns: minmax(110px, 32%) minmax(0, 1fr);
    gap: 8px;
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
  .hdr-key {
    color: var(--muted);
    font-weight: 600;
  }
  .hdr-val {
    color: var(--term-text);
  }
  .err {
    padding: 8px 10px;
    border-radius: 5px;
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.9286rem;
    overflow-wrap: anywhere;
  }
  .err-inline {
    font-size: 0.8571rem;
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .wh-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-height: 180px;
    overflow-y: auto;
  }
  .wh-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    text-align: left;
    min-width: 0;
  }
  .wh-row .badge {
    flex: none;
    white-space: nowrap;
  }
  .wh-row.sel {
    border-color: var(--accent);
    background: var(--accent-bg);
  }
  .wh-path {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .wh-time {
    flex: none;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  @media (max-width: 1080px) {
    .split-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
