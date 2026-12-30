<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import PanelPreview from './PanelPreview.svelte';
  import PluginCard from './PluginCard.svelte';
  import PluginDbQueryDrawer from './PluginDbQueryDrawer.svelte';
  import type { PluginInfo, PluginPanelSchema } from './api';

  interface Props {
    plugins: PluginInfo[];
    loading: boolean;
    loadErr: string;
    busyId: string;
    panelPlugin: PluginInfo | null;
    panelSchema: PluginPanelSchema | null;
    panelLoading: boolean;
    panelActionBusy: string;
    dbQueryPlugin: PluginInfo | null;
    onRefresh: () => void;
    onBrowseRegistry: () => void;
    onCloseDbQuery: () => void;
    onLog: (source: string, level: string, message: string) => void;
    onRefreshPanel: () => void;
    onClosePanel: () => void;
    onPanelAction: (method: string, id: string) => void;
    onApprove: (plugin: PluginInfo) => void;
    onRevoke: (plugin: PluginInfo) => void;
    onRevokeSessionToken?: (plugin: PluginInfo) => void;
    onStart: (plugin: PluginInfo) => void;
    onStop: (plugin: PluginInfo) => void;
    onOpenPanel: (plugin: PluginInfo) => void;
    onOpenDbQuery: (plugin: PluginInfo) => void;
    onToggleAutoStart: (plugin: PluginInfo, enabled: boolean) => void;
    onUninstall: (plugin: PluginInfo) => void;
  }

  let {
    plugins,
    loading,
    loadErr,
    busyId,
    panelPlugin,
    panelSchema,
    panelLoading,
    panelActionBusy,
    dbQueryPlugin,
    onRefresh,
    onBrowseRegistry,
    onCloseDbQuery,
    onLog,
    onRefreshPanel,
    onClosePanel,
    onPanelAction,
    onApprove,
    onRevoke,
    onRevokeSessionToken,
    onStart,
    onStop,
    onOpenPanel,
    onOpenDbQuery,
    onToggleAutoStart,
    onUninstall,
  }: Props = $props();
</script>

{#if dbQueryPlugin}
  <PluginDbQueryDrawer plugin={dbQueryPlugin} onClose={onCloseDbQuery} {onLog} />
{/if}

{#if panelPlugin && panelSchema}
  <PanelPreview
    pluginName={panelPlugin.manifest.name}
    schema={panelSchema}
    loading={panelLoading}
    busyAction={panelActionBusy}
    onRefresh={onRefreshPanel}
    onClose={onClosePanel}
    onAction={onPanelAction}
  />
{/if}

{#if plugins.length === 0 && !loading}
  <UiEmptyState
    icon={loadErr ? 'alert-circle' : 'code'}
    title={loadErr ? 'Could not load plugins' : 'No plugins installed'}
    description={loadErr
      ? 'Check folder permissions or logs and try again.'
      : 'Install extensions from the Registry tab or add approved local plugins.'}
    centered={true}
  >
    {#snippet action()}
      {#if loadErr}
        <UiButton size="sm" icon="refresh" onclick={onRefresh}>Retry</UiButton>
      {:else}
        <UiButton size="sm" variant="primary" icon="globe" onclick={onBrowseRegistry}>Browse registry</UiButton>
      {/if}
    {/snippet}
  </UiEmptyState>
{:else}
  <div class="pl-list">
    {#each plugins as p (p.manifest.id)}
      <PluginCard
        plugin={p}
        busy={busyId === p.manifest.id}
        panelLoading={panelLoading && panelPlugin?.manifest.id === p.manifest.id}
        onApprove={() => onApprove(p)}
        onRevoke={() => onRevoke(p)}
        onRevokeSessionToken={onRevokeSessionToken ? () => onRevokeSessionToken(p) : undefined}
        onStart={() => onStart(p)}
        onStop={() => onStop(p)}
        onOpenPanel={() => onOpenPanel(p)}
        onOpenDbQuery={() => onOpenDbQuery(p)}
        onToggleAutoStart={(enabled) => onToggleAutoStart(p, enabled)}
        onUninstall={() => onUninstall(p)}
      />
    {/each}
  </div>
{/if}

<style>
  .pl-list {
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
  }
</style>
