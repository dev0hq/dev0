<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { PullRequest, PullRequestThread } from '../../lib/types';

  interface Props {
    selectedPR: PullRequest;
    thread: PullRequestThread | null;
    loading: boolean;
    error: string;
    canComment: boolean;
    canResolveThreads?: boolean;
    resolvedIds?: Record<string, boolean>;
    onRefresh: () => void;
    onOpenComment: () => void;
    onToggleResolved?: (threadId: string, resolved: boolean) => void;
  }

  let {
    selectedPR,
    thread,
    loading,
    error,
    canComment,
    canResolveThreads = false,
    resolvedIds = {},
    onRefresh,
    onOpenComment,
    onToggleResolved,
  }: Props = $props();

  function formatTime(raw: string): string {
    if (!raw) return '';
    const d = new Date(raw);
    return Number.isNaN(d.getTime()) ? raw : d.toLocaleString();
  }
</script>

<div class="conv-wrap">
  <div class="conv-head">
    <div class="conv-meta">
      <strong class="conv-title">{thread?.title || selectedPR.title}</strong>
      <span class="muted conv-sub">
        Opened by @{thread?.author || selectedPR.author}
        {#if thread?.createdAt}
          <span>({formatTime(thread.createdAt)})</span>
        {/if}
      </span>
    </div>
    <div class="row-gap-sm">
      <UiButton size="sm" variant="ghost" icon="refresh" {loading} onclick={onRefresh}>Refresh</UiButton>
      {#if canComment}
        <UiButton size="sm" variant="primary" icon="send" onclick={onOpenComment}>Comment</UiButton>
      {/if}
    </div>
  </div>

  {#if loading && !thread}
    <div class="conv-skel">
      <div class="skel conv-skel-row"></div>
      <div class="skel conv-skel-row"></div>
    </div>
  {:else if error}
    <div class="inline-banner warn" role="status">{error}</div>
  {:else}
    {#if thread?.description?.trim()}
      <article class="conv-item conv-desc">
        <div class="conv-item-head">
          <strong>@{thread.author || selectedPR.author}</strong>
          <span class="badge">Description</span>
        </div>
        <pre class="conv-body">{thread.description}</pre>
      </article>
    {/if}

    {#if !thread || thread.comments.length === 0}
      <div class="conv-empty muted">No conversation or inline comments yet.</div>
    {:else}
      {#each thread.comments as c (c.id)}
        {const tid = $derived(c.threadId || '')}
        {const isResolved = $derived(Boolean(tid && tid in resolvedIds ? resolvedIds[tid] : c.resolved))}
        <article class="conv-item">
          <div class="conv-item-head">
            <strong>@{c.author || 'reviewer'}</strong>
            {#if c.kind === 'inline' && c.path}
              <span class="badge mono">{c.path}{c.line ? `:${c.line}` : ''}</span>
              {#if isResolved}<span class="badge ok">resolved</span>{/if}
              {#if onToggleResolved && canResolveThreads && tid}
                <UiButton size="sm" variant="ghost" onclick={() => onToggleResolved(tid, !isResolved)}>
                  {isResolved ? 'Unresolve' : 'Resolve'}
                </UiButton>
              {/if}
            {:else if c.kind === 'review' && c.state}
              <span class="badge {c.state === 'approved' ? 'ok' : c.state === 'changes_requested' ? 'err' : ''}">
                {c.state.replace(/_/g, ' ')}
              </span>
            {/if}
            <span class="muted conv-time">{formatTime(c.createdAt)}</span>
          </div>
          {#if c.body}
            <pre class="conv-body">{c.body}</pre>
          {/if}
        </article>
      {/each}
    {/if}
  {/if}
</div>

<style>
  .conv-wrap {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 12px 14px 20px;
  }
  .conv-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 10px;
    padding-bottom: 10px;
    border-bottom: 1px solid var(--border);
  }
  .conv-meta {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }
  .conv-title {
    font-size: 0.9286rem;
    color: var(--text);
  }
  .conv-sub,
  .conv-time {
    font-size: 0.7857rem;
  }
  .conv-time {
    margin-left: auto;
  }
  .conv-skel {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .conv-skel-row {
    height: 48px;
    width: 100%;
  }
  .conv-item {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .conv-desc {
    background: var(--bg-deep);
  }
  .conv-item-head {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 0.8571rem;
  }
  .conv-body {
    margin: 0;
    font-family: var(--font-ui);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    color: var(--text-2);
  }
  .conv-empty {
    font-size: 0.8571rem;
    padding: 8px 2px;
  }
</style>
