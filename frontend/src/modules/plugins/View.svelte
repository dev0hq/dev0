<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiTabs, UiToolbar, type UiTabItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { ShellContext } from '../../lib/moduleTypes';
  import PluginDialogs from './PluginDialogs.svelte';
  import PluginsPackList from './PluginsPackList.svelte';
  import PluginsTabContent from './PluginsTabContent.svelte';
  import RegistryTab from './RegistryTab.svelte';
  import {
    pluginsApi,
    type PackLoadError,
    type PluginInfo,
    type PluginPack,
    type PluginPanelSchema,
    type PluginPanelUpdateEvent,
    type RegistryBookmark,
    type RegistryEntry,
    type RegistryEntryStatus,
    type RegistrySignatureMode,
    type RegistryTrustSummary,
  } from './api';

  let { ctx }: { ctx: ShellContext } = $props();

  let activeTab = $state<'plugins' | 'packs' | 'registry'>('plugins');
  let plugins = $state.raw<PluginInfo[]>([]);
  let packs = $state.raw<PluginPack[]>([]);
  let packErrors = $state.raw<PackLoadError[]>([]);
  let registryEntries = $state.raw<RegistryEntryStatus[]>([]);
  let registryTrust = $state.raw<RegistryTrustSummary | null>(null);
  let bookmarks = $state.raw<RegistryBookmark[]>([]);
  let officialPreset = $state<RegistryBookmark | null>(null);
  let registryUrl = $state('');
  let registryPinnedKey = $state('');
  let registryVerifyMode = $state<RegistrySignatureMode>('any');
  let registryCosignPem = $state('');
  let registryCosignBundleUrl = $state('');
  let registryCosignBundleJson = $state('');
  let registryLoading = $state(false);
  let installingId = $state('');
  let loading = $state(false);
  let busyId = $state('');
  let errMsg = $state('');
  let loadErr = $state('');
  let approveTarget = $state<PluginInfo | null>(null);
  let revokeTarget = $state<PluginInfo | null>(null);
  let resetPinTarget = $state<RegistryBookmark | null>(null);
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

  function clearPanelIf(id: string) {
    if (panelPlugin?.manifest.id === id) {
      panelPlugin = null;
      panelSchema = null;
    }
    if (dbQueryPlugin?.manifest.id === id) {
      dbQueryPlugin = null;
    }
  }

  async function refresh(reloadPacks = false) {
    loading = true;
    errMsg = '';
    loadErr = '';
    try {
      const [pluginsRes, packsRes, bmRes, presetRes] = await Promise.allSettled([
        pluginsApi.listPlugins(),
        reloadPacks ? pluginsApi.reloadPacks() : pluginsApi.listPacksDetailed(),
        pluginsApi.listRegistryBookmarks(),
        pluginsApi.officialRegistryPreset(),
      ]);
      const errs: string[] = [];
      if (pluginsRes.status === 'fulfilled') plugins = pluginsRes.value;
      else errs.push(`Plugins: ${String(pluginsRes.reason)}`);
      if (packsRes.status === 'fulfilled') {
        packs = packsRes.value.packs ?? [];
        packErrors = packsRes.value.errors ?? [];
      } else {
        errs.push(`Packs: ${String(packsRes.reason)}`);
      }
      if (bmRes.status === 'fulfilled') bookmarks = bmRes.value;
      if (presetRes.status === 'fulfilled') officialPreset = presetRes.value;
      if (errs.length > 0) {
        const msg = errs.join('; ');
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
    registryTrust = null;
    try {
      const res = await pluginsApi.checkRegistryUpdatesVerified({
        indexUrl: url,
        mode: registryVerifyMode,
        pinnedEd25519Key: registryPinnedKey.trim() || undefined,
        cosignPublicKeyPem: registryCosignPem.trim() || undefined,
        cosignBundleUrl: registryCosignBundleUrl.trim() || undefined,
        cosignBundleJson: registryCosignBundleJson.trim() || undefined,
      });
      registryEntries = res.entries ?? [];
      registryTrust = res.trust ?? null;
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      registryLoading = false;
    }
  }

  async function confirmResetPin() {
    const tgt = resetPinTarget;
    resetPinTarget = null;
    if (!tgt) return;
    errMsg = '';
    try {
      await pluginsApi.clearRegistryBookmarkPin(tgt.id);
      bookmarks = await pluginsApi.listRegistryBookmarks();
      ctx.pushLog('plugins', 'ok', `Reset TOFU pin for registry "${tgt.name}"`);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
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

  let offPanelUpdate: (() => void) | null = null;

  onMount(() => {
    void refresh();
    if (coreApi.isDesktop()) {
      offPanelUpdate = Events.On('plugins:panel-update', (ev: { data?: PluginPanelUpdateEvent }) => {
        const payload = ev?.data;
        if (payload && panelPlugin?.manifest.id === payload.pluginId && payload.schema) {
          panelSchema = payload.schema;
        }
      });
    }
  });

  onDestroy(() => {
    offPanelUpdate?.();
    offPanelUpdate = null;
  });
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
      <UiButton size="sm" variant="ghost" icon="refresh" {loading} onclick={() => void refresh(activeTab === 'packs')}>
        {activeTab === 'packs' ? 'Reload packs' : 'Refresh'}
      </UiButton>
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
      <PluginsTabContent
        {plugins}
        {loading}
        {loadErr}
        {busyId}
        {panelPlugin}
        {panelSchema}
        {panelLoading}
        {panelActionBusy}
        {dbQueryPlugin}
        onRefresh={() => void refresh()}
        onBrowseRegistry={() => (activeTab = 'registry')}
        onCloseDbQuery={() => (dbQueryPlugin = null)}
        onLog={(source, level, message) => ctx.pushLog(source, level, message)}
        onRefreshPanel={() => panelPlugin && void openPanel(panelPlugin)}
        onClosePanel={() => {
          panelPlugin = null;
          panelSchema = null;
        }}
        onPanelAction={(method, id) => void triggerPanelAction(method, id)}
        onApprove={(p) => (approveTarget = p)}
        onRevoke={(p) => (revokeTarget = p)}
        onRevokeSessionToken={(p) =>
          void runPluginOp(p.manifest.id, `Revoked session token for "${p.manifest.name}"`, () =>
            pluginsApi.revokePluginSessionToken(p.manifest.id),
          )}
        onStart={(p) =>
          void runPluginOp(p.manifest.id, `Started plugin "${p.manifest.name}"`, () =>
            pluginsApi.startPlugin(p.manifest.id),
          )}
        onStop={(p) => {
          clearPanelIf(p.manifest.id);
          void runPluginOp(p.manifest.id, `Stopped plugin "${p.manifest.name}"`, () =>
            pluginsApi.stopPlugin(p.manifest.id),
          );
        }}
        onOpenPanel={(p) => void openPanel(p)}
        onOpenDbQuery={(p) => (dbQueryPlugin = p)}
        onToggleAutoStart={(p, enabled) =>
          void runPluginOp(
            p.manifest.id,
            `${enabled ? 'Enabled' : 'Disabled'} auto-start for "${p.manifest.name}"`,
            () => pluginsApi.setPluginAutoStart(p.manifest.id, enabled),
          )}
        onUninstall={(p) => (uninstallTarget = { kind: 'plugin', id: p.manifest.id, name: p.manifest.name })}
      />
    {:else if activeTab === 'registry'}
      <RegistryTab
        bind:indexUrl={registryUrl}
        bind:pinnedKey={registryPinnedKey}
        bind:verifyMode={registryVerifyMode}
        bind:cosignPem={registryCosignPem}
        bind:cosignBundleUrl={registryCosignBundleUrl}
        bind:cosignBundleJson={registryCosignBundleJson}
        trustSummary={registryTrust}
        entries={registryEntries}
        {bookmarks}
        {officialPreset}
        loading={registryLoading}
        {installingId}
        onLoad={() => void loadRegistry()}
        onSelectPreset={(url) => void loadRegistry(url)}
        onSaveBookmark={(name, url) => void saveBookmark(name, url)}
        onDeleteBookmark={(id) => void deleteBookmark(id)}
        onRequestResetPin={(bm) => (resetPinTarget = bm)}
        onInstall={(entry) => void installOrUpdateEntry(entry, false)}
        onUpdate={(entry) => void installOrUpdateEntry(entry, true)}
      />
    {:else}
      <PluginsPackList
        {packs}
        {packErrors}
        {loading}
        {loadErr}
        {busyId}
        onRefresh={() => void refresh(true)}
        onBrowseRegistry={() => (activeTab = 'registry')}
        onUninstallPack={(pack) => (uninstallTarget = { kind: 'pack', id: pack.id, name: pack.name })}
      />
    {/if}
  </div>
</div>

<PluginDialogs
  {approveTarget}
  {revokeTarget}
  {uninstallTarget}
  {resetPinTarget}
  onCancelApprove={() => (approveTarget = null)}
  onConfirmApprove={confirmApprove}
  onCancelRevoke={() => (revokeTarget = null)}
  onConfirmRevoke={confirmRevoke}
  onCancelUninstall={() => (uninstallTarget = null)}
  onConfirmUninstall={confirmUninstall}
  onCancelResetPin={() => (resetPinTarget = null)}
  onConfirmResetPin={() => void confirmResetPin()}
/>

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
  .err-text {
    overflow-wrap: anywhere;
    flex: 1;
    min-width: 0;
  }
</style>
