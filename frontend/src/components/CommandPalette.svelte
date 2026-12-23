<script lang="ts">
  import { UiDialog, UiEmptyState } from './ui';
  import { coreApi } from '../lib/coreApi';
  import type { CommandEntry } from '../lib/moduleTypes';
  import type { GlobalSearchHit, Site } from '../lib/types';
  import { workspacesApi } from '../modules/workspaces/api';

  const KIND_ORDER = ['site', 'service', 'db_conn', 'db_query', 'http_request', 'ssh_host', 'workspace'];
  const KIND_META: Record<string, { badge: string; group: string }> = {
    site: { badge: 'site', group: 'Search · Sites' },
    service: { badge: 'service', group: 'Search · Services' },
    db_conn: { badge: 'db', group: 'Search · Databases' },
    db_query: { badge: 'query', group: 'Search · Queries' },
    http_request: { badge: 'http', group: 'Search · HTTP' },
    ssh_host: { badge: 'ssh', group: 'Search · SSH' },
    workspace: { badge: 'workspace', group: 'Search · Workspaces' },
  };
  type PaletteRow =
    | { key: string; group: string; kind: 'cmd'; cmd: CommandEntry }
    | { key: string; group: string; kind: 'hit'; hit: GlobalSearchHit; badge: string };

  interface Props {
    open: boolean;
    commands: CommandEntry[];
    onClose: () => void;
  }

  let { open, commands, onClose }: Props = $props();
  let query = $state('');
  let activeIdx = $state(0);
  let pickerMode = $state<'commands' | 'workspaces'>('commands');
  let wsSites = $state.raw<Site[]>([]);
  let wsActiveDir = $state('');
  let wsLoading = $state(false);
  let wsBusy = $state(false);
  let wsError = $state('');
  let searchHits = $state.raw<GlobalSearchHit[]>([]);
  let searchLoading = $state(false);
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let searchSeq = 0;
  let inputEl: HTMLInputElement | undefined = $state();
  let itemEls = $state<(HTMLButtonElement | undefined)[]>([]);

  async function enterWorkspacePicker() {
    pickerMode = 'workspaces';
    query = '';
    activeIdx = 0;
    wsError = '';
    wsLoading = true;
    try {
      const [active, sites] = await Promise.all([
        workspacesApi.activeWorkspace().catch(() => ''),
        workspacesApi.listLocalSites(),
      ]);
      wsActiveDir = active || '';
      wsSites = Array.isArray(sites) ? sites : [];
    } catch (err) {
      wsError = String(err);
      wsSites = [];
    } finally {
      wsLoading = false;
      queueMicrotask(() => inputEl?.focus());
    }
  }

  async function switchWorkspaceTo(site: Site) {
    if (wsBusy) return;
    wsBusy = true;
    wsError = '';
    try {
      const res = await workspacesApi.workspaceSwitch(site.path);
      wsActiveDir = res.path || site.path;
      onClose();
    } catch (err) {
      wsError = String(err);
    } finally {
      wsBusy = false;
    }
  }

  const allCommands = $derived.by<CommandEntry[]>(() => {
    if (pickerMode === 'workspaces') {
      return wsSites.map((site) => {
        const isCurrent = Boolean(wsActiveDir && wsActiveDir.toLowerCase() === site.path.toLowerCase());
        return {
          id: `ws-switch-${site.path}`,
          label: isCurrent ? `${site.domain || site.name} (active)` : site.domain || site.name,
          group: 'Switch workspace',
          shortcut: site.runtime || undefined,
          keywords: [site.name, site.domain, site.path, site.runtime],
          action: () => void switchWorkspaceTo(site),
        };
      });
    }
    const hasSwitch = commands.some((c) => c.id === 'switch-workspace');
    if (hasSwitch) return commands;
    return [
      {
        id: 'switch-workspace',
        label: 'Switch workspace…',
        group: 'Workspaces',
        keywords: ['workspace', 'switch', 'project', 'dev0.json', 'up'],
        action: () => void enterWorkspacePicker(),
      },
      ...commands,
    ];
  });

  const filtered = $derived(
    allCommands.filter((cmd) => {
      const q = query.trim().toLowerCase();
      if (!q) return true;
      const hay = [cmd.label, cmd.group, ...(cmd.keywords ?? [])].join(' ').toLowerCase();
      return q.split(/\s+/).every((part) => hay.includes(part));
    }),
  );

  const rows = $derived.by<PaletteRow[]>(() => {
    const out: PaletteRow[] = filtered.map((cmd) => ({ key: `cmd:${cmd.id}`, group: cmd.group, kind: 'cmd', cmd }));
    if (pickerMode !== 'commands' || query.trim().length < 2 || searchHits.length === 0) return out;
    const rank = (k: string) => (KIND_ORDER.indexOf(k) === -1 ? KIND_ORDER.length : KIND_ORDER.indexOf(k));
    const sorted = [...searchHits].sort((a, b) => rank(a.kind) - rank(b.kind) || b.score - a.score);
    for (const hit of sorted) {
      const meta = KIND_META[hit.kind] ?? { badge: hit.kind, group: 'Search · Results' };
      out.push({ key: `hit:${hit.kind}:${hit.id}`, group: meta.group, kind: 'hit', hit, badge: meta.badge });
    }
    return out;
  });

  $effect(() => {
    if (open) {
      pickerMode = 'commands';
      query = '';
      activeIdx = 0;
      wsError = '';
      searchHits = [];
      searchLoading = false;
    }
  });

  $effect(() => {
    const q = open && pickerMode === 'commands' ? query.trim() : '';
    clearTimeout(searchTimer);
    if (q.length < 2) {
      searchSeq++;
      searchHits = [];
      searchLoading = false;
      return;
    }
    const seq = ++searchSeq;
    searchLoading = true;
    searchTimer = setTimeout(() => {
      void coreApi
        .globalSearchV2(q, 30)
        .then((hits) => {
          if (seq === searchSeq) searchHits = Array.isArray(hits) ? hits : [];
        })
        .catch(() => {
          if (seq === searchSeq) searchHits = [];
        })
        .finally(() => {
          if (seq === searchSeq) searchLoading = false;
        });
    }, 150);
    return () => clearTimeout(searchTimer);
  });

  $effect(() => {
    if (activeIdx >= rows.length) activeIdx = Math.max(0, rows.length - 1);
  });

  function runRow(row: PaletteRow) {
    if (row.kind === 'cmd') {
      if (row.cmd.id === 'switch-workspace' || pickerMode === 'workspaces') {
        void row.cmd.action();
        return;
      }
      row.cmd.action();
      onClose();
      return;
    }
    const nav = commands.find((c) => c.id === `nav-${row.hit.moduleId}`);
    if (nav) void nav.action();
    else if (row.hit.moduleId === 'sites' && row.hit.targetId) {
      const siteCmd = commands.find((c) => c.id === `site-open-${row.hit.targetId}`);
      if (siteCmd) void siteCmd.action();
    }
    onClose();
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      if (pickerMode === 'workspaces') {
        pickerMode = 'commands';
        query = '';
        activeIdx = 0;
        wsError = '';
        return;
      }
      onClose();
    } else if (e.key === 'ArrowDown' && rows.length > 0) {
      e.preventDefault();
      activeIdx = (activeIdx + 1) % rows.length;
      itemEls[activeIdx]?.scrollIntoView({ block: 'nearest' });
    } else if (e.key === 'ArrowUp' && rows.length > 0) {
      e.preventDefault();
      activeIdx = (activeIdx - 1 + rows.length) % rows.length;
      itemEls[activeIdx]?.scrollIntoView({ block: 'nearest' });
    } else if (e.key === 'Enter' && rows.length > 0) {
      e.preventDefault();
      runRow(rows[activeIdx] ?? rows[0]);
    }
  }
