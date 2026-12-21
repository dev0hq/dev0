<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiEmptyState, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { PHPVersion, Site } from '../../lib/types';
  import { resolveSitePHPPort } from './sitesViewHelpers';

  interface Props {
    sites: Site[];
    filteredSites: Site[];
    selected: Site | null;
    siteQuery: string;
    phpVersions: PHPVersion[];
    onQueryChange: (value: string) => void;
    onSelectSite: (site: Site) => void;
    onOpenQuickApp: () => void;
    onOpenPaths: () => void;
    siteMenuItems: (site: Site) => UiMenuItem[];
  }

  let {
    sites,
    filteredSites,
    selected,
    siteQuery,
    phpVersions,
    onQueryChange,
    onSelectSite,
    onOpenQuickApp,
    onOpenPaths,
    siteMenuItems,
  }: Props = $props();
</script>

<aside class="wb-sidebar sites-sidebar">
  <div class="wb-sidebar-head">
    <div class="search-wrap">
      <span class="search-ico" aria-hidden="true"><Icon name="search" size={13} /></span>
      <input
        class="ui-input site-search"
        type="search"
        aria-label="Filter sites"
        placeholder="Filter sites…"
        value={siteQuery}
        oninput={(e) => onQueryChange((e.currentTarget as HTMLInputElement).value)}
      />
    </div>
    {#if siteQuery}
      <button class="btn-icon sm" type="button" aria-label="Clear filter" onclick={() => onQueryChange('')}>
        <Icon name="close" size={12} />
      </button>
    {/if}
  </div>

  <div class="wb-sidebar-list">
    {#if sites.length === 0}
      <UiEmptyState
        icon="globe"
        title="No sites found"
        description="Add a project folder in Settings or create a Quick App."
      >
        {#snippet action()}
          <div class="row-wrap">
            <button class="btn btn-sm btn-primary" type="button" onclick={onOpenQuickApp}>Quick App</button>
            <button class="btn btn-sm" type="button" onclick={onOpenPaths}>Settings</button>
          </div>
        {/snippet}
      </UiEmptyState>
    {:else if filteredSites.length === 0}
      <UiEmptyState icon="search" title="No matching sites" description="No sites match “{siteQuery}”.">
        {#snippet action()}
          <button class="btn btn-sm" type="button" onclick={() => onQueryChange('')}>Clear filter</button>
        {/snippet}
      </UiEmptyState>
    {:else}
      {#each filteredSites as site (site.domain)}
        {@const phpPort = resolveSitePHPPort(site, phpVersions)}
        <div class="list-row site-row" class:sel-row={selected?.domain === site.domain}>
          <button
            class="list-row-main site-pick-btn"
            type="button"
            aria-pressed={selected?.domain === site.domain}
            onclick={() => onSelectSite(site)}
          >
            <span class="list-row-title mono">{site.domain}</span>
            <span class="site-meta-line">
              <span class="mono site-runtime">
                {site.runtime}{site.manifest?.phpVersion ? ` ${site.manifest.phpVersion}` : ''}{site.proxyPort
                  ? ` :${site.proxyPort}`
                  : phpPort > 0
                    ? ` :${phpPort}`
                    : ''}
              </span>
              <UiStatusDot
                tone={site.tlsEnabled ? 'ok' : 'idle'}
                title={site.tlsEnabled ? 'HTTPS enabled' : 'HTTP only'}
              />
              {#if site.git.isRepo}
                <span class="site-git-dot" title="{site.git.branch} ({site.git.summary})">
                  <UiStatusDot tone={site.git.dirty > 0 ? 'warn' : 'ok'} />
                  <span class="mono truncate">{site.git.branch}</span>
                </span>
              {/if}
            </span>
          </button>
          <div class="row-hover-actions">
            <UiDropdownMenu
              triggerClass="btn-icon sm"
              triggerIcon="more-horizontal"
              triggerIconSize={13}
              align="end"
              ariaLabel="Actions for {site.domain}"
              items={siteMenuItems(site)}
            />
          </div>
        </div>
      {/each}
    {/if}
  </div>
</aside>

<style>
  .sites-sidebar {
    border-right: none;
    height: 100%;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    flex: 1;
    min-width: 0;
  }
  .search-ico {
    position: absolute;
    left: 8px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .site-search {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 8px 0 26px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .site-row {
    padding: 0 6px 0 0;
  }
  .site-pick-btn {
    padding: var(--list-row-pad);
    color: inherit;
    min-width: 0;
  }
  .site-meta-line {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.7857rem;
    color: var(--muted);
    min-width: 0;
  }
  .site-runtime {
    flex: none;
    white-space: nowrap;
  }
  .site-git-dot {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
    overflow: hidden;
  }
</style>
