<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { DraftReviewComment } from '../../modules/reviews/api';

  interface Props {
    comments: DraftReviewComment[];
    busy: boolean;
    error: string;
    onRemove: (idx: number) => void;
    onDiscard: () => void;
    onSubmit: (event: 'COMMENT' | 'APPROVE' | 'REQUEST_CHANGES', body: string) => Promise<boolean>;
  }

  let { comments, busy, error, onRemove, onDiscard, onSubmit }: Props = $props();

  let expanded = $state(false);
  let eventType = $state<'COMMENT' | 'APPROVE' | 'REQUEST_CHANGES'>('COMMENT');
  const eventItems: UiSelectItem[] = [
    { value: 'COMMENT', label: 'Comment' },
    { value: 'APPROVE', label: 'Approve' },
    { value: 'REQUEST_CHANGES', label: 'Request changes' },
  ];
  let summaryBody = $state('');

  async function submit() {
    const ok = await onSubmit(eventType, summaryBody.trim());
    if (ok) {
      summaryBody = '';
      expanded = false;
    }
  }
</script>

{#if comments.length > 0}
  <div class="draft-bar" role="region" aria-label="Pending draft review">
    <div class="draft-head">
      <button type="button" class="draft-toggle" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>
        <span class="badge warn">{comments.length} draft</span>
        <span class="draft-label">Pending inline review comment{comments.length === 1 ? '' : 's'}</span>
      </button>
      <div class="row-gap-sm">
        <UiSelect
          compact
          ariaLabel="Review decision"
          items={eventItems}
          value={eventType}
          onValueChange={(v) => (eventType = v as 'COMMENT' | 'APPROVE' | 'REQUEST_CHANGES')}
          className="draft-ev"
        />
        <UiButton size="sm" variant="ghost" disabled={busy} onclick={onDiscard}>Discard</UiButton>
        <UiButton size="sm" variant="primary" loading={busy} disabled={busy} onclick={() => void submit()}>
          Submit review
        </UiButton>
      </div>
    </div>

    {#if error}
      <div class="inline-banner err" role="alert">{error}</div>
    {/if}

    {#if expanded}
      <div class="draft-body">
        <textarea
          class="ui-textarea w-full"
          rows="2"
          aria-label="Draft review summary"
          placeholder="Optional review summary…"
          bind:value={summaryBody}></textarea>
        <div class="draft-list">
          {#each comments as c, idx (`${c.path}:${c.line}:${idx}`)}
            <div class="draft-item">
              <div class="draft-item-meta">
                <span class="mono">{c.path}:{c.line}</span>
                <span class="muted">{c.side || 'RIGHT'}</span>
              </div>
              <span class="draft-item-text truncate">{c.body}</span>
              <UiButton
                size="sm"
                variant="icon"
                icon="trash"
                ariaLabel="Remove draft comment {idx + 1}"
                onclick={() => onRemove(idx)}
              />
            </div>
          {/each}
        </div>
      </div>
    {/if}
  </div>
{/if}

<style>
  .draft-bar {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
  }
  .draft-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }
  .draft-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text);
    font-size: 0.8571rem;
  }
  .draft-label {
    font-weight: 600;
  }
  :global(.draft-ev) {
    height: var(--input-h-sm);
    width: auto;
    font-size: 0.8571rem;
  }
  .draft-body {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .draft-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .draft-item {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: 8px;
    align-items: center;
    padding: 4px 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-xs);
    background: var(--bg-deep);
    font-size: 0.7857rem;
  }
  .draft-item-meta {
    display: flex;
    gap: 6px;
  }
  .draft-item-text {
    color: var(--text-2);
  }
</style>
