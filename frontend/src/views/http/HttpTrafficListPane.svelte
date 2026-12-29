<script lang="ts">
  import { UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { CapturedExchange } from '../../modules/http/api';
  import { methodBadgeTone, statusTone } from './httpHelpers';

  interface Props {
    totalCount: number;
    filteredExchanges: CapturedExchange[];
    selectedId: string;
    running: boolean;
    listenAddr: string;
    searchQuery: string;
    methodFilter: string;
    statusFilter: string;
    methodFilters: UiSelectItem[];
    statusFilters: UiSelectItem[];
    onSearchChange: (v: string) => void;
    onMethodFilterChange: (v: string) => void;
    onStatusFilterChange: (v: string) => void;
    onSelect: (id: string) => void;
  }

  let {
    totalCount,
    filteredExchanges,
    selectedId,
    running,
    listenAddr,
    searchQuery,
    methodFilter,
    statusFilter,
    methodFilters,
    statusFilters,
    onSearchChange,
    onMethodFilterChange,
    onStatusFilterChange,
    onSelect,
  }: Props = $props();

  function shortPath(raw: string): string {
    try {
      const u = new URL(raw);
      return `${u.pathname}${u.search}`;
    } catch {
      return raw;
    }
  }
</script>

<aside class="wb-sidebar traffic-pane">
  <div class="wb-sidebar-head">
    <span class="sidebar-title">Captured</span>
    <span class="mono muted sidebar-count">{filteredExchanges.length}/{totalCount}</span>
  </div>
  <div class="traffic-filters">
    <input
      class="ui-input sm-in flex-1"
      type="text"
      aria-label="Search captured traffic"
      placeholder="Filter URL or host…"
      value={searchQuery}
      oninput={(e) => onSearchChange((e.currentTarget as HTMLInputElement).value)}
    />
    <UiSelect
      compact
      ariaLabel="Filter method"
      items={methodFilters}
      value={methodFilter}
      onValueChange={onMethodFilterChange}
    />
    <UiSelect
      compact
      ariaLabel="Filter status"
      items={statusFilters}
      value={statusFilter}
      onValueChange={onStatusFilterChange}
    />
  </div>
  <div class="wb-sidebar-list">
    {#if filteredExchanges.length === 0}
      <UiEmptyState
        centered
        icon="activity"
        title={totalCount > 0 ? 'No matching requests' : running ? 'Waiting for traffic' : 'Traffic proxy stopped'}
        description={totalCount > 0
          ? 'Clear or adjust the search, method, or status filters above.'
          : running
            ? `Send requests to http://${listenAddr}/ to inspect them.`
            : 'Start the opt-in loopback proxy to inspect local requests.'}
      />
    {:else}
      {#each filteredExchanges as ex (ex.id)}
        <button
          type="button"
          class={['list-row tx-row', { 'sel-row': Boolean(selectedId === ex.id) }]}
          onclick={() => onSelect(ex.id)}
        >
          <span class="mono method-tag tone-{methodBadgeTone(ex.method)}">{ex.method}</span>
          <span class="mono tx-path" title={ex.url}>{shortPath(ex.url)}</span>
          <span class="mono status-pill tone-{statusTone(ex.statusCode)}">{ex.statusCode || 'ERR'}</span>
          <span class="mono muted tx-ms">{ex.durationMs} ms</span>
        </button>
      {/each}
    {/if}
  </div>
</aside>

<style>
  .traffic-pane {
    height: 100%;
  }
  .traffic-filters {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .sm-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
    min-width: 0;
  }
  .sidebar-title,
  .sidebar-count {
    font-size: 0.7857rem;
  }
  .sidebar-title {
    font-weight: 600;
    color: var(--muted);
  }
  .tx-row {
    width: 100%;
    text-align: left;
    gap: 8px;
    padding: 7px 10px;
    cursor: pointer;
  }
  .method-tag {
    font-size: 0.7857rem;
    font-weight: 700;
    min-width: 44px;
    flex: none;
  }
  .status-pill {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .method-tag.tone-ok,
  .status-pill.tone-ok {
    color: var(--teal);
  }
  .method-tag.tone-warn,
  .status-pill.tone-warn {
    color: var(--accent);
  }
  .method-tag.tone-red,
  .status-pill.tone-red {
    color: var(--red);
  }
  .method-tag.tone-off {
    color: var(--text-2);
  }
  .tx-path {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .tx-ms {
    flex: none;
    white-space: nowrap;
    font-size: 0.7857rem;
  }
</style>
