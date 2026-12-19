<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { SSHHost } from '../../lib/types';

  interface Props {
    groupedHosts: Array<[string, SSHHost[]]>;
    selectedId: string;
    search: string;
    onSearchChange: (val: string) => void;
    onSelect: (id: string) => void;
    onConnect: (host: SSHHost) => void;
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
    selectedId,
    search,
    onSearchChange,
    onSelect,
    onConnect,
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
    <input
      class="wt-search"
      placeholder="Filter sessions…"
      value={search}
      oninput={(e) => onSearchChange((e.currentTarget as HTMLInputElement).value)}
    />
  </div>
  <div class="wt-sess-list">
    {#if groupedHosts.length === 0}
      <div class="wt-empty-side">
        <p>No saved hosts.</p>
        <button class="btn btn-sm btn-primary" type="button" onclick={onNew}>Add host</button>
      </div>
    {:else}
      {#each groupedHosts as [groupName, items] (groupName)}
        <div class="wt-grp-label">{groupName}</div>
        {#each items as h (h.id)}
          {@const hConn = connStateFor(h.id)}
          <div
            class="wt-host"
            class:sel={h.id === selectedId}
            role="button"
            tabindex="0"
            title="Double-click to connect · Right-click for options"
            onclick={() => onSelect(h.id)}
            ondblclick={() => onConnect(h)}
            oncontextmenu={(e) => onContextMenu(e, h)}
            onkeydown={(e) => { if (e.key === 'Enter') onConnect(h); }}
          >
            <span class="dot" title={hConn} style="background:{connDotColor(hConn)};"></span>
            <div class="wt-host-meta">
              <div class="wt-host-name">{h.label} <span class="env-pill {envBadgeClass(h.env)}">{envShort(h.env)}</span></div>
              <div class="wt-host-sub mono">{h.username}@{h.host}</div>
            </div>
            <div class="wt-host-acts">
              <button class="ico-btn" type="button" title="Edit host" aria-label="Edit {h.label}" onclick={(e) => { e.stopPropagation(); onEdit(h); }}><Icon name="edit" size={12} /></button>
              <button class="ico-btn" type="button" title="Connect" aria-label="Connect {h.label}" onclick={(e) => { e.stopPropagation(); onConnect(h); }}><Icon name="play" size={12} /></button>
            </div>
          </div>
        {/each}
      {/each}
    {/if}
  </div>
</aside>

<style>
  .wt-sessions { width: 230px; flex: none; display: flex; flex-direction: column; border-right: 1px solid var(--border); background: var(--bg-ctx); min-height: 0; }
  @media (max-width: 980px) { .wt-sessions { width: 180px; } }
  .wt-sess-head { padding: 8px; border-bottom: 1px solid var(--border); }
  .wt-search { width: 100%; height: 28px; padding: 0 8px; border-radius: 5px; border: 1px solid var(--border); background: var(--surface); color: var(--text); font-size: 12px; }
  .wt-sess-list { flex: 1; overflow-y: auto; padding: 6px; display: flex; flex-direction: column; gap: 2px; }
  .wt-empty-side { padding: 14px 8px; text-align: center; color: var(--muted); font-size: 12px; display: flex; flex-direction: column; gap: 8px; align-items: center; }
  .wt-empty-side p { margin: 0; }
  .wt-grp-label { font-size: 10px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.08em; color: var(--muted); padding: 8px 6px 3px; }
  .wt-host { display: flex; align-items: center; gap: 8px; padding: 6px 7px; border-radius: 5px; cursor: pointer; }
  .wt-host:hover { background: var(--surface); }
  .wt-host.sel { background: var(--accent-bg); border: 1px solid var(--accent-border); padding: 5px 6px; }
  .wt-host-meta { flex: 1; min-width: 0; }
  .wt-host-name { font-size: 12px; font-weight: 600; color: var(--text); display: flex; align-items: center; gap: 5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .wt-host-sub { font-size: 11px; color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .wt-host-acts { display: flex; gap: 2px; opacity: 0.25; transition: opacity 120ms ease; }
  .wt-host:hover .wt-host-acts, .wt-host.sel .wt-host-acts { opacity: 1; }
  .dot { width: 7px; height: 7px; border-radius: 50%; flex: none; }
  .env-pill { font-family: var(--font-mono); font-size: 10px; padding: 0 5px; border-radius: 3px; text-transform: uppercase; }
  .env-pill.red { background: var(--red-bg); color: var(--red); }
  .env-pill.warn { background: var(--accent-bg); color: var(--accent); }
  .env-pill.ok { background: var(--teal-bg); color: var(--teal); }
  .ico-btn { width: 22px; height: 22px; display: grid; place-items: center; border-radius: 4px; color: var(--text-2); }
  .ico-btn:hover { background: var(--surface-2); color: var(--text); }
</style>
