<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { GitAccount, PullRequest, Site } from '../../lib/types';
  import type { WorktreeStack } from '../../modules/sites/api';
  import ReviewsPrRow from './ReviewsPrRow.svelte';
  import { ALL_ACCOUNTS, buildPRMenuItems, type ReviewFilterCI, type ReviewSortBy } from './reviewsHelpers';

  interface Props {
    accounts: GitAccount[];
    prs: PullRequest[];
    filteredPRs: PullRequest[];
    matchedSiteByPR: Map<string, Site | null>;
    selectedPRId: string;
    loadingPRs: boolean;
    hasErrors?: boolean;
    prPage: number;
    checkingOutId: string;
    searchQuery: string;
    filterAccountId: string;
    filterCI: ReviewFilterCI;
    hideDrafts: boolean;
    sortBy: ReviewSortBy;
    onLoadPage: (page: number) => void;
    onOpenAccounts: () => void;
    onRefresh: () => void;
    onClearFilters: () => void;
    onOpenInBrowser: (pr: PullRequest) => void;
    onRequestCheckout: (pr: PullRequest) => void;
    onRequestWorktreeCheckout?: (pr: PullRequest) => void;
    onLaunchStack?: (pr: PullRequest) => void;
    onTeardownStack?: (stack: WorktreeStack) => void;
    findStackForPR?: (pr: PullRequest, site: Site | null) => WorktreeStack | null;
    onViewDiff: (pr: PullRequest) => void;
    onOpenCILogs: (pr: PullRequest) => void;
    onCopyText: (text: string, okMsg: string) => void;
  }

  let {
    accounts,
    prs,
    filteredPRs,
    matchedSiteByPR,
    selectedPRId,
    loadingPRs,
    hasErrors = false,
    prPage,
    checkingOutId,
    searchQuery = $bindable(),
    filterAccountId = $bindable(),
    filterCI = $bindable(),
    hideDrafts = $bindable(),
    sortBy = $bindable(),
    onLoadPage,
    onOpenAccounts,
    onRefresh,
    onClearFilters,
    onOpenInBrowser,
    onRequestCheckout,
    onRequestWorktreeCheckout,
    onLaunchStack,
    onTeardownStack,
    findStackForPR,
    onViewDiff,
    onOpenCILogs,
    onCopyText,
  }: Props = $props();

  const ciSelectItems: UiSelectItem[] = [
    { value: 'all', label: 'All CI' },
    { value: 'success', label: 'Success' },
    { value: 'pending', label: 'Pending' },
    { value: 'failed', label: 'Failed' },
  ];

  const sortSelectItems: UiSelectItem[] = [
    { value: 'updated', label: 'Sort: Updated' },
    { value: 'title', label: 'Sort: Title' },
  ];

  const accountSelectItems = $derived<UiSelectItem[]>([
    { value: ALL_ACCOUNTS, label: 'All accounts' },
    ...accounts.map((a) => ({ value: a.id, label: a.label })),
  ]);

  function prMenuItems(pr: PullRequest, matchedSite: Site | null) {
    const stack = findStackForPR?.(pr, matchedSite) ?? null;
    return buildPRMenuItems(pr, matchedSite, stack, {
      onOpenCILogs,
      onRequestWorktreeCheckout,
      onLaunchStack,
      onTeardownStack,
      onCopyText,
      onOpenInBrowser,
    });
  }
</script>

