<script lang="ts">
  import Icon from '../Icon.svelte';
  import { coreApi } from '../../lib/coreApi';
  import type { Site } from '../../lib/types';

  interface Props {
    sites: Site[];
    onCopyURL: (site: Site) => void;
    onOpenInEditor: (site: Site) => void;
  }

  let { sites, onCopyURL, onOpenInEditor }: Props = $props();

  let siteQuery = $state('');
  let showAllSites = $state(false);

  const normalizedSiteQuery = $derived(siteQuery.trim().toLowerCase());
  const filteredSites = $derived(
    normalizedSiteQuery
      ? sites.filter(
          (s) =>
            s.domain.toLowerCase().includes(normalizedSiteQuery) || s.name.toLowerCase().includes(normalizedSiteQuery),
        )
      : sites,
  );
</script>

<section class="pop-section sites-sec">
  <div class="sec-head">
    <span class="sec-label">Sites ({filteredSites.length})</span>
    {#if sites.length > 3}
      <div class="filter-wrap">
        <input class="site-filter" type="text" bind:value={siteQuery} placeholder="Filter…" aria-label="Filter sites" />
        {#if siteQuery}
          <button
            class="icon-btn"
            type="button"
            aria-label="Clear site filter"
            title="Clear filter"
            onclick={() => (siteQuery = '')}
          >
            <Icon name="close" size={11} />
          </button>
        {/if}
      </div>
    {/if}
  </div>
  <div class="site-list">
    {#each showAllSites ? filteredSites : filteredSites.slice(0, 8) as site (site.path)}
      <div class="site-row">
        <button
          class="site-open mono"
          type="button"
          title="Open {site.domain} in browser"
          onclick={() => coreApi.openURL(`${site.tlsEnabled ? 'https' : 'http'}://${site.domain}`)}
        >
          {site.domain}
        </button>
        <div class="site-actions">
          <button
            class="icon-btn"
            type="button"
            title="Copy URL"
            aria-label="Copy URL for {site.domain}"
            onclick={() => onCopyURL(site)}
          >
            <Icon name="copy" size={12} />
          </button>
          <button
            class="icon-btn"
            type="button"
            title="Open in editor"
            aria-label="Open {site.domain} in editor"
            onclick={() => onOpenInEditor(site)}
          >
            <Icon name="code" size={12} />
          </button>
        </div>
      </div>
    {:else}
      <div class="muted empty">No site matches "{siteQuery.trim()}".</div>
    {/each}
    {#if !showAllSites && filteredSites.length > 8}
      <button class="btn btn-sm" type="button" onclick={() => (showAllSites = true)}>
        +{filteredSites.length - 8} more
      </button>
    {:else if showAllSites && filteredSites.length > 8}
      <button class="btn btn-sm" type="button" onclick={() => (showAllSites = false)}>Show fewer</button>
    {/if}
  </div>
</section>

<style>
  .sites-sec {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-height: 0;
    flex: 1;
  }
  .sec-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .filter-wrap {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .sec-label {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .site-filter {
    width: 118px;
    height: 22px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface);
    font-size: 0.7857rem;
  }
  .site-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    flex: 1;
    min-height: 0;
  }
  .site-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 4px;
    padding: 4px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .site-row:last-child {
    border-bottom: none;
  }
  .site-row:hover {
    background: var(--row-hover);
  }
  .site-open {
    flex: 1;
    min-width: 0;
    text-align: left;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text);
  }
  .site-open:hover {
    color: var(--accent);
  }
  .site-actions {
    display: inline-flex;
    gap: 2px;
    flex: none;
  }
  .icon-btn {
    width: 24px;
    height: 24px;
    border-radius: var(--radius-sm);
    display: grid;
    place-items: center;
    color: var(--muted);
  }
  .icon-btn:hover,
  .icon-btn:focus-visible {
    background: var(--surface-2);
    color: var(--text);
  }
  .empty {
    font-size: 0.8571rem;
    padding: 6px;
  }
</style>
