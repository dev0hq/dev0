<script lang="ts">
  import { onMount } from 'svelte';
  import { UiAlertDialog, UiButton, UiEmptyState, UiTabs, UiToolbar, type UiTabItem } from '../../components/ui';
  import type { ShellContext } from '../../lib/moduleTypes';
  import PanelPreview from './PanelPreview.svelte';
  import PluginCard from './PluginCard.svelte';
  import PluginDbQueryDrawer from './PluginDbQueryDrawer.svelte';
  import RegistryTab from './RegistryTab.svelte';
  import { pluginsApi, type PluginInfo, type PluginPack, type PluginPanelSchema, type RegistryEntry } from './api';

  let { ctx }: { ctx: ShellContext } = $props();

  let activeTab = $state<'plugins' | 'packs' | 'registry'>('plugins');
  let plugins = $state.raw<PluginInfo[]>([]);
  let packs = $state.raw<PluginPack[]>([]);
  let registryEntries = $state.raw<RegistryEntry[]>([]);
  let registryUrl = $state('');
  let registryLoading = $state(false);
  let installingId = $state('');
  let loading = $state(false);
  let busyId = $state('');
  let errMsg = $state('');
  let loadErr = $state('');
  let approveTarget = $state<PluginInfo | null>(null);
  let revokeTarget = $state<PluginInfo | null>(null);
  let panelPlugin = $state<PluginInfo | null>(null);
  let panelSchema = $state.raw<PluginPanelSchema | null>(null);
  let panelLoading = $state(false);
  let panelActionBusy = $state('');
  let dbQueryPlugin = $state<PluginInfo | null>(null);

  const tabItems = $derived<UiTabItem[]>([
    { id: 'plugins', label: 'Plugins', icon: 'code', count: plugins.length },
    { id: 'packs', label: 'Packs', icon: 'layers', count: packs.length },
    { id: 'registry', label: 'Registry', icon: 'globe', count: registryEntries.length },
  ]);

  function clearPanelIf(id: string) {
    if (panelPlugin?.manifest.id === id) {
      panelPlugin = null;
      panelSchema = null;
    }
    if (dbQueryPlugin?.manifest.id === id) {
      dbQueryPlugin = null;
    }
  }

  async function refresh() {
    loading = true;
    errMsg = '';
    loadErr = '';
    try {
      const [pluginsRes, packsRes] = await Promise.allSettled([pluginsApi.listPlugins(), pluginsApi.listPacks()]);
      const errs: string[] = [];
      if (pluginsRes.status === 'fulfilled') plugins = pluginsRes.value;
      else errs.push(`Plugins: ${String(pluginsRes.reason)}`);
      if (packsRes.status === 'fulfilled') packs = packsRes.value;
      else errs.push(`Packs: ${String(packsRes.reason)}`);
      if (errs.length > 0) {
        const msg = errs.join(' · ');
        errMsg = msg;
        loadErr = msg;
        ctx.pushLog('plugins', 'err', msg);
      }
    } finally {
      loading = false;
    }
  }

  async function runPluginOp(id: string, okMsg: string, op: () => Promise<unknown>) {
    busyId = id;
    errMsg = '';
    try {
      await op();
      ctx.pushLog('plugins', 'ok', okMsg);
      await refresh();
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      busyId = '';
    }
  }

  function confirmApprove() {
    const tgt = approveTarget;
    approveTarget = null;
    if (tgt) {
      void runPluginOp(tgt.manifest.id, `Approved plugin "${tgt.manifest.name}"`, () =>
        pluginsApi.approvePlugin(tgt.manifest.id),
      );
    }
  }

  function confirmRevoke() {
    const tgt = revokeTarget;
    revokeTarget = null;
    if (!tgt) return;
    clearPanelIf(tgt.manifest.id);
    void runPluginOp(tgt.manifest.id, `Revoked plugin "${tgt.manifest.name}"`, () =>
      pluginsApi.revokePlugin(tgt.manifest.id),
    );
  }

  async function openPanel(p: PluginInfo) {
    panelPlugin = p;
    panelLoading = true;
    errMsg = '';
    try {
      panelSchema = await pluginsApi.renderPluginPanel(p.manifest.id);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      panelLoading = false;
    }
  }

  async function triggerPanelAction(method: string, actionId: string) {
    if (!panelPlugin) return;
    panelActionBusy = actionId;
    errMsg = '';
    try {
      await pluginsApi.callPluginAction(panelPlugin.manifest.id, method, {});
      ctx.pushLog('plugins', 'ok', `Ran panel action "${actionId}" on ${panelPlugin.manifest.name}`);
      await openPanel(panelPlugin);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      panelActionBusy = '';
    }
  }

  async function loadRegistry() {
    if (!registryUrl.trim()) return;
    registryLoading = true;
    errMsg = '';
    try {
      registryEntries = await pluginsApi.listPluginRegistry(registryUrl.trim());
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      registryLoading = false;
    }
  }

  async function installEntry(entry: RegistryEntry) {
    installingId = entry.id;
    errMsg = '';
    try {
      const res = await pluginsApi.installFromRegistry(entry);
      ctx.pushLog('plugins', 'ok', `Installed ${res.kind} "${res.id}" v${res.version} (unapproved)`);
      await refresh();
      activeTab = res.kind === 'pack' ? 'packs' : 'plugins';
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      installingId = '';
    }
  }

  onMount(() => void refresh());