</script>

<UiDialog
  {open}
  {onClose}
  ariaLabel="Command palette"
  level="palette"
  align="top"
  width="580px"
  padding="0"
  overflow="hidden"
  initialFocus="input"
>
  <input
    bind:this={inputEl}
    bind:value={query}
    type="text"
    aria-label={pickerMode === 'workspaces' ? 'Filter workspaces' : 'Filter commands'}
    aria-controls="cmd-listbox"
    aria-activedescendant={rows[activeIdx] ? `cmd-opt-${activeIdx}` : undefined}
    placeholder={pickerMode === 'workspaces'
      ? 'Select a workspace to switch… (Esc to go back)'
      : 'Jump to module, site, server, service, or command'}
    spellcheck="false"
    autocomplete="off"
    oninput={() => (activeIdx = 0)}
    onkeydown={handleKeydown}
  />
  {#if wsError}
    <div class="ws-err" role="alert">{wsError}</div>
  {/if}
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
            <button
              class="btn btn-sm"
              type="button"
              onclick={() => {
                query = '';
                inputEl?.focus();
              }}
            >
              Clear search
            </button>
          {:else if pickerMode === 'workspaces'}
            <button
              class="btn btn-sm"
              type="button"
              onclick={() => {
                pickerMode = 'commands';
                wsError = '';
                inputEl?.focus();
              }}
            >
              Back to commands
            </button>
          {/if}
        {/snippet}
      </UiEmptyState>
    {:else}
      {#each rows as row, idx (row.key)}
        {#if idx === 0 || rows[idx - 1].group !== row.group}
          <div class="group-head" class:group-sep={idx > 0}>{row.group}</div>
        {/if}
        <button
          bind:this={itemEls[idx]}
          id={`cmd-opt-${idx}`}
          class="item"
          class:sel={idx === activeIdx}
          role="option"
          aria-selected={idx === activeIdx}
          disabled={wsBusy}
          type="button"
          onmouseenter={() => (activeIdx = idx)}
          onclick={() => runRow(row)}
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
  <div class="foot muted">
    <span>Up/Down navigate</span>
    <span>Enter {pickerMode === 'workspaces' ? 'switch' : 'run'}</span>
    <span>Esc {pickerMode === 'workspaces' ? 'back' : 'close'}</span>
    {#if searchLoading && pickerMode === 'commands'}<span>Searching…</span>{/if}
    <span class="count">{rows.length}</span>
  </div>
</UiDialog>

<style>
  input {
    width: 100%;
    padding: 13px 16px;
    background: var(--bg-deep);
    border: none;
    border-bottom: 1px solid var(--border);
    font-size: 1rem;
    color: var(--text);
  }
  input:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
    border-bottom-color: var(--accent);
    box-shadow: inset 0 -1px 0 var(--accent);
  }
  .ws-err {
    padding: 7px 16px;
    font-size: 0.7857rem;
    color: var(--red);
    background: var(--red-bg);
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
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
  .foot {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 7px 14px;
    background: var(--bg-ctx);
    border-top: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .count {
    margin-left: auto;
  }
</style>
