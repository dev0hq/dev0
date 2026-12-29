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
    worktreeFilter?: 'all' | 'worktrees';
    worktreeDomainSet?: Set<string>;
    worktreeCountByParent?: Map<string, number>;
    searchInputEl?: HTMLInputElement | null;
    onQueryChange: (value: string) => void;
    onWorktreeFilterChange?: (value: 'all' | 'worktrees') => void;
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
    worktreeFilter = 'all',
    worktreeDomainSet = new Set<string>(),
    worktreeCountByParent = new Map<string, number>(),
    searchInputEl = $bindable(null),
    onQueryChange,
    onWorktreeFilterChange,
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
        bind:this={searchInputEl}
        class="ui-input site-search"
        type="search"
        aria-label="Filter sites"
        placeholder="Filter sites… (/)"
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

  {#if onWorktreeFilterChange}
    <div class="wt-filter-bar" role="group" aria-label="Filter sites by worktree stacks">
      <button
        class={['wt-chip', { active: Boolean(worktreeFilter === 'all') }]}
        type="button"
        aria-pressed={worktreeFilter === 'all'}
        onclick={() => onWorktreeFilterChange('all')}
      >
        All ({sites.length})
      </button>
      <button
        class={['wt-chip', { active: Boolean(worktreeFilter === 'worktrees') }]}
        type="button"
        aria-pressed={worktreeFilter === 'worktrees'}
        onclick={() => onWorktreeFilterChange('worktrees')}
      >
        <Icon name="layers" size={11} />
        <span>Worktrees ({worktreeDomainSet.size})</span>
      </button>
    </div>
  {/if}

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
        {const phpPort = $derived(resolveSitePHPPort(site, phpVersions))}
        {const isWorktree = $derived(worktreeDomainSet.has(site.domain.toLowerCase()))}
        {const childCount = $derived(worktreeCountByParent.get(site.domain.toLowerCase()) ?? 0)}
        <div class={['list-row site-row', { 'sel-row': Boolean(selected?.domain === site.domain) }]}>
          <button
            class="list-row-main site-pick-btn"
            type="button"
            aria-pressed={selected?.domain === site.domain}
            onclick={() => onSelectSite(site)}
          >
            <span class="site-title-line">
              <span class="list-row-title mono truncate">{site.domain}</span>
              {#if isWorktree}
                <span class="wt-badge mono">wt</span>
              {:else if childCount > 0}
                <span class="wt-badge wt-badge-parent mono" title="{childCount} active worktree stack(s)">
                  {childCount} wt
                </span>
              {/if}
            </span>
            <span class="site-meta-line">
              <span class="mono site-runtime">
                {site.runtime}{site.manifest?.phpVersion ? ` ${site.manifest.phpVersion}` : ''}{site.proxyPort
                  ? ` :${site.proxyPort}`
                  : phpPort > 0
                    ? ` :${phpPort}`
                    : ''}
              </span>
              <span class="site-tls-wrap" title={site.tlsEnabled ? 'HTTPS enabled' : 'HTTP only'}>
                <UiStatusDot tone={site.tlsEnabled ? 'ok' : 'idle'} />
                <span class={['mono tls-tag', { 'is-https': Boolean(site.tlsEnabled) }]}>
                  {site.tlsEnabled ? 'HTTPS' : 'HTTP'}
                </span>
              </span>
              {#if site.git.isRepo}
                <span class="site-git-dot" title="{site.git.branch} ({site.git.summary})">
                  <UiStatusDot tone={site.git.dirty > 0 ? 'warn' : 'ok'} />
                  <span class="mono truncate">{site.git.branch}</span>
                  {#if site.git.dirty > 0}
                    <span class="mono git-dirty">+{site.git.dirty}</span>
                  {/if}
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
    border-bottom: none;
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
  .site-tls-wrap {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  .tls-tag {
    font-size: 0.7143rem;
    color: var(--muted);
  }
  .tls-tag.is-https {
    color: var(--text-2);
  }
  .site-git-dot {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
    overflow: hidden;
  }
  .git-dirty {
    flex: none;
    color: var(--warn);
    font-size: 0.7143rem;
  }
  .wt-filter-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 10px 8px;
    border-bottom: 1px solid var(--border);
  }
  .wt-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-full);
    background: var(--bg-deep);
    color: var(--text-2);
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .wt-chip:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .wt-chip.active {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--accent);
  }
  .site-title-line {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .wt-badge {
    flex: none;
    padding: 0 5px;
    border: 1px solid var(--accent-border);
    border-radius: var(--radius-sm);
    background: var(--accent-bg);
    color: var(--accent);
    font-size: 0.7143rem;
    line-height: 1.4;
  }
  .wt-badge-parent {
    border-color: var(--border-strong);
    background: var(--surface);
    color: var(--text-2);
  }
</style>
