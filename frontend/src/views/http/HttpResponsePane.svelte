<script lang="ts">
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiMetaRow,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import HttpExtractorsPane from './HttpExtractorsPane.svelte';
  import HttpResponseDiffPane from './HttpResponseDiffPane.svelte';
  import type { ResponseExtractorRule, ResponseSnapshot } from '../../lib/types';
  import type { HttpClientState, HttpRespTab } from './httpClientState.svelte';
  import {
    BODY_PREVIEW_LIMIT,
    detectBodyLang,
    formatBytes,
    formatJson,
    formatStatusLabel,
    getHeaderValue,
    headerEntries,
    headersToText,
    statusTone,
  } from './httpHelpers';

  interface Props {
    client: HttpClientState;
    onSafeCopy: (text: string, okMsg: string) => void;
  }

  let { client, onSafeCopy }: Props = $props();
  let extractorRules = $state.raw<ResponseExtractorRule[]>([]);
  let pinnedBaseline = $state.raw<ResponseSnapshot | null>(null);

  const respHeadersList = $derived(headerEntries(client.resp?.headers));
  const respActiveBody = $derived(client.respFormatted || client.resp?.body || '');
  const respTruncated = $derived(respActiveBody.length > BODY_PREVIEW_LIMIT);
  const respPreview = $derived.by(() => {
    if (!client.resp) return '';
    if (!respActiveBody) return '(empty body)';
    if (client.respShowFull || respActiveBody.length <= BODY_PREVIEW_LIMIT) return respActiveBody;
    return `${respActiveBody.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${respActiveBody.length} chars)`;
  });

  const assertions = $derived(client.evalResult?.assertions ?? []);
  const passedCount = $derived(assertions.filter((a) => a.passed).length);
  const extractedEntries = $derived(Object.entries(client.evalResult?.extracted ?? {}));
  const testsBadge = $derived(
    assertions.length > 0
      ? `${passedCount}/${assertions.length}`
      : extractedEntries.length > 0
        ? String(extractedEntries.length)
        : undefined,
  );

  const respTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: respHeadersList.length },
    { id: 'tests', label: 'Tests', count: testsBadge },
    { id: 'extractors', label: 'Extractors', count: extractorRules.length || undefined },
    { id: 'diff', label: 'Diff', count: pinnedBaseline ? '1' : undefined },
  ]);

  const respBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(respActiveBody, getHeaderValue(client.resp?.headers, 'content-type')),
  );

  const timingSegments = $derived.by(() => {
    const t = client.resp?.timings;
    if (!t) return null;
    const parts = [
      { id: 'dns', label: 'DNS', ms: t.dnsMs },
      { id: 'tcp', label: 'TCP', ms: t.tcpMs },
      { id: 'tls', label: 'TLS', ms: t.tlsMs },
      { id: 'ttfb', label: 'TTFB', ms: t.ttfbMs },
      { id: 'xfer', label: 'Transfer', ms: t.transferMs },
    ];
    const sum = parts.reduce((acc, p) => acc + p.ms, 0) || Math.max(1, client.resp?.durationMs ?? 1);
    return {
      reused: Boolean(t.reused),
      parts: parts.map((p) => ({
        ...p,
        pct: p.ms > 0 ? Math.max(4, Math.round((p.ms / sum) * 100)) : 0,
      })),
    };
  });

  function formatRespBody(mode: 'pretty' | 'minify') {
    if (!client.resp?.body) return;
    const out = formatJson(client.resp.body, mode);
    if (out === null) {
      client.errMsg = 'Response body is not valid JSON.';
      return;
    }
    client.respFormatted = out;
    client.errMsg = '';
  }
</script>

