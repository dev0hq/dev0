<script lang="ts">
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiFormField,
    UiSelect,
    UiSplitPane,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import type { HTTPResponseSpec } from '../../lib/types';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import {
    AUTH_OPTIONS,
    BODY_PREVIEW_LIMIT,
    detectBodyLang,
    firstNonWsChar,
    formatBytes,
    formatJson,
    formatStatusLabel,
    getHeaderValue,
    hasContentTypeHeader,
    headerEntries,
    headersToText,
    MAX_JSON_DETECT_BYTES,
    METHOD_OPTIONS,
    parseHeaders,
    statusTone,
    type HttpAuthType,
  } from './httpHelpers';

  interface Props {
    method: string;
    url: string;
    headersText: string;
    reqBody: string;
    reqTab: 'body' | 'headers' | 'auth';
    resp: HTTPResponseSpec | null;
    respTab: 'body' | 'headers';
    respShowFull: boolean;
    respFormatted: string;
    sending: boolean;
    timeoutSec: number;
    authType: HttpAuthType;
    authUser: string;
    authToken: string;
    authHeader: string;
    errMsg: string;
    jsonHintErr: string;
    onMethodChange: (next: string) => void;
    onUrlChange: (val: string) => void;
    onHeadersTextChange: (val: string) => void;
    onReqBodyChange: (val: string) => void;
    onReqTabChange: (val: 'body' | 'headers' | 'auth') => void;
    onRespTabChange: (val: 'body' | 'headers') => void;
    onRespShowFullToggle: () => void;
    onRespFormattedChange: (val: string) => void;
    onTimeoutSecChange: (val: number) => void;
    onAuthTypeChange: (val: HttpAuthType) => void;
    onAuthUserChange: (val: string) => void;
    onAuthTokenChange: (val: string) => void;
    onAuthHeaderChange: (val: string) => void;
    onErrMsgChange: (val: string) => void;
    onJsonHintErrChange: (val: string) => void;
    onSend: () => void;
    onCancel: () => void;
    onSafeCopy: (text: string, okMsg: string) => void;
  }

  let {
    method,
    url,
    headersText,
    reqBody,
    reqTab,
    resp,
    respTab,
    respShowFull,
    respFormatted,
    sending,
    timeoutSec,
    authType,
    authUser,
    authToken,
    authHeader,
    errMsg,
    jsonHintErr,
    onMethodChange,
    onUrlChange,
    onHeadersTextChange,
    onReqBodyChange,
    onReqTabChange,
    onRespTabChange,
    onRespShowFullToggle,
    onRespFormattedChange,
    onTimeoutSecChange,
    onAuthTypeChange,
    onAuthUserChange,
    onAuthTokenChange,
    onAuthHeaderChange,
    onErrMsgChange,
    onJsonHintErrChange,
    onSend,
    onCancel,
    onSafeCopy,
  }: Props = $props();

  let suggestJsonContentType = $state(false);
  let jsonSuggestTimer: ReturnType<typeof setTimeout> | undefined;

  const respHeadersList = $derived(headerEntries(resp?.headers));
  const reqHeaderCount = $derived(Object.keys(parseHeaders(headersText)).length);
  const respActiveBody = $derived(respFormatted || resp?.body || '');
  const respTruncated = $derived(respActiveBody.length > BODY_PREVIEW_LIMIT);
  const respPreview = $derived.by(() => {
    if (!resp) return '';
    if (!respActiveBody) return '(empty body)';
    if (respShowFull || respActiveBody.length <= BODY_PREVIEW_LIMIT) return respActiveBody;
    return `${respActiveBody.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${respActiveBody.length} chars)`;
  });

  const reqTabs = $derived<UiTabItem[]>([
    { id: 'headers', label: 'Headers', count: reqHeaderCount || undefined },
    { id: 'body', label: 'Body', disabled: method === 'GET' || method === 'HEAD' },
    { id: 'auth', label: 'Auth', count: authType !== 'none' ? authType : undefined },
  ]);

  const respTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: respHeadersList.length },
  ]);

  const reqBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(reqBody, getHeaderValue(parseHeaders(headersText), 'content-type')),
  );
  const respBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(respActiveBody, getHeaderValue(resp?.headers, 'content-type')),
  );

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

  function addJsonContentType() {
    const trimmed = headersText.trim();
    onHeadersTextChange(trimmed ? `${trimmed}\nContent-Type: application/json` : 'Content-Type: application/json');
  }

  function formatReqBody(mode: 'pretty' | 'minify') {
    onJsonHintErrChange('');
    if (!reqBody.trim()) return;
    const out = formatJson(reqBody, mode);
    if (out === null) {
      onJsonHintErrChange('Request body is not valid JSON.');
      return;
    }
    onReqBodyChange(out);
  }

  function formatRespBody(mode: 'pretty' | 'minify') {
    if (!resp?.body) return;
    const out = formatJson(resp.body, mode);
    if (out === null) {
      onErrMsgChange('Response body is not valid JSON.');
      return;
    }
    onRespFormattedChange(out);
    onErrMsgChange('');
  }

  function handleSendShortcut(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && !sending) {
      e.preventDefault();
      onSend();
    }
  }
