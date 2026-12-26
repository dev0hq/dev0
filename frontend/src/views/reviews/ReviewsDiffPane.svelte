<script lang="ts">
  import { UiButton, UiDropdownMenu, UiTabs, type UiMenuItem, type UiTabItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { DiffFile, PullRequest, PullRequestThread, Site } from '../../lib/types';
  import {
    reviewsApi,
    type CheckAnnotation,
    type DraftReviewComment,
    type PRChecksSummary,
    type ReviewCapabilities,
  } from '../../modules/reviews/api';
  import type { WorktreeStack } from '../../modules/sites/api';
  import { isSafeHostname } from '../sites/sitesViewHelpers';
  import ReviewsConversationPanel from './ReviewsConversationPanel.svelte';
  import ReviewsDiffFileCard from './ReviewsDiffFileCard.svelte';
  import { type IndexedDiffItem } from './reviewsHelpers';

  interface Props {
    selectedPR: PullRequest;
    diffs: DiffFile[];
    checkAnnotations?: CheckAnnotation[];
    indexedFilteredDiffs: IndexedDiffItem[];
    diffFilter: string;
    expandedDiffs: Record<string, boolean>;
    fullPatchDiffs: Record<string, boolean>;
    loadingDiff: boolean;
    thread?: PullRequestThread | null;
    loadingThread?: boolean;
    threadErr?: string;
    inlineBusy?: boolean;
    capabilities: ReviewCapabilities | null;
    actionBusy: string;
    matchedSite?: Site | null;
    activeStack?: WorktreeStack | null;
    onSetAllDiffs: (expanded: boolean) => void;
    onClose: () => void;
    onOpenApprove: () => void;
    onOpenRequestChanges: () => void;
    onOpenComment: () => void;
    onOpenMerge: () => void;
    onOpenCILogs: (pr: PullRequest) => void;
    onLaunchStack?: (pr: PullRequest) => void;
    onTeardownStack?: (stack: WorktreeStack) => void;
    onRefreshThread?: () => void;
    onPostInlineComment?: (path: string, line: number, side: 'RIGHT' | 'LEFT', body: string) => Promise<boolean>;
    onCopyText: (text: string, okMsg: string) => void;
  }

  let {
    selectedPR,
    diffs,
    checkAnnotations = [],
    indexedFilteredDiffs,
    diffFilter = $bindable(),
    expandedDiffs = $bindable(),
    fullPatchDiffs = $bindable(),
    loadingDiff,
    thread = null,
    loadingThread = false,
    threadErr = '',
    inlineBusy = false,
    capabilities,
    actionBusy,
    matchedSite = null,
    activeStack = null,
    onSetAllDiffs,
    onClose,
    onOpenApprove,
    onOpenRequestChanges,
    onOpenComment,
    onOpenMerge,
    onOpenCILogs,
    onLaunchStack,
    onTeardownStack,
    onRefreshThread = () => {},
    onPostInlineComment = async () => false,
    onCopyText,
  }: Props = $props();

  let activeTab = $state<'conversation' | 'files' | 'checks'>('files');
  let checksSummary = $state.raw<PRChecksSummary | null>(null);
  let checksLoading = $state(false);
  let checksErr = $state('');
  let draftComments = $state.raw<DraftReviewComment[]>([]);
  let draftBusy = $state(false);
  let draftErr = $state('');
  let resolvedIds = $state<Record<string, boolean>>({});
  let lastPRId = $state('');

  const supportsThreads = $derived(
    ['github', 'gitlab', 'gitea', 'forgejo', 'bitbucket', 'azuredevops'].includes(selectedPR.provider),
  );
  const canResolveThreads = $derived(Boolean(capabilities?.canResolveThreads));
  const inlineComments = $derived((thread?.comments ?? []).filter((c) => c.kind === 'inline'));
  const checksLabel = $derived(
    checksSummary
      ? `Checks (${checksSummary.totalCount})`
      : checkAnnotations.length > 0
        ? `Checks (${checkAnnotations.length})`
        : 'Checks',
  );
  const paneTabs = $derived<UiTabItem[]>([
    { id: 'conversation', label: `Conversation${thread ? ` (${thread.comments.length})` : ''}` },
    { id: 'files', label: `Files (${diffs.length})` },
    { id: 'checks', label: checksLabel },
  ]);

  $effect(() => {
    const id = selectedPR.id;
    if (id !== lastPRId) {
      lastPRId = id;
      checksSummary = null;
      checksErr = '';
      draftComments = [];
      draftErr = '';
      resolvedIds = {};
    }
  });

  async function loadChecks() {
    const pr = selectedPR;
    checksLoading = true;
    checksErr = '';
    try {
      const res = await reviewsApi.getPRChecks(pr.accountId, pr.repo, pr.number);
      if (selectedPR.id === pr.id) checksSummary = res;
    } catch (err) {
      if (selectedPR.id === pr.id) checksErr = String(err);
    } finally {
      if (selectedPR.id === pr.id) checksLoading = false;
    }
  }

  function queueDraft(path: string, line: number, side: 'RIGHT' | 'LEFT', body: string) {
    draftErr = '';
    draftComments = [...draftComments, { path, line, side, body }];
  }

  async function submitDraft(event: 'COMMENT' | 'APPROVE' | 'REQUEST_CHANGES', body: string): Promise<boolean> {
    if (draftBusy || draftComments.length === 0) return false;
    draftBusy = true;
    draftErr = '';
    try {
      await reviewsApi.submitDraftReview(selectedPR.accountId, selectedPR.repo, selectedPR.number, {
        event,
        body,
        comments: draftComments,
      });
      draftComments = [];
      onRefreshThread();
      return true;
    } catch (err) {
      draftErr = String(err);
      return false;
    } finally {
      draftBusy = false;
    }
  }

  async function toggleResolved(threadId: string, resolved: boolean) {
    if (!canResolveThreads || !threadId) return;
    try {
      await reviewsApi.setPRThreadResolved(
        selectedPR.accountId,
        selectedPR.repo,
        selectedPR.number,
        threadId,
        resolved,
      );
      resolvedIds = { ...resolvedIds, [threadId]: resolved };
    } catch (err) {
      draftErr = String(err);
    }
  }

  const reviewMenuItems = $derived<UiMenuItem[]>([
    {
      id: 'approve',
      label: actionBusy === 'approve' ? 'Approving…' : 'Approve…',
      icon: 'check-circle',
      disabled: Boolean(actionBusy) || (capabilities !== null && !capabilities.canApprove),
      onSelect: onOpenApprove,
    },
    {
      id: 'request-changes',
      label: actionBusy === 'request_changes' ? 'Submitting…' : 'Request changes…',
      icon: 'alert-triangle',
      disabled: Boolean(actionBusy) || (capabilities !== null && !capabilities.canRequestChanges),
      onSelect: onOpenRequestChanges,
    },
    {
      id: 'comment',
      label: actionBusy === 'comment' ? 'Posting…' : 'Comment…',
      icon: 'send',
      disabled: Boolean(actionBusy) || (capabilities !== null && !capabilities.canComment),
      onSelect: onOpenComment,
    },
    ...(activeTab === 'files' && diffs.length > 0
      ? [
          { id: 'sep-diff', kind: 'separator' as const },
          { id: 'expand-all', label: 'Expand all files', onSelect: () => onSetAllDiffs(true) },
          { id: 'collapse-all', label: 'Collapse all files', onSelect: () => onSetAllDiffs(false) },
        ]
      : []),
  ]);
</script>

<section class="wb-pane flex-1" aria-label="Pull request diff">
  <div class="wb-pane-head diff-head">
    <div class="row-gap min-w-0">
      <UiTabs
        variant="underline"
        size="sm"
        ariaLabel="Pull request view mode"
        items={paneTabs}
        value={activeTab}
        onValueChange={(next) => {
          activeTab = next as 'conversation' | 'files' | 'checks';
          if (activeTab === 'checks' && !checksSummary && !checksLoading) void loadChecks();
        }}
      />
      <span class="mono truncate diff-repo" title={capabilities?.notes || `${selectedPR.repo}#${selectedPR.number}`}>
        {selectedPR.repo}#{selectedPR.number}
      </span>
    </div>
    <div class="row-gap-sm diff-head-acts">
      {#if activeTab === 'files' && diffs.length > 0}
        <input
          class="ui-input diff-filter"
          type="text"
          aria-label="Filter diff files"
          placeholder="Filter files…"
          bind:value={diffFilter}
        />
      {/if}
      <UiDropdownMenu
        align="end"
        triggerClass="btn btn-sm btn-ghost"
        label="Review"
        showChevron={true}
        ariaLabel="Review actions"
        items={reviewMenuItems}
      />
      <UiButton
        size="sm"
        variant="primary"
        icon="git-branch"
        disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canMerge)}
        loading={actionBusy === 'merge'}
        onclick={onOpenMerge}
      >
        Merge
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        icon="terminal"
        disabled={capabilities !== null && !capabilities.canViewCILogs}
        onclick={() => onOpenCILogs(selectedPR)}
      >
        CI logs
      </UiButton>
      {#if activeStack}
        <UiButton
          size="sm"
          variant="ghost"
          icon="external"
          title="Open {activeStack.tlsEnabled ? 'https' : 'http'}://{activeStack.domain}"
          onclick={() => {
            if (isSafeHostname(activeStack.domain)) {
              void coreApi.openURL(`${activeStack.tlsEnabled ? 'https' : 'http'}://${activeStack.domain}`);
            }
          }}
        >
          {activeStack.domain}
        </UiButton>
        {#if onTeardownStack}
          <UiButton size="sm" variant="danger" icon="trash" onclick={() => onTeardownStack(activeStack)}>
            Teardown
          </UiButton>
        {/if}
      {:else if matchedSite && selectedPR.headBranch && onLaunchStack}
        <UiButton
          size="sm"
          variant="ghost"
          icon="layers"
          title="Launch ephemeral worktree stack for {selectedPR.headBranch}"
          onclick={() => onLaunchStack(selectedPR)}
        >
          Launch stack
        </UiButton>
      {/if}
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close diff" title="Close (Esc)" onclick={onClose} />
    </div>
  </div>

  {#if draftComments.length > 0 || draftErr}
    {#await import('./ReviewsDraftReviewBar.svelte') then mod}
      <mod.default
        comments={draftComments}
        busy={draftBusy}
        error={draftErr}
        onRemove={(idx) => (draftComments = draftComments.filter((_, i) => i !== idx))}
        onDiscard={() => {
          draftComments = [];
          draftErr = '';
        }}
        onSubmit={(ev, body) => submitDraft(ev, body)}
      />
    {/await}
  {/if}

  <div class="diff-list">
    {#if activeTab === 'conversation'}
      <ReviewsConversationPanel
        {selectedPR}
        {thread}
        loading={loadingThread}
        error={threadErr}
        canComment={capabilities === null || capabilities.canComment}
        {canResolveThreads}
        {resolvedIds}
        onRefresh={onRefreshThread}
        {onOpenComment}
        onToggleResolved={(id, res) => void toggleResolved(id, res)}
      />
    {:else if activeTab === 'checks'}
      {#await import('./ReviewsChecksPanel.svelte') then mod}
        <mod.default
          summary={checksSummary}
          loading={checksLoading}
          error={checksErr}
          onRefresh={() => void loadChecks()}
          onOpenLogs={() => onOpenCILogs(selectedPR)}
        />
      {/await}
    {:else if loadingDiff}
      <div class="skel-wrap">
        <div class="skel row-skel"></div>
        <div class="skel row-skel"></div>
      </div>
    {:else if diffs.length === 0}
      <div class="diff-note">No file diffs returned.</div>
    {:else if indexedFilteredDiffs.length === 0}
      <div class="diff-note">No files match "{diffFilter}".</div>
    {:else}
      {#each indexedFilteredDiffs as { df, key, counts } (key)}
        <ReviewsDiffFileCard
          {df}
          fileKey={key}
          {counts}
          isExpanded={Boolean(expandedDiffs[key])}
          showFull={Boolean(fullPatchDiffs[key])}
          fileAnnotations={checkAnnotations.filter((a) => a.path === df.path)}
          {inlineComments}
          canInlineComment={supportsThreads && (capabilities === null || capabilities.canComment)}
          {canResolveThreads}
          {inlineBusy}
          {resolvedIds}
          onToggleExpand={() => (expandedDiffs = { ...expandedDiffs, [key]: !expandedDiffs[key] })}
          onToggleFull={() => (fullPatchDiffs = { ...fullPatchDiffs, [key]: !fullPatchDiffs[key] })}
          {onCopyText}
          onSubmitInlineComment={onPostInlineComment}
          onQueueDraftComment={queueDraft}
          onToggleResolved={(id, res) => void toggleResolved(id, res)}
        />
      {/each}
    {/if}
  </div>
</section>

<style>
  .skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 12px 14px;
  }
  .row-skel {
    height: 40px;
    width: 100%;
  }
  .diff-head {
    flex-wrap: nowrap;
    gap: 10px;
  }
  .diff-head-acts {
    flex: none;
  }
  .diff-repo {
    color: var(--text-2);
    font-weight: 600;
  }
  .diff-filter {
    height: var(--input-h-sm);
    width: 140px;
    font-size: 0.8571rem;
  }
  .diff-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .diff-note {
    padding: 16px 14px;
    font-size: 0.8571rem;
    color: var(--muted);
  }
</style>