<section class="wb-pane flex-1" aria-label="Pull requests inbox">
  {#if prs.length > 0 || prPage > 1}
    <div class="filter-bar">
      <div class="search-wrap flex-1">
        <span class="search-icon" aria-hidden="true">
          <Icon name="search" size={13} />
        </span>
        <input
          class="ui-input search-in w-full"
          type="text"
          aria-label="Search pull requests"
          placeholder="Search title, repo, author, branch…"
          bind:value={searchQuery}
        />
      </div>
      {#if accounts.length > 1}
        <UiSelect
          compact
          ariaLabel="Filter by account"
          items={accountSelectItems}
          value={filterAccountId || ALL_ACCOUNTS}
          onValueChange={(v) => (filterAccountId = v === ALL_ACCOUNTS ? '' : v)}
        />
      {/if}
      <UiSelect
        compact
        ariaLabel="Filter by CI status"
        items={ciSelectItems}
        value={filterCI}
        onValueChange={(v) => (filterCI = v as ReviewFilterCI)}
      />
      <UiSelect
        compact
        ariaLabel="Sort pull requests"
        items={sortSelectItems}
        value={sortBy}
        onValueChange={(v) => (sortBy = v as ReviewSortBy)}
      />
      <label class="draft-toggle">
        <input type="checkbox" bind:checked={hideDrafts} />
        <span>Hide drafts</span>
      </label>
      <div class="pager row-gap-sm">
        <UiButton size="sm" variant="ghost" disabled={loadingPRs || prPage <= 1} onclick={() => onLoadPage(prPage - 1)}>
          Prev
        </UiButton>
        <span class="pager-label">p.{prPage}</span>
        <UiButton
          size="sm"
          variant="ghost"
          disabled={loadingPRs || prs.length === 0}
          onclick={() => onLoadPage(prPage + 1)}
        >
          Next
        </UiButton>
      </div>
    </div>
  {/if}

  <div class="wb-sidebar-list">
    {#if loadingPRs && prs.length === 0}
      <div class="skel-wrap">
        <div class="skel pr-skel"></div>
        <div class="skel pr-skel"></div>
        <div class="skel pr-skel"></div>
      </div>
    {:else if prs.length === 0}
      <UiEmptyState
        centered
        icon="reviews"
        title={accounts.length === 0
          ? 'No accounts connected'
          : hasErrors
            ? 'Could not load pull requests'
            : 'No open pull requests'}
        description={accounts.length === 0
          ? 'Connect a GitHub, GitLab, Bitbucket, Gitea, Forgejo, or Azure DevOps token to load open pull and merge requests.'
          : hasErrors
            ? 'One or more accounts failed to fetch. Review the error banner above, edit the account, or retry.'
            : 'Nothing open for this scope right now.'}
      >
        {#snippet action()}
          {#if accounts.length === 0}
            <UiButton variant="primary" size="sm" icon="key" onclick={onOpenAccounts}>Add account</UiButton>
          {:else}
            <UiButton size="sm" icon="refresh" disabled={loadingPRs} onclick={onRefresh}>Refresh</UiButton>
          {/if}
        {/snippet}
      </UiEmptyState>
    {:else if filteredPRs.length === 0}
      <UiEmptyState
        centered
        icon="filter"
        title="No matching pull requests"
        description="Adjust or clear your active filters."
      >
        {#snippet action()}
          <UiButton size="sm" onclick={onClearFilters}>Clear filters</UiButton>
        {/snippet}
      </UiEmptyState>
    {:else}
      {#each filteredPRs as pr (pr.id)}
        {const matchedSite = $derived(matchedSiteByPR.get(pr.id) ?? null)}
        {const menuItems = $derived(prMenuItems(pr, matchedSite))}
        <ReviewsPrRow
          {pr}
          {matchedSite}
          {menuItems}
          selected={selectedPRId === pr.id}
          checkingOut={checkingOutId === pr.id}
          {onOpenInBrowser}
          {onRequestCheckout}
          {onViewDiff}
        />
      {/each}
    {/if}
  </div>
</section>

<style>
  .filter-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 14px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
    flex: none;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    min-width: 180px;
  }
  .search-icon {
    position: absolute;
    left: 9px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .search-in {
    height: var(--input-h-sm);
    padding-left: 28px;
    font-size: 0.8571rem;
  }
  .draft-toggle {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
    cursor: pointer;
  }
  .pager {
    margin-left: auto;
  }
  .pager-label {
    font-size: 0.8571rem;
    color: var(--muted);
    min-width: 24px;
    text-align: center;
  }
  .skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 12px 14px;
  }
  .pr-skel {
    height: 52px;
    width: 100%;
  }
</style>
