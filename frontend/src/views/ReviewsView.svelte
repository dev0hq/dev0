<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { UiButton, UiSplitPane, UiTabs, UiToolbar, type UiTabItem } from '../components/ui';
  import type { Site } from '../lib/types';
  import ReviewsAccountsDialog from './reviews/ReviewsAccountsDialog.svelte';
  import ReviewsActionDialogs from './reviews/ReviewsActionDialogs.svelte';
  import ReviewsCILogsDialog from './reviews/ReviewsCILogsDialog.svelte';
  import { ReviewsController } from './reviews/reviewsController.svelte';
  import ReviewsDiffPane from './reviews/ReviewsDiffPane.svelte';
  import { scopeHintForProvider, type ReviewScope } from './reviews/reviewsHelpers';
  import ReviewsPrListPane from './reviews/ReviewsPrListPane.svelte';
  import ReviewsWorktreeDialogs from './reviews/ReviewsWorktreeDialogs.svelte';

  interface Props {
    sites: Site[];
    onLog: (source: string, level: string, message: string) => void;
    onSitesChanged?: () => void;
    onAwaitingCountChange?: (count: number) => void;
  }

  let { sites, onLog, onSitesChanged, onAwaitingCountChange }: Props = $props();
  let accountsDialogRef: ReviewsAccountsDialog | undefined = $state();
  let accountErrorsExpanded = $state(false);

  const ctrl = new ReviewsController({
    getSites: () => sites,
    onLog: (source, level, message) => onLog(source, level, message),
    onSitesChanged: () => onSitesChanged?.(),
    onAwaitingCountChange: (count) => onAwaitingCountChange?.(count),
    prepareAccountsOpen: (forceOpenForm) => accountsDialogRef?.prepareOpen(forceOpenForm),
    startEditAccount: (acct) => accountsDialogRef?.startEditAccount(acct),
    getEditingAcctId: () => accountsDialogRef?.getEditingAcctId() ?? '',
    resetAccountsForm: () => accountsDialogRef?.resetForm(),
  });

  const scopeTabItems = $derived<UiTabItem[]>([
    { id: 'all', label: 'All open', disabled: ctrl.loadingPRs },
    { id: 'authored', label: 'Authored', disabled: ctrl.loadingPRs },
    {
      id: 'review',
      label: ctrl.awaitingCount > 0 ? `Awaiting review (${ctrl.awaitingCount})` : 'Awaiting review',
      disabled: ctrl.loadingPRs,
    },
  ]);

  const activeBanner = $derived.by<'scope' | 'accounts' | 'err' | 'ok' | null>(() => {
    if (ctrl.scopeErr) return 'scope';
    if (ctrl.accountErrors.length > 0) return 'accounts';
    if (ctrl.errMsg) return 'err';
    if (ctrl.okMsg) return 'ok';
    return null;
  });

  function handleWindowKeydown(e: KeyboardEvent) {
    if (
      e.key === 'Escape' &&
      ctrl.selectedPR &&
      !ctrl.removeTarget &&
      !ctrl.actions.dirtyCheckoutTarget &&
      !ctrl.accountsDialogOpen &&
      !ctrl.actions.anyActionDialogOpen
    ) {
      ctrl.closeDiff();
    }
  }

  onMount(() => {
    void ctrl.refresh(false);
    void ctrl.actions.loadWorktreeStacks();
    const onFocusChange = () => ctrl.handleFocusChange();
    window.addEventListener('focus', onFocusChange);
    window.addEventListener('blur', onFocusChange);
    document.addEventListener('visibilitychange', onFocusChange);
    return () => {
      window.removeEventListener('focus', onFocusChange);
      window.removeEventListener('blur', onFocusChange);
      document.removeEventListener('visibilitychange', onFocusChange);
    };
  });

  onDestroy(() => {
    ctrl.destroy();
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
    checkingOutId={ctrl.actions.checkingOutId}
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
    onRequestCheckout={ctrl.actions.requestCheckout}
    onRequestWorktreeCheckout={ctrl.actions.requestWorktreeCheckout}
    onLaunchStack={ctrl.actions.openLaunchStack}
    onTeardownStack={ctrl.actions.requestTeardownStack}
    findStackForPR={ctrl.actions.findStackForPR}
    onViewDiff={(pr) => void ctrl.viewDiff(pr)}
    onOpenCILogs={(pr) => void ctrl.actions.openCILogs(pr)}
    onCopyText={(t, m) => void ctrl.safeCopy(t, m)}
  />
{/snippet}

{#snippet diffPane()}
  {#if ctrl.selectedPR}
    {@const matchedSite = ctrl.matchedSiteByPR.get(ctrl.selectedPR.id) ?? null}
    {@const activeStack = ctrl.actions.findStackForPR(ctrl.selectedPR, matchedSite)}
    <ReviewsDiffPane
      selectedPR={ctrl.selectedPR}
      {matchedSite}
      {activeStack}
      diffs={ctrl.diffs}
      checkAnnotations={ctrl.checkAnnotations}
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
      actionBusy={ctrl.actions.actionBusy}
      onSetAllDiffs={ctrl.setAllDiffs}
      onClose={ctrl.closeDiff}
      onRefreshThread={() => ctrl.selectedPR && void ctrl.loadThread(ctrl.selectedPR)}
      onPostInlineComment={ctrl.postInlineComment}
      onOpenApprove={() => {
        ctrl.actions.approveBody = '';
        ctrl.actions.approveDialogOpen = true;
      }}
      onOpenRequestChanges={() => {
        ctrl.actions.requestChangesBody = '';
        ctrl.actions.requestChangesErr = '';
        ctrl.actions.requestChangesDialogOpen = true;
      }}
      onOpenComment={() => {
        ctrl.actions.commentBody = '';
        ctrl.actions.commentErr = '';
        ctrl.actions.commentDialogOpen = true;
      }}
      onOpenMerge={() => {
        ctrl.actions.mergeMethod = 'merge';
        ctrl.actions.mergeDialogOpen = true;
      }}
      onOpenCILogs={(pr) => void ctrl.actions.openCILogs(pr)}
      onLaunchStack={ctrl.actions.openLaunchStack}
      onTeardownStack={ctrl.actions.requestTeardownStack}
      onCopyText={(t, m) => void ctrl.safeCopy(t, m)}
    />
  {/if}
{/snippet}

<div class="workbench">
  <UiToolbar title="Reviews">
    {#snippet meta()}
      {#if ctrl.accounts.length > 0}
        <span>
          {ctrl.filteredPRs.length}{ctrl.prs.length !== ctrl.filteredPRs.length ? ` / ${ctrl.prs.length}` : ''} open{ctrl.fromCache
            ? ' (cached)'
            : ''}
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
      <UiButton
        size="sm"
        variant="ghost"
        active={ctrl.autoRefresh}
        ariaPressed={ctrl.autoRefresh}
        title="Opt-in conditional ETag background refresh every 60s (paused when window is unfocused)"
        onclick={ctrl.toggleAutoRefresh}
      >
        {ctrl.autoRefresh ? 'Auto: On' : 'Auto'}
      </UiButton>
      <UiButton size="sm" variant="ghost" icon="key" onclick={ctrl.openAccountsDialog}>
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
    {/snippet}
  </UiToolbar>

  {#if activeBanner === 'scope' && ctrl.scopeErr}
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
  {:else if activeBanner === 'accounts'}
    {@const firstErr = ctrl.accountErrors[0]}
    <div class="inline-banner err scope-banner" role="alert">
      <div class="scope-banner-body">
        <span class="scope-banner-title">
          {ctrl.accountErrors.length === 1
            ? 'Account fetch failed'
            : `${ctrl.accountErrors.length} accounts failed to fetch`}
        </span>
        <div class="acct-err-row">
          <span class="scope-banner-msg">
            {#if firstErr.label}<strong>{firstErr.label}:</strong>
            {/if}{firstErr.message}
          </span>
          <UiButton size="sm" variant="ghost" icon="key" onclick={() => ctrl.openAccountForError(firstErr.accountId)}>
            Edit account
          </UiButton>
        </div>
        {#if ctrl.accountErrors.length > 1 && accountErrorsExpanded}
          {#each ctrl.accountErrors.slice(1) as ae, i (`${ae.accountId || ae.label || 'err'}-${i}`)}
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
        {/if}
      </div>
      <div class="row-gap-sm scope-banner-actions">
        {#if ctrl.accountErrors.length > 1}
          <UiButton size="sm" variant="ghost" onclick={() => (accountErrorsExpanded = !accountErrorsExpanded)}>
            {accountErrorsExpanded ? 'Hide details' : `+${ctrl.accountErrors.length - 1} more`}
          </UiButton>
        {/if}
        <UiButton
          size="sm"
          icon="refresh"
          loading={ctrl.loadingPRs}
          disabled={ctrl.loadingPRs}
          onclick={() => void ctrl.loadPRs(ctrl.prPage)}
        >
          Retry
        </UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          onclick={() => {
            ctrl.accountErrors = [];
            accountErrorsExpanded = false;
          }}
        >
          Dismiss
        </UiButton>
      </div>
    </div>
  {:else if activeBanner === 'err'}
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
  {:else if activeBanner === 'ok'}
    <div class="inline-banner ok" role="status">
      <span class="truncate">{ctrl.okMsg}</span>
      <UiButton size="sm" variant="ghost" onclick={() => (ctrl.okMsg = '')}>Dismiss</UiButton>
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
  actionBusy={ctrl.actions.actionBusy}
  removeTarget={ctrl.removeTarget}
  dirtyCheckoutTarget={ctrl.actions.dirtyCheckoutTarget}
  worktreeCleanupTarget={ctrl.actions.worktreeCleanupTarget}
  worktreeCleanupBusy={ctrl.actions.worktreeCleanupBusy}
  approveDialogOpen={ctrl.actions.approveDialogOpen}
  bind:approveBody={ctrl.actions.approveBody}
  requestChangesDialogOpen={ctrl.actions.requestChangesDialogOpen}
  bind:requestChangesBody={ctrl.actions.requestChangesBody}
  requestChangesErr={ctrl.actions.requestChangesErr}
  commentDialogOpen={ctrl.actions.commentDialogOpen}
  bind:commentBody={ctrl.actions.commentBody}
  commentErr={ctrl.actions.commentErr}
  mergeDialogOpen={ctrl.actions.mergeDialogOpen}
  bind:mergeMethod={ctrl.actions.mergeMethod}
  onCancelRemove={() => (ctrl.removeTarget = null)}
  onConfirmRemove={() => void ctrl.confirmRemoveAccount()}
  onCancelDirtyCheckout={() => (ctrl.actions.dirtyCheckoutTarget = null)}
  onConfirmDirtyCheckout={() => {
    const tgt = ctrl.actions.dirtyCheckoutTarget;
    ctrl.actions.dirtyCheckoutTarget = null;
    if (tgt) void ctrl.actions.performCheckout(tgt.pr, tgt.site);
  }}
  onConfirmWorktreeCheckout={() => {
    const tgt = ctrl.actions.dirtyCheckoutTarget;
    ctrl.actions.dirtyCheckoutTarget = null;
    if (tgt) void ctrl.actions.performWorktreeCheckout(tgt.pr, tgt.site);
  }}
  onCancelWorktreeCleanup={() => (ctrl.actions.worktreeCleanupTarget = null)}
  onConfirmWorktreeCleanup={(force) => void ctrl.actions.confirmWorktreeCleanup(force)}
  onCloseApprove={() => (ctrl.actions.approveDialogOpen = false)}
  onSubmitApprove={ctrl.actions.submitApprove}
  onCloseRequestChanges={() => (ctrl.actions.requestChangesDialogOpen = false)}
  onSubmitRequestChanges={ctrl.actions.submitRequestChanges}
  onCloseComment={() => (ctrl.actions.commentDialogOpen = false)}
  onSubmitComment={ctrl.actions.submitComment}
  onCloseMerge={() => (ctrl.actions.mergeDialogOpen = false)}
  onSubmitMerge={ctrl.actions.submitMerge}
/>

<ReviewsCILogsDialog
  open={ctrl.actions.ciLogsDialogOpen}
  target={ctrl.actions.ciLogsTarget}
  text={ctrl.actions.ciLogsText}
  loading={ctrl.actions.ciLogsLoading}
  error={ctrl.actions.ciLogsErr}
  onClose={ctrl.actions.closeCILogs}
  onRefresh={(pr) => void ctrl.actions.fetchCILogs(pr)}
  onCopyLogs={(t) => void ctrl.safeCopy(t, 'Copied CI logs')}
  onUpdatePAT={ctrl.openAccountForScopeError}
/>

<ReviewsWorktreeDialogs
  launchTarget={ctrl.actions.stackDialogTarget}
  teardownTarget={ctrl.actions.stackTeardownTarget}
  teardownBusy={ctrl.actions.stackTeardownBusy}
  teardownError={ctrl.actions.stackTeardownErr}
  onCloseLaunch={ctrl.actions.closeLaunchStack}
  onProvisioned={ctrl.actions.handleStackProvisioned}
  onCancelTeardown={ctrl.actions.cancelTeardownStack}
  onConfirmTeardown={(force) => void ctrl.actions.confirmTeardownStack(force)}
  {onLog}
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
