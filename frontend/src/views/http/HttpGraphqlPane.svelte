<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiCodeEditor, UiEmptyState, UiMetaRow } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import { httpApi, type HTTPResponseWithTimings } from '../../modules/http/api';
  import type { GraphQLSchemaSummary, StreamFrame } from '../../lib/types';
  import HttpGraphqlSchemaBox from './HttpGraphqlSchemaBox.svelte';
  import HttpRealtimeHeadersDrawer from './HttpRealtimeHeadersDrawer.svelte';
  import { buildAuthHeaders, kvRowsToRecord, type HttpAuthType, type KvRow } from './httpHelpers';

  interface Props {
    drawerOpen: boolean;
    authType: HttpAuthType;
    authUser: string;
    authToken: string;
    authHeader: string;
    headerRows: KvRow[];
    configuredHeaderCount: number;
    onToggleDrawer: () => void;
    onAuthTypeChange: (v: HttpAuthType) => void;
    onAuthUserChange: (v: string) => void;
    onAuthTokenChange: (v: string) => void;
    onAuthHeaderChange: (v: string) => void;
    onHeaderRowsChange: (rows: KvRow[]) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    drawerOpen,
    authType,
    authUser,
    authToken,
    authHeader,
    headerRows,
    configuredHeaderCount,
    onToggleDrawer,
    onAuthTypeChange,
    onAuthUserChange,
    onAuthTokenChange,
    onAuthHeaderChange,
    onHeaderRowsChange,
    onLog,
  }: Props = $props();

  let gqlUrl = $state('http://127.0.0.1:8080/graphql');
  let gqlOperation = $state('');
  let gqlQuery = $state('query Health {\n  __typename\n}');
  let gqlVars = $state('{}');
  let gqlInitPayload = $state('{}');
  let gqlResp = $state.raw<HTTPResponseWithTimings | null>(null);
  let gqlSchema = $state.raw<GraphQLSchemaSummary | null>(null);
  let schemaOpen = $state(false);
  let gqlBusy = $state(false);
  let gqlErr = $state('');
  let gqlSubFrames = $state.raw<StreamFrame[]>([]);
  let activeSubId = $state('');
  let gqlSeq = 0;
  let offSubFrame: (() => void) | null = null;
  let offSubClosed: (() => void) | null = null;

  onMount(() => {
    if (isDesktop('HTTPAPI')) {
      offSubFrame = Events.On('http:graphql-ws-frame', (ev) => {
        const d = ev.data as { subId?: string; frame?: StreamFrame } | null;
        if (!d || d.subId !== activeSubId || !d.frame) return;
        gqlSubFrames = [...gqlSubFrames.slice(-199), d.frame];
      });
      offSubClosed = Events.On('http:graphql-ws-closed', (ev) => {
        const d = ev.data as { subId?: string; error?: string } | null;
        if (!d || d.subId !== activeSubId) return;
        if (d.error) gqlErr = d.error;
        activeSubId = '';
        gqlBusy = false;
      });
    }
  });

  onDestroy(() => {
    offSubFrame?.();
    offSubClosed?.();
    if (activeSubId) void httpApi.cancelGraphQLWSSubscription(activeSubId);
  });

  async function stopSubscription() {
    const id = activeSubId;
    if (!id) return;
    activeSubId = '';
    gqlBusy = false;
    try {
      await httpApi.cancelGraphQLWSSubscription(id);
      onLog('http', 'info', 'Stopped GraphQL WS subscription');
    } catch (err) {
      gqlErr = String(err);
    }
  }

  async function runSubscription() {
    if (activeSubId) {
      await stopSubscription();
      return;
    }
    const seq = ++gqlSeq;
    const subId = `gqlws-${Date.now()}-${seq}`;
    gqlBusy = true;
    gqlErr = '';
    gqlResp = null;
    gqlSubFrames = [];
    const hdrs = buildAuthHeaders(kvRowsToRecord(headerRows), authType, authUser, authToken, authHeader);
    const wsUrl = gqlUrl.trim().replace(/^http/i, 'ws');
    try {
      if (isDesktop('HTTPAPI')) {
        activeSubId = subId;
        await httpApi.startGraphQLWSSubscription(
          subId,
          wsUrl,
          hdrs,
          gqlInitPayload.trim() || '{}',
          gqlQuery,
          gqlVars.trim() || '{}',
          gqlOperation.trim(),
          100,
          60,
        );
        onLog('http', 'info', 'Started GraphQL WS subscription stream');
        return;
      }
      const frames = await httpApi.subscribeGraphQLWS(
        wsUrl,
        hdrs,
        gqlInitPayload.trim() || '{}',
        gqlQuery,
        gqlVars.trim() || '{}',
        gqlOperation.trim(),
        20,
        10,
      );
      if (seq !== gqlSeq) return;
      gqlSubFrames = frames;
      onLog('http', 'ok', `GraphQL WS received ${frames.length} frame(s)`);
      gqlBusy = false;
    } catch (err) {
      if (seq === gqlSeq) {
        activeSubId = '';
        gqlErr = String(err);
        gqlBusy = false;
      }
    }
  }

  async function runGraphQL() {
    const seq = ++gqlSeq;
    gqlBusy = true;
    gqlErr = '';
    try {
      const next = await httpApi.sendGraphQL({
        url: gqlUrl.trim(),
        query: gqlQuery,
        variables: gqlVars.trim(),
        operationName: gqlOperation.trim() || undefined,
        headers: kvRowsToRecord(headerRows),
        authType: authType === 'none' ? '' : authType,
        authUser: authType === 'basic' ? authUser : undefined,
        authToken: authType !== 'none' ? authToken : undefined,
        authHeader: authType === 'api-key' ? authHeader : undefined,
      });
      if (seq !== gqlSeq) return;
      gqlResp = next;
      onLog('http', 'ok', `GraphQL ${next.status} (${next.durationMs} ms)`);
    } catch (err) {
      if (seq === gqlSeq) gqlErr = String(err);
    } finally {
      if (seq === gqlSeq) gqlBusy = false;
    }
  }

  async function introspect() {
    const seq = ++gqlSeq;
    gqlBusy = true;
    gqlErr = '';
    try {
      const hdrs = buildAuthHeaders(kvRowsToRecord(headerRows), authType, authUser, authToken, authHeader);
      const next = await httpApi.introspectGraphQLSchema(gqlUrl.trim(), hdrs);
      if (seq !== gqlSeq) return;
      gqlSchema = next;
      schemaOpen = true;
      onLog(
        'http',
        'ok',
        `Introspected ${next.queryFields.length} query, ${next.mutationFields.length} mutation, ${next.types.length} type(s)`,
      );
    } catch (err) {
      if (seq === gqlSeq) gqlErr = String(err);
    } finally {
      if (seq === gqlSeq) gqlBusy = false;
    }
  }

  function insertField(kind: 'query' | 'mutation', fieldName: string) {
    gqlQuery = `${kind} {\n  ${fieldName}\n}`;
  }
