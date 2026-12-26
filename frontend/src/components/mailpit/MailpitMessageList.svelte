<script lang="ts">
  import { UiButton } from '../ui';
  import type { MailpitMessageSummary } from '../../lib/types';
  import { formatMailSize, formatMailTime, PAGE_SIZE } from './mailpitHelpers';

  interface Props {
    messages: MailpitMessageSummary[];
    selectedId: string | null;
    search: string;
    tags?: string[];
    selectedTag?: string;
    pageStart: number;
    totalCount: number;
    busy: boolean;
    errorMsg: string;
    onSearchChange: (val: string) => void;
    onTagChange?: (tag: string) => void;
    onDeleteBySearch?: () => void;
    onClearSearch: () => void;
    onRefresh: (start?: number) => void;
    onOpenMessage: (id: string) => void;
  }

  let {
    messages,
    selectedId,
    search,
    tags = [],
    selectedTag = '',
    pageStart,
    totalCount,
    busy,
    errorMsg,
    onSearchChange,
    onTagChange,
    onDeleteBySearch,
    onClearSearch,
    onRefresh,
    onOpenMessage,
  }: Props = $props();
</script>

<div class="list">
  <div class="filter-wrap">
    <input
      class="ui-input filter-in"
      type="search"
      value={search}
      oninput={(e) => onSearchChange((e.currentTarget as HTMLInputElement).value)}
      placeholder="Search Mailpit (subject, from, to)…"
      aria-label="Search emails"
      spellcheck="false"
    />
    {#if tags.length > 0 || search.trim() || selectedTag}
      <div class="tag-filter-row">
        {#if tags.length > 0}
          <button
            type="button"
            class="tag-chip mono"
            class:active={!selectedTag}
            onclick={() => onTagChange?.('')}
          >
            All
          </button>
          {#each tags as tag (tag)}
            <button
              type="button"
              class="tag-chip mono"
              class:active={selectedTag === tag}
              onclick={() => onTagChange?.(selectedTag === tag ? '' : tag)}
            >
              {tag}
            </button>
          {/each}
        {/if}
        {#if (search.trim() || selectedTag) && onDeleteBySearch && totalCount > 0}
          <button
            type="button"
            class="del-match-btn mono"
            disabled={busy}
            title="Delete all messages matching the current filter"
            onclick={() => onDeleteBySearch?.()}
          >
            Delete matches ({totalCount})
          </button>
        {/if}
      </div>
    {/if}
  </div>
  {#if errorMsg && messages.length === 0}
    <div class="wb-empty">
      <p class="wb-empty-desc">Unable to reach Mailpit inbox. Start Mailpit in Services and retry.</p>
      <UiButton size="sm" icon="refresh" disabled={busy} onclick={() => onRefresh()}>Retry</UiButton>
    </div>
  {:else if messages.length === 0}
    <div class="wb-empty">
      <p class="wb-empty-desc">
        {search.trim()
          ? `No email matches "${search.trim()}".`
          : 'No captured emails yet. Start Mailpit in Services or send SMTP mail to 127.0.0.1:1025.'}
      </p>
      {#if search.trim()}
        <UiButton size="sm" onclick={onClearSearch}>Clear search</UiButton>
      {:else}
        <UiButton size="sm" icon="refresh" disabled={busy} onclick={() => onRefresh()}>Refresh inbox</UiButton>
      {/if}
    </div>
  {:else}
    {#each messages as m (m.id)}
      <button
        class="mrow"
        class:sel-row={selectedId === m.id}
        class:unread={!m.read}
        type="button"
        onclick={() => onOpenMessage(m.id)}
      >
        <div class="row-top">
          <span class="subj">
            {#if !m.read}<span class="status-dot warn" aria-label="Unread"></span>{/if}
            {m.subject || '(no subject)'}
          </span>
          {#if m.created}
            <span class="mono muted ts">{formatMailTime(m.created)}</span>
          {/if}
        </div>
        <div class="meta mono muted">{m.from} → {m.to}{m.size ? ` · ${formatMailSize(m.size)}` : ''}</div>
        {#if m.snippet}
          <div class="snippet muted">{m.snippet}</div>
        {/if}
      </button>
    {/each}
    {#if totalCount > PAGE_SIZE}
      <div class="pager">
        <UiButton
          size="sm"
          disabled={busy || pageStart <= 0}
          onclick={() => onRefresh(Math.max(0, pageStart - PAGE_SIZE))}
        >
          Prev
        </UiButton>
        <span class="mono muted ts">
          {pageStart + 1}–{Math.min(totalCount, pageStart + messages.length)} / {totalCount}
        </span>
        <UiButton
          size="sm"
          disabled={busy || pageStart + PAGE_SIZE >= totalCount}
          onclick={() => onRefresh(pageStart + PAGE_SIZE)}
        >
          Next
        </UiButton>
      </div>
    {/if}
  {/if}
</div>

<style>
  .list {
    overflow-y: auto;
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
  }
  .filter-wrap {
    padding: 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .filter-in {
    width: 100%;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .tag-filter-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    margin-top: 6px;
  }
  .tag-chip,
  .del-match-btn {
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .tag-chip.active {
    border-color: var(--accent);
    color: var(--text);
  }
  .del-match-btn {
    margin-left: auto;
    color: var(--red);
    border-color: var(--red-bg);
  }
  .del-match-btn:hover:not(:disabled) {
    background: var(--red-bg);
  }
  .mrow {
    position: relative;
    width: 100%;
    text-align: left;
    padding: var(--list-row-pad);
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .mrow:hover {
    background: var(--surface-hover);
  }
  .row-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .subj {
    font-size: 0.9286rem;
    font-weight: 500;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .mrow.unread .subj {
    font-weight: 700;
  }
  .ts {
    font-size: 0.7857rem;
    flex: none;
  }
  .meta {
    font-size: 0.7857rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .snippet {
    font-size: 0.7857rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .pager {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 8px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  @media (max-width: 760px) {
    .list {
      border-right: none;
      border-bottom: 1px solid var(--border);
    }
  }
</style>
