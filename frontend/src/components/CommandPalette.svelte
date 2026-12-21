<script lang="ts">
  import { UiDialog } from './ui';
  import type { CommandEntry } from '../lib/moduleTypes';

  interface Props {
    open: boolean;
    commands: CommandEntry[];
    onClose: () => void;
  }

  let { open, commands, onClose }: Props = $props();
  let query = $state('');
  let activeIdx = $state(0);
  let inputEl: HTMLInputElement | undefined = $state();
  let itemEls = $state<(HTMLButtonElement | undefined)[]>([]);

  const filtered = $derived(
    commands.filter((cmd) => {
      const q = query.trim().toLowerCase();
      if (!q) return true;
      const hay = [cmd.label, cmd.group, ...(cmd.keywords ?? [])].join(' ').toLowerCase();
      return q.split(/\s+/).every((part) => hay.includes(part));
    }),
  );

  $effect(() => {
    if (open) {
      query = '';
      activeIdx = 0;
    }
  });

  $effect(() => {
    if (activeIdx >= filtered.length) {
      activeIdx = Math.max(0, filtered.length - 1);
    }
  });

  function run(cmd: CommandEntry) {
    cmd.action();
    onClose();
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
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
    aria-label="Filter commands"
    aria-controls="cmd-listbox"
    aria-activedescendant={filtered[activeIdx] ? `cmd-opt-${activeIdx}` : undefined}
    placeholder="Jump to module, site, server, service, or command"
    spellcheck="false"
    autocomplete="off"
    oninput={() => (activeIdx = 0)}
    onkeydown={handleKeydown}
  />
  <div class="results" id="cmd-listbox" role="listbox">
    {#if filtered.length === 0}
      <div class="empty-state">
        <p>No command matches "{query.trim()}".</p>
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
      </div>
    {:else}
      {#each filtered as cmd, idx (cmd.id)}
        {#if idx === 0 || filtered[idx - 1].group !== cmd.group}
          <div class="group-head">{cmd.group}</div>
        {/if}
        <button
          bind:this={itemEls[idx]}
          id={`cmd-opt-${idx}`}
          class="item"
          class:sel={idx === activeIdx}
          role="option"
          aria-selected={idx === activeIdx}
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
    <span>Enter run</span>
    <span>Esc close</span>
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
  .results {
    max-height: min(360px, 56vh);
    overflow-y: auto;
  }
  .group-head {
    padding: 6px 16px 4px;
    font-family: var(--font-ui);
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
  }
  .item {
    position: relative;
    width: 100%;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    padding: 9px 16px;
    font-size: 0.9286rem;
    border-bottom: 1px solid var(--border);
    color: var(--text-2);
    text-align: left;
  }
  .item:last-child {
    border-bottom: none;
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