</script>

<div class="rt-bar">
  <input
    class="ui-input mono rt-url"
    type="text"
    aria-label="GraphQL endpoint URL"
    placeholder="http://127.0.0.1:8080/graphql"
    bind:value={gqlUrl}
  />
  <input
    class="ui-input mono rt-op"
    type="text"
    aria-label="GraphQL operation name"
    placeholder="Operation (opt)"
    bind:value={gqlOperation}
  />
  <UiButton size="sm" variant="ghost" icon="key" ariaPressed={drawerOpen} onclick={onToggleDrawer}>
    Headers / Auth{configuredHeaderCount > 0 ? ` (${configuredHeaderCount})` : ''}
  </UiButton>
  <UiButton size="sm" variant="ghost" disabled={gqlBusy || !gqlUrl.trim()} onclick={introspect}>
    Introspect schema
  </UiButton>
  <UiButton
    size="sm"
    variant={activeSubId ? 'default' : 'ghost'}
    disabled={(!activeSubId && gqlBusy) || !gqlUrl.trim() || !gqlQuery.trim()}
    onclick={() => void runSubscription()}
  >
    {activeSubId ? 'Stop WS' : 'Subscribe (WS)'}
  </UiButton>
  <UiButton variant="primary" size="sm" disabled={gqlBusy || !gqlUrl.trim() || !gqlQuery.trim()} onclick={runGraphQL}>
    {gqlBusy ? 'Sending…' : 'Send'}
  </UiButton>
</div>

{#if drawerOpen}
  <HttpRealtimeHeadersDrawer
    {authType}
    {authUser}
    {authToken}
    {authHeader}
    {headerRows}
    {onAuthTypeChange}
    {onAuthUserChange}
    {onAuthTokenChange}
    {onAuthHeaderChange}
    {onHeaderRowsChange}
  />
{/if}

{#if gqlErr}
  <div class="inline-banner err" role="alert">{gqlErr}</div>
{/if}

<div class="gql-grid">
  <div class="gql-col">
    <div class="pane-cap muted">Query</div>
    <UiCodeEditor ariaLabel="GraphQL query" lang="text" minHeight="180px" bind:value={gqlQuery} onRun={runGraphQL} />
    <div class="pane-cap muted">Variables (JSON)</div>
    <UiCodeEditor ariaLabel="GraphQL variables" lang="json" minHeight="84px" bind:value={gqlVars} />
    <div class="pane-cap muted">WS connection_init payload (JSON)</div>
    <UiCodeEditor
      ariaLabel="GraphQL WS connection_init payload"
      lang="json"
      minHeight="64px"
      bind:value={gqlInitPayload}
    />
  </div>
  <div class="gql-col">
    <div class="pane-cap muted">
      <span>Response</span>
      {#if gqlResp}
        <UiMetaRow mono items={[`HTTP ${gqlResp.status}`, `${gqlResp.durationMs} ms`]} />
      {/if}
    </div>
    {#if gqlResp}
      <UiCodeEditor ariaLabel="GraphQL response" lang="json" readOnly={true} minHeight="220px" value={gqlResp.body} />
    {:else if gqlSubFrames.length > 0}
      <UiCodeEditor
        ariaLabel="GraphQL subscription frames"
        lang="json"
        readOnly={true}
        minHeight="220px"
        value={JSON.stringify(gqlSubFrames, null, 2)}
      />
    {:else}
      <UiEmptyState
        icon="code"
        title="No response yet"
        description="Run a GraphQL query or introspect schema."
        centered
      />
    {/if}
    {#if schemaOpen && gqlSchema}
      <HttpGraphqlSchemaBox schema={gqlSchema} onInsertField={insertField} onClose={() => (schemaOpen = false)} />
    {/if}
  </div>
</div>

<style>
  .rt-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .rt-url {
    flex: 1;
    min-width: 0;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .rt-op {
    width: 130px;
    flex: none;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .gql-grid {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    overflow: hidden;
  }
  .gql-col {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow-y: auto;
    border-right: 1px solid var(--border);
  }
  .gql-col:last-child {
    border-right: none;
  }
  .pane-cap {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 12px;
    font-size: 0.7857rem;
    font-weight: 600;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
</style>
