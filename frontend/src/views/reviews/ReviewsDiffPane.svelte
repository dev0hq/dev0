<script lang="ts">
  import { UiButton, UiDropdownMenu, UiTabs, type UiMenuItem, type UiTabItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { DiffFile, PullRequest, PullRequestThread, Site } from '../../lib/types';
  import type { CheckAnnotation, ReviewCapabilities } from '../../modules/reviews/api';
  import type { WorktreeStack } from '../../modules/sites/api';
  import { isSafeHostname } from '../sites/sitesViewHelpers';
  import ReviewsConversationPanel from './ReviewsConversationPanel.svelte';
  import { PATCH_PREVIEW_LIMIT, type IndexedDiffItem } from './reviewsHelpers';
  import ReviewsPatchLines from './ReviewsPatchLines.svelte';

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

  let activeTab = $state<'conversation' | 'files'>('files');

  const supportsThreads = $derived(
    selectedPR.provider === 'github' ||
      selectedPR.provider === 'gitlab' ||
      selectedPR.provider === 'gitea' ||
      selectedPR.provider === 'forgejo' ||
      selectedPR.provider === 'bitbucket' ||
      selectedPR.provider === 'azuredevops',
  );
  const inlineComments = $derived((thread?.comments ?? []).filter((c) => c.kind === 'inline'));
  const paneTabs = $derived<UiTabItem[]>([
    { id: 'conversation', label: `Conversation${thread ? ` (${thread.comments.length})` : ''}` },
    { id: 'files', label: `Files (${diffs.length})` },
  ]);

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
        onValueChange={(next) => (activeTab = next as 'conversation' | 'files')}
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
        {@const fileAnnotations = checkAnnotations.filter((a) => a.path === df.path)}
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
                {#if fileAnnotations.length > 0}
                  <span
                    class="badge {fileAnnotations.some((a) => a.level === 'failure') ? 'err' : 'warn'}"
                    title={`${fileAnnotations.length} CI check annotation(s)`}
                  >
                    CI {fileAnnotations.length}
                  </span>
                {/if}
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
                  annotations={fileAnnotations}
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
    background: var(--bg);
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
    font-weight: 400;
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
    background: var(--bg);
    border-top: 1px solid var(--border);
  }
</style>
