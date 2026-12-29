<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';

  export interface WorkspaceRailEntry {
    path: string;
    label: string;
    subtitle: string;
    isSite: boolean;
  }

  interface Props {
    projectDir: string;
    activeWorkspaceDir: string;
    entries: WorkspaceRailEntry[];
    sitesLoading: boolean;
    sitesErr: string;
    onDirChange: (next: string) => void;
    onInspect: (dir?: string) => void;
    onPickFolder: () => void;
    onRetrySites: () => void;
  }

  let {
    projectDir,
    activeWorkspaceDir,
    entries,
    sitesLoading,
    sitesErr,
    onDirChange,
    onInspect,
    onPickFolder,
    onRetrySites,
  }: Props = $props();

  let filterText = $state('');

  const filteredEntries = $derived.by(() => {
    const q = filterText.trim().toLowerCase();
    if (!q) return entries;
    return entries.filter((e) => e.label.toLowerCase().includes(q) || e.path.toLowerCase().includes(q));
  });

  function samePath(a: string, b: string): boolean {
    return Boolean(a && b && a.trim().toLowerCase() === b.trim().toLowerCase());
  }
</script>

<aside class="ws-rail" aria-label="Workspaces list">
  <form
    class="ws-rail-head"
    onsubmit={(e) => {
      e.preventDefault();
      if (projectDir.trim()) onInspect(projectDir.trim());
    }}
  >
    <input
      class="ws-rail-input mono"
      type="text"
      aria-label="Filter workspaces or enter folder path"
      placeholder="Filter or paste path…"
      value={filterText || projectDir}
      oninput={(e) => {
        const val = (e.currentTarget as HTMLInputElement).value;
        if (val.includes('\\') || val.includes('/')) {
          filterText = '';
          onDirChange(val);
        } else {
          filterText = val;
        }
      }}
    />
    {#if coreApi.isDesktop()}
      <UiButton
        size="sm"
        variant="icon"
        icon="folder"
        ariaLabel="Browse workspace folder"
        title="Browse workspace folder"
        onclick={onPickFolder}
      />
    {/if}
  </form>

  {#if sitesErr}
    <div class="ws-rail-err" role="alert">
      <span class="truncate">{sitesErr}</span>
      <UiButton size="sm" variant="ghost" onclick={onRetrySites}>Retry</UiButton>
    </div>
  {/if}

  <div class="ws-rail-list" role="listbox" aria-label="Discovered and recent workspaces">
    {#if sitesLoading && entries.length === 0}
      <div class="ws-rail-empty muted">Loading sites…</div>
    {:else if filteredEntries.length === 0}
      <div class="ws-rail-empty muted">No matching workspaces.</div>
    {:else}
      {#each filteredEntries as entry (entry.path.toLowerCase())}
        {const selected = $derived(samePath(projectDir, entry.path))}
        {const active = $derived(samePath(activeWorkspaceDir, entry.path))}
        <button
          type="button"
          role="option"
          aria-selected={selected}
          class={['ws-rail-row', { selected: Boolean(selected) }]}
          title={entry.path}
          onclick={() => onInspect(entry.path)}
        >
          <div class="ws-rail-row-top">
            {#if active}
              <UiStatusDot tone="ok" label="Active workspace" />
            {/if}
            <span class="ws-rail-label truncate">{entry.label}</span>
            {#if active}
              <span class="badge ok">Active</span>
            {/if}
          </div>
          <span class="ws-rail-sub mono truncate">{entry.subtitle}</span>
        </button>
      {/each}
    {/if}
  </div>
</aside>

<style>
  .ws-rail {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
    background: var(--bg);
  }
  .ws-rail-head {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 8px;
    border-bottom: 1px solid var(--border);
    flex-shrink: 0;
  }
  .ws-rail-input {
    flex: 1 1 auto;
    min-width: 0;
    height: 28px;
    padding: 0 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.7857rem;
  }
  .ws-rail-input:focus-visible {
    outline: 2px solid transparent;
    border-color: var(--accent-border);
    box-shadow: var(--focus-ring);
  }
  .ws-rail-err {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
    color: var(--red);
  }
  .ws-rail-list {
    flex: 1 1 auto;
    min-height: 0;
    overflow: auto;
    padding: 6px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .ws-rail-row {
    width: 100%;
    text-align: left;
    border: none;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--text);
    padding: 6px 8px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    cursor: pointer;
    position: relative;
  }
  .ws-rail-row:hover {
    background: var(--surface);
  }
  .ws-rail-row.selected {
    background: var(--surface-2);
  }
  .ws-rail-row.selected::before {
    content: '';
    position: absolute;
    left: 0;
    top: 4px;
    bottom: 4px;
    width: 2px;
    background: var(--accent);
  }
  .ws-rail-row-top {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .ws-rail-label {
    font-size: 0.8571rem;
    font-weight: 600;
    flex: 1 1 auto;
    min-width: 0;
  }
  .ws-rail-sub {
    font-size: 0.75rem;
    color: var(--muted);
  }
  .ws-rail-empty {
    padding: 16px 8px;
    font-size: 0.8571rem;
    text-align: center;
  }
</style>
