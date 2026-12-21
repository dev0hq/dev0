<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { PackLoadError, PluginPack } from './api';

  interface Props {
    packs: PluginPack[];
    packErrors?: PackLoadError[];
    loading: boolean;
    loadErr: string;
    busyId: string;
    onRefresh: () => void;
    onBrowseRegistry: () => void;
    onUninstallPack: (pack: PluginPack) => void;
  }

  let {
    packs,
    packErrors = [],
    loading,
    loadErr,
    busyId,
    onRefresh,
    onBrowseRegistry,
    onUninstallPack,
  }: Props = $props();
</script>

{#if packErrors.length > 0}
  <div class="inline-banner warn pack-errs" role="alert">
    <div class="pack-errs-body">
      <strong>{packErrors.length} pack file{packErrors.length === 1 ? '' : 's'} failed to load</strong>
      {#each packErrors as pe (pe.file)}
        <div class="mono pack-err-line">{pe.file}: {pe.error}</div>
      {/each}
    </div>
    <UiButton size="sm" variant="ghost" icon="refresh" onclick={onRefresh}>Reload</UiButton>
  </div>
{/if}

{#if packs.length === 0 && !loading}
  <UiEmptyState
    icon={loadErr ? 'alert-circle' : 'layers'}
    title={loadErr ? 'Could not load packs' : 'No extension packs installed'}
    description={loadErr
      ? 'Check folder permissions or logs and try again.'
      : 'Install preset packs from the Registry tab to add service definitions, HTTP templates, log parsers, or project scaffolds.'}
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
  <div class="pl-pack-list">
    {#each packs as pack (pack.id)}
      <article class="pl-pack-row">
        <div class="pl-pack-main">
          <div class="row-gap-sm min-w-0">
            <strong class="pl-pack-name truncate">{pack.name}</strong>
            <span class="mono muted pl-pack-id">{pack.id}{pack.version ? ` v${pack.version}` : ''}</span>
            <span class="muted pl-pack-kind">Preset pack</span>
          </div>
          {#if pack.description}
            <p class="pl-pack-desc">{pack.description}</p>
          {/if}
          {#if (pack.serviceManifests?.length ?? 0) > 0 || (pack.logParsers?.length ?? 0) > 0 || (pack.httpTemplates?.length ?? 0) > 0 || (pack.scaffolds?.length ?? 0) > 0}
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
          {/if}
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
      </article>
    {/each}
  </div>
{/if}

<style>
  .pack-errs {
    align-items: flex-start;
    gap: 10px;
  }
  .pack-errs-body {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 0.8571rem;
  }
  .pack-err-line {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .pl-pack-list {
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
  }
  .pl-pack-row {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding: 9px 6px;
    border-bottom: 1px solid var(--border);
  }
  .pl-pack-row:last-child {
    border-bottom: none;
  }
  .pl-pack-row:hover {
    background: var(--surface-2);
  }
  .pl-pack-main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .pl-pack-name {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .pl-pack-id,
  .pl-pack-kind {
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
    gap: 4px;
  }
</style>
