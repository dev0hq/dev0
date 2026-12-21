<script lang="ts">
  import { UiButton, UiCodeEditor, UiTabs, type CodeEditorLang, type UiTabItem } from '../../components/ui';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import type { WebhookEvent } from '../../lib/types';
  import {
    BODY_PREVIEW_LIMIT,
    detectBodyLang,
    formatJson,
    getHeaderValue,
    headerEntries,
    headersToText,
  } from './httpHelpers';

  interface Props {
    event: WebhookEvent;
    loading: boolean;
    onWhErrChange: (val: string) => void;
    onDeleteEvent: (id: string) => void;
    onSafeCopy: (text: string, okMsg: string) => void;
  }

  let { event, loading, onWhErrChange, onDeleteEvent, onSafeCopy }: Props = $props();

  let tab = $state<'body' | 'headers'>('body');
  let showFullBody = $state(false);
  let formatted = $state('');
  let lastEventId = '';

  $effect(() => {
    if (event.id !== lastEventId) {
      lastEventId = event.id;
      tab = 'body';
      showFullBody = false;
      formatted = '';
    }
  });

  const headersList = $derived(headerEntries(event.headers));
  const activeBody = $derived(formatted || event.body || '');
  const truncated = $derived(!loading && activeBody.length > BODY_PREVIEW_LIMIT);
  const preview = $derived.by(() => {
    if (loading) return 'Loading payload…';
    if (!activeBody) return '(empty body)';
    if (showFullBody || activeBody.length <= BODY_PREVIEW_LIMIT) return activeBody;
    return `${activeBody.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${activeBody.length} chars)`;
  });
  const bodyLang = $derived<CodeEditorLang>(detectBodyLang(activeBody, getHeaderValue(event.headers, 'content-type')));
  const tabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: headersList.length },
  ]);

  function formatBody(mode: 'pretty' | 'minify') {
    if (!event.body) return;
    const out = formatJson(event.body, mode);
    if (out === null) {
      onWhErrChange('Webhook body is not valid JSON.');
      return;
    }
    formatted = out;
    onWhErrChange('');
  }
</script>

<div class="wb-pane http-pane">
  <div class="wb-pane-head tabs-head">
    <div class="row-gap-sm min-w-0">
      <UiTabs
        variant="underline"
        size="sm"
        ariaLabel="Webhook payload view"
        items={tabs}
        value={tab}
        onValueChange={(v) => (tab = v as 'body' | 'headers')}
      />
      {#if event.hmacValid === true}
        <span class="hmac-badge tone-ok mono">HMAC ✓</span>
      {:else if event.hmacValid === false}
        <span class="hmac-badge tone-red mono">HMAC ✗</span>
      {/if}
    </div>
    <div class="row-gap-sm">
      {#if tab === 'body'}
        <UiButton size="sm" variant="ghost" onclick={() => formatBody('pretty')}>Pretty</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => formatBody('minify')}>Minify</UiButton>
        {#if truncated}
          <UiButton size="sm" variant="ghost" onclick={() => (showFullBody = !showFullBody)}>
            {showFullBody ? 'Preview' : 'Full'}
          </UiButton>
        {/if}
        <UiButton
          variant="icon"
          size="sm"
          icon="copy"
          title="Copy body"
          ariaLabel="Copy webhook body"
          onclick={() => onSafeCopy(activeBody, 'Copied webhook body')}
        />
      {:else}
        <UiButton
          variant="icon"
          size="sm"
          icon="copy"
          title="Copy headers"
          ariaLabel="Copy webhook headers"
          onclick={() => onSafeCopy(headersToText(event.headers), 'Copied webhook headers')}
        />
      {/if}
      <UiButton
        variant="icon"
        size="sm"
        icon="trash"
        title="Delete event"
        ariaLabel="Delete selected webhook event"
        onclick={() => onDeleteEvent(event.id)}
      />
    </div>
  </div>
  {#if tab === 'body'}
    <UiCodeEditor value={preview} lang={bodyLang} readOnly ariaLabel="Webhook body" />
  {:else}
    <HttpHeadersList headers={headersList} emptyText="No captured headers." />
  {/if}
</div>

<style>
  .http-pane {
    height: 100%;
  }
  .tabs-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .hmac-badge {
    font-size: 0.7143rem;
    font-weight: 600;
    padding: 1px 5px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    flex: none;
    white-space: nowrap;
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-red {
    color: var(--red);
  }
</style>
