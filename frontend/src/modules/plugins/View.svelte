<script lang="ts">
  import { onMount } from 'svelte';
  import { UiAlertDialog, UiButton, UiEmptyState, UiTabs, UiToolbar, type UiTabItem } from '../../components/ui';
  import type { ShellContext } from '../../lib/moduleTypes';
  import PanelPreview from './PanelPreview.svelte';
  import PluginCard from './PluginCard.svelte';
  import PluginDbQueryDrawer from './PluginDbQueryDrawer.svelte';
  import PluginsPackList from './PluginsPackList.svelte';
  import RegistryTab from './RegistryTab.svelte';
  import {
    pluginsApi,
    type PluginInfo,
    type PluginPack,
    type PluginPanelSchema,
    type RegistryBookmark,
    type RegistryEntry,
    type RegistryEntryStatus,
  } from './api';

  let { ctx }: { ctx: ShellContext } = $props();

  let activeTab = $state<'plugins' | 'packs' | 'registry'>('plugins');
  let plugins = $state.raw<PluginInfo[]>([]);
  let packs = $state.raw<PluginPack[]>([]);
  let registryEntries = $state.raw<RegistryEntryStatus[]>([]);
  let bookmarks = $state.raw<RegistryBookmark[]>([]);
  let officialPreset = $state<RegistryBookmark | null>(null);
  let registryUrl = $state('');
  let registryLoading = $state(false);
  let installingId = $state('');
  let loading = $state(false);
  let busyId = $state('');
  let errMsg = $state('');
  let loadErr = $state('');
  let approveTarget = $state<PluginInfo | null>(null);
  let revokeTarget = $state<PluginInfo | null>(null);
  let uninstallTarget = $state<{ kind: 'plugin' | 'pack'; id: string; name: string } | null>(null);
  let panelPlugin = $state<PluginInfo | null>(null);
  let panelSchema = $state.raw<PluginPanelSchema | null>(null);
  let panelLoading = $state(false);
  let panelActionBusy = $state('');
  let dbQueryPlugin = $state<PluginInfo | null>(null);

  const tabItems = $derived<UiTabItem[]>([
    { id: 'plugins', label: 'Plugins', count: plugins.length },
    { id: 'packs', label: 'Packs', count: packs.length },
    { id: 'registry', label: 'Registry', count: registryEntries.length },
  ]);

  const approveAddedCaps = $derived.by(() => {
    if (!approveTarget?.approved) return [] as string[];
    const prev = new Set(approveTarget.approvedCapabilities ?? []);
    return (approveTarget.manifest.capabilities ?? []).filter((c) => !prev.has(c));
  });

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
      const [pluginsRes, packsRes, bmRes, presetRes] = await Promise.allSettled([
        pluginsApi.listPlugins(),
        pluginsApi.listPacks(),
        pluginsApi.listRegistryBookmarks(),
        pluginsApi.officialRegistryPreset(),
      ]);
      const errs: string[] = [];
      if (pluginsRes.status === 'fulfilled') plugins = pluginsRes.value;
      else errs.push(`Plugins: ${String(pluginsRes.reason)}`);
      if (packsRes.status === 'fulfilled') packs = packsRes.value;
      else errs.push(`Packs: ${String(packsRes.reason)}`);
      if (bmRes.status === 'fulfilled') bookmarks = bmRes.value;
      if (presetRes.status === 'fulfilled') officialPreset = presetRes.value;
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

  function confirmUninstall() {
    const tgt = uninstallTarget;
    uninstallTarget = null;
    if (!tgt) return;
    if (tgt.kind === 'plugin') {
      clearPanelIf(tgt.id);
      void runPluginOp(tgt.id, `Uninstalled plugin "${tgt.name}"`, () => pluginsApi.uninstallPlugin(tgt.id));
    } else {
      void runPluginOp(tgt.id, `Uninstalled pack "${tgt.name}"`, () => pluginsApi.uninstallPack(tgt.id));
    }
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

  async function loadRegistry(overrideUrl?: string) {
    const url = (overrideUrl ?? registryUrl).trim();
    if (!url) return;
    registryUrl = url;
    registryLoading = true;
    errMsg = '';
    try {
      registryEntries = await pluginsApi.checkRegistryUpdates(url);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      registryLoading = false;
    }
  }

  async function saveBookmark(name: string, url: string) {
    errMsg = '';
    try {
      await pluginsApi.saveRegistryBookmark(name, url);
      bookmarks = await pluginsApi.listRegistryBookmarks();
      ctx.pushLog('plugins', 'ok', `Saved registry bookmark "${name}"`);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    }
  }

  async function deleteBookmark(id: string) {
    errMsg = '';
    try {
      await pluginsApi.deleteRegistryBookmark(id);
      bookmarks = await pluginsApi.listRegistryBookmarks();
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    }
  }

  async function installOrUpdateEntry(entry: RegistryEntry, isUpdate: boolean) {
    installingId = entry.id;
    errMsg = '';
    try {
      const res = isUpdate ? await pluginsApi.updateFromRegistry(entry) : await pluginsApi.installFromRegistry(entry);
      ctx.pushLog(
        'plugins',
        'ok',
        `${isUpdate ? 'Updated' : 'Installed'} ${res.kind} "${res.id}" v${res.version} (approval required)`,
      );
      await refresh();
      if (registryUrl.trim()) await loadRegistry();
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
    {#snippet center()}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Plugins, packs, and registry tabs"
        items={tabItems}
        value={activeTab}
        onValueChange={(v) => (activeTab = v as 'plugins' | 'packs' | 'registry')}
      />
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
        <UiEmptyState
          icon={loadErr ? 'alert-circle' : 'code'}
          title={loadErr ? 'Could not load plugins' : 'No plugins discovered'}
          description={loadErr
            ? 'Retry reading plugins after checking permissions or logs.'
            : 'Install extensions from the Registry tab or place approved binaries in your plugins directory.'}
          centered={true}
        >
          {#snippet action()}
            {#if loadErr}
              <UiButton size="sm" icon="refresh" onclick={() => void refresh()}>Retry</UiButton>
            {:else}
              <UiButton size="sm" variant="primary" icon="globe" onclick={() => (activeTab = 'registry')}>
                Browse registry
              </UiButton>
            {/if}
          {/snippet}
        </UiEmptyState>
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
            onToggleAutoStart={(enabled) =>
              void runPluginOp(
                p.manifest.id,
                `${enabled ? 'Enabled' : 'Disabled'} auto-start for "${p.manifest.name}"`,
                () => pluginsApi.setPluginAutoStart(p.manifest.id, enabled),
              )}
            onUninstall={() => (uninstallTarget = { kind: 'plugin', id: p.manifest.id, name: p.manifest.name })}
          />
        {/each}
      {/if}
    {:else if activeTab === 'registry'}
      <RegistryTab
        bind:indexUrl={registryUrl}
        entries={registryEntries}
        {bookmarks}
        {officialPreset}
        loading={registryLoading}
        {installingId}
        onLoad={() => void loadRegistry()}
        onSelectPreset={(url) => void loadRegistry(url)}
        onSaveBookmark={(name, url) => void saveBookmark(name, url)}
        onDeleteBookmark={(id) => void deleteBookmark(id)}
        onInstall={(entry) => void installOrUpdateEntry(entry, false)}
        onUpdate={(entry) => void installOrUpdateEntry(entry, true)}
      />
    {:else}
      <PluginsPackList
        {packs}
        {loading}
        {loadErr}
        {busyId}
        onRefresh={() => void refresh()}
        onBrowseRegistry={() => (activeTab = 'registry')}
        onUninstallPack={(pack) => (uninstallTarget = { kind: 'pack', id: pack.id, name: pack.name })}
      />
    {/if}
  </div>
</div>

<UiAlertDialog
  open={approveTarget !== null}
  title="Approve plugin execution?"
  description="Out-of-process plugins run locally with the capabilities listed below. Approval pins this exact binary SHA-256 digest and capability set."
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
        {#if approveTarget.approved && approveTarget.approvedSha256 && approveTarget.approvedSha256.toLowerCase() !== approveTarget.manifest.sha256.toLowerCase()}
          <div>Previous SHA-256: {approveTarget.approvedSha256}</div>
        {/if}
        <div>Capabilities: {(approveTarget.manifest.capabilities ?? []).join(', ') || 'none'}</div>
        {#if approveAddedCaps.length > 0}
          <div>Added capabilities: {approveAddedCaps.join(', ')}</div>
        {/if}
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

<UiAlertDialog
  open={uninstallTarget !== null}
  title={`Uninstall ${uninstallTarget?.kind ?? 'item'} "${uninstallTarget?.name ?? ''}"?`}
  description={uninstallTarget?.kind === 'plugin'
    ? 'Stops the plugin process, revokes approval, and permanently deletes its plugin folder.'
    : 'Permanently deletes this declarative pack file.'}
  onClose={() => (uninstallTarget = null)}
>
  {#snippet actions()}
    <UiButton onclick={() => (uninstallTarget = null)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={confirmUninstall}>Uninstall</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .pl-body {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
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
