<script lang="ts">
  import type { CommandEntry } from '../lib/modules';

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
      return (
        cmd.label.toLowerCase().includes(q) ||
        cmd.group.toLowerCase().includes(q)
      );
    })
  );

  $effect(() => {
    if (open) {
      query = '';
      activeIdx = 0;
      queueMicrotask(() => inputEl?.focus());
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
      run(filtered[activeIdx] ?? filtered[0]);
    }
  }
</script>

{#if open}
  <div
    class="backdrop"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) onClose();
    }}
  >
    <div class="palette" role="dialog" aria-modal="true" aria-label="Command palette">
      <input
        bind:this={inputEl}
        bind:value={query}
        type="text"
        aria-label="Filter commands"
        placeholder="Jump to module, theme, or directory"
        oninput={() => (activeIdx = 0)}
        onkeydown={handleKeydown}
      />
      <div class="results" role="listbox">
        {#if filtered.length === 0}
          <div class="empty-state">
            <p>No command matches "{query.trim()}".</p>
            <button class="btn btn-sm" type="button" onclick={() => { query = ''; inputEl?.focus(); }}>Clear search</button>
          </div>
        {:else}
          {#each filtered as cmd, idx (cmd.id)}
            <button
              bind:this={itemEls[idx]}
              class="item"
              class:sel={idx === activeIdx}
              role="option"
              aria-selected={idx === activeIdx}
              type="button"
              onmouseenter={() => (activeIdx = idx)}
              onclick={() => run(cmd)}
            >
              <span>{cmd.label}</span>
              <span class="group">{cmd.group}</span>
            </button>
          {/each}
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    background: var(--overlay);
    display: flex;
    align-items: flex-start;
    justify-content: center;
    padding-top: 112px;
    z-index: 50;
  }
  .palette {
    width: 560px;
    max-width: 92vw;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: 8px;
    overflow: hidden;
    box-shadow: var(--shadow-lg);
  }
  input {
    width: 100%;
    padding: 14px 16px;
    background: var(--bg-deep);
    border: none;
    border-bottom: 1px solid var(--border);
    font-size: 14px;
    color: var(--text);
  }
  input:focus {
    outline: none;
    border-bottom-color: var(--accent);
  }
  .results {
    max-height: 360px;
    overflow-y: auto;
  }
  .item {
    width: 100%;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    padding: 11px 16px;
    font-size: 14px;
    border-bottom: 1px solid var(--border);
    color: var(--text-2);
    text-align: left;
  }
  .item:last-child {
    border-bottom: none;
  }
  .item:hover,
  .item.sel {
    background: var(--accent-bg);
    color: var(--text);
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .group {
    font-family: var(--font-mono);
    font-size: 12px;
    color: var(--muted);
  }
</style>
