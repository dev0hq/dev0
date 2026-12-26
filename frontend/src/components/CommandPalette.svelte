<script lang="ts">
  import { UiDialog } from './ui';
  import CommandPaletteResults from './CommandPaletteResults.svelte';
  import {
    buildPaletteCommands,
    buildPaletteRows,
    filterPaletteCommands,
    type PaletteRow,
  } from './commandPaletteHelpers';
  import { coreApi } from '../lib/coreApi';
  import type { CommandEntry } from '../lib/moduleTypes';
  import type { GlobalSearchHit, Site } from '../lib/types';
  import { workspacesApi } from '../modules/workspaces/api';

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
  let resultsComp: { scrollActiveIntoView: (idx: number) => void } | undefined = $state();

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

  const allCommands = $derived(
    buildPaletteCommands({
      pickerMode,
      commands,
      wsSites,
      wsActiveDir,
      onEnterWorkspacePicker: () => void enterWorkspacePicker(),
      onSwitchWorkspace: (site) => void switchWorkspaceTo(site),
    }),
  );

  const filtered = $derived(filterPaletteCommands(allCommands, query));

  const rows = $derived(buildPaletteRows(filtered, pickerMode, query, searchHits));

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
    if (row.hit.targetId) {
      if (row.hit.moduleId === 'sites') {
        const siteCmd = commands.find((c) => c.id === `site-open-${row.hit.targetId}`);
        if (siteCmd) void siteCmd.action();
      }
      window.dispatchEvent(new CustomEvent('dev0:search-navigate', { detail: row.hit }));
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
      resultsComp?.scrollActiveIntoView(activeIdx);
    } else if (e.key === 'ArrowUp' && rows.length > 0) {
      e.preventDefault();
      activeIdx = (activeIdx - 1 + rows.length) % rows.length;
      resultsComp?.scrollActiveIntoView(activeIdx);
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
  <CommandPaletteResults
    bind:this={resultsComp}
    {rows}
    {activeIdx}
    {pickerMode}
    {query}
    {wsLoading}
    {wsBusy}
    {searchLoading}
    onHoverIdx={(idx) => (activeIdx = idx)}
    onRunRow={runRow}
    onClearQuery={() => {
      query = '';
      inputEl?.focus();
    }}
    onBackToCommands={() => {
      pickerMode = 'commands';
      wsError = '';
      inputEl?.focus();
    }}
  />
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
