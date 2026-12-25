<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiEmptyState, UiSelect, UiSplitPane, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import HttpTrafficDetailPane from './HttpTrafficDetailPane.svelte';
  import { httpApi, type CapturedExchange } from '../../modules/http/api';
  import { isDesktop } from '../../lib/invoke';
  import type { Site } from '../../lib/types';
  import { methodBadgeTone, sanitizeURLsInText, statusTone } from './httpHelpers';

  interface Props {
    sites: Site[];
    onReplay: (ex: CapturedExchange) => void;
    onSafeCopy: (text: string, okMsg: string) => void;
    onAssertionSaved?: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { sites, onReplay, onSafeCopy, onAssertionSaved, onLog }: Props = $props();

  const METHOD_FILTERS: UiSelectItem[] = [
    { value: 'all', label: 'All methods' },
    { value: 'GET', label: 'GET' },
    { value: 'POST', label: 'POST' },
    { value: 'PUT', label: 'PUT' },
    { value: 'PATCH', label: 'PATCH' },
    { value: 'DELETE', label: 'DELETE' },
  ];
  const STATUS_FILTERS: UiSelectItem[] = [
    { value: 'all', label: 'All status' },
    { value: '2xx', label: '2xx' },
    { value: '3xx', label: '3xx' },
    { value: '4xx', label: '4xx' },
    { value: '5xx', label: '5xx' },
    { value: 'err', label: 'Error' },
  ];

  let targetURL = $state('http://127.0.0.1:8000');
  let targetSeeded = false;
  let running = $state(false);
  let listenAddr = $state('');
  let activeTarget = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let exchanges = $state.raw<CapturedExchange[]>([]);
  let selectedId = $state('');
  let searchQuery = $state('');
  let methodFilter = $state('all');
  let statusFilter = $state('all');

  let refreshSeq = 0;
  let offTrafficCaptured: (() => void) | null = null;

  const filteredExchanges = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    return exchanges.filter((ex) => {
      if (methodFilter !== 'all' && ex.method.toUpperCase() !== methodFilter) return false;
      if (statusFilter === '2xx' && (ex.statusCode < 200 || ex.statusCode >= 300)) return false;
      if (statusFilter === '3xx' && (ex.statusCode < 300 || ex.statusCode >= 400)) return false;
      if (statusFilter === '4xx' && (ex.statusCode < 400 || ex.statusCode >= 500)) return false;
      if (statusFilter === '5xx' && (ex.statusCode < 500 || ex.statusCode >= 600)) return false;
      if (statusFilter === 'err' && ex.statusCode !== 0 && ex.statusCode < 400) return false;
      if (
        q &&
        !ex.url.toLowerCase().includes(q) &&
        !ex.host.toLowerCase().includes(q) &&
        !ex.method.toLowerCase().includes(q)
      ) {
        return false;
      }
      return true;
    });
  });

  const selected = $derived(exchanges.find((ex) => ex.id === selectedId) ?? null);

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
  {#if running && listenAddr}
    <button
      type="button"
      class="proxy-url-chip mono"
      title={`Copy http://${listenAddr}/ (proxying ${activeTarget})`}
      onclick={() => onSafeCopy(`http://${listenAddr}/`, 'Copied traffic proxy URL')}
    >
      http://{listenAddr}
    </button>
  {/if}
  <UiButton
    size="sm"
    variant={!running && !selected ? 'primary' : 'default'}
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

{#if errMsg}
  <div class="inline-banner err" role="alert">
    <span class="err-text">{errMsg}</span>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
  </div>
{/if}

<UiSplitPane
  storageKey="httpTrafficSplit"
  defaultSize={330}
  minFirst={230}
  maxFirst={520}
  minSecond={300}
  ariaLabel="Resize captured traffic list"
>
  {#snippet first()}
    <aside class="wb-sidebar traffic-pane">
      <div class="wb-sidebar-head">
        <span class="sidebar-title">Captured</span>
        <span class="mono muted sidebar-count">{filteredExchanges.length}/{exchanges.length}</span>
      </div>
      <div class="traffic-filters">
        <input
          class="ui-input sm-in flex-1"
          type="text"
          aria-label="Search captured traffic"
          placeholder="Filter URL or host…"
          bind:value={searchQuery}
        />
        <UiSelect
          compact
          ariaLabel="Filter method"
          items={METHOD_FILTERS}
          value={methodFilter}
          onValueChange={(v) => (methodFilter = v)}
        />
        <UiSelect
          compact
          ariaLabel="Filter status"
          items={STATUS_FILTERS}
          value={statusFilter}
          onValueChange={(v) => (statusFilter = v)}
        />
      </div>
      <div class="wb-sidebar-list">
        {#if filteredExchanges.length === 0}
          <UiEmptyState
            centered
            icon="activity"
            title={exchanges.length > 0
              ? 'No matching requests'
              : running
                ? 'Waiting for traffic'
                : 'Traffic proxy stopped'}
            description={exchanges.length > 0
              ? 'Clear or adjust the search, method, or status filters above.'
              : running
                ? `Send requests to http://${listenAddr}/ to inspect them.`
                : 'Start the opt-in loopback proxy to inspect local requests.'}
          />
        {:else}
          {#each filteredExchanges as ex (ex.id)}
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
    <HttpTrafficDetailPane {sites} {selected} {onReplay} {onSafeCopy} {onAssertionSaved} {onLog} />
  {/snippet}
</UiSplitPane>

<style>
  .traffic-controls {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .proxy-url-chip {
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    color: var(--teal);
    padding: 2px 8px;
    font-size: 0.7857rem;
    cursor: pointer;
    flex: none;
  }
  .proxy-url-chip:hover {
    border-color: var(--accent-border);
  }
  .traffic-filters {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
    min-width: 0;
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
  .tx-path {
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
