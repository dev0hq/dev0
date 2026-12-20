<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiContextMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { SSHHost } from '../../lib/types';

  interface Props {
    groupedHosts: Array<[string, SSHHost[]]>;
    totalHostsCount?: number;
    loading?: boolean;
    selectedId: string;
    search: string;
    disableContextMenu?: boolean;
    contextMenuItems?: (host: SSHHost) => UiMenuItem[];
    onSearchChange: (val: string) => void;
    onSelect: (id: string) => void;
    onConnect: (host: SSHHost) => void;
    onPopOutHost?: (host: SSHHost) => void;
    onEdit: (host: SSHHost) => void;
    onNew: () => void;
    onContextMenu: (e: MouseEvent, host: SSHHost) => void;
    connStateFor: (hostId: string) => 'connected' | 'connecting' | 'error' | 'idle';
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
  }

  let {
    groupedHosts,
    totalHostsCount = 0,
    loading = false,
    selectedId,
    search,
    disableContextMenu = false,
    contextMenuItems,
    onSearchChange,
    onSelect,
    onConnect,
    onPopOutHost,
    onEdit,
    onNew,
    onContextMenu,
    connStateFor,
    envBadgeClass,
    envShort,
  }: Props = $props();

  function connTone(state: 'connected' | 'connecting' | 'error' | 'idle'): 'ok' | 'warn' | 'err' | 'idle' {
    if (state === 'connected') return 'ok';
    if (state === 'connecting') return 'warn';
    if (state === 'error') return 'err';
    return 'idle';
  }
</script>

<aside class="wb-sidebar wt-sessions" aria-label="Saved SSH sessions">
  <div class="wb-sidebar-head">
    <div class="wt-search-wrap w-full">
      <input
        class="ui-input wt-search w-full"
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
  <div class="wb-sidebar-list">
    {#if loading}
      <div class="skel-list" aria-label="Loading SSH hosts">
        <div class="skel skel-grp"></div>
        <div class="skel skel-row"></div>
        <div class="skel skel-row"></div>
        <div class="skel skel-row"></div>
      </div>
    {:else if groupedHosts.length === 0}
      <div class="wt-empty-side">
        {#if totalHostsCount > 0 && search.trim()}
          <p>No matching hosts.</p>
          <UiButton size="sm" onclick={() => onSearchChange('')}>Clear filter</UiButton>
        {:else}
          <p>No saved hosts yet.</p>
          <UiButton variant="primary" size="sm" onclick={onNew}>Add host</UiButton>
        {/if}
      </div>
    {:else}
      {#each groupedHosts as [groupName, items] (groupName)}
        <div class="wb-group-label">{groupName}</div>
        {#each items as h (h.id)}
          {@const hConn = connStateFor(h.id)}
          <UiContextMenu items={contextMenuItems ? contextMenuItems(h) : []} disabled={disableContextMenu}>
            <div class="list-row wt-host" class:sel-row={h.id === selectedId}>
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
                <UiStatusDot tone={connTone(hConn)} title={hConn} />
                <span class="wt-host-meta">
                  <span class="wt-host-name">
                    <span class="truncate">{h.label}</span>
                    <span class="env-pill {envBadgeClass(h.env)}">{envShort(h.env)}</span>
                  </span>
                  <span class="wt-host-sub mono truncate">{h.username}@{h.host}</span>
                </span>
              </button>
              <div class="row-hover-actions wt-host-acts">
                {#if onPopOutHost}
                  <button
                    class="btn-icon sm"
                    type="button"
                    title="Open in new window"
                    aria-label="Open {h.label} in new window"
                    onclick={() => onPopOutHost(h)}
                  >
                    <Icon name="external" size={12} />
                  </button>
                {/if}
                <button
                  class="btn-icon sm"
                  type="button"
                  title="Edit host"
                  aria-label="Edit {h.label}"
                  onclick={() => onEdit(h)}
                >
                  <Icon name="edit" size={12} />
                </button>
                <button
                  class="btn-icon sm"
                  type="button"
                  title="Connect"
                  aria-label="Connect {h.label}"
                  onclick={() => onConnect(h)}
                >
                  <Icon name="play" size={12} />
                </button>
              </div>
            </div>
          </UiContextMenu>
        {/each}
      {/each}
    {/if}
  </div>
</aside>

<style>
  .wt-sessions {
    width: var(--sidebar-w);
    flex: none;
  }
  @media (max-width: 980px) {
    .wt-sessions {
      width: 192px;
    }
  }
  .wt-search-wrap {
    position: relative;
    display: flex;
    align-items: center;
  }
  .wt-search {
    height: var(--input-h-sm);
    padding: 0 26px 0 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .wt-search-clear {
    position: absolute;
    right: 4px;
    width: 20px;
    height: 20px;
    display: grid;
    place-items: center;
    border-radius: var(--radius-xs);
    color: var(--muted);
  }
  .wt-search-clear:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .skel-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 10px 12px;
  }
  .skel-grp {
    height: 12px;
    width: 45%;
    margin-bottom: 2px;
  }
  .skel-row {
    height: 36px;
    width: 100%;
  }
  .wt-empty-side {
    padding: 18px 12px;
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
  .wt-host {
    padding: 0 4px 0 0;
    gap: 2px;
    border-bottom: none;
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
  .wt-host-sub {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .wt-host-acts {
    gap: 1px;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    padding: 0 4px;
    border-radius: var(--radius-xs);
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
</style>
