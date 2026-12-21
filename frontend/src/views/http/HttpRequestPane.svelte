<script lang="ts">
  import {
    UiButton,
    UiCodeEditor,
    UiFormField,
    UiSelect,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import type { HttpClientState } from './httpClientState.svelte';
  import {
    AUTH_OPTIONS,
    detectBodyLang,
    firstNonWsChar,
    formatJson,
    getHeaderValue,
    hasContentTypeHeader,
    MAX_JSON_DETECT_BYTES,
    parseHeaders,
    type HttpAuthType,
  } from './httpHelpers';

  let { client }: { client: HttpClientState } = $props();

  let suggestJsonContentType = $state(false);
  let jsonSuggestTimer: ReturnType<typeof setTimeout> | undefined;

  const reqHeaderCount = $derived(Object.keys(parseHeaders(client.headersText)).length);
  const reqTabs = $derived<UiTabItem[]>([
    { id: 'headers', label: 'Headers', count: reqHeaderCount || undefined },
    { id: 'body', label: 'Body', disabled: client.method === 'GET' || client.method === 'HEAD' },
    { id: 'auth', label: 'Auth', count: client.authType !== 'none' ? client.authType : undefined },
  ]);
  const reqBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(client.reqBody, getHeaderValue(parseHeaders(client.headersText), 'content-type')),
  );

  $effect(() => {
    if (jsonSuggestTimer) {
      clearTimeout(jsonSuggestTimer);
      jsonSuggestTimer = undefined;
    }
    const m = client.method;
    const body = client.reqBody;
    const hdrs = client.headersText;
    if (m === 'GET' || m === 'HEAD' || !body || body.length > MAX_JSON_DETECT_BYTES) {
      suggestJsonContentType = false;
      return;
    }
    const first = firstNonWsChar(body);
    if ((first !== '{' && first !== '[') || hasContentTypeHeader(hdrs)) {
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
    const trimmed = client.headersText.trim();
    client.headersText = trimmed ? `${trimmed}\nContent-Type: application/json` : 'Content-Type: application/json';
  }

  function formatReqBody(mode: 'pretty' | 'minify') {
    client.jsonHintErr = '';
    if (!client.reqBody.trim()) return;
    const out = formatJson(client.reqBody, mode);
    if (out === null) {
      client.jsonHintErr = 'Request body is not valid JSON.';
      return;
    }
    client.reqBody = out;
  }

  function handleSendShortcut(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && !client.sending) {
      e.preventDefault();
      void client.sendReq();
    }
  }
</script>

<section class="wb-pane http-pane">
  <div class="wb-pane-head tabs-head">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Request sections"
      items={reqTabs}
      value={client.reqTab}
      onValueChange={(v) => (client.reqTab = v as 'body' | 'headers' | 'auth')}
    />
    <div class="row-gap-sm">
      {#if client.reqTab === 'body' && client.method !== 'GET' && client.method !== 'HEAD'}
        {#if suggestJsonContentType}
          <UiButton size="sm" variant="ghost" onclick={addJsonContentType}>+ JSON CT</UiButton>
        {/if}
        <UiButton size="sm" variant="ghost" onclick={() => formatReqBody('pretty')}>Pretty</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => formatReqBody('minify')}>Minify</UiButton>
      {:else if client.reqTab === 'headers'}
        <span class="mono muted head-hint">Ctrl+Enter</span>
      {/if}
    </div>
  </div>

  {#if client.reqTab === 'headers'}
    <textarea
      class="http-editor"
      aria-label="Request headers"
      placeholder="Key: Value per line"
      bind:value={client.headersText}
      onkeydown={handleSendShortcut}></textarea>
  {:else if client.reqTab === 'body'}
    <UiCodeEditor
      ariaLabel="Request body"
      lang={reqBodyLang}
      placeholder="Request payload (Ctrl+Enter to send)"
      value={client.reqBody}
      onchange={(v) => (client.reqBody = v)}
      onRun={() => {
        if (!client.sending) void client.sendReq();
      }}
    />
    {#if client.jsonHintErr}
      <div class="inline-banner err">{client.jsonHintErr}</div>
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
            value={client.authType}
            onValueChange={(v) => (client.authType = v as HttpAuthType)}
          />
        </UiFormField>
        <UiFormField label="Timeout (seconds)" forId="http-timeout">
          <input
            id="http-timeout"
            class="ui-input mono"
            type="number"
            min="1"
            max="300"
            bind:value={client.timeoutSec}
          />
        </UiFormField>
        {#if client.authType === 'basic'}
          <UiFormField label="Username" forId="http-auth-user">
            <input id="http-auth-user" class="ui-input" placeholder="Username" bind:value={client.authUser} />
          </UiFormField>
        {/if}
        {#if client.authType === 'api-key'}
          <UiFormField label="Header name" forId="http-auth-hdr">
            <input id="http-auth-hdr" class="ui-input mono" placeholder="X-Api-Key" bind:value={client.authHeader} />
          </UiFormField>
        {/if}
        {#if client.authType !== 'none'}
          <div class="span-2">
            <UiFormField
              label={client.authType === 'bearer' ? 'Bearer token' : 'Secret / password'}
              forId="http-auth-secret"
            >
              <input
                id="http-auth-secret"
                class="ui-input mono"
                type="password"
                placeholder={client.authType === 'bearer' ? 'Bearer token or {{api_token}}' : 'Secret / password'}
                bind:value={client.authToken}
              />
            </UiFormField>
          </div>
        {/if}
      </div>
    </div>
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
  .span-2 {
    grid-column: 1 / -1;
  }
</style>
