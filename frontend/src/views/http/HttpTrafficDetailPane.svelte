<script lang="ts">
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiSelect,
    UiTabs,
    type CodeEditorLang,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import HttpTrafficAssertBar from './HttpTrafficAssertBar.svelte';
  import { httpApi, type CapturedExchange } from '../../modules/http/api';
  import type { Site } from '../../lib/types';
  import {
    buildCurlCommand,
    detectBodyLang,
    formatBytes,
    getHeaderValue,
    headerEntries,
    headersToText,
    methodBadgeTone,
    sanitizeURLsInText,
    statusTone,
  } from './httpHelpers';

  interface Props {
    sites?: Site[];
    selected: CapturedExchange | null;
    onReplay: (ex: CapturedExchange) => void;
    onOpenTrace?: (exchangeId: string) => void;
    onSafeCopy: (text: string, okMsg: string) => void;
    onAssertionSaved?: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { sites = [], selected, onReplay, onOpenTrace, onSafeCopy, onAssertionSaved, onLog }: Props = $props();

  type TrafficDetailTab = 'resp-body' | 'resp-headers' | 'req-body' | 'req-headers';
  let detailTab = $state<TrafficDetailTab>('resp-body');
  let assertBarOpen = $state(false);
  let forwardOpen = $state(false);
  let forwardSiteOrigin = $state('');
  let forwarding = $state(false);
  let forwardMsg = $state('');
  let forwardIsErr = $state(false);
  let traceOpen = $state(false);
  let traceComp = $state.raw<typeof import('./RequestTraceDrawer.svelte').default | null>(null);
  let lastSelId = '';

  const localSiteItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Original URL' },
    ...sites.map((s) => {
      const origin = `${s.tlsEnabled ? 'https' : 'http'}://${s.domain}`;
      return { value: origin, label: s.domain };
    }),
  ]);

  $effect(() => {
    const id = selected?.id ?? '';
    if (id !== lastSelId) {
      lastSelId = id;
      assertBarOpen = false;
      forwardOpen = false;
      forwardMsg = '';
      forwardIsErr = false;
    }
  });

  function buildForwardTarget(ex: CapturedExchange, origin: string): string {
    if (!origin) return ex.url;
    try {
      const u = new URL(ex.url);
      return `${origin}${u.pathname}${u.search}`;
    } catch {
      return origin;
    }
  }

  async function runForwardLocal() {
    if (!selected || forwarding) return;
    forwarding = true;
    forwardMsg = '';
    forwardIsErr = false;
    const override = forwardSiteOrigin ? buildForwardTarget(selected, forwardSiteOrigin) : '';
    try {
      const resp = await httpApi.replayCapturedHTTPRequest(selected.id, override);
      forwardMsg = `Forwarded → HTTP ${resp.status} (${resp.durationMs} ms)`;
      onLog(
        'traffic',
        resp.status >= 200 && resp.status < 400 ? 'ok' : 'warn',
        `Forwarded captured ${selected.method} → ${resp.status} (${resp.durationMs} ms)`,
      );
    } catch (err) {
      forwardIsErr = true;
      forwardMsg = sanitizeURLsInText(String(err));
      onLog('traffic', 'err', forwardMsg);
    } finally {
      forwarding = false;
    }
  }

  async function openTrace() {
    if (!selected) return;
    if (onOpenTrace) {
      onOpenTrace(selected.id);
      return;
    }
    if (!traceComp) {
      const mod = await import('./RequestTraceDrawer.svelte');
      traceComp = mod.default;
    }
    traceOpen = true;
  }

  const reqHeadersList = $derived(headerEntries(selected?.reqHeaders));
  const respHeadersList = $derived(headerEntries(selected?.respHeaders));
  const isReqTab = $derived(detailTab === 'req-body' || detailTab === 'req-headers');
  const isBodyTab = $derived(detailTab === 'resp-body' || detailTab === 'req-body');
  const activeHeaders = $derived(isReqTab ? reqHeadersList : respHeadersList);
  const activeBody = $derived((isReqTab ? selected?.reqBody : selected?.respBody) ?? '');
  const activeContentType = $derived(
    getHeaderValue(isReqTab ? selected?.reqHeaders : selected?.respHeaders, 'content-type'),
  );
  const activeLang = $derived<CodeEditorLang>(detectBodyLang(activeBody, activeContentType));

  const detailTabs = $derived<UiTabItem[]>([
    { id: 'resp-body', label: 'Resp Body' },
    { id: 'resp-headers', label: 'Resp Headers', count: respHeadersList.length },
    { id: 'req-body', label: 'Req Body' },
    { id: 'req-headers', label: 'Req Headers', count: reqHeadersList.length },
  ]);

  function copySelectedCurl() {
    if (!selected) return;
    onSafeCopy(
      buildCurlCommand(selected.method, selected.url, headersToText(selected.reqHeaders), selected.reqBody ?? ''),
      'Copied captured request as cURL',
    );
  }
