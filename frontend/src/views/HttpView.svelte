<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import HttpRealtimePanel from './http/HttpRealtimePanel.svelte';
  import HttpRulesDialog from './http/HttpRulesDialog.svelte';
  import { httpApi } from '../modules/http/api';
  import {
    UiButton,
    UiCodeEditor,
    UiDialog,
    UiDropdownMenu,
    UiEmptyState,
    UiFormField,
    UiSelect,
    UiSplitPane,
    UiTabs,
    UiToolbar,
    type CodeEditorLang,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../components/ui';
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

  const METHOD_OPTIONS: UiSelectItem[] = [
    { value: 'GET', label: 'GET' },
    { value: 'POST', label: 'POST' },
    { value: 'PUT', label: 'PUT' },
    { value: 'PATCH', label: 'PATCH' },
    { value: 'DELETE', label: 'DELETE' },
    { value: 'HEAD', label: 'HEAD' },
    { value: 'OPTIONS', label: 'OPTIONS' },
  ];

  const AUTH_OPTIONS: UiSelectItem[] = [
    { value: 'none', label: 'No Auth' },
    { value: 'bearer', label: 'Bearer Token' },
    { value: 'basic', label: 'Basic Auth' },
    { value: 'api-key', label: 'API Key' },
  ];

  let { sites, prefill = null, onLog }: Props = $props();
  let activeMode = $state<'client' | 'graphql' | 'ws' | 'sse' | 'webhooks'>('client');
  let importOpen = $state(false);
  let reqTab = $state<'body' | 'headers' | 'auth'>('headers');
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
  const reqHeaderCount = $derived(Object.keys(parseHeaders(headersText)).length);
  const respActiveBody = $derived(respFormatted || resp?.body || '');
  const whActiveBody = $derived(whFormatted || whSelected?.body || '');

  const modeTabs = $derived<UiTabItem[]>([
    { id: 'client', label: 'HTTP', icon: 'send' },
    { id: 'graphql', label: 'GraphQL', icon: 'code' },
    { id: 'ws', label: 'WS', icon: 'activity' },
    { id: 'sse', label: 'SSE', icon: 'activity' },
    { id: 'webhooks', label: 'Webhooks', icon: 'zap', count: whEvents.length || undefined },
  ]);

  const reqTabs = $derived<UiTabItem[]>([
    { id: 'headers', label: 'Headers', count: reqHeaderCount || undefined },
    { id: 'body', label: 'Body', disabled: method === 'GET' || method === 'HEAD' },
    { id: 'auth', label: 'Auth', count: authType !== 'none' ? authType : undefined },
  ]);

  const respTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: respHeadersList.length },
  ]);

  const whTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: whHeadersList.length },
  ]);

  const replayTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: replayHeadersList.length },
  ]);

  const siteOriginItems = $derived<UiSelectItem[]>(
    sites.map((s) => ({ value: `${s.tlsEnabled ? 'https' : 'http'}://${s.domain}`, label: s.domain })),
  );

  const whMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [];
    if (whRunning) {
      items.push({
        id: 'copy-url',
        label: 'Copy listener URL',
        icon: 'copy',
        onSelect: () => void safeCopy(`http://127.0.0.1:${whPort}/`, 'Copied listener URL'),
      });
      items.push({ kind: 'separator', id: 'sep-wh' });
    }
    items.push({
      id: 'clear-wh',
      label: 'Clear webhooks',
      icon: 'trash',
      danger: true,
      disabled: whBusy || whEvents.length === 0,
      onSelect: () => (clearConfirmOpen = true),
    });
    return items;
  });

  function handleMethodChange(next: string) {
    method = next;
    if ((next === 'GET' || next === 'HEAD') && reqTab === 'body') {
      reqTab = 'headers';
    }
  }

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

  function getHeaderValue(headers: Record<string, string> | undefined, name: string): string {
    if (!headers) return '';
    const needle = name.toLowerCase();
    for (const [k, v] of Object.entries(headers)) {
      if (k.toLowerCase() === needle) return v;
    }
    return '';
  }

  function detectBodyLang(content: string, contentType?: string): CodeEditorLang {
    if (!content || content === '(empty body)' || content === 'Loading payload…') return 'text';
    if (contentType && /json/i.test(contentType)) return 'json';
    const first = firstNonWsChar(content);
    if (first === '{' || first === '[') return 'json';
    return 'text';
  }

  const reqBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(reqBody, getHeaderValue(parseHeaders(headersText), 'content-type')),
  );
  const respBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(respActiveBody, getHeaderValue(resp?.headers, 'content-type')),
  );
  const whBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(whActiveBody, getHeaderValue(whSelected?.headers, 'content-type')),
  );
  const replayBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(replayResp?.body ?? '', getHeaderValue(replayResp?.headers, 'content-type')),
  );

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
      if (typeof prefill.body === 'string') {
        reqBody = prefill.body;
        if (prefill.body && method !== 'GET' && method !== 'HEAD') reqTab = 'body';
      }
      if ((method === 'GET' || method === 'HEAD') && reqTab === 'body') {
        reqTab = 'headers';
      }
      activeMode = 'client';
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

