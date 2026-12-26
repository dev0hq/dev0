<script lang="ts">
  import LogsFilterBar from './LogsFilterBar.svelte';
  import LogsPresetsBar from './LogsPresetsBar.svelte';
  import type { createLogsFileState } from './logsFileState.svelte';
  import type { ActiveLogBanner } from './logsHelpers';

  interface Props {
    mode: 'buffer' | 'file';
    fs: ReturnType<typeof createLogsFileState>;
    source: string;
    sourceItems: Array<{ value: string; label: string }>;
    parserItems: Array<{ value: string; label: string }>;
    isStreaming: boolean;
    severityValue: string;
    level: string;
    minLevelMode: boolean;
    search: string;
    useRegex: boolean;
    fieldFilters: string[];
    searchEl?: HTMLInputElement;
    activeBanner: ActiveLogBanner | null;
    onSourceChange: (next: string) => void;
    onSeverityChange: (next: string) => void;
    onSearchInput: () => void;
    onClearSearch: () => void;
    onRemoveFieldFilter: (token: string) => void;
    onApplyPreset: (id: string) => void;
    onSavePreset: (name?: string) => void;
    onRunBannerAction: (kind: ActiveLogBanner['actionKind']) => void;
  }

  let {
    mode,
    fs,
    source,
    sourceItems,
    parserItems,
    isStreaming,
    severityValue,
    level,
    minLevelMode,
    search = $bindable(),
    useRegex = $bindable(),
    fieldFilters,
    searchEl = $bindable(),
    activeBanner,
    onSourceChange,
    onSeverityChange,
    onSearchInput,
    onClearSearch,
    onRemoveFieldFilter,
    onApplyPreset,
    onSavePreset,
    onRunBannerAction,
  }: Props = $props();
</script>

<LogsFilterBar
  {mode}
  {source}
  {sourceItems}
  files={fs.files}
  selectedFiles={fs.selectedFiles}
  selectedParser={fs.selectedParser}
  {parserItems}
  lineCap={fs.lineCap}
  {isStreaming}
  {severityValue}
  bind:search
  bind:useRegex
  {fieldFilters}
  presets={fs.presets}
  selectedPresetId={fs.selectedPresetId}
  savingPreset={fs.savingPreset}
  bind:searchEl
  {onSourceChange}
  onSelectSingleFile={fs.selectSingleFile}
  onToggleMergedFile={fs.toggleMergedFile}
  onRestoreWatchPaths={(paths) => void fs.restoreWatchPaths(paths)}
  onParserChange={(next) => {
    fs.selectedParser = next;
    void fs.loadFile(false);
  }}
  onLineCapChange={(next) => {
    fs.lineCap = next;
    void fs.loadFile(false);
  }}
  onToggleStream={() => void fs.toggleBackendWatch()}
  {onSeverityChange}
  {onSearchInput}
  {onClearSearch}
  {onRemoveFieldFilter}
  {onApplyPreset}
  onDeletePreset={(id) => void fs.removePresetById(id)}
  onSavePreset={() => onSavePreset()}
/>

{#if mode === 'buffer'}
  <LogsPresetsBar
    presets={fs.presets}
    selectedPresetId={fs.selectedPresetId}
    savingPreset={fs.savingPreset}
    {source}
    {level}
    {minLevelMode}
    {search}
    onApply={onApplyPreset}
    onSave={(name) => onSavePreset(name)}
    onDelete={(id) => void fs.removePresetById(id)}
  />
{/if}

{#if activeBanner}
  <div class="inline-banner {activeBanner.tone} row-gap-sm" role={activeBanner.tone === 'info' ? 'status' : 'alert'}>
    <span class="flex-1">{activeBanner.text}</span>
    {#if activeBanner.actionLabel && activeBanner.actionKind}
      <button class="btn btn-sm" type="button" onclick={() => onRunBannerAction(activeBanner.actionKind)}>
        {activeBanner.actionLabel}
      </button>
    {/if}
  </div>
{/if}