</script>

<section class="wb-pane traffic-pane">
  {#if !selected}
    <UiEmptyState
      centered
      icon="http"
      title="No exchange selected"
      description="Pick a captured request to inspect headers, body, and latency."
    />
  {:else}
    <div class="tx-head">
      <div class="tx-summary min-w-0">
        <span class="mono method-tag tone-{methodBadgeTone(selected.method)}">{selected.method}</span>
        <span class="mono tx-url" title={selected.url}>{selected.url}</span>
        <span class="mono status-pill tone-{statusTone(selected.statusCode)}">{selected.statusCode || 'ERR'}</span>
        <span class="mono muted tx-ms">{selected.durationMs} ms</span>
      </div>
      <div class="row-gap-sm">
        <UiButton size="sm" variant="ghost" icon="copy" onclick={copySelectedCurl}>cURL</UiButton>
        <UiButton size="sm" variant="ghost" icon="clock" onclick={() => void openTrace()}>Open trace</UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          icon="check"
          ariaPressed={assertBarOpen}
          onclick={() => (assertBarOpen = !assertBarOpen)}
        >
          Assert
        </UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          icon="external"
          ariaPressed={forwardOpen}
          onclick={() => (forwardOpen = !forwardOpen)}
        >
          Forward .test
        </UiButton>
        <UiButton
          size="sm"
          variant="primary"
          icon="send"
          title="Replay in HTTP Studio"
          onclick={() => onReplay(selected)}
        >
          Replay in Studio
        </UiButton>
      </div>
    </div>

    {#if forwardOpen}
      <div class="forward-bar">
        <span class="muted forward-lbl">Target:</span>
        <UiSelect
          compact
          ariaLabel="Forward target site"
          items={localSiteItems}
          value={forwardSiteOrigin}
          onValueChange={(v) => (forwardSiteOrigin = v)}
        />
        <UiButton
          size="sm"
          variant="primary"
          icon="send"
          disabled={forwarding}
          loading={forwarding}
          onclick={() => void runForwardLocal()}
        >
          Forward now
        </UiButton>
      </div>
    {/if}

    {#if forwardMsg}
      <div class="inline-banner {forwardIsErr ? 'err' : 'ok'}" role={forwardIsErr ? 'alert' : 'status'}>
        <span class="flex-1 min-w-0">{forwardMsg}</span>
        <UiButton
          variant="icon"
          size="sm"
          icon="close"
          ariaLabel="Dismiss forward status"
          onclick={() => (forwardMsg = '')}
        />
      </div>
    {/if}

    {#if assertBarOpen}
      <HttpTrafficAssertBar
        exchange={selected}
        onSaved={() => {
          assertBarOpen = false;
          onAssertionSaved?.();
        }}
        onCancel={() => (assertBarOpen = false)}
        {onLog}
      />
    {/if}

    {#if selected.truncated}
      <div class="inline-banner warn">Body preview truncated at 256 KiB.</div>
    {/if}

    <div class="wb-pane-head tabs-head">
      <UiTabs
        variant="underline"
        size="sm"
        ariaLabel="Exchange section"
        items={detailTabs}
        value={detailTab}
        onValueChange={(v) => (detailTab = v as TrafficDetailTab)}
      />
      <span class="mono muted tx-ms">{isBodyTab ? formatBytes(activeBody) : `${activeHeaders.length} headers`}</span>
    </div>

    {#if isBodyTab}
      <UiCodeEditor
        value={activeBody || '(empty body)'}
        lang={activeLang}
        readOnly
        ariaLabel={isReqTab ? 'Captured request body' : 'Captured response body'}
      />
    {:else}
      <HttpHeadersList headers={activeHeaders} emptyText="No captured headers." />
    {/if}
  {/if}
</section>

{#if traceOpen && traceComp && selected}
  {const TraceDrawer = $derived(traceComp)}
  <TraceDrawer open={traceOpen} initialTraceId={selected.id} onClose={() => (traceOpen = false)} {onLog} />
{/if}

<style>
  .forward-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
    flex-wrap: wrap;
  }
  .forward-lbl {
    font-size: 0.7857rem;
    font-weight: 600;
  }
  .traffic-pane {
    height: 100%;
  }
  .tx-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 12px;
    background: var(--bg);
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
</style>
