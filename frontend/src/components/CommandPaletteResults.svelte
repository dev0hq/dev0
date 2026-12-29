<script lang="ts">
  import { UiEmptyState } from './ui';
  import type { PaletteRow } from './commandPaletteHelpers';

  interface Props {
    rows: PaletteRow[];
    activeIdx: number;
    pickerMode: 'commands' | 'workspaces';
    query: string;
    wsLoading: boolean;
    wsBusy: boolean;
    searchLoading: boolean;
    onHoverIdx: (idx: number) => void;
    onRunRow: (row: PaletteRow) => void;
    onClearQuery: () => void;
    onBackToCommands: () => void;
  }

  let {
    rows,
    activeIdx,
    pickerMode,
    query,
    wsLoading,
    wsBusy,
    searchLoading,
    onHoverIdx,
    onRunRow,
    onClearQuery,
    onBackToCommands,
  }: Props = $props();

  let itemEls = $state<(HTMLButtonElement | undefined)[]>([]);

  export function scrollActiveIntoView(idx: number) {
    itemEls[idx]?.scrollIntoView({ block: 'nearest' });
  }
</script>

<div class="results" id="cmd-listbox" role="listbox">
  {#if (pickerMode === 'workspaces' && wsLoading) || (pickerMode === 'commands' && rows.length === 0 && searchLoading)}
    <UiEmptyState centered={false} title={pickerMode === 'workspaces' ? 'Loading local workspaces…' : 'Searching…'} />
  {:else if rows.length === 0}
    <UiEmptyState
      centered={false}
      title={pickerMode === 'workspaces'
        ? query.trim()
          ? `No workspace matches "${query.trim()}".`
          : 'No local sites available to switch.'
        : `No command matches "${query.trim()}".`}
    >
      {#snippet action()}
        {#if query.trim()}
          <button class="btn btn-sm" type="button" onclick={onClearQuery}>Clear search</button>
        {:else if pickerMode === 'workspaces'}
          <button class="btn btn-sm" type="button" onclick={onBackToCommands}>Back to commands</button>
        {/if}
      {/snippet}
    </UiEmptyState>
  {:else}
    {#each rows as row, idx (row.key)}
      {#if idx === 0 || rows[idx - 1].group !== row.group}
        <div class={['group-head', { 'group-sep': Boolean(idx > 0) }]}>{row.group}</div>
      {/if}
      <button
        bind:this={itemEls[idx]}
        id={`cmd-opt-${idx}`}
        class={['item', { sel: Boolean(idx === activeIdx) }]}
        role="option"
        aria-selected={idx === activeIdx}
        disabled={wsBusy}
        type="button"
        onmouseenter={() => onHoverIdx(idx)}
        onclick={() => onRunRow(row)}
      >
        {#if row.kind === 'cmd'}
          <span class="label">{row.cmd.label}</span>
          <span class="meta">
            {#if row.cmd.shortcut}<span class="kbd">{row.cmd.shortcut}</span>{/if}
          </span>
        {:else}
          <span class="hit-main">
            <span class="label">{row.hit.title}</span>
            {#if row.hit.subtitle}<span class="sub">{row.hit.subtitle}</span>{/if}
          </span>
          <span class="meta"><span class="kind-badge">{row.badge}</span></span>
        {/if}
      </button>
    {/each}
  {/if}
</div>

<style>
  .results {
    max-height: min(360px, 56vh);
    overflow-y: auto;
  }
  .group-head {
    padding: 8px 16px 4px;
    font-family: var(--font-ui);
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    background: var(--bg);
  }
  .group-head.group-sep {
    margin-top: 4px;
    border-top: 1px solid var(--border);
  }
  .item {
    position: relative;
    width: 100%;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    padding: 8px 16px;
    font-size: 0.9286rem;
    color: var(--text-2);
    text-align: left;
  }
  .hit-main {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }
  .label,
  .sub {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sub {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .meta {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .kind-badge,
  .kbd {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    border: 1px solid var(--border-strong);
    color: var(--muted);
  }
  .kind-badge {
    border-color: var(--border);
    color: var(--text-2);
  }
  .item:hover,
  .item.sel {
    background: var(--surface-2);
    color: var(--text);
  }
  .item.sel::before {
    content: '';
    position: absolute;
    left: 0;
    top: 0;
    bottom: 0;
    width: var(--indicator-w);
    background: var(--accent);
    pointer-events: none;
  }
</style>
