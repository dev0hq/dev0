<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { RegistryEntry } from './api';

  let {
    indexUrl = $bindable(''),
    entries = [],
    loading = false,
    installingId = '',
    onLoad,
    onInstall,
  }: {
    indexUrl: string;
    entries: RegistryEntry[];
    loading: boolean;
    installingId: string;
    onLoad: () => void;
    onInstall: (entry: RegistryEntry) => void;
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
</div>

<p class="reg-note">
  Read-only SHA-256 index (1 MiB max). HTTPS, loopback HTTP, or local file URLs only. Installed plugins are never
  auto-enabled or auto-approved.
</p>

{#if entries.length === 0 && !loading}
  <UiEmptyState
    icon="globe"
    title="No registry entries loaded"
    description="Enter a trusted HTTPS or local file JSON index URL to browse SHA-256 pinned packs and plugins."
    centered={true}
  />
{:else}
  {#each entries as entry (`${entry.kind}:${entry.id}`)}
    {@const home = safeHomepage(entry.homepage)}
    <article class="reg-card">
      <div class="reg-head">
        <div class="reg-title-row">
          <strong class="reg-name">{entry.name}</strong>
          <span class="mono muted reg-id">{entry.id} · v{entry.version}</span>
          <span class="reg-badge {entry.kind === 'pack' ? 'ok' : 'warn'}">{entry.kind}</span>
        </div>
        <UiButton
          size="sm"
          icon="download"
          loading={installingId === entry.id}
          disabled={installingId !== ''}
          onclick={() => onInstall(entry)}
        >
          Install
        </UiButton>
      </div>

      {#if entry.description}
        <p class="reg-desc">{entry.description}</p>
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
            <span class="reg-badge mono">{cap}</span>
          {/each}
        </div>
      {/if}
    </article>
  {/each}
{/if}

<style>
  .reg-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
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
  .reg-badge {
    font-size: 0.7857rem;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .reg-badge.ok {
    border-color: color-mix(in srgb, var(--teal) 40%, var(--border));
    background: var(--teal-bg);
    color: var(--teal);
  }
  .reg-badge.warn {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
  }
</style>
