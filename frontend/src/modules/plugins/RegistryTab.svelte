<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { RegistryBookmark, RegistryEntry, RegistryEntryStatus } from './api';

  let {
    indexUrl = $bindable(''),
    pinnedKey = $bindable(''),
    entries = [],
    bookmarks = [],
    officialPreset,
    loading = false,
    installingId = '',
    onLoad,
    onSelectPreset,
    onSaveBookmark,
    onDeleteBookmark,
    onInstall,
    onUpdate,
  }: {
    indexUrl: string;
    pinnedKey?: string;
    entries: RegistryEntryStatus[];
    bookmarks: RegistryBookmark[];
    officialPreset: RegistryBookmark | null;
    loading: boolean;
    installingId: string;
    onLoad: () => void;
    onSelectPreset: (url: string) => void;
    onSaveBookmark: (name: string, url: string) => void;
    onDeleteBookmark: (id: string) => void;
    onInstall: (entry: RegistryEntry) => void;
    onUpdate: (entry: RegistryEntry) => void;
  } = $props();

  let bookmarkName = $state('');
  let showBookmarkForm = $state(false);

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

  function submitBookmark() {
    const cleanUrl = indexUrl.trim();
    if (!cleanUrl) return;
    const cleanName = bookmarkName.trim() || deriveHostLabel(cleanUrl);
    onSaveBookmark(cleanName, cleanUrl);
    bookmarkName = '';
    showBookmarkForm = false;
  }

  function deriveHostLabel(raw: string): string {
    try {
      return new URL(raw).hostname || 'Custom registry';
    } catch {
      return 'Custom registry';
    }
  }
</script>

<div class="reg-toolbar">
  <input
    class="reg-input mono"
    type="url"
    placeholder="https://registry.example.com/index.json or file:///path/to/index.json"
    aria-label="Registry index URL"
    bind:value={indexUrl}
    onkeydown={(e) => {
      if (e.key === 'Enter' && indexUrl.trim()) onLoad();
    }}
  />
  <UiButton size="sm" variant="primary" icon="download" {loading} disabled={!indexUrl.trim()} onclick={onLoad}>
    Load index
  </UiButton>
  <UiButton
    size="sm"
    variant="ghost"
    icon="plus"
    disabled={!indexUrl.trim()}
    onclick={() => (showBookmarkForm = !showBookmarkForm)}
  >
    Save
  </UiButton>
</div>

{#if showBookmarkForm}
  <form
    class="reg-bm-form"
    onsubmit={(e) => {
      e.preventDefault();
      submitBookmark();
    }}
  >
    <input
      class="reg-input"
      type="text"
      aria-label="Registry bookmark name"
      placeholder="Bookmark name (e.g. Team Registry)"
      bind:value={bookmarkName}
    />
    <UiButton type="submit" size="sm" variant="primary" disabled={!indexUrl.trim()}>Save bookmark</UiButton>
    <UiButton size="sm" variant="ghost" onclick={() => (showBookmarkForm = false)}>Cancel</UiButton>
  </form>
{/if}

<div class="reg-presets">
  {#if officialPreset}
    <UiButton
      size="sm"
      variant={indexUrl.trim() === officialPreset.url ? 'default' : 'ghost'}
      icon="globe"
      onclick={() => onSelectPreset(officialPreset.url)}
    >
      {officialPreset.name}
    </UiButton>
  {/if}
  {#each bookmarks as bm (bm.id)}
    <div class="reg-bm-chip">
      <UiButton
        size="sm"
        variant={indexUrl.trim() === bm.url ? 'default' : 'ghost'}
        onclick={() => onSelectPreset(bm.url)}
      >
        {bm.name}
      </UiButton>
      {#if bm.publicKey}
        <span class="badge ok mono" title="TOFU-pinned Ed25519 key: {shortHash(bm.publicKey)}">TOFU</span>
      {/if}
      <UiButton
        size="sm"
        variant="icon"
        icon="close"
        ariaLabel="Remove bookmark {bm.name}"
        onclick={() => onDeleteBookmark(bm.id)}
      />
    </div>
  {/each}
</div>

<div class="reg-toolbar">
  <input
    class="reg-input mono"
    type="text"
    placeholder="Optional Ed25519 pinned public key (hex or base64, fail-closed verification)"
    aria-label="Pinned Ed25519 public key"
    bind:value={pinnedKey}
  />
</div>

<p class="reg-note">
  Read-only SHA-256 index (1 MiB max) with fail-closed Ed25519 signature verification when signed or pinned. Installed
  and updated plugins are never auto-enabled or auto-approved.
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
  .reg-toolbar,
  .reg-bm-form {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .reg-presets {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .reg-bm-chip {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }
  .reg-input {
    flex: 1;
    min-width: 0;
    height: var(--input-h-sm);
    padding: 0 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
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
