<script lang="ts">
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import HttpTrafficAssertBar from './HttpTrafficAssertBar.svelte';
  import type { CapturedExchange } from '../../modules/http/api';
  import {
    buildCurlCommand,
    detectBodyLang,
    formatBytes,
    getHeaderValue,
    headerEntries,
    headersToText,
    methodBadgeTone,
    statusTone,
  } from './httpHelpers';

  interface Props {
    selected: CapturedExchange | null;
    onReplay: (ex: CapturedExchange) => void;
    onSafeCopy: (text: string, okMsg: string) => void;
    onAssertionSaved?: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { selected, onReplay, onSafeCopy, onAssertionSaved, onLog }: Props = $props();

  type TrafficDetailTab = 'resp-body' | 'resp-headers' | 'req-body' | 'req-headers';
  let detailTab = $state<TrafficDetailTab>('resp-body');
  let assertBarOpen = $state(false);
  let lastSelId = '';

  $effect(() => {
    const id = selected?.id ?? '';
    if (id !== lastSelId) {
      lastSelId = id;
      assertBarOpen = false;
    }
  });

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
        <UiButton
          size="sm"
          variant="ghost"
          icon="check"
          ariaPressed={assertBarOpen}
          onclick={() => (assertBarOpen = !assertBarOpen)}
        >
          Save as Assertion
        </UiButton>
        <UiButton size="sm" variant="primary" icon="send" onclick={() => onReplay(selected)}>Replay</UiButton>
      </div>
    </div>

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

<style>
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
