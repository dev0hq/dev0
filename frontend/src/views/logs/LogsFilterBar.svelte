<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiPopover, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import type { LogFilterPreset } from '../../lib/types';
  import LogsFilePickerPopover from './LogsFilePickerPopover.svelte';
  import { CAP_ITEMS, LEVEL_ITEMS } from './logsHelpers';

  interface Props {
    mode: 'buffer' | 'file';
    source: string;
    sourceItems: UiSelectItem[];
    files: string[];
    selectedFiles: string[];
    selectedParser: string;
    parserItems: UiSelectItem[];
    lineCap: number;
    isStreaming: boolean;
    severityValue: string;
    search: string;
    useRegex: boolean;
    fieldFilters?: string[];
    presets: LogFilterPreset[];
    selectedPresetId: string;
    savingPreset: boolean;
    searchEl?: HTMLInputElement;
    onSourceChange: (next: string) => void;
    onSelectSingleFile: (path: string) => void;
    onToggleMergedFile: (path: string) => void;
    onParserChange: (next: string) => void;
    onLineCapChange: (next: number) => void;
    onToggleStream: () => void;
    onSeverityChange: (next: string) => void;
    onSearchInput: () => void;
    onClearSearch: () => void;
    onRemoveFieldFilter?: (token: string) => void;
    onApplyPreset: (id: string) => void;
    onDeletePreset: (id: string) => void;
    onSavePreset: () => void;
  }

  let {
    mode,
    source,
    sourceItems,
    files,
    selectedFiles,
    selectedParser,
    parserItems,
    lineCap,
    isStreaming,
    severityValue,
    search = $bindable(),
    useRegex = $bindable(),
    fieldFilters = [],
    presets,
    selectedPresetId,
    savingPreset,
    searchEl = $bindable(),
    onSourceChange,
    onSelectSingleFile,
    onToggleMergedFile,
    onParserChange,
    onLineCapChange,
    onToggleStream,
    onSeverityChange,
    onSearchInput,
    onClearSearch,
    onRemoveFieldFilter,
    onApplyPreset,
    onDeletePreset,
    onSavePreset,
  }: Props = $props();

  let presetsOpen = $state(false);
  let fileOptsOpen = $state(false);
  const isMerged = $derived(selectedFiles.length > 1);
</script>