<div class="workbench">
  <UiToolbar title="HTTP">
    {#snippet center()}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="HTTP workspace mode"
        items={modeTabs}
        value={activeMode}
        onValueChange={(v) => (activeMode = v as 'client' | 'graphql' | 'ws' | 'sse' | 'webhooks')}
      />
    {/snippet}
    {#snippet actions()}
      {#if activeMode === 'client'}
        {#if sites.length > 0}
          <UiSelect
            compact
            ariaLabel="Fill site URL"
            placeholder="Site origin…"
            items={siteOriginItems}
            value=""
            onValueChange={applySiteOrigin}
            className="site-origin-select"
          />
        {/if}
        <UiButton size="sm" variant="ghost" icon="copy" onclick={copyAsCurl}>Copy cURL</UiButton>
        <UiButton size="sm" variant="ghost" icon="upload" onclick={() => (importOpen = true)}>Import</UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          icon="upload"
          onclick={() => {
            pasteCurlErr = '';
            pasteCurlOpen = true;
          }}
        >
          Paste cURL
        </UiButton>
      {:else if activeMode === 'webhooks'}
        <input
          class="ui-input mono port-in"
          type="number"
          min="1"
          max="65535"
          aria-label="Webhook listener port"
          bind:value={whPort}
          disabled={whRunning || whBusy}
        />
        <UiButton
          size="sm"
          variant={whRunning ? 'default' : 'primary'}
          icon={whRunning ? 'stop' : 'play'}
          disabled={whBusy}
          onclick={toggleWH}
        >
          {whRunning ? 'Stop' : 'Listen'}
        </UiButton>
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          disabled={whBusy}
          title="Refresh webhooks"
          ariaLabel="Refresh webhooks"
          onclick={() => refreshWH(false)}
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel="Webhook actions"
          items={whMenuItems}
        />
      {/if}
    {/snippet}
  </UiToolbar>

  <div class="wb-body">
    {#if activeMode === 'client'}
      <div class="http-req-bar">
        <UiSelect
          mono
          ariaLabel="HTTP method"
          items={METHOD_OPTIONS}
          value={method}
          onValueChange={handleMethodChange}
          className="http-method-select method-{method.toLowerCase()}"
        />
        <input
          class="ui-input mono flex-1"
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
        {#if sending}
          <UiButton onclick={() => void cancelReq()}>Cancel</UiButton>
        {:else}
          <UiButton variant="primary" icon="send" onclick={sendReq}>Send</UiButton>
        {/if}
      </div>

      {#if errMsg}
        <div class="inline-banner err" role="alert">
          <span class="err-text">{errMsg}</span>
          <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
        </div>
      {/if}

      <UiSplitPane
        storageKey="httpSplit"
        defaultSize={420}
        minFirst={260}
        maxFirst={760}
        minSecond={260}
        ariaLabel="Resize request and response panes"
      >
        {#snippet first()}
          <section class="wb-pane http-pane">
            <div class="wb-pane-head tabs-head">
              <UiTabs
                variant="underline"
                size="sm"
                ariaLabel="Request sections"
                items={reqTabs}
                value={reqTab}
                onValueChange={(v) => (reqTab = v as 'body' | 'headers' | 'auth')}
              />
              <div class="row-gap-sm">
                {#if reqTab === 'body' && method !== 'GET' && method !== 'HEAD'}
                  {#if suggestJsonContentType}
                    <UiButton size="sm" variant="ghost" onclick={addJsonContentType}>+ JSON CT</UiButton>
                  {/if}
                  <UiButton size="sm" variant="ghost" onclick={() => formatReqBody('pretty')}>Pretty</UiButton>
                  <UiButton size="sm" variant="ghost" onclick={() => formatReqBody('minify')}>Minify</UiButton>
                {:else if reqTab === 'headers'}
                  <span class="mono muted head-hint">Ctrl+Enter</span>
                {/if}
              </div>
            </div>

            {#if reqTab === 'headers'}
              <textarea
                class="http-editor"
                aria-label="Request headers"
                placeholder="Key: Value per line"
                bind:value={headersText}
                onkeydown={handleSendShortcut}></textarea>
            {:else if reqTab === 'body'}
              <UiCodeEditor
                ariaLabel="Request body"
                lang={reqBodyLang}
                placeholder="Request payload (Ctrl+Enter to send)"
                bind:value={reqBody}
                onRun={() => {
                  if (!sending) void sendReq();
                }}
              />
              {#if jsonHintErr}
                <div class="inline-banner err">{jsonHintErr}</div>
              {/if}
            {:else}
              <div class="wb-pane-body stack">
                <div class="form-grid-2">
                  <UiFormField label="Auth type" forId="http-auth-type">
                    <UiSelect
                      id="http-auth-type"
                      fullWidth
                      ariaLabel="Auth type"
                      items={AUTH_OPTIONS}
                      value={authType}
                      onValueChange={(v) => (authType = v as 'none' | 'bearer' | 'basic' | 'api-key')}
                    />
                  </UiFormField>
                  <UiFormField label="Timeout (seconds)" forId="http-timeout">
                    <input
                      id="http-timeout"
                      class="ui-input mono"
                      type="number"
                      min="1"
                      max="300"
                      bind:value={timeoutSec}
                    />
                  </UiFormField>
                  {#if authType === 'basic'}
                    <UiFormField label="Username" forId="http-auth-user">
                      <input id="http-auth-user" class="ui-input" placeholder="Username" bind:value={authUser} />
                    </UiFormField>
                  {/if}
                  {#if authType === 'api-key'}
                    <UiFormField label="Header name" forId="http-auth-hdr">
                      <input id="http-auth-hdr" class="ui-input mono" placeholder="X-Api-Key" bind:value={authHeader} />
                    </UiFormField>
                  {/if}
                  {#if authType !== 'none'}
                    <div class="span-2">
                      <UiFormField
                        label={authType === 'bearer' ? 'Bearer token' : 'Secret / password'}
                        forId="http-auth-secret"
                      >
                        <input
                          id="http-auth-secret"
                          class="ui-input mono"
                          type="password"
                          placeholder={authType === 'bearer' ? 'Bearer token' : 'Secret / password'}
                          bind:value={authToken}
                        />
                      </UiFormField>
                    </div>
                  {/if}
                </div>
              </div>
            {/if}
          </section>
        {/snippet}

        {#snippet second()}
          <section class="wb-pane http-pane">
            {#if !resp}
              <UiEmptyState
                centered
                icon="send"
                title="No response yet"
                description="Send a request to inspect status, timing, headers, and body."
              />
            {:else}
              <div class="wb-pane-head tabs-head">
                <div class="row-gap min-w-0">
                  <UiTabs
                    variant="underline"
                    size="sm"
                    ariaLabel="Response view"
                    items={respTabs}
                    value={respTab}
                    onValueChange={(v) => (respTab = v as 'body' | 'headers')}
                  />
                  <span class="mono status-label tone-{statusTone(resp.status)}">{formatStatusLabel(resp)}</span>
                  <span class="mono muted resp-meta">{resp.durationMs} ms · {formatBytes(resp.body)}</span>
                </div>
                <div class="row-gap-sm">
                  {#if respTab === 'body'}
                    <UiButton size="sm" variant="ghost" onclick={() => formatRespBody('pretty')}>Pretty</UiButton>
                    <UiButton size="sm" variant="ghost" onclick={() => formatRespBody('minify')}>Minify</UiButton>
                    {#if respTruncated}
                      <UiButton size="sm" variant="ghost" onclick={() => (respShowFull = !respShowFull)}>
                        {respShowFull ? 'Preview' : 'Full'}
                      </UiButton>
                    {/if}
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="copy"
                      title="Copy body"
                      ariaLabel="Copy response body"
                      onclick={() => resp && safeCopy(respActiveBody, 'Copied response body')}
                    />
                  {:else}
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="copy"
                      title="Copy headers"
                      ariaLabel="Copy response headers"
                      onclick={() => resp && safeCopy(headersToText(resp.headers), 'Copied response headers')}
                    />
                  {/if}
                </div>
              </div>

              {#if respTab === 'body'}
                <UiCodeEditor value={respPreview} lang={respBodyLang} readOnly ariaLabel="Response body" />
              {:else}
                <div class="http-hdr-scroll">
                  {#if respHeadersList.length === 0}
                    <div class="empty-note muted">No response headers.</div>
                  {:else}
                    {#each respHeadersList as [k, v] (k)}
                      <div class="kv-row mono hdr-line">
                        <span class="hdr-key">{k}</span>
                        <span class="hdr-val">{v}</span>
                      </div>
                    {/each}
                  {/if}
                </div>
              {/if}
            {/if}
          </section>
        {/snippet}
      </UiSplitPane>
    {:else if activeMode === 'graphql' || activeMode === 'ws' || activeMode === 'sse'}
      <HttpRealtimePanel mode={activeMode} {onLog} />
    {:else}
      {#if whRunning}
        <div class="inline-banner ok">
          <span class="mono truncate">Listening at http://127.0.0.1:{whPort}/</span>
          <UiButton
            size="sm"
            icon="copy"
            onclick={() => safeCopy(`http://127.0.0.1:${whPort}/`, 'Copied listener URL')}
          >
            Copy URL
          </UiButton>
        </div>
      {/if}

      {#if whErr}
        <div class="inline-banner err" role="alert">
          <span class="err-text">{whErr}</span>
          <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (whErr = '')} />
        </div>
      {/if}

      <UiSplitPane
        storageKey="httpWhSplit"
        defaultSize={300}
        minFirst={210}
        maxFirst={460}
        minSecond={300}
        ariaLabel="Resize webhook events sidebar"
      >
        {#snippet first()}
          <aside class="wb-sidebar http-pane">
            <div class="wb-sidebar-head">
              <span class="sidebar-title">Captured</span>
              <span class="mono muted sidebar-count">{whEvents.length}</span>
            </div>
            <div class="wb-sidebar-list">
              {#if whEvents.length === 0}
                <UiEmptyState
                  centered
                  icon="zap"
                  title={whRunning ? 'Waiting for webhooks' : 'Listener stopped'}
                  description={whRunning
                    ? `POST or GET http://127.0.0.1:${whPort}/`
                    : 'Start listening to capture inbound callbacks.'}
                >
                  {#snippet action()}
                    {#if !whRunning}
                      <UiButton size="sm" variant="primary" icon="play" disabled={whBusy} onclick={toggleWH}>
                        Listen
                      </UiButton>
                    {/if}
                  {/snippet}
                </UiEmptyState>
              {:else}
                {#each whEvents as ev (ev.id)}
                  <button
                    class="list-row wh-row"
                    class:sel-row={whSelected?.id === ev.id}
                    type="button"
                    onclick={() => selectWebhook(ev)}
                  >
                    <span class="mono method-tag tone-{methodBadgeTone(ev.method)}">{ev.method}</span>
                    <span class="mono wh-path" title={ev.path}>{ev.path}</span>
                    <span class="mono muted wh-time">{ev.time}</span>
                  </button>
                {/each}
              {/if}
            </div>
          </aside>
        {/snippet}

        {#snippet second()}
          <section class="wb-pane http-pane">
            {#if !whSelected}
              <UiEmptyState
                centered
                icon="http"
                title="No webhook selected"
                description="Select a captured event on the left to inspect or replay it."
              />
            {:else}
              <UiSplitPane
                direction="vertical"
                storageKey="httpWhDetailSplit"
                defaultSize={280}
                minFirst={120}
                maxFirst={560}
                minSecond={120}
                ariaLabel="Resize webhook payload and replay panes"
              >
                {#snippet first()}
                  <div class="wb-pane http-pane">
                    <div class="wb-pane-head tabs-head">
                      <UiTabs
                        variant="underline"
                        size="sm"
                        ariaLabel="Webhook payload view"
                        items={whTabs}
                        value={whTab}
                        onValueChange={(v) => (whTab = v as 'body' | 'headers')}
                      />
                      <div class="row-gap-sm">
                        {#if whTab === 'body'}
                          <UiButton size="sm" variant="ghost" onclick={() => formatWhBody('pretty')}>Pretty</UiButton>
                          <UiButton size="sm" variant="ghost" onclick={() => formatWhBody('minify')}>Minify</UiButton>
                          {#if whTruncated}
                            <UiButton size="sm" variant="ghost" onclick={() => (whShowFullBody = !whShowFullBody)}>
                              {whShowFullBody ? 'Preview' : 'Full'}
                            </UiButton>
                          {/if}
                          <UiButton
                            variant="icon"
                            size="sm"
                            icon="copy"
                            title="Copy body"
                            ariaLabel="Copy webhook body"
                            onclick={() => whSelected && safeCopy(whActiveBody, 'Copied webhook body')}
                          />
                        {:else}
                          <UiButton
                            variant="icon"
                            size="sm"
                            icon="copy"
                            title="Copy headers"
                            ariaLabel="Copy webhook headers"
                            onclick={() =>
                              whSelected && safeCopy(headersToText(whSelected.headers), 'Copied webhook headers')}
                          />
                        {/if}
                      </div>
                    </div>
                    {#if whTab === 'body'}
                      <UiCodeEditor value={whPreview} lang={whBodyLang} readOnly ariaLabel="Webhook body" />
                    {:else}
                      <div class="http-hdr-scroll">
                        {#if whHeadersList.length === 0}
                          <div class="empty-note muted">No captured headers.</div>
                        {:else}
                          {#each whHeadersList as [k, v] (k)}
                            <div class="kv-row mono hdr-line">
                              <span class="hdr-key">{k}</span>
                              <span class="hdr-val">{v}</span>
                            </div>
                          {/each}
                        {/if}
                      </div>
                    {/if}
                  </div>
                {/snippet}

                {#snippet second()}
                  <div class="wb-pane http-pane">
                    <div class="http-req-bar replay-bar">
                      <input
                        class="ui-input mono flex-1"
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
                      <UiButton
                        variant="primary"
                        size="sm"
                        icon="refresh"
                        disabled={replaying}
                        loading={replaying}
                        onclick={requestReplay}
                      >
                        {replaying ? 'Replaying…' : 'Replay'}
                      </UiButton>
                    </div>
                    {#if replayErr}
                      <div class="inline-banner err">{replayErr}</div>
                    {/if}
                    {#if replayResp}
                      <div class="wb-pane-head tabs-head">
                        <div class="row-gap min-w-0">
                          <UiTabs
                            variant="underline"
                            size="sm"
                            ariaLabel="Replay response view"
                            items={replayTabs}
                            value={replayTab}
                            onValueChange={(v) => (replayTab = v as 'body' | 'headers')}
                          />
                          <span class="mono status-label tone-{statusTone(replayResp.status)}">
                            {formatStatusLabel(replayResp)}
                          </span>
                          <span class="mono muted resp-meta">
                            {replayResp.durationMs} ms · {formatBytes(replayResp.body)}
                          </span>
                        </div>
                      </div>
                      {#if replayTab === 'body'}
                        <UiCodeEditor
                          value={replayResp.body || '(empty body)'}
                          lang={replayBodyLang}
                          readOnly
                          ariaLabel="Replay response body"
                        />
                      {:else}
                        <div class="http-hdr-scroll">
                          {#each replayHeadersList as [k, v] (k)}
                            <div class="kv-row mono hdr-line">
                              <span class="hdr-key">{k}</span>
                              <span class="hdr-val">{v}</span>
                            </div>
                          {/each}
                        </div>
                      {/if}
                    {:else}
                      <UiEmptyState
                        centered
                        icon="refresh"
                        title="Replay payload"
                        description="Forward this webhook to a local or staging endpoint."
                      />
                    {/if}
                  </div>
                {/snippet}
              </UiSplitPane>
            {/if}
          </section>
        {/snippet}
      </UiSplitPane>
    {/if}
  </div>
</div>

<HttpRulesDialog {importOpen} onCloseImport={() => (importOpen = false)} onImported={() => {}} {onLog} />

<UiDialog
  open={pasteCurlOpen}
  onClose={() => (pasteCurlOpen = false)}
  title="Paste cURL"
  level="modal"
  width="560px"
  initialFocus="textarea"
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      applyPasteCurl();
    }}
  >
    <textarea
      class="ui-textarea mono curl-ta"
      aria-label="cURL command text"
      placeholder={'curl -X POST https://myapp.test/api -H "Content-Type: application/json" -d \'{"ok":true}\''}
      bind:value={pasteCurlText}></textarea>
    {#if pasteCurlErr}<div class="field-error" role="alert">{pasteCurlErr}</div>{/if}
    <div class="form-actions">
      <UiButton onclick={() => (pasteCurlOpen = false)}>Cancel</UiButton>
      <UiButton variant="primary" type="submit">Import cURL</UiButton>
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
  .http-req-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .replay-bar {
    border-top: 1px solid var(--border);
  }
  :global(.site-origin-select) {
    max-width: 170px;
  }
  :global(.http-method-select) {
    min-width: 98px;
    font-weight: 700;
    flex: none;
  }
  :global(.http-method-select.method-get .ui-select-label),
  :global(.http-method-select.method-head .ui-select-label) {
    color: var(--teal);
  }
  :global(.http-method-select.method-post .ui-select-label),
  :global(.http-method-select.method-put .ui-select-label),
  :global(.http-method-select.method-patch .ui-select-label) {
    color: var(--accent);
  }
  :global(.http-method-select.method-delete .ui-select-label) {
    color: var(--red);
  }
  .port-in {
    width: 74px;
    height: var(--input-h-sm);
    padding: 0 8px;
    font-size: 0.8571rem;
  }
  .http-pane {
    height: 100%;
  }
  .tabs-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .head-hint {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .http-editor {
    flex: 1;
    min-height: 0;
    width: 100%;
    border: none;
    margin: 0;
    padding: 12px 14px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.5;
    resize: none;
  }
  .http-editor:focus-visible {
    outline: none;
  }
  .http-hdr-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 4px 14px;
    background: var(--bg-deep);
  }
  .hdr-line {
    display: grid;
    grid-template-columns: minmax(110px, 32%) minmax(0, 1fr);
    gap: 10px;
    align-items: start;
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
  .status-label {
    font-size: 0.8571rem;
    font-weight: 600;
    white-space: nowrap;
  }
  .status-label.tone-ok,
  .method-tag.tone-ok {
    color: var(--teal);
  }
  .status-label.tone-warn,
  .method-tag.tone-warn {
    color: var(--accent);
  }
  .status-label.tone-red,
  .method-tag.tone-red {
    color: var(--red);
  }
  .method-tag.tone-off {
    color: var(--text-2);
  }
  .resp-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
  .empty-note {
    padding: 12px 0;
    font-size: 0.8571rem;
  }
  .span-2 {
    grid-column: 1 / -1;
  }
  .sidebar-title {
    font-size: 0.7857rem;
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--muted);
  }
  .sidebar-count {
    font-size: 0.7857rem;
  }
  .wh-row {
    width: 100%;
    text-align: left;
    gap: 8px;
    padding: 7px 10px;
    cursor: pointer;
  }
  .method-tag {
    font-size: 0.7857rem;
    font-weight: 700;
    min-width: 44px;
    flex: none;
  }
  .wh-path {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .wh-time {
    flex: none;
    white-space: nowrap;
    font-size: 0.7857rem;
  }
  .curl-ta {
    width: 100%;
    min-height: 120px;
    font-size: 0.8571rem;
    resize: vertical;
  }
</style>
