<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { DiffFile, ReviewComment } from '../../lib/types';
  import type { CheckAnnotation } from '../../modules/reviews/api';
  import { PATCH_PREVIEW_LIMIT } from './reviewsHelpers';
  import ReviewsPatchLines from './ReviewsPatchLines.svelte';

  interface Props {
    df: DiffFile;
    fileKey: string;
    counts: { adds: number; dels: number };
    isExpanded: boolean;
    showFull: boolean;
    fileAnnotations: CheckAnnotation[];
    inlineComments: ReviewComment[];
    canInlineComment: boolean;
    canResolveThreads?: boolean;
    inlineBusy: boolean;
    resolvedIds: Record<string, boolean>;
    onToggleExpand: () => void;
    onToggleFull: () => void;
    onCopyText: (text: string, okMsg: string) => void;
    onSubmitInlineComment: (path: string, line: number, side: 'RIGHT' | 'LEFT', body: string) => Promise<boolean>;
    onQueueDraftComment: (path: string, line: number, side: 'RIGHT' | 'LEFT', body: string) => void;
    onToggleResolved: (threadId: string, resolved: boolean) => void;
  }

  let {
    df,
    counts,
    isExpanded,
    showFull,
    fileAnnotations,
    inlineComments,
    canInlineComment,
    canResolveThreads = false,
    inlineBusy,
    resolvedIds,
    onToggleExpand,
    onToggleFull,
    onCopyText,
    onSubmitInlineComment,
    onQueueDraftComment,
    onToggleResolved,
  }: Props = $props();

  const patchText = $derived(df.patch || '');
  const isTrunc = $derived(patchText.length > PATCH_PREVIEW_LIMIT && !showFull);
  const displayedPatch = $derived(isTrunc ? patchText.slice(0, PATCH_PREVIEW_LIMIT) : patchText);
</script>

<div class="diff-file">
  <div class="file-head">
    <button class="file-name" type="button" aria-expanded={isExpanded} onclick={onToggleExpand}>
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
      <div class="patch-wrap">
        <ReviewsPatchLines
          path={df.path}
          patch={displayedPatch}
          {inlineComments}
          annotations={fileAnnotations}
          {canInlineComment}
          {canResolveThreads}
          {inlineBusy}
          {resolvedIds}
          {onSubmitInlineComment}
          {onQueueDraftComment}
          {onToggleResolved}
        />
        {#if isTrunc}
          <div class="diff-trunc-note mono">
            … (truncated at 32 KiB of {patchText.length} chars)
          </div>
        {/if}
      </div>
      {#if patchText.length > PATCH_PREVIEW_LIMIT}
        <div class="patch-actions">
          <UiButton size="sm" onclick={onToggleFull}>
            {showFull ? 'Show 32 KiB preview' : `Show full patch (${Math.ceil(patchText.length / 1024)} KiB)`}
          </UiButton>
        </div>
      {/if}
    {/if}
  {/if}
</div>

<style>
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
  .diff-binary {
    padding: 12px 14px;
    background: var(--bg-deep);
    font-size: 0.8571rem;
    color: var(--muted);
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
