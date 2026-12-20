<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState, UiStatusDot } from '../../components/ui';
  import type { ServicePresetManifest } from '../../modules/services/api';

  interface Props {
    open: boolean;
    presets: ServicePresetManifest[];
    installedIds: string[];
    loading?: boolean;
    installingId?: string;
    error?: string;
    onInstall: (id: string) => void;
    onRetry?: () => void;
    onClose: () => void;
  }

  let {
    open,
    presets,
    installedIds,
    loading = false,
    installingId = '',
    error = '',
    onInstall,
    onRetry,
    onClose,
  }: Props = $props();

  const installedSet = $derived(new Set(installedIds.map((id) => id.toLowerCase())));
  const busy = $derived(installingId !== '');

  function categoryLabel(cat: string): string {
    if (!cat) return 'custom';
    return cat.toLowerCase();
  }

  function portLabel(ports: number[]): string {
    if (!ports || ports.length === 0) return 'none';
    return ports.map((p) => `:${p}`).join(', ');
  }
</script>

<UiDialog
  {open}
  {onClose}
  title="Add service preset"
  description="Install an opt-in manifest into services.d/. Built-in defaults stay unchanged."
  level="modal"
  width="560px"
  padding="20px"
  dismissible={!busy}
>
  <div class="preset-body">
    {#if error}
      <div class="preset-error" role="alert">
        <span>{error}</span>
        {#if onRetry && presets.length === 0}
          <UiButton size="sm" variant="ghost" onclick={onRetry}>Retry</UiButton>
        {/if}
      </div>
    {/if}

    {#if loading && presets.length === 0}
      <UiEmptyState icon="services" title="Loading presets…" centered />
    {:else if presets.length === 0}
      <UiEmptyState
        icon="services"
        title="No presets available"
        description="Opt-in service presets will appear here when loaded from the desktop runtime."
        centered
      />
    {:else}
      <ul class="preset-list" aria-label="Available service presets">
        {#each presets as preset (preset.id)}
          {@const installed = installedSet.has(preset.id.toLowerCase())}
          {@const installing = installingId === preset.id}
          <li class="preset-row">
            <div class="preset-info">
              <div class="preset-head">
                <span class="preset-name">{preset.name}</span>
                <span class="badge off preset-cat">{categoryLabel(preset.category)}</span>
                {#if preset.version}
                  <span class="mono muted preset-ver">v{preset.version}</span>
                {/if}
              </div>
              <div class="preset-meta mono">
                <span>ports {portLabel(preset.defaultPorts)}</span>
                {#if preset.binaryNames?.length}
                  <span aria-hidden="true">·</span>
                  <span>{preset.binaryNames[0]}</span>
                {/if}
                {#if preset.healthProbe}
                  <span aria-hidden="true">·</span>
                  <span>{preset.healthProbe}</span>
                {/if}
              </div>
            </div>
            <div class="preset-action">
              {#if installed}
                <UiStatusDot tone="ok" label="Installed" />
              {:else}
                <UiButton
                  size="sm"
                  variant="primary"
                  icon="plus"
                  loading={installing}
                  disabled={busy}
                  onclick={() => onInstall(preset.id)}
                >
                  {installing ? 'Adding…' : 'Add'}
                </UiButton>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {/if}

    <div class="preset-footer">
      <UiButton disabled={busy} onclick={onClose}>Close</UiButton>
    </div>
  </div>
</UiDialog>

<style>
  .preset-body {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .preset-error {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--red-border);
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.8571rem;
  }
  .preset-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 360px;
    overflow-y: auto;
  }
  .preset-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }
  .preset-row:hover {
    background: var(--surface-2);
    border-color: var(--border-strong);
  }
  .preset-info {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }
  .preset-head {
    display: flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
  }
  .preset-name {
    font-weight: 600;
    color: var(--text);
  }
  .preset-cat {
    font-size: 0.7857rem;
    text-transform: lowercase;
  }
  .preset-ver {
    font-size: 0.7857rem;
  }
  .preset-meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    font-size: 0.7857rem;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
  .preset-action {
    flex: none;
    display: inline-flex;
    align-items: center;
  }
  .preset-footer {
    display: flex;
    justify-content: flex-end;
    padding-top: 4px;
  }
</style>
