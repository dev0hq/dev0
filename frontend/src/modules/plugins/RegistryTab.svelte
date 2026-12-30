<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import RegistryTrustControls from './RegistryTrustControls.svelte';
  import type {
    RegistryBookmark,
    RegistryEntry,
    RegistryEntryStatus,
    RegistrySignatureMode,
    RegistryTrustSummary,
  } from './api';

  let {
    indexUrl = $bindable(''),
    pinnedKey = $bindable(''),
    verifyMode = $bindable<RegistrySignatureMode>('any'),
    cosignPem = $bindable(''),
    cosignBundleUrl = $bindable(''),
    cosignBundleJson = $bindable(''),
    trustSummary = null,
    entries = [],
    bookmarks = [],
    officialPreset,
    loading = false,
    installingId = '',
    onLoad,
    onSelectPreset,
    onSaveBookmark,
    onDeleteBookmark,
    onRequestResetPin,
    onInstall,
    onUpdate,
  }: {
    indexUrl: string;
    pinnedKey?: string;
    verifyMode?: RegistrySignatureMode;
    cosignPem?: string;
    cosignBundleUrl?: string;
    cosignBundleJson?: string;
    trustSummary?: RegistryTrustSummary | null;
    entries: RegistryEntryStatus[];
    bookmarks: RegistryBookmark[];
    officialPreset: RegistryBookmark | null;
    loading: boolean;
    installingId: string;
    onLoad: () => void;
    onSelectPreset: (url: string) => void;
    onSaveBookmark: (name: string, url: string) => void;
    onDeleteBookmark: (id: string) => void;
    onRequestResetPin: (bookmark: RegistryBookmark) => void;
    onInstall: (entry: RegistryEntry) => void;
    onUpdate: (entry: RegistryEntry) => void;
  } = $props();

  function shortHash(sha?: string): string {
    if (!sha) return '—';
    return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
  }

  function safeHomepage(raw?: string): string | null {
    if (!raw) return null;
    try {
      const u = new URL(raw);
      return u.protocol === 'https:' || u.protocol === 'http:' ? u.toString() : null;
    } catch {
      return null;
    }
  }
</script>

<RegistryTrustControls
  bind:indexUrl
  bind:pinnedKey
  bind:verifyMode
  bind:cosignPem
  bind:cosignBundleUrl
  bind:cosignBundleJson
  {trustSummary}
  {bookmarks}
  {officialPreset}
  {loading}
  {onLoad}
  {onSelectPreset}
  {onSaveBookmark}
  {onDeleteBookmark}
  {onRequestResetPin}
/>

<p class="reg-note">
  Read-only SHA-256 index (1 MiB max) with fail-closed Ed25519 or Cosign verification. Installed and updated plugins are
  never auto-enabled or auto-approved.
</p>

{#if entries.length === 0 && !loading}
  <UiEmptyState
    icon="globe"
    title="No registry entries loaded"
    description="Pick the Official dev0 Registry preset or enter a trusted HTTPS/file JSON index URL to browse SHA-256 pinned packs and plugins."
    centered={true}
  />
{:else}
  {#each entries as item (`${item.entry.kind}:${item.entry.id}`)}
    {const entry = $derived(item.entry)}
    {const home = $derived(safeHomepage(entry.homepage))}
    <article class="reg-card">
      <div class="reg-head">
        <div class="reg-title-row">
          <strong class="reg-name">{entry.name}</strong>
          <span class="mono muted reg-id">{entry.id} · v{entry.version}</span>
          <span class="badge {entry.kind === 'pack' ? 'ok' : 'warn'}">{entry.kind}</span>
          {#if item.installed && item.updateAvailable}
            <span class="badge warn mono">Update {item.installedVersion || '?'} → {entry.version}</span>
          {:else if item.installed}
            <span class="badge ok">Installed</span>
          {/if}
        </div>
        {#if item.installed && item.updateAvailable}
          <UiButton
            size="sm"
            variant="primary"
            icon="download"
            loading={installingId === entry.id}
            disabled={installingId !== ''}
            onclick={() => onUpdate(entry)}
          >
            Update
          </UiButton>
        {:else if !item.installed}
          <UiButton
            size="sm"
            icon="download"
            loading={installingId === entry.id}
            disabled={installingId !== ''}
            onclick={() => onInstall(entry)}
          >
            Install
          </UiButton>
        {/if}
      </div>

      {#if entry.description}
        <p class="reg-desc">{entry.description}</p>
      {/if}

      {#if (item.addedCapabilities?.length ?? 0) > 0 || (item.removedCapabilities?.length ?? 0) > 0}
        <div class="reg-caps">
          <span class="reg-caps-label">Capability diff:</span>
          {#each item.addedCapabilities ?? [] as cap (`add-${cap}`)}
            <span class="badge warn mono">+{cap}</span>
          {/each}
          {#each item.removedCapabilities ?? [] as cap (`rem-${cap}`)}
            <span class="badge off mono">-{cap}</span>
          {/each}
        </div>
      {/if}

      <div class="reg-meta mono muted">
        <span title={entry.sha256}>sha256: {shortHash(entry.sha256)}</span>
        <span class="truncate" title={entry.downloadUrl}>{entry.downloadUrl}</span>
        {#if home}
          <a href={home} target="_blank" rel="noreferrer noopener">Homepage</a>
        {/if}
      </div>

      {#if (entry.capabilities?.length ?? 0) > 0}
        <div class="reg-caps">
          <span class="reg-caps-label">Capabilities:</span>
          {#each entry.capabilities ?? [] as cap (cap)}
            <span class="badge mono">{cap}</span>
          {/each}
        </div>
      {/if}
    </article>
  {/each}
{/if}

<style>
  .reg-note {
    margin: 0;
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .reg-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 7px;
  }
  .reg-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .reg-title-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    min-width: 0;
  }
  .reg-name {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .reg-id {
    font-size: 0.7857rem;
  }
  .reg-desc {
    margin: 0;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .reg-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 14px;
    font-size: 0.7857rem;
  }
  .reg-caps {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .reg-caps-label {
    font-size: 0.7857rem;
    color: var(--muted);
  }
</style>