</script>

<div class="workbench">
  <UiToolbar title="Plugins">
    {#snippet meta()}
      <span class="muted">{plugins.length} plugins, {packs.length} packs</span>
    {/snippet}
    {#snippet actions()}
      <UiButton size="sm" icon="refresh" {loading} onclick={() => void refresh()}>Refresh</UiButton>
    {/snippet}
  </UiToolbar>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-text">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <div class="pl-tabs-bar">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Plugins, packs, and registry tabs"
      items={tabItems}
      value={activeTab}
      onValueChange={(v) => (activeTab = v as 'plugins' | 'packs' | 'registry')}
    />
  </div>

  <div class="pl-body">
    {#if activeTab === 'plugins'}
      {#if dbQueryPlugin}
        <PluginDbQueryDrawer
          plugin={dbQueryPlugin}
          onClose={() => (dbQueryPlugin = null)}
          onLog={(source, level, message) => ctx.pushLog(source, level, message)}
        />
      {/if}

      {#if panelPlugin && panelSchema}
        <PanelPreview
          pluginName={panelPlugin.manifest.name}
          schema={panelSchema}
          loading={panelLoading}
          busyAction={panelActionBusy}
          onRefresh={() => panelPlugin && void openPanel(panelPlugin)}
          onClose={() => {
            panelPlugin = null;
            panelSchema = null;
          }}
          onAction={(method, id) => void triggerPanelAction(method, id)}
        />
      {/if}

      {#if plugins.length === 0 && !loading}
        {#if loadErr}
          <UiEmptyState
            icon="alert-circle"
            title="Could not load plugins"
            description="Retry reading plugins.d after checking permissions or logs."
            centered={true}
          >
            {#snippet action()}
              <UiButton size="sm" icon="refresh" onclick={() => void refresh()}>Retry</UiButton>
            {/snippet}
          </UiEmptyState>
        {:else}
          <UiEmptyState
            icon="code"
            title="No plugins discovered"
            description="Place out-of-process stdio JSON-RPC plugins in plugins.d/. Each plugin requires explicit SHA-256 and capability approval before starting."
            centered={true}
          />
        {/if}
      {:else}
        {#each plugins as p (p.manifest.id)}
          <PluginCard
            plugin={p}
            busy={busyId === p.manifest.id}
            panelLoading={panelLoading && panelPlugin?.manifest.id === p.manifest.id}
            onApprove={() => (approveTarget = p)}
            onRevoke={() => (revokeTarget = p)}
            onStart={() =>
              void runPluginOp(p.manifest.id, `Started plugin "${p.manifest.name}"`, () =>
                pluginsApi.startPlugin(p.manifest.id),
              )}
            onStop={() => {
              clearPanelIf(p.manifest.id);
              void runPluginOp(p.manifest.id, `Stopped plugin "${p.manifest.name}"`, () =>
                pluginsApi.stopPlugin(p.manifest.id),
              );
            }}
            onOpenPanel={() => void openPanel(p)}
            onOpenDbQuery={() => (dbQueryPlugin = p)}
          />
        {/each}
      {/if}
    {:else if activeTab === 'registry'}
      <RegistryTab
        bind:indexUrl={registryUrl}
        entries={registryEntries}
        loading={registryLoading}
        {installingId}
        onLoad={() => void loadRegistry()}
        onInstall={(entry) => void installEntry(entry)}
      />
    {:else if packs.length === 0 && !loading}
      {#if loadErr}
        <UiEmptyState
          icon="alert-circle"
          title="Could not load packs"
          description="Retry reading packs.d after checking permissions or logs."
          centered={true}
        >
          {#snippet action()}
            <UiButton size="sm" icon="refresh" onclick={() => void refresh()}>Retry</UiButton>
          {/snippet}
        </UiEmptyState>
      {:else}
        <UiEmptyState
          icon="layers"
          title="No declarative packs found"
          description="Add declarative JSON extension packs under packs.d/ (zero executable code)."
          centered={true}
        />
      {/if}
    {:else}
      {#each packs as pack (pack.id)}
        <article class="pl-card">
          <div class="pl-card-head">
            <div class="row-gap min-w-0">
              <strong class="pl-name">{pack.name}</strong>
              <span class="mono muted pl-id">{pack.id}{pack.version ? ` · v${pack.version}` : ''}</span>
              <span class="pl-badge ok">Declarative</span>
            </div>
          </div>
          {#if pack.description}
            <p class="pl-desc">{pack.description}</p>
          {/if}
          <div class="pl-caps">
            <span class="pl-badge mono">{pack.serviceManifests?.length ?? 0} services</span>
            <span class="pl-badge mono">{pack.logParsers?.length ?? 0} log parsers</span>
            <span class="pl-badge mono">{pack.httpTemplates?.length ?? 0} HTTP templates</span>
            <span class="pl-badge mono">{pack.scaffolds?.length ?? 0} scaffolds</span>
          </div>
          {#if pack.filePath}
            <div class="mono muted pl-path truncate" title={pack.filePath}>{pack.filePath}</div>
          {/if}
        </article>
      {/each}
    {/if}
  </div>
</div>

<UiAlertDialog
  open={approveTarget !== null}
  title="Approve plugin execution?"
  description="Out-of-process plugins run on your machine with the capabilities listed below. Approval pins this exact binary SHA-256 digest and capability set."
  onClose={() => (approveTarget = null)}
>
  {#snippet body()}
    {#if approveTarget}
      <div class="pl-dialog-meta mono">
        <div>
          <strong>{approveTarget.manifest.name}</strong> ({approveTarget.manifest.id} v{approveTarget.manifest.version})
        </div>
        <div>Entry: {approveTarget.manifest.entry}</div>
        <div>SHA-256: {approveTarget.manifest.sha256}</div>
        <div>Capabilities: {(approveTarget.manifest.capabilities ?? []).join(', ') || 'none'}</div>
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={() => (approveTarget = null)}>Cancel</UiButton>
    <UiButton variant="primary" onclick={confirmApprove}>Approve plugin</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={revokeTarget !== null}
  title="Revoke plugin approval?"
  description="Stops the plugin process if running and removes its pinned SHA-256 approval."
  onClose={() => (revokeTarget = null)}
>
  {#snippet actions()}
    <UiButton onclick={() => (revokeTarget = null)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={confirmRevoke}>Revoke</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .pl-tabs-bar {
    padding: 0 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .pl-body {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .pl-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pl-card-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pl-name {
    font-size: 1rem;
    font-weight: 600;
  }
  .pl-id,
  .pl-path {
    font-size: 0.7857rem;
  }
  .pl-desc {
    margin: 0;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .pl-caps {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .pl-badge {
    font-size: 0.7857rem;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .pl-badge.ok {
    border-color: color-mix(in srgb, var(--teal) 40%, var(--border));
    background: var(--teal-bg);
    color: var(--teal);
  }
  .pl-dialog-meta {
    font-size: 0.7857rem;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text-2);
    overflow-wrap: anywhere;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .err-text {
    overflow-wrap: anywhere;
    flex: 1;
    min-width: 0;
  }
</style>