</script>

<div class="http-req-bar">
  <UiSelect
    mono
    ariaLabel="HTTP method"
    items={METHOD_OPTIONS}
    value={method}
    onValueChange={onMethodChange}
    className="http-method-select method-{method.toLowerCase()}"
  />
  <input
    class="ui-input mono flex-1"
    type="text"
    aria-label="Request URL"
    placeholder="https://myapp.test/api/health"
    value={url}
    oninput={(e) => onUrlChange((e.currentTarget as HTMLInputElement).value)}
    onkeydown={(e) => {
      if (e.key === 'Enter' && !sending) {
        e.preventDefault();
        onSend();
      }
    }}
  />
  {#if sending}
    <UiButton onclick={onCancel}>Cancel</UiButton>
  {:else}
    <UiButton variant="primary" icon="send" onclick={onSend}>Send</UiButton>
  {/if}
</div>

{#if errMsg}
  <div class="inline-banner err" role="alert">
    <span class="err-text">{errMsg}</span>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => onErrMsgChange('')} />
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
          onValueChange={(v) => onReqTabChange(v as 'body' | 'headers' | 'auth')}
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
          value={headersText}
          oninput={(e) => onHeadersTextChange((e.currentTarget as HTMLTextAreaElement).value)}
          onkeydown={handleSendShortcut}></textarea>
      {:else if reqTab === 'body'}
        <UiCodeEditor
          ariaLabel="Request body"
          lang={reqBodyLang}
          placeholder="Request payload (Ctrl+Enter to send)"
          value={reqBody}
          onchange={onReqBodyChange}
          onRun={() => {
            if (!sending) onSend();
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
                onValueChange={(v) => onAuthTypeChange(v as HttpAuthType)}
              />
            </UiFormField>
            <UiFormField label="Timeout (seconds)" forId="http-timeout">
              <input
                id="http-timeout"
                class="ui-input mono"
                type="number"
                min="1"
                max="300"
                value={timeoutSec}
                oninput={(e) => onTimeoutSecChange(Number((e.currentTarget as HTMLInputElement).value))}
              />
            </UiFormField>
            {#if authType === 'basic'}
              <UiFormField label="Username" forId="http-auth-user">
                <input
                  id="http-auth-user"
                  class="ui-input"
                  placeholder="Username"
                  value={authUser}
                  oninput={(e) => onAuthUserChange((e.currentTarget as HTMLInputElement).value)}
                />
              </UiFormField>
            {/if}
            {#if authType === 'api-key'}
              <UiFormField label="Header name" forId="http-auth-hdr">
                <input
                  id="http-auth-hdr"
                  class="ui-input mono"
                  placeholder="X-Api-Key"
                  value={authHeader}
                  oninput={(e) => onAuthHeaderChange((e.currentTarget as HTMLInputElement).value)}
                />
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
                    value={authToken}
                    oninput={(e) => onAuthTokenChange((e.currentTarget as HTMLInputElement).value)}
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
              onValueChange={(v) => onRespTabChange(v as 'body' | 'headers')}
            />
            <span class="mono status-label tone-{statusTone(resp.status)}">{formatStatusLabel(resp)}</span>
            <span class="mono muted resp-meta">{resp.durationMs} ms · {formatBytes(resp.body)}</span>
          </div>
          <div class="row-gap-sm">
            {#if respTab === 'body'}
              <UiButton size="sm" variant="ghost" onclick={() => formatRespBody('pretty')}>Pretty</UiButton>
              <UiButton size="sm" variant="ghost" onclick={() => formatRespBody('minify')}>Minify</UiButton>
              {#if respTruncated}
                <UiButton size="sm" variant="ghost" onclick={onRespShowFullToggle}>
                  {respShowFull ? 'Preview' : 'Full'}
                </UiButton>
              {/if}
              <UiButton
                variant="icon"
                size="sm"
                icon="copy"
                title="Copy body"
                ariaLabel="Copy response body"
                onclick={() => resp && onSafeCopy(respActiveBody, 'Copied response body')}
              />
            {:else}
              <UiButton
                variant="icon"
                size="sm"
                icon="copy"
                title="Copy headers"
                ariaLabel="Copy response headers"
                onclick={() => resp && onSafeCopy(headersToText(resp.headers), 'Copied response headers')}
              />
            {/if}
          </div>
        </div>

        {#if respTab === 'body'}
          <UiCodeEditor value={respPreview} lang={respBodyLang} readOnly ariaLabel="Response body" />
        {:else}
          <HttpHeadersList headers={respHeadersList} emptyText="No response headers." />
        {/if}
      {/if}
    </section>
  {/snippet}
</UiSplitPane>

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
    outline: 2px solid var(--accent);
    outline-offset: -2px;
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
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
  .span-2 {
    grid-column: 1 / -1;
  }
</style>
