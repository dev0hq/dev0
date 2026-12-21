<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import HttpRealtimePanel from './http/HttpRealtimePanel.svelte';
  import HttpRulesDialog from './http/HttpRulesDialog.svelte';
  import HttpClientPane from './http/HttpClientPane.svelte';
  import HttpWebhooksPane from './http/HttpWebhooksPane.svelte';
  import HttpPasteCurlDialog from './http/HttpPasteCurlDialog.svelte';
  import HttpTrafficPanel from './http/HttpTrafficPanel.svelte';
  import { httpApi, type CapturedExchange } from '../modules/http/api';
  import {
    UiButton,
    UiDropdownMenu,
    UiSelect,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../components/ui';
  import { copyText } from '../lib/ui';
  import { isDesktop } from '../lib/invoke';
  import type { HTTPResponseSpec, Site, WebhookEvent } from '../lib/types';
  import {
    ALLOWED_METHODS,
    buildCurlCommand,
    headersToText,
    parseHeaders,
    sanitizeLogURL,
    sanitizeURLsInText,
    type HttpAuthType,
    type HttpWorkspaceMode,
    type ParsedCurl,
  } from './http/httpHelpers';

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

  let { sites, prefill = null, onLog }: Props = $props();
  let activeMode = $state<HttpWorkspaceMode | 'traffic'>('client');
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
  let authType = $state<HttpAuthType>('none');
  let authUser = $state('');
  let authToken = $state('');
  let authHeader = $state('X-Api-Key');
  let errMsg = $state('');
  let jsonHintErr = $state('');
  let pasteCurlOpen = $state(false);

  let whPort = $state(4040);
  let whRunning = $state(false);
  let whBusy = $state(false);
  let whErr = $state('');
  let whEvents = $state.raw<WebhookEvent[]>([]);
  let clearConfirmOpen = $state(false);
  let clearSeq = $state(0);

  let whRefreshSeq = 0;
  let lastPrefillSeq = 0;
  let offWebhookEvent: (() => void) | null = null;

  const modeTabs = $derived<UiTabItem[]>([
    { id: 'client', label: 'HTTP', icon: 'send' },
    { id: 'graphql', label: 'GraphQL', icon: 'code' },
    { id: 'ws', label: 'WS', icon: 'activity' },
    { id: 'sse', label: 'SSE', icon: 'activity' },
    { id: 'webhooks', label: 'Webhooks', icon: 'zap', count: whEvents.length || undefined },
    { id: 'traffic', label: 'Traffic', icon: 'activity' },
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

  function handleWebhookPushed(payload: unknown) {
    const ev = payload as Partial<WebhookEvent> | null;
    if (ev && typeof ev.id === 'string' && ev.id) {
      const nextEv: WebhookEvent = {
        id: ev.id,
        time: ev.time ?? new Date().toISOString(),
        method: ev.method ?? 'POST',
        path: ev.path ?? '/',
        headers: ev.headers ?? {},
        body: ev.body ?? '',
        hmacValid: ev.hmacValid,
      };
      whEvents = [nextEv, ...whEvents.filter((item) => item.id !== nextEv.id)].slice(0, 100);
      if (ev.headers !== undefined && ev.body !== undefined) {
        return;
      }
    }
    if (whRunning && !whBusy) void refreshWH(true);
  }

  function handleVisibilityChange() {
    if (!document.hidden && whRunning && !whBusy) {
      void refreshWH(true);
    }
  }

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    onLog('http', ok ? 'ok' : 'warn', ok ? okMsg : 'Clipboard write failed — copy manually.');
  }

  function copyAsCurl() {
    void safeCopy(buildCurlCommand(method, url, headersText, reqBody), 'Copied request as cURL');
  }

  function replayTraffic(ex: CapturedExchange) {
    if (ALLOWED_METHODS.has(ex.method.toUpperCase())) method = ex.method.toUpperCase();
    url = ex.url;
    headersText = headersToText(ex.reqHeaders);
    reqBody = ex.reqBody ?? '';
    reqTab = reqBody && method !== 'GET' && method !== 'HEAD' ? 'body' : 'headers';
    activeMode = 'client';
    errMsg = '';
    onLog('traffic', 'ok', `Loaded ${ex.method} ${sanitizeLogURL(ex.url)} into HTTP client`);
  }

  function applyPasteCurl(parsed: ParsedCurl) {
    method = parsed.method;
    url = parsed.url;
    if (parsed.headers.length > 0) headersText = parsed.headers.join('\n');
    reqBody = parsed.body;
    pasteCurlOpen = false;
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

  async function refreshWH(silent = false, preserveErr = false) {
    const seq = ++whRefreshSeq;
    if (!silent) whBusy = true;
    try {
      const snap = await httpApi.webhookSummaries();
      if (seq !== whRefreshSeq) return;
      whRunning = snap.running;
      if (snap.port) whPort = snap.port;
      whEvents = snap.events;
      if (!preserveErr) whErr = '';
    } catch (err) {
      if (seq !== whRefreshSeq) return;
      whErr = String(err);
      onLog('webhooks', 'err', whErr);
    } finally {
      if (seq === whRefreshSeq && !silent) whBusy = false;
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
    let hadErr = false;
    try {
      if (whRunning) await httpApi.stopWebhookCatcher();
      else await httpApi.startWebhookCatcher(Number(whPort));
    } catch (err) {
      hadErr = true;
      whErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', whErr);
    } finally {
      whBusy = false;
    }
    await refreshWH(false, hadErr);
  }

  async function confirmClearWH() {
    clearConfirmOpen = false;
    if (whBusy) return;
    whBusy = true;
    whErr = '';
    try {
      await httpApi.clearWebhooks();
      whEvents = [];
      clearSeq++;
      onLog('webhooks', 'ok', 'Cleared captured webhooks');
    } catch (err) {
      whErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', whErr);
    } finally {
      whBusy = false;
    }
  }

  onMount(() => {
    void refreshWH();
    document.addEventListener('visibilitychange', handleVisibilityChange);
    if (isDesktop('HTTPAPI')) {
      offWebhookEvent = Events.On('http:webhook-event', (event) => {
        handleWebhookPushed(event.data);
      });
    }
  });

  onDestroy(() => {
    offWebhookEvent?.();
    offWebhookEvent = null;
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
        onValueChange={(v) => (activeMode = v as HttpWorkspaceMode | 'traffic')}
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
        <UiButton size="sm" variant="ghost" icon="upload" onclick={() => (pasteCurlOpen = true)}>Paste cURL</UiButton>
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
      <HttpClientPane
        {method}
        {url}
        {headersText}
        {reqBody}
        {reqTab}
        {resp}
        {respTab}
        {respShowFull}
        {respFormatted}
        {sending}
        {timeoutSec}
        {authType}
        {authUser}
        {authToken}
        {authHeader}
        {errMsg}
        {jsonHintErr}
        onMethodChange={handleMethodChange}
        onUrlChange={(v) => (url = v)}
        onHeadersTextChange={(v) => (headersText = v)}
        onReqBodyChange={(v) => (reqBody = v)}
        onReqTabChange={(v) => (reqTab = v)}
        onRespTabChange={(v) => (respTab = v)}
        onRespShowFullToggle={() => (respShowFull = !respShowFull)}
        onRespFormattedChange={(v) => (respFormatted = v)}
        onTimeoutSecChange={(v) => (timeoutSec = v)}
        onAuthTypeChange={(v) => (authType = v)}
        onAuthUserChange={(v) => (authUser = v)}
        onAuthTokenChange={(v) => (authToken = v)}
        onAuthHeaderChange={(v) => (authHeader = v)}
        onErrMsgChange={(v) => (errMsg = v)}
        onJsonHintErrChange={(v) => (jsonHintErr = v)}
        onSend={() => void sendReq()}
        onCancel={() => void cancelReq()}
        onSafeCopy={(text, msg) => void safeCopy(text, msg)}
      />
    {:else if activeMode === 'graphql' || activeMode === 'ws' || activeMode === 'sse'}
      <HttpRealtimePanel mode={activeMode} {onLog} />
    {:else if activeMode === 'traffic'}
      <HttpTrafficPanel {sites} onReplay={replayTraffic} {onLog} />
    {:else}
      <HttpWebhooksPane
        {sites}
        {whPort}
        {whRunning}
        {whBusy}
        {whErr}
        {whEvents}
        {clearSeq}
        onWhErrChange={(v) => (whErr = v)}
        onToggleWH={() => void toggleWH()}
        onSafeCopy={(text, msg) => void safeCopy(text, msg)}
        {onLog}
      />
    {/if}
  </div>
</div>

<HttpRulesDialog {importOpen} onCloseImport={() => (importOpen = false)} onImported={() => {}} {onLog} />

<HttpPasteCurlDialog open={pasteCurlOpen} onClose={() => (pasteCurlOpen = false)} onApply={applyPasteCurl} />

<ConfirmModal
  open={clearConfirmOpen}
  title="Clear captured webhooks?"
  message={`Remove all ${whEvents.length} captured webhook event${whEvents.length === 1 ? '' : 's'} from memory?`}
  confirmLabel="Clear webhooks"
  danger={true}
  onCancel={() => (clearConfirmOpen = false)}
  onConfirm={confirmClearWH}
/>

<style>
  :global(.site-origin-select) {
    max-width: 170px;
  }
  .port-in {
    width: 74px;
    height: var(--input-h-sm);
    padding: 0 8px;
    font-size: 0.8571rem;
  }
</style>