<section class="wb-pane http-pane">
  {#if !client.resp}
    <UiEmptyState
      centered
      icon="send"
      title="No response yet"
      description="Send a request to inspect status, timing, headers, tests, and body."
    />
  {:else}
    <div class="wb-pane-head tabs-head">
      <div class="row-gap min-w-0">
        <UiTabs
          variant="underline"
          size="sm"
          ariaLabel="Response view"
          items={respTabs}
          value={client.respTab}
          onValueChange={(v) => (client.respTab = v as HttpRespTab)}
        />
        <span class="mono status-label tone-{statusTone(client.resp.status)}">{formatStatusLabel(client.resp)}</span>
        <UiMetaRow mono items={[`${client.resp.durationMs} ms`, formatBytes(client.resp.body)]} />
      </div>
      <div class="row-gap-sm">
        {#if client.respTab === 'body'}
          <UiButton size="sm" variant="ghost" onclick={() => formatRespBody('pretty')}>Pretty</UiButton>
          <UiButton size="sm" variant="ghost" onclick={() => formatRespBody('minify')}>Minify</UiButton>
          {#if respTruncated}
            <UiButton size="sm" variant="ghost" onclick={() => (client.respShowFull = !client.respShowFull)}>
              {client.respShowFull ? 'Preview' : 'Full'}
            </UiButton>
          {/if}
          <UiButton
            variant="icon"
            size="sm"
            icon="copy"
            title="Copy body"
            ariaLabel="Copy response body"
            onclick={() => onSafeCopy(respActiveBody, 'Copied response body')}
          />
        {:else if client.respTab === 'headers'}
          <UiButton
            variant="icon"
            size="sm"
            icon="copy"
            title="Copy headers"
            ariaLabel="Copy response headers"
            onclick={() => client.resp && onSafeCopy(headersToText(client.resp.headers), 'Copied response headers')}
          />
        {:else if client.respTab === 'tests'}
          <UiButton size="sm" variant="ghost" icon="refresh" onclick={() => void client.evaluateCurrentResponse()}>
            Re-run
          </UiButton>
        {/if}
      </div>
    </div>

    {#if timingSegments}
      <div class="wf-strip" aria-label="Request timing waterfall">
        <div class="wf-bar" role="presentation">
          {#each timingSegments.parts as seg (seg.id)}
            {#if seg.pct > 0}
              <span class="wf-seg seg-{seg.id}" style:width={`${seg.pct}%`} title={`${seg.label}: ${seg.ms} ms`}></span>
            {/if}
          {/each}
        </div>
        <div class="wf-legend mono">
          {#each timingSegments.parts as seg (seg.id)}
            <span class="wf-item">
              <span class="wf-swatch seg-{seg.id}" aria-hidden="true"></span>
              <span>{seg.label} {seg.ms}ms</span>
            </span>
          {/each}
          {#if timingSegments.reused}
            <span class="muted">reused</span>
          {/if}
        </div>
      </div>
    {/if}

    {#if client.respTab === 'body'}
      <UiCodeEditor value={respPreview} lang={respBodyLang} readOnly ariaLabel="Response body" />
    {:else if client.respTab === 'headers'}
      <HttpHeadersList headers={respHeadersList} emptyText="No response headers." />
    {:else if client.respTab === 'extractors'}
      <HttpExtractorsPane
        resp={client.resp}
        rules={extractorRules}
        onRulesChange={(next) => (extractorRules = next)}
        {onSafeCopy}
      />
    {:else if client.respTab === 'diff'}
      <HttpResponseDiffPane
        resp={client.resp}
        baseline={pinnedBaseline}
        onPinBaseline={(snap) => (pinnedBaseline = snap)}
        onClearBaseline={() => (pinnedBaseline = null)}
      />
    {:else}
      <div class="tests-wrap">
        {#if assertions.length === 0 && extractedEntries.length === 0}
          <UiEmptyState
            centered
            icon="check"
            title="No test rules evaluated"
            description="Add assertions or extractors in the Request → Rules tab, then send or re-run."
          />
        {:else}
          {#if assertions.length > 0}
            <div class="tests-sec">
              <div class="tests-head">
                <span>Assertions</span>
                <span class="mono {passedCount === assertions.length ? 'tone-ok' : 'tone-red'}">
                  {passedCount}/{assertions.length} passed
                </span>
              </div>
              {#each assertions as item (item.ruleId)}
                <div class="test-row">
                  <span class="badge {item.passed ? 'ok' : 'err'}">{item.passed ? 'PASS' : 'FAIL'}</span>
                  <span class="mono test-msg">{item.message}</span>
                  {#if item.actual}
                    <span class="mono muted test-actual" title={item.actual}>{item.actual}</span>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
          {#if extractedEntries.length > 0}
            <div class="tests-sec">
              <div class="tests-head">
                <span>Extracted session variables</span>
                <span class="mono muted">{extractedEntries.length}</span>
              </div>
              {#each extractedEntries as [k, v] (k)}
                <div class="test-row">
                  <span class="mono test-var">{`{{${k}}}`}</span>
                  <span class="mono muted test-msg">{v}</span>
                </div>
              {/each}
            </div>
          {/if}
        {/if}
      </div>
    {/if}
  {/if}
</section>

<style>
  .http-pane {
    height: 100%;
  }
  .tabs-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .status-label {
    font-size: 0.8571rem;
    font-weight: 600;
    white-space: nowrap;
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-warn {
    color: var(--accent);
  }
  .tone-red {
    color: var(--red);
  }
  .wf-strip {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .wf-bar {
    display: flex;
    height: 4px;
    width: 100%;
    border-radius: var(--radius-full);
    overflow: hidden;
    background: var(--surface-2);
    gap: 1px;
  }
  .wf-seg {
    height: 100%;
    display: block;
  }
  .wf-legend {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .wf-item {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .wf-swatch {
    width: 6px;
    height: 6px;
    border-radius: var(--radius-full);
    display: inline-block;
  }
  .seg-dns {
    background: var(--muted);
  }
  .seg-tcp {
    background: var(--text-2);
  }
  .seg-tls {
    background: var(--accent);
  }
  .seg-ttfb {
    background: var(--teal);
  }
  .seg-xfer {
    background: var(--text);
  }
  .tests-wrap {
    flex: 1;
    min-height: 0;
    overflow: auto;
    background: var(--bg);
    display: flex;
    flex-direction: column;
  }
  .tests-sec {
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .tests-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .test-row {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.7857rem;
    padding: 3px 0;
  }
  .test-var {
    color: var(--accent);
    flex: none;
  }
  .test-msg {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .test-actual {
    max-width: 180px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
