<script lang="ts">
  import { UiButton, UiCodeEditor, UiEmptyState, UiMetaRow } from '../../components/ui';
  import { httpApi, type HTTPResponseWithTimings } from '../../modules/http/api';
  import type { GraphQLSchemaSummary } from '../../lib/types';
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
  let gqlResp = $state.raw<HTTPResponseWithTimings | null>(null);
  let gqlSchema = $state.raw<GraphQLSchemaSummary | null>(null);
  let schemaOpen = $state(false);
  let schemaFilter = $state('');
  let gqlBusy = $state(false);
  let gqlErr = $state('');
  let gqlSubFrames = $state.raw<import('../../lib/types').StreamFrame[]>([]);
  let gqlSeq = 0;

  async function runSubscription() {
    const seq = ++gqlSeq;
    gqlBusy = true;
    gqlErr = '';
    gqlSubFrames = [];
    try {
      const hdrs = buildAuthHeaders(kvRowsToRecord(headerRows), authType, authUser, authToken, authHeader);
      const wsUrl = gqlUrl.trim().replace(/^http/i, 'ws');
      const frames = await httpApi.subscribeGraphQLWS(
        wsUrl,
        hdrs,
        '{}',
        gqlQuery,
        gqlVars.trim() || '{}',
        gqlOperation.trim(),
        20,
        10,
      );
      if (seq !== gqlSeq) return;
      gqlSubFrames = frames;
      onLog('http', 'ok', `GraphQL WS received ${frames.length} frame(s)`);
    } catch (err) {
      if (seq === gqlSeq) gqlErr = String(err);
    } finally {
      if (seq === gqlSeq) gqlBusy = false;
    }
  }

  const filteredTypes = $derived.by(() => {
    const list = gqlSchema?.types ?? [];
    const q = schemaFilter.trim().toLowerCase();
    return q ? list.filter((t) => t.name.toLowerCase().includes(q) || t.kind.toLowerCase().includes(q)) : list;
  });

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
    variant="ghost"
    disabled={gqlBusy || !gqlUrl.trim() || !gqlQuery.trim()}
    onclick={runSubscription}
  >
    Subscribe (WS)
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
    <UiCodeEditor ariaLabel="GraphQL variables" lang="json" minHeight="100px" bind:value={gqlVars} />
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
      <div class="schema-box">
        <div class="pane-cap muted">
          <span>Schema ({gqlSchema.types.length} types)</span>
          <div class="row-gap-sm">
            <input
              class="ui-input mono schema-filter"
              type="text"
              aria-label="Filter GraphQL types"
              placeholder="Filter types…"
              bind:value={schemaFilter}
            />
            <UiButton
              variant="icon"
              size="sm"
              icon="close"
              ariaLabel="Close schema drawer"
              onclick={() => (schemaOpen = false)}
            />
          </div>
        </div>
        <div class="schema-list">
          {#if gqlSchema.queryFields.length > 0}
            <div class="schema-sec">
              <div class="schema-sec-title muted">Query ({gqlSchema.queryFields.length})</div>
              <div class="chip-wrap">
                {#each gqlSchema.queryFields as f (f)}
                  <button type="button" class="schema-chip mono" onclick={() => insertField('query', f)}>{f}</button>
                {/each}
              </div>
            </div>
          {/if}
          {#if gqlSchema.mutationFields.length > 0}
            <div class="schema-sec">
              <div class="schema-sec-title muted">Mutation ({gqlSchema.mutationFields.length})</div>
              <div class="chip-wrap">
                {#each gqlSchema.mutationFields as f (f)}
                  <button type="button" class="schema-chip mono" onclick={() => insertField('mutation', f)}>
                    {f}
                  </button>
                {/each}
              </div>
            </div>
          {/if}
          {#each filteredTypes.slice(0, 40) as t (`${t.kind}:${t.name}`)}
            <div class="schema-item mono">
              <strong>{t.name}</strong>
              <span class="muted">{t.kind}{t.fields?.length ? ` · ${t.fields.slice(0, 6).join(', ')}` : ''}</span>
            </div>
          {/each}
        </div>
      </div>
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
  .schema-box {
    border-top: 1px solid var(--border);
  }
  .schema-list {
    padding: 6px 12px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 220px;
    overflow-y: auto;
    font-size: 0.7857rem;
  }
  .schema-filter {
    width: 120px;
    height: var(--input-h-sm);
    font-size: 0.7857rem;
    padding: 0 6px;
  }
  .schema-sec {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding-bottom: 4px;
    border-bottom: 1px solid var(--border);
  }
  .schema-sec-title {
    font-weight: 600;
  }
  .chip-wrap {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .schema-chip {
    border: 1px solid var(--border-strong);
    background: var(--surface);
    color: var(--text);
    border-radius: var(--radius-xs);
    padding: 2px 6px;
    font-size: 0.7143rem;
    cursor: pointer;
  }
  .schema-chip:hover {
    border-color: var(--accent);
    color: var(--accent);
  }
  .schema-item {
    display: flex;
    gap: 8px;
  }
</style>
