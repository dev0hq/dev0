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
  import type { HttpClientState } from './httpClientState.svelte';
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

  const respHeadersList = $derived(headerEntries(client.resp?.headers));
  const respActiveBody = $derived(client.respFormatted || client.resp?.body || '');
  const respTruncated = $derived(respActiveBody.length > BODY_PREVIEW_LIMIT);
  const respPreview = $derived.by(() => {
    if (!client.resp) return '';
    if (!respActiveBody) return '(empty body)';
    if (client.respShowFull || respActiveBody.length <= BODY_PREVIEW_LIMIT) return respActiveBody;
    return `${respActiveBody.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${respActiveBody.length} chars)`;
  });
  const respTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: respHeadersList.length },
  ]);
  const respBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(respActiveBody, getHeaderValue(client.resp?.headers, 'content-type')),
  );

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
          value={client.respTab}
          onValueChange={(v) => (client.respTab = v as 'body' | 'headers')}
        />
        <span class="mono status-label tone-{statusTone(client.resp.status)}">{formatStatusLabel(client.resp)}</span>
        <span class="mono muted resp-meta">{client.resp.durationMs} ms · {formatBytes(client.resp.body)}</span>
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
        {:else}
          <UiButton
            variant="icon"
            size="sm"
            icon="copy"
            title="Copy headers"
            ariaLabel="Copy response headers"
            onclick={() => client.resp && onSafeCopy(headersToText(client.resp.headers), 'Copied response headers')}
          />
        {/if}
      </div>
    </div>

    {#if client.respTab === 'body'}
      <UiCodeEditor value={respPreview} lang={respBodyLang} readOnly ariaLabel="Response body" />
    {:else}
      <HttpHeadersList headers={respHeadersList} emptyText="No response headers." />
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
  .status-label.tone-ok {
    color: var(--teal);
  }
  .status-label.tone-warn {
    color: var(--accent);
  }
  .status-label.tone-red {
    color: var(--red);
  }
  .resp-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
</style>
