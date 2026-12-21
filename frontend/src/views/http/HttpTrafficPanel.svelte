<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiSplitPane,
    UiStatusDot,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import { httpApi, type CapturedExchange } from '../../modules/http/api';
  import { isDesktop } from '../../lib/invoke';
  import type { Site } from '../../lib/types';
  import {
    detectBodyLang,
    formatBytes,
    getHeaderValue,
    headerEntries,
    methodBadgeTone,
    sanitizeURLsInText,
    statusTone,
  } from './httpHelpers';

  interface Props {
    sites: Site[];
    onReplay: (ex: CapturedExchange) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { sites, onReplay, onLog }: Props = $props();

  let targetURL = $state('http://127.0.0.1:8000');
  let targetSeeded = false;
  let running = $state(false);
  let listenAddr = $state('');
  let activeTarget = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let exchanges = $state.raw<CapturedExchange[]>([]);
  let selectedId = $state('');
  let detailPane = $state<'req' | 'resp'>('resp');
  let detailSub = $state<'body' | 'headers'>('body');

  let refreshSeq = 0;
  let offTrafficCaptured: (() => void) | null = null;

  const selected = $derived(exchanges.find((ex) => ex.id === selectedId) ?? null);
  const reqHeadersList = $derived(headerEntries(selected?.reqHeaders));
  const respHeadersList = $derived(headerEntries(selected?.respHeaders));
  const activeHeaders = $derived(detailPane === 'req' ? reqHeadersList : respHeadersList);
  const activeBody = $derived((detailPane === 'req' ? selected?.reqBody : selected?.respBody) ?? '');
  const activeContentType = $derived(
    getHeaderValue(detailPane === 'req' ? selected?.reqHeaders : selected?.respHeaders, 'content-type'),
  );
  const activeLang = $derived<CodeEditorLang>(detectBodyLang(activeBody, activeContentType));

  const paneTabs = $derived<UiTabItem[]>([
    { id: 'resp', label: 'Response' },
    { id: 'req', label: 'Request' },
  ]);

  const subTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: activeHeaders.length },
  ]);

  $effect(() => {
    if (!targetSeeded && sites.length > 0 && targetURL === 'http://127.0.0.1:8000') {
      targetURL = `${sites[0].tlsEnabled ? 'https' : 'http'}://${sites[0].domain}`;
      targetSeeded = true;
    }
  });

  function handleTrafficPushed(payload: unknown) {
    const ex = payload as Partial<CapturedExchange> | null;
    if (ex && typeof ex.id === 'string' && ex.id) {
      const next: CapturedExchange = {
        id: ex.id,
        method: ex.method ?? 'GET',
        url: ex.url ?? '',
        host: ex.host ?? '',
        statusCode: ex.statusCode ?? 0,
        durationMs: ex.durationMs ?? 0,
        reqHeaders: ex.reqHeaders ?? {},
        reqBody: ex.reqBody ?? '',
        respHeaders: ex.respHeaders ?? {},
        respBody: ex.respBody ?? '',
        capturedAt: ex.capturedAt ?? new Date().toISOString(),
        truncated: Boolean(ex.truncated),
      };
      exchanges = [next, ...exchanges.filter((item) => item.id !== next.id)].slice(0, 200);
      return;
    }
    if (running && !busy) void refresh(true);
  }

  function shortPath(raw: string): string {
    try {
      const u = new URL(raw);
      return `${u.pathname}${u.search}`;
    } catch {
      return raw;
    }
  }

  async function refresh(silent = false, preserveErr = false) {
    const seq = ++refreshSeq;
    if (!silent) busy = true;
    try {
      const [st, list] = await Promise.all([httpApi.trafficProxyStatus(), httpApi.listCapturedTraffic(200)]);
      if (seq !== refreshSeq) return;
      running = st.running;
      listenAddr = st.listenAddr;
      activeTarget = st.targetUrl;
      exchanges = list;
      if (selectedId && !list.some((ex) => ex.id === selectedId)) {
        selectedId = list[0]?.id ?? '';
      }
      if (!preserveErr) errMsg = '';
    } catch (err) {
      if (seq !== refreshSeq) return;
      errMsg = sanitizeURLsInText(String(err));
      onLog('traffic', 'err', errMsg);
    } finally {
      if (seq === refreshSeq && !silent) busy = false;
    }
  }

  async function toggleProxy() {
    if (busy) return;
    errMsg = '';
    const trimmed = targetURL.trim();
    if (!running && !trimmed) {
      errMsg = 'Enter a local loopback or *.test target URL.';
      return;
    }
    busy = true;
    let hadErr = false;
    try {
      if (running) {
        await httpApi.stopTrafficProxy();
        onLog('traffic', 'info', 'Stopped traffic proxy');
      } else {
        const st = await httpApi.startTrafficProxy(trimmed);
        running = st.running;
        listenAddr = st.listenAddr;
        activeTarget = st.targetUrl;
        onLog('traffic', 'ok', `Traffic proxy listening on http://${st.listenAddr}`);
      }
    } catch (err) {
      hadErr = true;
      errMsg = sanitizeURLsInText(String(err));
      onLog('traffic', 'err', errMsg);
    } finally {
      busy = false;
    }
    await refresh(false, hadErr);
  }

  async function clearAll() {
    if (busy || exchanges.length === 0) return;
    busy = true;
    errMsg = '';
    try {
      await httpApi.clearCapturedTraffic();
      exchanges = [];
      selectedId = '';
      onLog('traffic', 'ok', 'Cleared captured HTTP traffic');
    } catch (err) {
      errMsg = sanitizeURLsInText(String(err));
      onLog('traffic', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    void refresh();
    if (isDesktop('HTTPAPI')) {
      offTrafficCaptured = Events.On('http:traffic-captured', (event) => {
        handleTrafficPushed(event.data);
      });
    }
  });

  onDestroy(() => {
    offTrafficCaptured?.();
    offTrafficCaptured = null;
  });
</script>

<div class="traffic-controls">
  <UiStatusDot tone={running ? 'ok' : 'off'} title={running ? 'Proxy running' : 'Proxy stopped'} />
  <input
    class="ui-input mono flex-1"
    type="text"
    aria-label="Traffic proxy target URL"
    placeholder="http://127.0.0.1:8000"
    bind:value={targetURL}
    disabled={running || busy}
    onkeydown={(e) => {
      if (e.key === 'Enter' && !running && !busy) void toggleProxy();
    }}
  />
  <UiButton
    size="sm"
    variant={running ? 'default' : 'primary'}
    icon={running ? 'stop' : 'play'}
    disabled={busy}
    onclick={toggleProxy}
  >
    {running ? 'Stop' : 'Start proxy'}
  </UiButton>
  <UiButton
    variant="icon"
    size="sm"
    icon="refresh"
    disabled={busy}
    title="Refresh traffic"
    ariaLabel="Refresh traffic"
    onclick={() => refresh(false)}
  />
  <UiButton size="sm" variant="ghost" icon="trash" disabled={busy || exchanges.length === 0} onclick={clearAll}>
    Clear
  </UiButton>
</div>

{#if running && listenAddr}
  <div class="inline-banner ok">
    <span class="mono truncate">Proxy http://{listenAddr} → {activeTarget}</span>
    <span class="muted banner-note">Loopback / *.test only · secrets redacted</span>
  </div>
{/if}

{#if errMsg}
  <div class="inline-banner err" role="alert">
    <span class="err-text">{errMsg}</span>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
  </div>
{/if}

<UiSplitPane
  storageKey="httpTrafficSplit"
  defaultSize={330}
  minFirst={220}
  maxFirst={520}
  minSecond={300}
  ariaLabel="Resize captured traffic list"
>
  {#snippet first()}
    <aside class="wb-sidebar traffic-pane">
      <div class="wb-sidebar-head">
        <span class="sidebar-title">Captured</span>
        <span class="mono muted sidebar-count">{exchanges.length}</span>
      </div>
      <div class="wb-sidebar-list">
        {#if exchanges.length === 0}
          <UiEmptyState
            centered
            icon="activity"
            title={running ? 'Waiting for traffic' : 'Traffic proxy stopped'}
            description={running
              ? `Send requests to http://${listenAddr}/ to inspect them.`
              : 'Start the opt-in loopback proxy to inspect local requests.'}
          />
        {:else}
          {#each exchanges as ex (ex.id)}
            <button
              type="button"
              class="list-row tx-row"
              class:sel-row={selectedId === ex.id}
              onclick={() => (selectedId = ex.id)}
            >
              <span class="mono method-tag tone-{methodBadgeTone(ex.method)}">{ex.method}</span>
              <span class="mono tx-path" title={ex.url}>{shortPath(ex.url)}</span>
              <span class="mono status-pill tone-{statusTone(ex.statusCode)}">{ex.statusCode || 'ERR'}</span>
              <span class="mono muted tx-ms">{ex.durationMs} ms</span>
            </button>
          {/each}
        {/if}
      </div>
    </aside>
  {/snippet}

  {#snippet second()}
    <section class="wb-pane traffic-pane">
      {#if !selected}
        <UiEmptyState
          centered
          icon="http"
          title="No exchange selected"
          description="Pick a captured request to inspect redacted headers, body, and latency."
        />
      {:else}
        <div class="tx-head">
          <div class="tx-summary min-w-0">
            <span class="mono method-tag tone-{methodBadgeTone(selected.method)}">{selected.method}</span>
            <span class="mono tx-url" title={selected.url}>{selected.url}</span>
            <span class="mono status-pill tone-{statusTone(selected.statusCode)}">{selected.statusCode || 'ERR'}</span>
            <span class="mono muted tx-ms">{selected.durationMs} ms</span>
          </div>
          <UiButton size="sm" variant="primary" icon="send" onclick={() => onReplay(selected)}>
            Replay in HTTP Client
          </UiButton>
        </div>

        {#if selected.truncated}
          <div class="inline-banner warn">Body preview truncated at 256 KiB.</div>
        {/if}

        <div class="wb-pane-head tabs-head">
          <div class="row-gap">
            <UiTabs
              variant="underline"
              size="sm"
              ariaLabel="Exchange direction"
              items={paneTabs}
              value={detailPane}
              onValueChange={(v) => (detailPane = v as 'req' | 'resp')}
            />
            <UiTabs
              variant="segmented"
              size="sm"
              ariaLabel="Exchange section"
              items={subTabs}
              value={detailSub}
              onValueChange={(v) => (detailSub = v as 'body' | 'headers')}
            />
          </div>
          {#if detailSub === 'body'}
            <span class="mono muted tx-ms">{formatBytes(activeBody)}</span>
          {:else}
            <span class="mono muted tx-ms">{activeHeaders.length} headers</span>
          {/if}
        </div>

        {#if detailSub === 'body'}
          <UiCodeEditor
            value={activeBody || '(empty body)'}
            lang={activeLang}
            readOnly
            ariaLabel={detailPane === 'req' ? 'Captured request body' : 'Captured response body'}
          />
        {:else}
          <HttpHeadersList headers={activeHeaders} emptyText="No captured headers." />
        {/if}
      {/if}
    </section>
  {/snippet}
</UiSplitPane>

<style>
  .traffic-controls {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .banner-note {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .traffic-pane {
    height: 100%;
  }
  .sidebar-title,
  .sidebar-count {
    font-size: 0.7857rem;
  }
  .sidebar-title {
    font-weight: 600;
    color: var(--muted);
  }
  .tx-row {
    width: 100%;
    text-align: left;
    gap: 8px;
    padding: 7px 10px;
    cursor: pointer;
  }
  .tx-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .tx-summary {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 1;
  }
  .tabs-head {
    padding: 0 12px 0 0;
    gap: 8px;
    min-height: 36px;
  }
  .method-tag {
    font-size: 0.7857rem;
    font-weight: 700;
    min-width: 44px;
    flex: none;
  }
  .status-pill {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .method-tag.tone-ok,
  .status-pill.tone-ok {
    color: var(--teal);
  }
  .method-tag.tone-warn,
  .status-pill.tone-warn {
    color: var(--accent);
  }
  .method-tag.tone-red,
  .status-pill.tone-red {
    color: var(--red);
  }
  .method-tag.tone-off {
    color: var(--text-2);
  }
  .tx-path,
  .tx-url {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .tx-ms {
    flex: none;
    white-space: nowrap;
    font-size: 0.7857rem;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
</style>
