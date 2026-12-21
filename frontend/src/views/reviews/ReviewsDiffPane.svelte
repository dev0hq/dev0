<script lang="ts">
  import { UiButton, UiTabs, type UiTabItem } from '../../components/ui';
  import type { DiffFile, PullRequest, PullRequestThread } from '../../lib/types';
  import type { ReviewCapabilities } from '../../modules/reviews/api';
  import ReviewsConversationPanel from './ReviewsConversationPanel.svelte';
  import { PATCH_PREVIEW_LIMIT, type IndexedDiffItem } from './reviewsHelpers';
  import ReviewsPatchLines from './ReviewsPatchLines.svelte';

  interface Props {
    selectedPR: PullRequest;
    diffs: DiffFile[];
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
    onSetAllDiffs: (expanded: boolean) => void;
    onClose: () => void;
    onOpenApprove: () => void;
    onOpenRequestChanges: () => void;
    onOpenComment: () => void;
    onOpenMerge: () => void;
    onOpenCILogs: (pr: PullRequest) => void;
    onRefreshThread?: () => void;
    onPostInlineComment?: (path: string, line: number, side: 'RIGHT' | 'LEFT', body: string) => Promise<boolean>;
    onCopyText: (text: string, okMsg: string) => void;
  }

  let {
    selectedPR,
    diffs,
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
    onSetAllDiffs,
    onClose,
    onOpenApprove,
    onOpenRequestChanges,
    onOpenComment,
    onOpenMerge,
    onOpenCILogs,
    onRefreshThread = () => {},
    onPostInlineComment = async () => false,
    onCopyText,
  }: Props = $props();

  let activeTab = $state<'conversation' | 'files'>('files');

  const supportsThreads = $derived(selectedPR.provider === 'github' || selectedPR.provider === 'gitlab');
  const inlineComments = $derived((thread?.comments ?? []).filter((c) => c.kind === 'inline'));
  const paneTabs = $derived<UiTabItem[]>([
    { id: 'conversation', label: `Conversation${thread ? ` (${thread.comments.length})` : ''}` },
    { id: 'files', label: `Files (${diffs.length})` },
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
        onValueChange={(next) => (activeTab = next as 'conversation' | 'files')}
      />
      <span class="mono truncate diff-repo">{selectedPR.repo}#{selectedPR.number}</span>
    </div>
    <div class="row-gap-sm">
      {#if activeTab === 'files' && diffs.length > 0}
        <input
          class="ui-input diff-filter"
          type="text"
          aria-label="Filter diff files"
          placeholder="Filter files…"
          bind:value={diffFilter}
        />
        <UiButton size="sm" variant="ghost" onclick={() => onSetAllDiffs(true)}>Expand all</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => onSetAllDiffs(false)}>Collapse all</UiButton>
      {/if}
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close diff" title="Close (Esc)" onclick={onClose} />
    </div>
  </div>
  <div class="review-action-bar" aria-label="Review actions">
    <UiButton
      size="sm"
      icon="check-circle"
      disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canApprove)}
      loading={actionBusy === 'approve'}
      onclick={onOpenApprove}
    >
      Approve
    </UiButton>
    <UiButton
      size="sm"
      icon="alert-triangle"
      disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canRequestChanges)}
      loading={actionBusy === 'request_changes'}
      onclick={onOpenRequestChanges}
    >
      Request changes
    </UiButton>
    <UiButton
      size="sm"
      icon="send"
      disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canComment)}
      loading={actionBusy === 'comment'}
      onclick={onOpenComment}
    >
      Comment
    </UiButton>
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
    {#if capabilities?.notes}
      <span class="cap-note truncate" title={capabilities.notes}>{capabilities.notes}</span>
    {/if}
  </div>
  <div class="diff-list">
    {#if activeTab === 'conversation'}
      <ReviewsConversationPanel
        {selectedPR}
        {thread}
        loading={loadingThread}
        error={threadErr}
        canComment={capabilities === null || capabilities.canComment}
        onRefresh={onRefreshThread}
        {onOpenComment}
      />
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
        {@const isExpanded = Boolean(expandedDiffs[key])}
        {@const patchText = df.patch || ''}
        {@const showFull = Boolean(fullPatchDiffs[key])}
        {@const isTrunc = patchText.length > PATCH_PREVIEW_LIMIT && !showFull}
        <div class="diff-file">
          <div class="file-head">
            <button
              class="file-name"
              type="button"
              aria-expanded={isExpanded}
              onclick={() => {
                expandedDiffs = { ...expandedDiffs, [key]: !isExpanded };
              }}
            >
              <span class="mono file-path" title={df.path}>{df.path}</span>
              <span class="file-counts mono">
                <span class="add-cnt">+{counts.adds}</span>
                <span class="del-cnt">-{counts.dels}</span>
                <span class="muted toggle-word">{isExpanded ? 'Hide' : 'Show'}</span>
              </span>
            </button>
            <div class="row-gap-sm file-actions">
              <UiButton
                variant="icon"
                size="sm"
                icon="copy"
                ariaLabel="Copy file path"
                title="Copy path"
                onclick={() => onCopyText(df.path, 'Copied file path')}
              />
              {#if patchText}
                <UiButton size="sm" variant="ghost" onclick={() => onCopyText(patchText, 'Copied file patch')}>
                  Copy patch
                </UiButton>
              {/if}
            </div>
          </div>
          {#if isExpanded}
            {#if !patchText}
              <div class="diff-binary">(binary or empty diff)</div>
            {:else}
              {@const displayedPatch = isTrunc ? patchText.slice(0, PATCH_PREVIEW_LIMIT) : patchText}
              <div class="patch-wrap">
                <ReviewsPatchLines
                  path={df.path}
                  patch={displayedPatch}
                  {inlineComments}
                  canInlineComment={supportsThreads && (capabilities === null || capabilities.canComment)}
                  {inlineBusy}
                  onSubmitInlineComment={onPostInlineComment}
                />
                {#if isTrunc}
                  <div class="diff-trunc-note mono">
                    … (truncated at 32 KiB of {patchText.length} chars)
                  </div>
                {/if}
              </div>
              {#if patchText.length > PATCH_PREVIEW_LIMIT}
                <div class="patch-actions">
                  <UiButton
                    size="sm"
                    onclick={() => {
                      fullPatchDiffs = { ...fullPatchDiffs, [key]: !fullPatchDiffs[key] };
                    }}
                  >
                    {fullPatchDiffs[key]
                      ? 'Show 32 KiB preview'
                      : `Show full patch (${Math.ceil(patchText.length / 1024)} KiB)`}
                  </UiButton>
                </div>
              {/if}
            {/if}
          {/if}
        </div>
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
  }
  .diff-repo {
    color: var(--text-2);
    font-weight: 500;
  }
  .diff-count {
    font-size: 0.8571rem;
    font-weight: 400;
    color: var(--muted);
    flex: none;
  }
  .diff-filter {
    height: var(--input-h-sm);
    width: 160px;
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
  .diff-binary {
    padding: 12px 14px;
    background: var(--bg-deep);
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .diff-file {
    border-bottom: 1px solid var(--border);
  }
  .file-head {
    display: flex;
    align-items: center;
    gap: 8px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    padding-right: 10px;
  }
  .file-name {
    flex: 1;
    min-width: 0;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: 7px 14px;
    font-weight: 600;
    text-align: left;
    color: var(--text);
  }
  .file-path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .file-counts {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
    font-weight: 500;
    flex: none;
    white-space: nowrap;
  }
  .toggle-word {
    font-family: var(--font-ui);
    font-weight: 400;
  }
  .add-cnt {
    color: var(--teal);
  }
  .del-cnt {
    color: var(--red);
  }
  .file-actions {
    flex: none;
  }
  .patch-wrap {
    background: var(--bg-deep);
  }
  .diff-trunc-note {
    padding: 4px 12px;
    background: var(--surface);
    color: var(--accent);
    font-size: 0.7857rem;
    border-top: 1px solid var(--border);
  }
  .patch-actions {
    padding: 8px 14px;
    background: var(--bg-ctx);
    border-top: 1px solid var(--border);
  }
  .review-action-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 7px 14px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
    flex: none;
  }
  .cap-note {
    margin-left: auto;
    font-size: 0.7857rem;
    color: var(--muted);
    max-width: 340px;
  }
</style>
