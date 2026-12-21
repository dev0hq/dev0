<script lang="ts">
  import { UiDialog, UiEmptyState } from './ui';
  import type { CommandEntry } from '../lib/moduleTypes';
  import type { Site } from '../lib/types';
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

  $effect(() => {
    if (open) {
      pickerMode = 'commands';
      query = '';
      activeIdx = 0;
      wsError = '';
    }
  });

  $effect(() => {
    if (activeIdx >= filtered.length) {
      activeIdx = Math.max(0, filtered.length - 1);
    }
  });

  function run(cmd: CommandEntry) {
    if (cmd.id === 'switch-workspace' || pickerMode === 'workspaces') {
      void cmd.action();
      return;
    }
    cmd.action();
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
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (filtered.length > 0) {
        activeIdx = (activeIdx + 1) % filtered.length;
        itemEls[activeIdx]?.scrollIntoView({ block: 'nearest' });
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (filtered.length > 0) {
        activeIdx = (activeIdx - 1 + filtered.length) % filtered.length;
        itemEls[activeIdx]?.scrollIntoView({ block: 'nearest' });
      }
    } else if (e.key === 'Enter' && filtered.length > 0) {
      e.preventDefault();
      run(filtered[activeIdx] ?? filtered[0]);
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
    aria-activedescendant={filtered[activeIdx] ? `cmd-opt-${activeIdx}` : undefined}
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
    {#if pickerMode === 'workspaces' && wsLoading}
      <UiEmptyState centered={false} title="Loading local workspaces…" />
    {:else if filtered.length === 0}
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
      {#each filtered as cmd, idx (cmd.id)}
        {#if idx === 0 || filtered[idx - 1].group !== cmd.group}
          <div class="group-head" class:group-sep={idx > 0}>{cmd.group}</div>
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
          onclick={() => run(cmd)}
        >
          <span class="label">{cmd.label}</span>
          <span class="meta">
            {#if cmd.shortcut}<span class="kbd">{cmd.shortcut}</span>{/if}
          </span>
        </button>
      {/each}
    {/if}
  </div>
  <div class="foot muted">
    <span>Up/Down navigate</span>
    <span>Enter {pickerMode === 'workspaces' ? 'switch' : 'run'}</span>
    <span>Esc {pickerMode === 'workspaces' ? 'back' : 'close'}</span>
    <span class="count">{filtered.length}</span>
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
  .label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meta {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .kbd {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    border: 1px solid var(--border-strong);
    color: var(--muted);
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
