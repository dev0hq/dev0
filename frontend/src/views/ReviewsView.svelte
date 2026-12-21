<script lang="ts">
  import { onMount } from 'svelte';
  import {
    UiButton,
    UiDropdownMenu,
    UiSplitPane,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiTabItem,
  } from '../components/ui';
  import type { Site } from '../lib/types';
  import ReviewsAccountsDialog from './reviews/ReviewsAccountsDialog.svelte';
  import ReviewsActionDialogs from './reviews/ReviewsActionDialogs.svelte';
  import ReviewsCILogsDialog from './reviews/ReviewsCILogsDialog.svelte';
  import { ReviewsController } from './reviews/reviewsController.svelte';
  import ReviewsDiffPane from './reviews/ReviewsDiffPane.svelte';
  import { scopeHintForProvider, type ReviewScope } from './reviews/reviewsHelpers';
  import ReviewsPrListPane from './reviews/ReviewsPrListPane.svelte';

  interface Props {
    sites: Site[];
    onLog: (source: string, level: string, message: string) => void;
    onSitesChanged?: () => void;
  }

  let { sites, onLog, onSitesChanged }: Props = $props();
  let accountsDialogRef: ReviewsAccountsDialog | undefined = $state();

  const ctrl = new ReviewsController({
    getSites: () => sites,
    onLog: (source, level, message) => onLog(source, level, message),
    onSitesChanged: () => onSitesChanged?.(),
    prepareAccountsOpen: (forceOpenForm) => accountsDialogRef?.prepareOpen(forceOpenForm),
    startEditAccount: (acct) => accountsDialogRef?.startEditAccount(acct),
    getEditingAcctId: () => accountsDialogRef?.getEditingAcctId() ?? '',
    resetAccountsForm: () => accountsDialogRef?.resetForm(),
  });

  const scopeTabItems = $derived<UiTabItem[]>([
    { id: 'all', label: 'All open', disabled: ctrl.loadingPRs },
    { id: 'authored', label: 'Authored', disabled: ctrl.loadingPRs },
    { id: 'review', label: 'Awaiting review', disabled: ctrl.loadingPRs },
  ]);
  const toolbarMenuItems = $derived<UiMenuItem[]>([
    { id: 'accounts', label: 'Manage accounts', icon: 'key', onSelect: ctrl.openAccountsDialog },
    {
      id: 'refresh',
      label: 'Refresh inbox',
      icon: 'refresh',
      disabled: ctrl.loadingAccounts || ctrl.loadingPRs,
      onSelect: () => void ctrl.refresh(true),
    },
  ]);

  function handleWindowKeydown(e: KeyboardEvent) {
    if (
      e.key === 'Escape' &&
      ctrl.selectedPR &&
      !ctrl.removeTarget &&
      !ctrl.dirtyCheckoutTarget &&
      !ctrl.accountsDialogOpen &&
      !ctrl.anyActionDialogOpen
    ) {
      ctrl.closeDiff();
    }
  }

  onMount(() => {
    void ctrl.refresh(false);
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

{#snippet prListPane()}
  <ReviewsPrListPane
    accounts={ctrl.accounts}
    prs={ctrl.prs}
    filteredPRs={ctrl.filteredPRs}
    matchedSiteByPR={ctrl.matchedSiteByPR}
    selectedPRId={ctrl.selectedPR?.id ?? ''}
    loadingPRs={ctrl.loadingPRs}
    hasErrors={ctrl.accountErrors.length > 0 || Boolean(ctrl.errMsg)}
    prPage={ctrl.prPage}
    checkingOutId={ctrl.checkingOutId}
    bind:searchQuery={ctrl.searchQuery}
    bind:filterAccountId={ctrl.filterAccountId}
    bind:filterCI={ctrl.filterCI}
    bind:hideDrafts={ctrl.hideDrafts}
    bind:sortBy={ctrl.sortBy}
    onLoadPage={(p) => void ctrl.loadPRs(p)}
    onOpenAccounts={ctrl.openAccountsDialog}
    onRefresh={() => void ctrl.refresh(true)}
    onClearFilters={ctrl.clearFilters}
    onOpenInBrowser={(pr) => void ctrl.openInBrowser(pr)}
    onRequestCheckout={ctrl.requestCheckout}
    onRequestWorktreeCheckout={ctrl.requestWorktreeCheckout}
    onViewDiff={(pr) => void ctrl.viewDiff(pr)}
    onOpenCILogs={(pr) => void ctrl.openCILogs(pr)}
    onCopyText={(t, m) => void ctrl.safeCopy(t, m)}
  />
{/snippet}

{#snippet diffPane()}
  {#if ctrl.selectedPR}
    <ReviewsDiffPane
      selectedPR={ctrl.selectedPR}
      diffs={ctrl.diffs}
      indexedFilteredDiffs={ctrl.indexedFilteredDiffs}
      bind:diffFilter={ctrl.diffFilter}
      bind:expandedDiffs={ctrl.expandedDiffs}
      bind:fullPatchDiffs={ctrl.fullPatchDiffs}
      loadingDiff={ctrl.loadingDiff}
      thread={ctrl.thread}
      loadingThread={ctrl.loadingThread}
      threadErr={ctrl.threadErr}
      inlineBusy={ctrl.inlineBusy}
      capabilities={ctrl.capabilities}
      actionBusy={ctrl.actionBusy}
      onSetAllDiffs={ctrl.setAllDiffs}
      onClose={ctrl.closeDiff}
      onRefreshThread={() => ctrl.selectedPR && void ctrl.loadThread(ctrl.selectedPR)}
      onPostInlineComment={ctrl.postInlineComment}
      onOpenApprove={() => {
        ctrl.approveBody = '';
        ctrl.approveDialogOpen = true;
      }}
      onOpenRequestChanges={() => {
        ctrl.requestChangesBody = '';
        ctrl.requestChangesErr = '';
        ctrl.requestChangesDialogOpen = true;
      }}
      onOpenComment={() => {
        ctrl.commentBody = '';
        ctrl.commentErr = '';
        ctrl.commentDialogOpen = true;
      }}
      onOpenMerge={() => {
        ctrl.mergeMethod = 'merge';
        ctrl.mergeDialogOpen = true;
      }}
      onOpenCILogs={(pr) => void ctrl.openCILogs(pr)}
      onCopyText={(t, m) => void ctrl.safeCopy(t, m)}
    />
  {/if}
{/snippet}

<div class="workbench">
  <UiToolbar title="Reviews">
    {#snippet meta()}
      {#if ctrl.accounts.length > 0}
        <span>
          {ctrl.filteredPRs.length}{ctrl.prs.length !== ctrl.filteredPRs.length ? ` / ${ctrl.prs.length}` : ''} open
        </span>
      {:else}
        <span>No accounts</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Pull request scope"
        items={scopeTabItems}
        value={ctrl.scope}
        onValueChange={(next) => {
          ctrl.scope = next as ReviewScope;
          void ctrl.loadPRs();
        }}
      />
      <UiButton size="sm" icon="key" onclick={ctrl.openAccountsDialog}>
        Accounts{ctrl.accounts.length > 0 ? ` (${ctrl.accounts.length})` : ''}
      </UiButton>
      <UiButton
        variant="icon"
        size="sm"
        icon="refresh"
        loading={ctrl.loadingAccounts || ctrl.loadingPRs}
        disabled={ctrl.loadingAccounts || ctrl.loadingPRs}
        ariaLabel="Refresh pull requests"
        title="Refresh"
        onclick={() => void ctrl.refresh(true)}
      />
      <UiDropdownMenu
        align="end"
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        ariaLabel="More reviews actions"
        items={toolbarMenuItems}
      />
    {/snippet}
  </UiToolbar>

  {#if ctrl.scopeErr}
    <div class="inline-banner err scope-banner" role="alert">
      <div class="scope-banner-body">
        <span class="scope-banner-title">Token scope insufficient (HTTP 403)</span>
        <span class="scope-banner-msg">{ctrl.scopeErr.message}</span>
        <span class="scope-banner-hint">{scopeHintForProvider(ctrl.scopeErr.provider)}</span>
      </div>
      <div class="row-gap-sm scope-banner-actions">
        <UiButton size="sm" icon="key" onclick={ctrl.openAccountForScopeError}>Update access token</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => (ctrl.scopeErr = null)}>Dismiss</UiButton>
      </div>
    </div>
  {/if}
  {#if ctrl.okMsg}
    <div class="inline-banner ok" role="status">
      <span class="truncate">{ctrl.okMsg}</span>
      <UiButton size="sm" variant="ghost" onclick={() => (ctrl.okMsg = '')}>Dismiss</UiButton>
    </div>
  {/if}
  {#if ctrl.accountErrors.length > 0}
    <div class="inline-banner err scope-banner" role="alert">
      <div class="scope-banner-body">
        <span class="scope-banner-title">
          {ctrl.accountErrors.length === 1
            ? 'Account fetch failed'
            : `${ctrl.accountErrors.length} accounts failed to fetch`}
        </span>
        {#each ctrl.accountErrors as ae, i (`${ae.accountId || ae.label || 'err'}-${i}`)}
          <div class="acct-err-row">
            <span class="scope-banner-msg">
              {#if ae.label}<strong>{ae.label}:</strong>
              {/if}{ae.message}
            </span>
            <UiButton size="sm" variant="ghost" icon="key" onclick={() => ctrl.openAccountForError(ae.accountId)}>
              Edit account
            </UiButton>
          </div>
        {/each}
      </div>
      <div class="row-gap-sm scope-banner-actions">
        <UiButton
          size="sm"
          icon="refresh"
          loading={ctrl.loadingPRs}
          disabled={ctrl.loadingPRs}
          onclick={() => void ctrl.loadPRs(ctrl.prPage)}
        >
          Retry
        </UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => (ctrl.accountErrors = [])}>Dismiss</UiButton>
      </div>
    </div>
  {/if}
  {#if ctrl.errMsg}
    <div class="inline-banner err" role="alert">
      <span class="truncate">{ctrl.errMsg}</span>
      <div class="row-gap-sm scope-banner-actions">
        <UiButton size="sm" variant="ghost" icon="refresh" onclick={() => void ctrl.loadPRs(ctrl.prPage)}>
          Retry
        </UiButton>
        <UiButton size="sm" variant="ghost" icon="key" onclick={() => ctrl.openAccountForError()}>
          Edit account
        </UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => (ctrl.errMsg = '')}>Dismiss</UiButton>
      </div>
    </div>
  {/if}

  <div class="wb-body">
    {#if ctrl.selectedPR}
      <UiSplitPane
        direction="vertical"
        storageKey="reviews-diff-split"
        defaultSize={280}
        minFirst={140}
        minSecond={180}
        ariaLabel="Resize pull requests and diff"
        first={prListPane}
        second={diffPane}
      />
    {:else}
      {@render prListPane()}
    {/if}
  </div>
</div>

<ReviewsAccountsDialog
  bind:this={accountsDialogRef}
  open={ctrl.accountsDialogOpen}
  accounts={ctrl.accounts}
  providers={ctrl.providers}
  loadingAccounts={ctrl.loadingAccounts}
  onClose={() => (ctrl.accountsDialogOpen = false)}
  onSaved={() => ctrl.refresh(true, 1)}
  onRequestRemove={(a) => (ctrl.removeTarget = a)}
  {onLog}
/>

<ReviewsActionDialogs
  selectedPR={ctrl.selectedPR}
  actionBusy={ctrl.actionBusy}
  removeTarget={ctrl.removeTarget}
  dirtyCheckoutTarget={ctrl.dirtyCheckoutTarget}
  worktreeCleanupTarget={ctrl.worktreeCleanupTarget}
  worktreeCleanupBusy={ctrl.worktreeCleanupBusy}
  approveDialogOpen={ctrl.approveDialogOpen}
  bind:approveBody={ctrl.approveBody}
  requestChangesDialogOpen={ctrl.requestChangesDialogOpen}
  bind:requestChangesBody={ctrl.requestChangesBody}
  requestChangesErr={ctrl.requestChangesErr}
  commentDialogOpen={ctrl.commentDialogOpen}
  bind:commentBody={ctrl.commentBody}
  commentErr={ctrl.commentErr}
  mergeDialogOpen={ctrl.mergeDialogOpen}
  bind:mergeMethod={ctrl.mergeMethod}
  onCancelRemove={() => (ctrl.removeTarget = null)}
  onConfirmRemove={() => void ctrl.confirmRemoveAccount()}
  onCancelDirtyCheckout={() => (ctrl.dirtyCheckoutTarget = null)}
  onConfirmDirtyCheckout={() => {
    const tgt = ctrl.dirtyCheckoutTarget;
    ctrl.dirtyCheckoutTarget = null;
    if (tgt) void ctrl.performCheckout(tgt.pr, tgt.site);
  }}
  onConfirmWorktreeCheckout={() => {
    const tgt = ctrl.dirtyCheckoutTarget;
    ctrl.dirtyCheckoutTarget = null;
    if (tgt) void ctrl.performWorktreeCheckout(tgt.pr, tgt.site);
  }}
  onCancelWorktreeCleanup={() => (ctrl.worktreeCleanupTarget = null)}
  onConfirmWorktreeCleanup={(force) => void ctrl.confirmWorktreeCleanup(force)}
  onCloseApprove={() => (ctrl.approveDialogOpen = false)}
  onSubmitApprove={ctrl.submitApprove}
  onCloseRequestChanges={() => (ctrl.requestChangesDialogOpen = false)}
  onSubmitRequestChanges={ctrl.submitRequestChanges}
  onCloseComment={() => (ctrl.commentDialogOpen = false)}
  onSubmitComment={ctrl.submitComment}
  onCloseMerge={() => (ctrl.mergeDialogOpen = false)}
  onSubmitMerge={ctrl.submitMerge}
/>

<ReviewsCILogsDialog
  open={ctrl.ciLogsDialogOpen}
  target={ctrl.ciLogsTarget}
  text={ctrl.ciLogsText}
  loading={ctrl.ciLogsLoading}
  error={ctrl.ciLogsErr}
  onClose={ctrl.closeCILogs}
  onRefresh={(pr) => void ctrl.fetchCILogs(pr)}
  onCopyLogs={(t) => void ctrl.safeCopy(t, 'Copied CI logs')}
  onUpdatePAT={ctrl.openAccountForScopeError}
/>

<style>
  .scope-banner {
    align-items: flex-start;
    gap: 12px;
  }
  .scope-banner-body {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .scope-banner-title {
    font-weight: 600;
    font-size: 0.8571rem;
  }
  .scope-banner-msg {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .scope-banner-hint {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .scope-banner-actions {
    flex: none;
  }
  .acct-err-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
</style>
