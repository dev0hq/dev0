<script lang="ts">
  import { UiButton, UiSelect, UiSplitPane, UiTabs, type UiSelectItem, type UiTabItem } from '../../components/ui';
  import { httpApi } from '../../modules/http/api';
  import HttpRealtimePanel from './HttpRealtimePanel.svelte';
  import HttpRequestPane from './HttpRequestPane.svelte';
  import HttpResponsePane from './HttpResponsePane.svelte';
  import HttpRunnerDialog from './HttpRunnerDialog.svelte';
  import HttpSidebar from './HttpSidebar.svelte';
  import HttpTabBar from './HttpTabBar.svelte';
  import type { HttpClientState } from './httpClientState.svelte';
  import { METHOD_OPTIONS, type HttpClientProtocol } from './httpHelpers';

  interface Props {
    client: HttpClientState;
    protocol: HttpClientProtocol;
    sidebarOpen: boolean;
    saveBarOpen: boolean;
    onProtocolChange: (p: HttpClientProtocol) => void;
    onToggleSidebar: () => void;
    onCloseSaveBar: () => void;
    onSafeCopy: (text: string, okMsg: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    client,
    protocol,
    sidebarOpen,
    saveBarOpen,
    onProtocolChange,
    onToggleSidebar,
    onCloseSaveBar,
    onSafeCopy,
    onLog,
  }: Props = $props();

  let saveName = $state('');
  let saveColId = $state('');
  let savingReq = $state(false);
  let prevSaveBarOpen = false;

  const protocolTabs: UiTabItem[] = [
    { id: 'rest', label: 'REST' },
    { id: 'graphql', label: 'GraphQL' },
    { id: 'ws', label: 'WS' },
    { id: 'sse', label: 'SSE' },
  ];

  const colItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Unfiled' },
    ...client.collections.map((c) => ({ value: c.id, label: c.name })),
  ]);

  $effect(() => {
    if (saveBarOpen && !prevSaveBarOpen) {
      saveName = client.selectedRequestName || `${client.method} ${client.url.replace(/^https?:\/\/[^/]+/, '') || '/'}`;
      saveColId = client.selectedCollectionId || client.collections[0]?.id || '';
    }
    prevSaveBarOpen = saveBarOpen;
  });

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
      const savedReq = saved.request as { secretRef?: string; hasAuthSecret?: boolean };
      client.secretRef = savedReq.secretRef ?? '';
      client.hasAuthSecret = Boolean(savedReq.hasAuthSecret);
      onCloseSaveBar();
      void client.refreshCollections();
      void client.refreshRules();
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
  {#if client.selectedRequestName && protocol === 'rest'}
    <span class="muted req-name truncate">{client.selectedRequestName}</span>
  {/if}
</div>

{#snippet restWorkspace()}
  <div class="rest-col">
    <HttpTabBar
      tabs={client.tabSummaries}
      activeTabId={client.activeTabId}
      onSelect={(id) => client.selectTab(id)}
      onAdd={() => client.addTab()}
      onClose={(id) => client.closeTab(id)}
    />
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
        value={client.url}
        oninput={(e) => client.setUrl((e.currentTarget as HTMLInputElement).value)}
        onkeydown={(e) => {
          if (e.key === 'Enter' && !client.sending) {
            e.preventDefault();
            void client.sendReq();
          }
        }}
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
        <UiButton size="sm" type="submit" disabled={savingReq || !saveName.trim()}>Save</UiButton>
        <UiButton size="sm" variant="ghost" onclick={onCloseSaveBar}>Cancel</UiButton>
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
        <HttpRequestPane {client} {onLog} />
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
        onRunCollection={(col) => void client.runCollection(col.id)}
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

<HttpRunnerDialog
  open={client.runnerDialogOpen}
  running={client.runningCollection}
  result={client.runnerResult}
  progressSteps={client.runnerProgressSteps}
  historyVersion={client.runnerHistoryVersion}
  error={client.runnerErr}
  stopOnError={client.runnerStopOnError}
  onStopOnErrorChange={(v) => (client.runnerStopOnError = v)}
  onRerun={() => void client.runCollection(client.runnerCollectionId, client.runnerStopOnError)}
  onClose={() => (client.runnerDialogOpen = false)}
/>

<style>
  .client-subbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .req-name {
    font-size: 0.7857rem;
    max-width: 240px;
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
    background: var(--bg);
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
