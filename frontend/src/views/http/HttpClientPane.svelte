<script lang="ts">
  import { UiButton, UiSelect, UiSplitPane, UiTabs, type UiSelectItem, type UiTabItem } from '../../components/ui';
  import { httpApi } from '../../modules/http/api';
  import HttpRealtimePanel from './HttpRealtimePanel.svelte';
  import HttpRequestPane from './HttpRequestPane.svelte';
  import HttpResponsePane from './HttpResponsePane.svelte';
  import HttpSidebar from './HttpSidebar.svelte';
  import type { HttpClientState } from './httpClientState.svelte';
  import { METHOD_OPTIONS, type HttpClientProtocol } from './httpHelpers';

  interface Props {
    client: HttpClientState;
    protocol: HttpClientProtocol;
    sidebarOpen: boolean;
    onProtocolChange: (p: HttpClientProtocol) => void;
    onToggleSidebar: () => void;
    onOpenEnvDialog: (tab: 'envs' | 'session') => void;
    onSafeCopy: (text: string, okMsg: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { client, protocol, sidebarOpen, onProtocolChange, onToggleSidebar, onOpenEnvDialog, onSafeCopy, onLog }: Props =
    $props();

  let saveBarOpen = $state(false);
  let saveName = $state('');
  let saveColId = $state('');
  let savingReq = $state(false);

  const protocolTabs: UiTabItem[] = [
    { id: 'rest', label: 'REST' },
    { id: 'graphql', label: 'GraphQL' },
    { id: 'ws', label: 'WS' },
    { id: 'sse', label: 'SSE' },
  ];

  const envItems = $derived<UiSelectItem[]>([
    { value: '', label: 'No env' },
    ...client.environments.map((e) => ({ value: e.id, label: e.name })),
  ]);

  const colItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Unfiled' },
    ...client.collections.map((c) => ({ value: c.id, label: c.name })),
  ]);

  const sessionSummary = $derived(
    client.sessionVars.length > 0
      ? client.sessionVars.map((sv) => `${sv.key}=${sv.isSecret ? '••••' : sv.value}`).join(', ')
      : 'No active session variables',
  );

  function toggleSaveBar() {
    if (!saveBarOpen) {
      saveName = client.selectedRequestName || `${client.method} ${client.url.replace(/^https?:\/\/[^/]+/, '') || '/'}`;
      saveColId = client.selectedCollectionId || client.collections[0]?.id || '';
    }
    saveBarOpen = !saveBarOpen;
  }

  async function saveCurrentRequest() {
    const name = saveName.trim();
    if (!name || savingReq) return;
    savingReq = true;
    try {
      const saved = await httpApi.saveHTTPRequest({
        id: client.selectedRequestId,
        collectionId: saveColId,
        name,
        request: client.buildRequestSpec(),
      });
      client.selectedRequestId = saved.id;
      client.selectedRequestName = saved.name;
      client.selectedCollectionId = saved.collectionId;
      saveBarOpen = false;
      void client.refreshCollections();
      onLog('http', 'ok', `Saved request "${saved.name}"`);
    } catch (err) {
      client.errMsg = String(err);
      onLog('http', 'err', String(err));
    } finally {
      savingReq = false;
    }
  }
</script>

