<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { Site } from '../../lib/types';

  interface Props {
    projectDir: string;
    sites: Site[];
    sitesLoading: boolean;
    sitesErr: string;
    recentDirs: string[];
    onDirChange: (next: string) => void;
    onInspect: (dir?: string) => void;
    onRetrySites: () => void;
  }

  let { projectDir, sites, sitesLoading, sitesErr, recentDirs, onDirChange, onInspect, onRetrySites }: Props = $props();

  const siteItems = $derived<UiSelectItem[]>(
    sites.map((s) => ({
      value: s.path,
      label: `${s.domain} — ${s.path}`,
    })),
  );

  const selectedSitePath = $derived(sites.some((s) => s.path === projectDir.trim()) ? projectDir.trim() : '');

  const extraRecentDirs = $derived.by(() => {
    const known = new Set(sites.map((s) => s.path.toLowerCase()));
    return recentDirs.filter((d) => !known.has(d.toLowerCase()));
  });

  function shortDirLabel(dir: string): string {
    return dir.split(/[\\/]/).filter(Boolean).pop() ?? dir;
  }
</script>

<form
  class="ws-picker"
  onsubmit={(e) => {
    e.preventDefault();
    onInspect();
  }}
>
  <div class="ws-picker-row">
    <input
      class="ws-path-in mono"
      type="text"
      aria-label="Workspace directory path"
      placeholder="C:\path\to\project (contains .dev0.json)"
      value={projectDir}
      oninput={(e) => onDirChange((e.currentTarget as HTMLInputElement).value)}
    />
    {#if sites.length > 0}
      <UiSelect
        items={siteItems}
        value={selectedSitePath}
        compact={true}
        mono={true}
        maxWidth="240px"
        placeholder="Pick local site…"
        ariaLabel="Quick-pick discovered local site"
        onValueChange={(next) => {
          if (next) onInspect(next);
        }}
      />
    {/if}
  </div>

  {#if sitesErr}
    <div class="ws-sites-err" role="alert">
      <span>Could not load local sites: {sitesErr}</span>
      <UiButton size="sm" variant="ghost" onclick={onRetrySites}>Retry</UiButton>
    </div>
  {/if}

  {#if sitesLoading && sites.length === 0}
    <span class="ws-picker-hint muted">Loading discovered local sites…</span>
  {:else if sites.length > 0 || extraRecentDirs.length > 0}
    <div class="ws-chip-list">
      {#each sites.slice(0, 8) as site (site.domain)}
        <button
          type="button"
          class="ws-chip mono"
          class:active={projectDir.trim().toLowerCase() === site.path.toLowerCase()}
          title={site.path}
          onclick={() => onInspect(site.path)}
        >
          {site.domain}
        </button>
      {/each}
      {#each extraRecentDirs as dir (dir)}
        <button
          type="button"
          class="ws-chip mono"
          class:active={projectDir.trim().toLowerCase() === dir.toLowerCase()}
          title={dir}
          onclick={() => onInspect(dir)}
        >
          {shortDirLabel(dir)}
        </button>
      {/each}
    </div>
  {/if}
</form>

<style>
  .ws-picker {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .ws-picker-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .ws-path-in {
    flex: 1 1 260px;
    min-width: 0;
    height: var(--input-h);
    padding: 0 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .ws-path-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
    border-color: var(--accent-border);
    box-shadow: var(--focus-ring);
  }
  .ws-sites-err {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 0.7857rem;
    color: var(--red);
  }
  .ws-picker-hint {
    font-size: 0.7857rem;
  }
  .ws-chip-list {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ws-chip {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-2);
    padding: 2px 8px;
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .ws-chip:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .ws-chip.active {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--text);
  }
</style>
