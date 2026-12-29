<script lang="ts">
  interface Props {
    status: string;
    connState: 'connecting' | 'connected' | 'error' | 'closed';
    dims: string;
    searchOpen: boolean;
    searchQuery: string;
    searchMatchCount: number;
    searchIdx: number;
    searchInputEl?: HTMLInputElement;
    canReconnect: boolean;
    onCopy: () => void;
    onPaste: () => void;
    onOpenSearch: () => void;
    onCloseSearch: () => void;
    onClear: () => void;
    onReconnect?: () => void;
    onSearchQueryChange: (val: string) => void;
    onRunSearch: (query: string, jumpTo: 'first' | 'next' | 'prev') => void;
  }

  let {
    status,
    connState,
    dims,
    searchOpen,
    searchQuery,
    searchMatchCount,
    searchIdx,
    searchInputEl = $bindable(),
    canReconnect,
    onCopy,
    onPaste,
    onOpenSearch,
    onCloseSearch,
    onClear,
    onReconnect,
    onSearchQueryChange,
    onRunSearch,
  }: Props = $props();
  const showStatusBanner = $derived(connState === 'error' || connState === 'closed');
</script>

{#if showStatusBanner}
  <div class="xterm-status mono muted" role={connState === 'error' ? 'alert' : 'status'}>
    <span class={['st-text', { 'st-err': Boolean(connState === 'error') }]}>{status}</span>
    <div class="st-right">
      {#if dims}<span class="dims">{dims}</span>{/if}
      <button class="st-btn" type="button" title="Copy selection (Ctrl+Shift+C)" onclick={onCopy}>Copy</button>
      <button class="st-btn" type="button" title="Paste clipboard (Ctrl+Shift+V)" onclick={onPaste}>Paste</button>
      <button class="st-btn" type="button" title="Find in buffer (Ctrl+F)" onclick={onOpenSearch}>Find</button>
      <button class="st-btn" type="button" title="Clear screen (Ctrl+Shift+K)" onclick={onClear}>Clear</button>
      {#if canReconnect && onReconnect}
        <button class="st-btn reconnect" type="button" onclick={onReconnect}>Reconnect</button>
      {/if}
    </div>
  </div>
{/if}
{#if searchOpen}
  <div class="xterm-search">
    <input
      bind:this={searchInputEl}
      type="search"
      aria-label="Search terminal output"
      placeholder="Search scrollback…"
      value={searchQuery}
      oninput={(e) => {
        const val = (e.currentTarget as HTMLInputElement).value;
        onSearchQueryChange(val);
        onRunSearch(val, 'first');
      }}
      onkeydown={(e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          onRunSearch(searchQuery, e.shiftKey ? 'prev' : 'next');
        } else if (e.key === 'Escape') {
          e.preventDefault();
          onCloseSearch();
        }
      }}
    />
    <span class="mono muted search-count">
      {searchMatchCount === 0 ? (searchQuery ? '0' : '') : `${searchIdx + 1}/${searchMatchCount}`}
    </span>
    <button class="st-btn" type="button" onclick={() => onRunSearch(searchQuery, 'prev')}>Prev</button>
    <button class="st-btn" type="button" onclick={() => onRunSearch(searchQuery, 'next')}>Next</button>
    <button class="st-btn" type="button" onclick={onCloseSearch}>Close</button>
  </div>
{/if}

<style>
  .xterm-status {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 3px 10px;
    font-size: 0.7857rem;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
  }
  .st-text {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .st-err {
    color: var(--red);
  }
  .st-right {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
  .dims {
    opacity: 0.75;
    padding-right: 4px;
  }
  .st-btn {
    display: inline-flex;
    align-items: center;
    min-height: 24px;
    padding: 0 7px;
    border-radius: var(--radius-xs);
    border: 1px solid transparent;
    color: var(--muted);
    font-family: var(--font-ui);
    font-size: 0.7857rem;
  }
  .st-btn:hover,
  .st-btn:focus-visible {
    background: var(--surface-2);
    color: var(--text);
    border-color: var(--border-strong);
  }
  .st-btn.reconnect {
    color: var(--accent);
    border-color: var(--accent-border);
    background: var(--accent-bg);
  }
  .xterm-search {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
  }
  .xterm-search input {
    flex: 1;
    min-width: 120px;
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg);
    font-size: 0.8571rem;
  }
  .search-count {
    font-size: 0.7857rem;
    min-width: 34px;
    text-align: right;
  }
</style>
