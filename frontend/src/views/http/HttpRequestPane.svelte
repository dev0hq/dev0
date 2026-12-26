<script lang="ts">
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiFormField,
    UiSelect,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import { httpApi, type MultipartFileSpec } from '../../modules/http/api';
  import HttpKvTable from './HttpKvTable.svelte';
  import HttpRulesPane from './HttpRulesPane.svelte';
  import type { HttpClientState, HttpReqTab } from './httpClientState.svelte';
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
    type HttpBodyMode,
  } from './httpHelpers';

  interface Props {
    client: HttpClientState;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { client, onLog }: Props = $props();

  let suggestJsonContentType = $state(false);
  let jsonSuggestTimer: ReturnType<typeof setTimeout> | undefined;
  let multipartFiles = $state.raw<MultipartFileSpec[]>([]);
  let mpBuilderComp = $state.raw<typeof import('./HttpMultipartBuilder.svelte').default | null>(null);
  let cookieJarOpen = $state(false);
  let cookieJarComp = $state.raw<typeof import('./HttpCookieJarDialog.svelte').default | null>(null);

  $effect(() => {
    if (client.bodyMode === 'multipart' && !mpBuilderComp) {
      void import('./HttpMultipartBuilder.svelte').then((mod) => (mpBuilderComp = mod.default));
    }
  });

  async function openCookieJar() {
    if (!cookieJarComp) {
      const mod = await import('./HttpCookieJarDialog.svelte');
      cookieJarComp = mod.default;
    }
    cookieJarOpen = true;
  }

  async function sendWithAttachments() {
    if (client.sending) return;
    client.sending = true;
    client.errMsg = '';
    try {
      const scope = client.activeEnvId ? `env:${client.activeEnvId}` : 'default';
      const resp = await httpApi.sendHTTPMultipartRequest(
        client.activeTabId,
        client.activeEnvId,
        scope,
        client.buildRequestSpec(),
        multipartFiles,
      );
      client.resp = resp;
      onLog('http', 'ok', `${client.method} multipart (${multipartFiles.length} file(s)) -> ${resp.status}`);
    } catch (err) {
      client.errMsg = String(err);
    } finally {
      client.sending = false;
    }
  }

  const BODY_MODE_TABS: UiTabItem[] = [
    { id: 'none', label: 'None' },
    { id: 'raw', label: 'Raw / JSON' },
    { id: 'multipart', label: 'Multipart' },
  ];

  const activeParamCount = $derived(client.paramRows.filter((r) => r.enabled && r.key.trim()).length);
  const reqHeaderCount = $derived(
    client.headersRawMode
      ? Object.keys(parseHeaders(client.headersText)).length
      : client.headerRows.filter((r) => r.enabled && r.key.trim()).length,
  );
  const rulesCount = $derived(client.assertions.length + client.extractors.length);
  const isNoBodyMethod = $derived(client.method === 'GET' || client.method === 'HEAD');

  const reqTabs = $derived<UiTabItem[]>([
    { id: 'params', label: 'Params', count: activeParamCount || undefined },
    { id: 'headers', label: 'Headers', count: reqHeaderCount || undefined },
    { id: 'body', label: 'Body', disabled: isNoBodyMethod },
    { id: 'auth', label: 'Auth', count: client.authType !== 'none' ? client.authType : undefined },
    { id: 'rules', label: 'Rules', count: rulesCount || undefined },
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
    if (m === 'GET' || m === 'HEAD' || client.bodyMode !== 'raw' || !body || body.length > MAX_JSON_DETECT_BYTES) {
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
    client.setHeadersText(trimmed ? `${trimmed}\nContent-Type: application/json` : 'Content-Type: application/json');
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
      onValueChange={(v) => (client.reqTab = v as HttpReqTab)}
    />
    <div class="row-gap-sm">
      <UiButton size="sm" variant="ghost" onclick={() => void openCookieJar()}>Cookies</UiButton>
      {#if client.reqTab === 'headers'}
        <UiButton
          size="sm"
          variant="ghost"
          ariaPressed={client.headersRawMode}
          onclick={() => (client.headersRawMode = !client.headersRawMode)}
        >
          {client.headersRawMode ? 'Table' : 'Raw'}
        </UiButton>
      {:else if client.reqTab === 'body' && !isNoBodyMethod && client.bodyMode === 'raw'}
        {#if suggestJsonContentType}
          <UiButton size="sm" variant="ghost" onclick={addJsonContentType}>+ JSON CT</UiButton>
        {/if}
        <UiButton size="sm" variant="ghost" onclick={() => formatReqBody('pretty')}>Pretty</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => formatReqBody('minify')}>Minify</UiButton>
      {/if}
    </div>
  </div>

  {#if client.reqTab === 'params'}
    <HttpKvTable
      rows={client.paramRows}
      keyPlaceholder="Query param"
      valuePlaceholder={'Value (supports {{var}})'}
      addLabel="Add param"
      ariaLabel="Query parameters"
      onChange={(next) => client.setParamRows(next)}
      onSendShortcut={handleSendShortcut}
    />
  {:else if client.reqTab === 'headers'}
    {#if client.headersRawMode}
      <textarea
        class="http-editor"
        aria-label="Request headers"
        placeholder="Key: Value per line"
        value={client.headersText}
        oninput={(e) => client.setHeadersText((e.currentTarget as HTMLTextAreaElement).value)}
        onkeydown={handleSendShortcut}></textarea>
    {:else}
      <HttpKvTable
        rows={client.headerRows}
        keyPlaceholder="Header name"
        valuePlaceholder={'Value (supports {{var}})'}
        addLabel="Add header"
        ariaLabel="Request headers"
        onChange={(next) => client.setHeaderRows(next)}
        onSendShortcut={handleSendShortcut}
      />
    {/if}
  {:else if client.reqTab === 'body'}
    <div class="body-mode-bar">
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Request body mode"
        items={BODY_MODE_TABS}
        value={client.bodyMode}
        onValueChange={(v) => (client.bodyMode = v as HttpBodyMode)}
      />
    </div>
    {#if client.bodyMode === 'none'}
      <UiEmptyState
        centered
        icon="code"
        title="No request body"
        description="Switch to Raw / JSON or Multipart form-data above."
      />
    {:else if client.bodyMode === 'multipart'}
      <HttpKvTable
        rows={client.multipartRows}
        keyPlaceholder="Field name"
        valuePlaceholder="Field value"
        addLabel="Add form field"
        ariaLabel="Multipart form-data fields"
        onChange={(next) => client.setMultipartRows(next)}
        onSendShortcut={handleSendShortcut}
      />
      {#if mpBuilderComp}
        {@const MpBuilder = mpBuilderComp}
        <MpBuilder
          files={multipartFiles}
          onChange={(next) => (multipartFiles = next)}
          onError={(msg) => (client.errMsg = msg)}
        />
      {/if}
      {#if multipartFiles.length > 0}
        <div class="body-mode-bar">
          <UiButton
            size="sm"
            variant="primary"
            icon="send"
            disabled={client.sending}
            onclick={() => void sendWithAttachments()}
          >
            Send with {multipartFiles.length} file(s)
          </UiButton>
        </div>
      {/if}
    {:else}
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
    {/if}
  {:else if client.reqTab === 'rules'}
    <HttpRulesPane {client} {onLog} />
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
            max="120"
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
                placeholder={client.hasAuthSecret
                  ? 'Saved in OS keyring (leave blank to keep)'
                  : client.authType === 'bearer'
                    ? 'Bearer token or {{api_token}}'
                    : 'Secret / password'}
                bind:value={client.authToken}
              />
            </UiFormField>
          </div>
        {/if}
      </div>
    </div>
  {/if}
</section>

{#if cookieJarComp}
  {@const CookieJar = cookieJarComp}
  <CookieJar
    open={cookieJarOpen}
    scope={client.activeEnvId ? `env:${client.activeEnvId}` : 'default'}
    onClose={() => (cookieJarOpen = false)}
    {onLog}
  />
{/if}

<style>
  .http-pane {
    height: 100%;
  }
  .tabs-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .body-mode-bar {
    display: flex;
    align-items: center;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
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
