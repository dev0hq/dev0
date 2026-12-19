<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { SSHHost } from '../../lib/types';

  interface Props {
    groupedHosts: Array<[string, SSHHost[]]>;
    totalHostsCount?: number;
    loading?: boolean;
    selectedId: string;
    search: string;
    onSearchChange: (val: string) => void;
    onSelect: (id: string) => void;
    onConnect: (host: SSHHost) => void;
    onPopOutHost?: (host: SSHHost) => void;
    onEdit: (host: SSHHost) => void;
    onNew: () => void;
    onContextMenu: (e: MouseEvent, host: SSHHost) => void;
    connStateFor: (hostId: string) => 'connected' | 'connecting' | 'error' | 'idle';
    connDotColor: (state?: string) => string;
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
  }

  let {
    groupedHosts,
    totalHostsCount = 0,
    loading = false,
    selectedId,
    search,
    onSearchChange,
    onSelect,
    onConnect,
    onPopOutHost,
    onEdit,
    onNew,
    onContextMenu,
    connStateFor,
    connDotColor,
    envBadgeClass,
    envShort,
  }: Props = $props();
</script>

<aside class="wt-sessions" aria-label="Saved SSH sessions">
  <div class="wt-sess-head">
    <div class="wt-search-wrap">
      <input
        class="wt-search"
        type="text"
        aria-label="Filter saved SSH sessions"
        placeholder="Filter sessions…"
        value={search}
        oninput={(e) => onSearchChange((e.currentTarget as HTMLInputElement).value)}
      />
      {#if search}
        <button
          class="wt-search-clear"
          type="button"
          aria-label="Clear session filter"
          onclick={() => onSearchChange('')}
        >
          <Icon name="close" size={12} />
        </button>
      {/if}
    </div>
  </div>
  <div class="wt-sess-list">
    {#if loading}
      <div class="skel-list" aria-label="Loading SSH hosts">
        <div class="skel" style="height: 12px; width: 45%; margin: 6px 6px 4px;"></div>
        <div class="skel" style="height: 36px;"></div>
        <div class="skel" style="height: 36px;"></div>
        <div class="skel" style="height: 36px;"></div>
      </div>
    {:else if groupedHosts.length === 0}
      <div class="wt-empty-side">
        {#if totalHostsCount > 0 && search.trim()}
          <p>No matching hosts.</p>
          <button class="btn btn-sm" type="button" onclick={() => onSearchChange('')}>Clear filter</button>
        {:else}
          <p>No saved hosts yet.</p>
          <button class="btn btn-sm btn-primary" type="button" onclick={onNew}>Add host</button>
        {/if}
      </div>
    {:else}
      {#each groupedHosts as [groupName, items] (groupName)}
        <div class="wt-grp-label">{groupName}</div>
        {#each items as h (h.id)}
          {@const hConn = connStateFor(h.id)}
          <div class="wt-host" class:sel={h.id === selectedId}>
            <button
              class="wt-host-main"
              type="button"
              title="Click to select · Double-click or Enter to connect · Right-click for options"
              onclick={() => onSelect(h.id)}
              ondblclick={() => onConnect(h)}
              oncontextmenu={(e) => onContextMenu(e, h)}
              onkeydown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  onConnect(h);
                }
              }}
            >
              <span class="dot" title={hConn} style="background:{connDotColor(hConn)};"></span>
              <span class="wt-host-meta">
                <span class="wt-host-name">
                  <span class="wt-host-label">{h.label}</span>
                  <span class="env-pill {envBadgeClass(h.env)}">{envShort(h.env)}</span>
                </span>
                <span class="wt-host-sub mono">{h.username}@{h.host}</span>
              </span>
            </button>
            <div class="wt-host-acts">
              {#if onPopOutHost}
                <button
                  class="ico-btn"
                  type="button"
                  title="Open in new window"
                  aria-label="Open {h.label} in new window"
                  onclick={() => onPopOutHost(h)}
                >
                  <Icon name="external" size={12} />
                </button>
              {/if}
              <button
                class="ico-btn"
                type="button"
                title="Edit host"
                aria-label="Edit {h.label}"
                onclick={() => onEdit(h)}
              >
                <Icon name="edit" size={12} />
              </button>
              <button
                class="ico-btn"
                type="button"
                title="Connect"
                aria-label="Connect {h.label}"
                onclick={() => onConnect(h)}
              >
                <Icon name="play" size={12} />
              </button>
            </div>
          </div>
        {/each}
      {/each}
    {/if}
  </div>
</aside>

<style>
  .wt-sessions {
    width: 230px;
    flex: none;
    display: flex;
    flex-direction: column;
    border-right: 1px solid var(--border);
    background: var(--bg-ctx);
    min-height: 0;
  }
  @media (max-width: 980px) {
    .wt-sessions {
      width: 185px;
    }
  }
  .wt-sess-head {
    padding: var(--control-gap);
    border-bottom: 1px solid var(--border);
  }
  .wt-search-wrap {
    position: relative;
    display: flex;
    align-items: center;
  }
  .wt-search {
    width: 100%;
    height: 28px;
    padding: 0 26px 0 8px;
    border-radius: 5px;
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .wt-search-clear {
    position: absolute;
    right: 4px;
    width: 20px;
    height: 20px;
    display: grid;
    place-items: center;
    border-radius: 3px;
    color: var(--muted);
  }
  .wt-search-clear:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .wt-sess-list {
    flex: 1;
    overflow-y: auto;
    padding: 6px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .skel-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 4px 2px;
  }
  .wt-empty-side {
    padding: 14px 8px;
    text-align: center;
    color: var(--muted);
    font-size: 0.8571rem;
    display: flex;
    flex-direction: column;
    gap: 8px;
    align-items: center;
  }
  .wt-empty-side p {
    margin: 0;
  }
  .wt-grp-label {
    font-size: 0.7857rem;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.08em;
    color: var(--muted);
    padding: 8px 6px 3px;
  }
  .wt-host {
    display: flex;
    align-items: center;
    gap: 4px;
    border-radius: 5px;
    border: 1px solid transparent;
    padding-right: 4px;
  }
  .wt-host:hover {
    background: var(--surface);
  }
  .wt-host.sel {
    background: var(--accent-bg);
    border-color: var(--accent-border);
  }
  .wt-host-main {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: var(--list-row-pad);
    padding-right: 4px;
    text-align: left;
  }
  .wt-host-meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
  .wt-host-name {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }
  .wt-host-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .wt-host-sub {
    font-size: 0.7857rem;
    color: var(--muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .wt-host-acts {
    display: flex;
    gap: 2px;
    opacity: 0.25;
    transition: opacity 120ms ease;
    flex: none;
  }
  .wt-host:hover .wt-host-acts,
  .wt-host.sel .wt-host-acts,
  .wt-host:focus-within .wt-host-acts {
    opacity: 1;
  }
  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    flex: none;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    padding: 0 5px;
    border-radius: 3px;
    text-transform: uppercase;
    flex: none;
  }
  .env-pill.red {
    background: var(--red-bg);
    color: var(--red);
  }
  .env-pill.warn {
    background: var(--accent-bg);
    color: var(--accent);
  }
  .env-pill.ok {
    background: var(--teal-bg);
    color: var(--teal);
  }
  .ico-btn {
    width: 22px;
    height: 22px;
    display: grid;
    place-items: center;
    border-radius: 4px;
    color: var(--text-2);
  }
  .ico-btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }
</style>
