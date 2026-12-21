<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { PluginPack } from './api';

  interface Props {
    packs: PluginPack[];
    loading: boolean;
    loadErr: string;
    busyId: string;
    onRefresh: () => void;
    onBrowseRegistry: () => void;
    onUninstallPack: (pack: PluginPack) => void;
  }

  let { packs, loading, loadErr, busyId, onRefresh, onBrowseRegistry, onUninstallPack }: Props = $props();
</script>

{#if packs.length === 0 && !loading}
  <UiEmptyState
    icon={loadErr ? 'alert-circle' : 'layers'}
    title={loadErr ? 'Could not load packs' : 'No declarative packs found'}
    description={loadErr
      ? 'Retry reading packs after checking permissions or logs.'
      : 'Install declarative packs from the Registry tab (zero executable code).'}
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
  {#each packs as pack (pack.id)}
    <article class="pl-pack-card">
      <div class="pl-pack-head">
        <div class="row-gap min-w-0">
          <strong class="pl-pack-name">{pack.name}</strong>
          <span class="mono muted pl-pack-id">{pack.id}{pack.version ? ` · v${pack.version}` : ''}</span>
          <span class="badge ok">Declarative</span>
        </div>
        <UiButton
          size="sm"
          variant="ghost"
          icon="trash"
          ariaLabel="Uninstall pack {pack.name}"
          disabled={busyId === pack.id}
          onclick={() => onUninstallPack(pack)}
        >
          Uninstall
        </UiButton>
      </div>
      {#if pack.description}
        <p class="pl-pack-desc">{pack.description}</p>
      {/if}
      <div class="pl-pack-caps">
        {#if (pack.serviceManifests?.length ?? 0) > 0}
          <span class="badge mono">{pack.serviceManifests?.length} services</span>
        {/if}
        {#if (pack.logParsers?.length ?? 0) > 0}
          <span class="badge mono">{pack.logParsers?.length} log parsers</span>
        {/if}
        {#if (pack.httpTemplates?.length ?? 0) > 0}
          <span class="badge mono">{pack.httpTemplates?.length} HTTP templates</span>
        {/if}
        {#if (pack.scaffolds?.length ?? 0) > 0}
          <span class="badge mono">{pack.scaffolds?.length} scaffolds</span>
        {/if}
      </div>
      {#if pack.filePath}
        <div class="mono muted pl-pack-path truncate" title={pack.filePath}>{pack.filePath}</div>
      {/if}
    </article>
  {/each}
{/if}

<style>
  .pl-pack-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pl-pack-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pl-pack-name {
    font-size: 1rem;
    font-weight: 600;
  }
  .pl-pack-id,
  .pl-pack-path {
    font-size: 0.7857rem;
  }
  .pl-pack-desc {
    margin: 0;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .pl-pack-caps {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
</style>