<div class="client-subbar">
  <div class="row-gap-sm">
    {#if protocol === 'rest'}
      <UiButton
        variant="icon"
        size="sm"
        icon="panel-left"
        title={sidebarOpen ? 'Hide sidebar' : 'Show collections & history'}
        ariaLabel={sidebarOpen ? 'Hide sidebar' : 'Show collections & history'}
        onclick={onToggleSidebar}
      />
    {/if}
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="HTTP client protocol"
      items={protocolTabs}
      value={protocol}
      onValueChange={(v) => onProtocolChange(v as HttpClientProtocol)}
    />
  </div>
  <div class="row-gap-sm">
    <UiSelect
      compact
      ariaLabel="Active environment"
      items={envItems}
      value={client.activeEnvId}
      onValueChange={(id) => void client.setActiveEnv(id)}
      className="env-select"
    />
    <UiButton size="sm" variant="ghost" icon="sliders" onclick={() => onOpenEnvDialog('envs')}>Envs</UiButton>
    <UiButton size="sm" variant="ghost" icon="key" title={sessionSummary} onclick={() => onOpenEnvDialog('session')}>
      Vars{client.sessionVars.length > 0 ? ` (${client.sessionVars.length})` : ''}
    </UiButton>
  </div>
</div>

{#snippet restWorkspace()}
  <div class="rest-col">
    <div class="http-req-bar">
      <UiSelect
        mono
        ariaLabel="HTTP method"
        items={METHOD_OPTIONS}
        value={client.method}
        onValueChange={(m) => client.setMethod(m)}
        className="http-method-select method-{client.method.toLowerCase()}"
      />
      <input
        class="ui-input mono flex-1"
        type="text"
        aria-label="Request URL"
        placeholder={'https://{{baseUrl}}/api/health'}
        bind:value={client.url}
        onkeydown={(e) => {
          if (e.key === 'Enter' && !client.sending) {
            e.preventDefault();
            void client.sendReq();
          }
        }}
      />
      <UiButton
        variant="icon"
        size="sm"
        icon="save"
        title="Save request to collection"
        ariaLabel="Save request"
        onclick={toggleSaveBar}
      />
      {#if client.sending}
        <UiButton onclick={() => void client.cancelReq()}>Cancel</UiButton>
      {:else}
        <UiButton variant="primary" icon="send" onclick={() => void client.sendReq()}>Send</UiButton>
      {/if}
    </div>

    {#if saveBarOpen}
      <form
        class="save-bar"
        onsubmit={(e) => {
          e.preventDefault();
          void saveCurrentRequest();
        }}
      >
        <input
          class="ui-input sm-in flex-1"
          placeholder="Request name"
          aria-label="Request name"
          bind:value={saveName}
        />
        <UiSelect
          compact
          ariaLabel="Target collection"
          items={colItems}
          value={saveColId}
          onValueChange={(v) => (saveColId = v)}
        />
        <UiButton size="sm" variant="primary" type="submit" disabled={savingReq || !saveName.trim()}>Save</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => (saveBarOpen = false)}>Cancel</UiButton>
      </form>
    {/if}

    {#if client.errMsg}
      <div class="inline-banner err" role="alert">
        <span class="err-text">{client.errMsg}</span>
        <UiButton
          variant="icon"
          size="sm"
          icon="close"
          ariaLabel="Dismiss error"
          onclick={() => (client.errMsg = '')}
        />
      </div>
    {/if}

    <UiSplitPane
      storageKey="httpSplit"
      defaultSize={420}
      minFirst={240}
      maxFirst={760}
      minSecond={240}
      ariaLabel="Resize request and response panes"
    >
      {#snippet first()}
        <HttpRequestPane {client} />
      {/snippet}
      {#snippet second()}
        <HttpResponsePane {client} {onSafeCopy} />
      {/snippet}
    </UiSplitPane>
  </div>
{/snippet}

{#if protocol !== 'rest'}
  <HttpRealtimePanel mode={protocol} {onLog} />
{:else if sidebarOpen}
  <UiSplitPane
    storageKey="httpSidebarSplit"
    defaultSize={240}
    minFirst={180}
    maxFirst={400}
    minSecond={380}
    ariaLabel="Resize HTTP collections sidebar"
  >
    {#snippet first()}
      <HttpSidebar
        collections={client.collections}
        savedRequests={client.savedRequests}
        history={client.history}
        selectedRequestId={client.selectedRequestId}
        onSelectSaved={(s) => client.selectSavedRequest(s)}
        onSelectHistory={(r) => client.selectHistoryItem(r)}
        onCollectionsChanged={() => void client.refreshCollections()}
        onHistoryCleared={() => (client.history = [])}
        {onLog}
      />
    {/snippet}
    {#snippet second()}
      {@render restWorkspace()}
    {/snippet}
  </UiSplitPane>
{:else}
  {@render restWorkspace()}
{/if}

<style>
  .client-subbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  :global(.env-select) {
    min-width: 110px;
    max-width: 170px;
  }
  .rest-col {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    height: 100%;
  }
  .http-req-bar,
  .save-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .save-bar {
    padding: 6px 12px;
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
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
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
</style>
