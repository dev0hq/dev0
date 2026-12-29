<script lang="ts">
  import type { Component } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { LogFilterPreset } from '../../lib/types';
  import { logsApi } from '../../modules/logs/api';
  import LogsFilePickerPopover from './LogsFilePickerPopover.svelte';
  import LogsFilterPopovers from './LogsFilterPopovers.svelte';
  import { LEVEL_ITEMS } from './logsHelpers';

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
    onRestoreWatchPaths?: (paths: string[]) => void;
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
    onRestoreWatchPaths,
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

  let alertsOpen = $state(false);
  let AlertsDialogComp = $state.raw<Component<{
    open: boolean;
    selectedFiles: string[];
    selectedParser: string;
    onClose: () => void;
    onRestoreWatchPaths?: (paths: string[]) => void;
  }> | null>(null);

  async function openAlertsDialog() {
    if (!AlertsDialogComp) {
      const mod = await import('./LogsAlertsDialog.svelte');
      AlertsDialogComp = mod.default;
    }
    alertsOpen = true;
  }

  async function exportFilteredCSV() {
    try {
      const levelFilter = severityValue === 'warn+' || severityValue === 'info+' ? '' : severityValue;
      const minLevel = severityValue === 'warn+' ? 'warn' : severityValue === 'info+' ? 'info' : '';
      const opts = {
        source: mode === 'buffer' ? source : '',
        level: levelFilter === 'all' ? '' : levelFilter,
        minLevel,
        query: search.trim(),
        limit: 2000,
      };
      const csv =
        mode === 'file'
          ? await logsApi.exportFileLogs(selectedFiles, selectedParser, lineCap, opts, 'csv')
          : await logsApi.exportLogs(opts, 'csv');
      if (csv) {
        await coreApi.saveFileWithDialog('Export logs CSV', 'dev0-logs.csv', 'CSV files', '*.csv', csv);
      }
    } catch {
      // Errors surface in shell toast/log dialog if canceled.
    }
  }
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
    <LogsFilePickerPopover {files} {selectedFiles} {onSelectSingleFile} {onToggleMergedFile} />
  {/if}

  <UiSelect
    items={LEVEL_ITEMS}
    value={severityValue}
    compact={true}
    mono={true}
    ariaLabel="Filter by severity"
    onValueChange={onSeverityChange}
  />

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
        class={['regex-btn mono', { 'is-active': Boolean(useRegex) }]}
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

  <LogsFilterPopovers
    {mode}
    {selectedFiles}
    {selectedParser}
    {parserItems}
    {lineCap}
    {isStreaming}
    {presets}
    {selectedPresetId}
    {savingPreset}
    {onParserChange}
    {onLineCapChange}
    {onToggleStream}
    {onApplyPreset}
    {onDeletePreset}
    {onSavePreset}
    onOpenAlerts={() => void openAlertsDialog()}
    onExportCSV={() => void exportFilteredCSV()}
  />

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

{#if AlertsDialogComp && alertsOpen}
  <AlertsDialogComp
    open={alertsOpen}
    {selectedFiles}
    {selectedParser}
    onClose={() => (alertsOpen = false)}
    onRestoreWatchPaths={(paths) => {
      if (paths.length > 0) {
        if (onRestoreWatchPaths) onRestoreWatchPaths(paths);
        else onSelectSingleFile(paths[0]);
      }
      alertsOpen = false;
    }}
  />
{/if}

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
</style>