<div class="log-filter-bar">
  <!-- 1. Source / File (multi-file merge up to 8) -->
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
    <LogsFilePickerPopover {files} {selectedFiles} {onSelectSingleFile} {onToggleMergedFile} />
  {/if}

  <!-- 2. Severity (integrates Warn+ / Info+ / Error) -->
  <UiSelect
    items={LEVEL_ITEMS}
    value={severityValue}
    compact={true}
    mono={true}
    ariaLabel="Filter by severity"
    onValueChange={onSeverityChange}
  />

  <!-- 3. Search with inline .* regex toggle inside input -->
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
    <div class="search-inline-acts">
      {#if search}
        <button class="btn-icon sm" type="button" aria-label="Clear search" onclick={onClearSearch}>
          <Icon name="close" size={12} />
        </button>
      {/if}
      <button
        class="regex-btn mono"
        class:is-active={useRegex}
        type="button"
        aria-pressed={useRegex}
        title="Toggle regular expression matching"
        aria-label="Toggle regular expression matching"
        onclick={() => (useRegex = !useRegex)}
      >
        .*
      </button>
    </div>
  </div>

  <!-- 4. Presets ▾ (buffer mode) or File options ▾ (file mode) -->
  {#if mode === 'buffer'}
    <UiPopover
      open={presetsOpen}
      onOpenChange={(v) => (presetsOpen = v)}
      align="end"
      ariaLabel="Log filter presets"
      contentClass="log-pop-menu"
    >
      {#snippet trigger({ props })}
        <button {...props} class="btn btn-sm filter-trigger" type="button">
          <span>Presets</span>
          <Icon name="chevron-down" size={12} />
        </button>
      {/snippet}
      <div class="pop-head"><span class="pop-title">Saved presets</span></div>
      {#if presets.length === 0}
        <div class="pop-empty muted">No saved presets yet.</div>
      {:else}
        <div class="preset-list">
          {#each presets as p (p.id)}
            <div class="preset-row" class:selected={selectedPresetId === p.id}>
              <button
                class="preset-apply"
                type="button"
                onclick={() => {
                  onApplyPreset(p.id);
                  presetsOpen = false;
                }}
              >
                {p.name}
              </button>
              <button
                class="btn-icon sm preset-del"
                type="button"
                title="Delete preset {p.name}"
                aria-label="Delete preset {p.name}"
                onclick={() => onDeletePreset(p.id)}
              >
                <Icon name="trash" size={12} />
              </button>
            </div>
          {/each}
        </div>
      {/if}
      <div class="pop-divider"></div>
      <button
        class="pop-action"
        type="button"
        disabled={savingPreset}
        onclick={() => {
          onSavePreset();
          presetsOpen = false;
        }}
      >
        <Icon name="plus" size={12} />
        <span>Save current filters</span>
      </button>
    </UiPopover>
  {:else}
    <UiPopover
      open={fileOptsOpen}
      onOpenChange={(v) => (fileOptsOpen = v)}
      align="end"
      ariaLabel="File tail options"
      contentClass="log-pop-menu"
    >
      {#snippet trigger({ props })}
        <button {...props} class="btn btn-sm filter-trigger" class:is-active={isStreaming} type="button">
          {#if isStreaming}<UiStatusDot tone="ok" />{/if}
          <span>File options</span>
          <Icon name="chevron-down" size={12} />
        </button>
      {/snippet}
      <div class="opt-group">
        <span class="opt-label">Parser</span>
        <UiSelect
          items={parserItems}
          value={isMerged ? 'auto' : selectedParser}
          disabled={isMerged}
          compact={true}
          mono={true}
          ariaLabel="Select log parser"
          onValueChange={onParserChange}
        />
        {#if isMerged}
          <span class="opt-hint muted">Merged view uses auto-detection per file.</span>
        {/if}
      </div>
      <div class="opt-group">
        <span class="opt-label">Line cap</span>
        <UiSelect
          items={CAP_ITEMS}
          value={String(lineCap)}
          compact={true}
          mono={true}
          ariaLabel="Log line limit"
          onValueChange={(next) => onLineCapChange(Number(next))}
        />
      </div>
      <div class="pop-divider"></div>
      <button
        class="pop-action"
        type="button"
        disabled={selectedFiles.length === 0 || isMerged}
        onclick={() => {
          onToggleStream();
          fileOptsOpen = false;
        }}
      >
        <Icon name={isStreaming ? 'stop' : 'play'} size={12} />
        <span>{isStreaming ? 'Stop live stream' : 'Stream live into Events'}</span>
      </button>
    </UiPopover>
  {/if}

  {#if fieldFilters.length > 0}
    <div class="active-fields" role="group" aria-label="Active field filters">
      {#each fieldFilters as token (token)}
        <button
          class="active-field-pill mono"
          type="button"
          title="Remove filter {token}"
          onclick={() => onRemoveFieldFilter?.(token)}
        >
          <span>{token}</span>
          <Icon name="close" size={10} />
        </button>
      {/each}
    </div>
  {/if}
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
  .filter-trigger {
    gap: 6px;
  }
  .filter-trigger.is-active {
    background: var(--surface-2);
    border-color: var(--border-strong);
    color: var(--text);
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
    padding: 0 56px 0 26px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .search-inline-acts {
    position: absolute;
    right: 4px;
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }
  .regex-btn {
    height: 20px;
    padding: 0 5px;
    border-radius: var(--radius-xs);
    border: 1px solid transparent;
    font-size: 0.7857rem;
    color: var(--muted);
    background: transparent;
    cursor: pointer;
  }
  .regex-btn:hover {
    color: var(--text);
    background: var(--surface-2);
  }
  .regex-btn.is-active {
    color: var(--text);
    background: var(--surface-2);
    border-color: var(--border-strong);
  }
  .active-fields {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    width: 100%;
  }
  .active-field-pill {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 1px 6px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--surface-2);
    color: var(--text);
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .active-field-pill:hover {
    background: var(--surface-hover);
  }
  :global(.log-pop-menu) {
    width: 240px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .pop-head {
    font-size: 0.7857rem;
    color: var(--text-2);
    padding: 0 2px;
  }
  .pop-title {
    font-weight: 600;
  }
  .pop-empty,
  .opt-hint {
    font-size: 0.7857rem;
    padding: 2px;
  }
  .preset-list {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 200px;
    overflow-y: auto;
  }
  .preset-row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 3px 6px;
    border-radius: var(--radius-xs);
  }
  .preset-row:hover {
    background: var(--surface-hover);
  }
  .preset-row.selected {
    background: var(--surface-2);
  }
  .preset-apply {
    flex: 1;
    min-width: 0;
    text-align: left;
    font-size: 0.8571rem;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    cursor: pointer;
  }
  .preset-del {
    opacity: 0.65;
  }
  .preset-row:hover .preset-del,
  .preset-del:focus-visible {
    opacity: 1;
  }
  .pop-divider {
    height: 1px;
    background: var(--border);
    margin: 2px 0;
  }
  .pop-action {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 5px 6px;
    border-radius: var(--radius-xs);
    font-size: 0.8571rem;
    color: var(--text);
    cursor: pointer;
  }
  .pop-action:hover:not(:disabled) {
    background: var(--surface-2);
  }
  .pop-action:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .opt-group {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .opt-label {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
</style>
