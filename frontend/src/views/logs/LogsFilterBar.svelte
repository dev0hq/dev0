<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiSelect, type UiSelectItem } from '../../components/ui';
  import type { LogFilterPreset } from '../../lib/types';
  import { CAP_ITEMS, LEVEL_ITEMS } from './logsHelpers';

  interface Props {
    mode: 'buffer' | 'file';
    source: string;
    sourceItems: UiSelectItem[];
    selectedFile: string;
    fileItems: UiSelectItem[];
    selectedParser: string;
    parserItems: UiSelectItem[];
    lineCap: number;
    autoTail: boolean;
    level: string;
    minLevelMode: boolean;
    search: string;
    useRegex: boolean;
    groupedMode: boolean;
    presets: LogFilterPreset[];
    selectedPresetId: string;
    savingPreset: boolean;
    searchEl?: HTMLInputElement;
    onSourceChange: (next: string) => void;
    onFileChange: (next: string) => void;
    onParserChange: (next: string) => void;
    onLineCapChange: (next: number) => void;
    onLevelChange: (next: string) => void;
    onSearchInput: () => void;
    onClearSearch: () => void;
    onToggleGrouped: () => void;
    onApplyPreset: (id: string) => void;
    onDeletePreset: () => void;
    onSavePreset: () => void;
  }

  let {
    mode,
    source,
    sourceItems,
    selectedFile,
    fileItems,
    selectedParser,
    parserItems,
    lineCap,
    autoTail = $bindable(),
    level,
    minLevelMode = $bindable(),
    search = $bindable(),
    useRegex = $bindable(),
    groupedMode,
    presets,
    selectedPresetId,
    savingPreset,
    searchEl = $bindable(),
    onSourceChange,
    onFileChange,
    onParserChange,
    onLineCapChange,
    onLevelChange,
    onSearchInput,
    onClearSearch,
    onToggleGrouped,
    onApplyPreset,
    onDeletePreset,
    onSavePreset,
  }: Props = $props();
</script>

<div class="log-filter-bar">
  {#if mode === 'buffer'}
    <UiSelect
      items={sourceItems}
      value={source}
      compact={true}
      mono={true}
      maxWidth="168px"
      ariaLabel="Filter by source"
      onValueChange={onSourceChange}
    />
  {:else}
    <UiSelect
      items={fileItems}
      value={selectedFile}
      disabled={fileItems.length === 0}
      compact={true}
      mono={true}
      maxWidth="240px"
      placeholder="No log files yet"
      ariaLabel="Select log file"
      onValueChange={onFileChange}
    />
    <UiSelect
      items={parserItems}
      value={selectedParser}
      compact={true}
      mono={true}
      ariaLabel="Select log parser"
      onValueChange={onParserChange}
    />
    <UiSelect
      items={CAP_ITEMS}
      value={String(lineCap)}
      compact={true}
      mono={true}
      ariaLabel="Log line limit"
      onValueChange={(next) => onLineCapChange(Number(next))}
    />
    <label class="inline-check" title="Refresh log file every 3 seconds">
      <input type="checkbox" bind:checked={autoTail} disabled={!selectedFile} />
      <span>Tail</span>
    </label>
  {/if}

  <UiSelect
    items={LEVEL_ITEMS}
    value={level}
    compact={true}
    mono={true}
    ariaLabel="Filter by level"
    onValueChange={onLevelChange}
  />
  <label class="inline-check" title="Include higher-severity levels (e.g. warn shows warn + error)">
    <input type="checkbox" bind:checked={minLevelMode} disabled={level === 'all'} />
    <span>&ge; lvl</span>
  </label>

  <div class="search-wrap">
    <span class="search-ico" aria-hidden="true"><Icon name="search" size={13} /></span>
    <input
      bind:this={searchEl}
      class="ui-input log-search"
      type="text"
      aria-label="Search logs"
      placeholder={useRegex ? 'Regex filter (e.g. port|FATAL)' : 'Search logs… (Ctrl+F)'}
      bind:value={search}
      oninput={onSearchInput}
    />
    {#if search}
      <button class="btn-icon sm search-clear" type="button" aria-label="Clear search" onclick={onClearSearch}>
        <Icon name="close" size={12} />
      </button>
    {/if}
  </div>

  <label class="inline-check" title="Toggle regular expression matching">
    <input type="checkbox" bind:checked={useRegex} />
    <span>Regex</span>
  </label>

  {#if mode === 'buffer'}
    <button
      class="btn btn-sm"
      class:grouped-active={groupedMode}
      type="button"
      aria-pressed={groupedMode}
      onclick={onToggleGrouped}
    >
      Grouped
    </button>
  {/if}

  {#if presets.length > 0}
    <UiSelect
      items={presets.map((p) => ({ value: p.id, label: p.name }))}
      value={selectedPresetId}
      compact={true}
      maxWidth="160px"
      placeholder="Presets"
      ariaLabel="Apply saved log filter preset"
      onValueChange={onApplyPreset}
    />
    {#if selectedPresetId}
      <button
        class="btn-icon sm"
        type="button"
        title="Delete selected preset"
        aria-label="Delete selected preset"
        onclick={onDeletePreset}
      >
        <Icon name="trash" size={12} />
      </button>
    {/if}
  {/if}
  <button
    class="btn-icon sm"
    type="button"
    disabled={savingPreset}
    title="Save current filters as preset"
    aria-label="Save current filters as preset"
    onclick={onSavePreset}
  >
    <Icon name="plus" size={12} />
  </button>
</div>

<style>
  .log-filter-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .inline-check {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
    white-space: nowrap;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    flex: 1;
    min-width: 180px;
  }
  .search-ico {
    position: absolute;
    left: 8px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .log-search {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 28px 0 26px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .search-clear {
    position: absolute;
    right: 3px;
  }
  .grouped-active {
    background: var(--surface-2);
    border-color: var(--accent);
    color: var(--accent);
  }
</style>
