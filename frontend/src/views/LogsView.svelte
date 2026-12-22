<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import type { UiMenuItem } from '../components/ui';
  import { coreApi } from '../lib/coreApi';
  import { copyText } from '../lib/ui';
  import type { LogEntry } from '../lib/types';
  import LogsFilterBar from './logs/LogsFilterBar.svelte';
  import LogsList from './logs/LogsList.svelte';
  import LogsToolbar from './logs/LogsToolbar.svelte';
  import { createLogsFileState } from './logs/logsFileState.svelte';
  import {
    compileLogFilter,
    filterLogEntries,
    formatEntriesAsJSONL,
    formatEntry,
    formatSeverityFilter,
    isEditableEventTarget,
    parseSeverityFilter,
    resolveActiveLogBanner,
    toggleFieldPredicate,
    type ActiveLogBanner,
  } from './logs/logsHelpers';

  interface Props {
    liveLogs: LogEntry[];
    onClear: () => void | Promise<void>;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { liveLogs, onClear, onLog }: Props = $props();

  let mode = $state<'buffer' | 'file'>('buffer');
  let source = $state('all');
  let level = $state('all');
  let minLevelMode = $state(false);
  let search = $state('');
  let debouncedSearch = $state('');
  let useRegex = $state(false);
  let fieldFilters = $state.raw<string[]>([]);
  let paused = $state(false);
  let pausedSnapshot = $state.raw<LogEntry[]>([]);
  let groupedMode = $state(false);
  let expandedKey = $state<string | null>(null);
  let selectedKey = $state<string | null>(null);
  let confirmClear = $state(false);
  let copyHint = $state('');

  let logListEl: HTMLDivElement | undefined = $state();
  let searchEl: HTMLInputElement | undefined = $state();
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let copyTimer: ReturnType<typeof setTimeout> | undefined;

  const fs = createLogsFileState({
    getMode: () => mode,
    setMode: (next) => (mode = next),
    onExpandReset: () => {
      expandedKey = null;
      selectedKey = null;
    },
    onLog: (s, l, m) => onLog?.(s, l, m),
  });

  function flashCopyHint(msg: string) {
    copyHint = msg;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copyHint = '';
      copyTimer = undefined;
    }, 2000);
  }

  async function copyContent(text: string, label: string) {
    const ok = await copyText(text);
    flashCopyHint(ok ? `Copied ${label}` : 'Copy failed');
  }

  function onSearchInput() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      debouncedSearch = search;
      searchTimer = undefined;
    }, 180);
  }

  function clearSearch() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = undefined;
    search = '';
    debouncedSearch = '';
    searchEl?.focus();
  }

  function clearFilters() {
    clearSearch();
    source = 'all';
    level = 'all';
    minLevelMode = false;
    useRegex = false;
    fieldFilters = [];
  }

  function setSeverity(next: string) {
    const parsed = parseSeverityFilter(next);
    level = parsed.level;
    minLevelMode = parsed.minLevelMode;
  }

  function togglePause() {
    if (paused) {
      paused = false;
      pausedSnapshot = [];
    } else {
      pausedSnapshot = [...liveLogs];
      paused = true;
    }
  }

  function toggleGrouped() {
    groupedMode = !groupedMode;
    selectedKey = null;
    if (groupedMode) void fs.refreshGroups(source, level, minLevelMode, debouncedSearch);
  }

  function scrollLogs(edge: 'top' | 'bottom') {
    if (!logListEl) return;
    logListEl.scrollTop = edge === 'top' ? 0 : logListEl.scrollHeight;
  }

  function applyPreset(id: string) {
    fs.selectedPresetId = id;
    const p = fs.presets.find((x) => x.id === id);
    if (!p) return;
    source = p.source || 'all';
    level = p.level || 'all';
    minLevelMode = Boolean(p.minLevel);
    search = p.search || '';
    debouncedSearch = p.search || '';
    if (groupedMode) void fs.refreshGroups(source, level, minLevelMode, debouncedSearch);
  }

  async function exportVisibleLogs(format: 'log' | 'jsonl') {
    if (displayedRows.length === 0) return;
    const entries = displayedRows.map((r) => r.entry);
    const content = format === 'jsonl' ? formatEntriesAsJSONL(entries) : entries.map(formatEntry).join('\n');
    const filename = format === 'jsonl' ? 'dev0-logs.jsonl' : 'dev0-logs.log';
    const filterLabel = format === 'jsonl' ? 'JSON Lines' : 'Log files';
    const pattern = format === 'jsonl' ? '*.jsonl' : '*.log;*.txt';
    try {
      const saved = await coreApi.saveFileWithDialog('Export logs', filename, filterLabel, pattern, content);
      if (saved) flashCopyHint(`Exported ${entries.length} ${format === 'jsonl' ? 'JSONL' : 'lines'}`);
    } catch (err) {
      flashCopyHint(`Export failed: ${String(err)}`);
    }
  }

  function stepSelection(delta: number) {
    const keys =
      groupedMode && mode === 'buffer'
        ? fs.errorGroups.map((g) => `grp-${g.fingerprint}`)
        : displayedRows.map((r) => r.key);
    if (keys.length === 0) return;
    const cur = selectedKey ? keys.indexOf(selectedKey) : -1;
    const nextIdx = cur < 0 ? (delta > 0 ? 0 : keys.length - 1) : Math.max(0, Math.min(keys.length - 1, cur + delta));
    selectedKey = keys[nextIdx];
    if (logListEl && !(groupedMode && mode === 'buffer')) {
      const targetY = nextIdx * 31;
      if (targetY < logListEl.scrollTop || targetY > logListEl.scrollTop + logListEl.clientHeight - 40) {
        logListEl.scrollTop = Math.max(0, targetY - logListEl.clientHeight / 3);
      }
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (confirmClear) return;
    const ctrl = e.ctrlKey || e.metaKey;
    if (ctrl && e.key.toLowerCase() === 'f' && searchEl) {
      e.preventDefault();
      searchEl.focus();
      searchEl.select();
      return;
    }
    if (ctrl || e.altKey || isEditableEventTarget(e.target)) return;
    const key = e.key.toLowerCase();
    if (e.key === ' ' && mode === 'buffer') {
      e.preventDefault();
      togglePause();
    } else if (key === 'j' || e.key === 'ArrowDown') {
      e.preventDefault();
      stepSelection(1);
    } else if (key === 'k' || e.key === 'ArrowUp') {
      e.preventDefault();
      stepSelection(-1);
    } else if (e.key === 'Enter' && selectedKey) {
      e.preventDefault();
      expandedKey = expandedKey === selectedKey ? null : selectedKey;
    } else if (key === 'g' && mode === 'buffer') {
      e.preventDefault();
      toggleGrouped();
    } else if (key === 'c') {
      e.preventDefault();
      const row = selectedKey ? displayedRows.find((r) => r.key === selectedKey) : null;
      if (row) void copyContent(formatEntry(row.entry), 'line');
      else if (displayedRows.length > 0) {
        void copyContent(
          displayedRows.map((r) => formatEntry(r.entry)).join('\n'),
          `${displayedRows.length} line${displayedRows.length === 1 ? '' : 's'}`,
        );
      }
    } else if (e.key === 'Escape' && selectedKey) {
      selectedKey = null;
    }
  }

  const activeBuffer = $derived(paused ? pausedSnapshot : liveLogs);
  const baseEntries = $derived(mode === 'file' ? fs.fileEntries : activeBuffer);
  const availableSources = $derived.by(() => {
    const set = new Set<string>();
    for (const e of liveLogs) if (e.source) set.add(e.source);
    for (const e of pausedSnapshot) if (e.source) set.add(e.source);
    if (source !== 'all') set.add(source);
    return Array.from(set).sort();
  });
  const sourceItems = $derived([
    { value: 'all', label: 'All sources' },
    ...availableSources.map((src) => ({ value: src, label: src })),
  ]);
  const parserItems = $derived(fs.parsers.map((p) => ({ value: p, label: `${p} parser` })));
  const severityValue = $derived(formatSeverityFilter(level, minLevelMode));
  const levelCounts = $derived.by(() => {
    let err = 0;
    let warn = 0;
    for (const e of baseEntries) {
      if (e.level === 'err') err++;
      else if (e.level === 'warn') warn++;
    }
    return { err, warn };
  });
  const compiledFilter = $derived(compileLogFilter(debouncedSearch, useRegex));
  const displayedRows = $derived(
    filterLogEntries(baseEntries, mode, source, level, minLevelMode, compiledFilter, fieldFilters),
  );
  const hasActiveFilter = $derived(
    Boolean(
      search ||
      (mode === 'buffer' && source !== 'all') ||
      level !== 'all' ||
      minLevelMode ||
      useRegex ||
      fieldFilters.length > 0,
    ),
  );
  const isStreamingSelected = $derived(Boolean(fs.selectedFile && fs.watchedFile === fs.selectedFile));
  const activeBanner = $derived(
    resolveActiveLogBanner({
      mode,
      groupedMode,
      compiledFilter,
      tailErr: fs.tailErr,
      listErr: fs.listErr,
      groupErr: fs.groupErr,
      presetErr: fs.presetErr,
      watchedFile: fs.watchedFile,
    }),
  );
  const moreMenuItems = $derived.by<UiMenuItem[]>(() => [
    {
      id: 'export-log',
      label: 'Export .log…',
      icon: 'download',
      disabled: displayedRows.length === 0,
      onSelect: () => void exportVisibleLogs('log'),
    },
    {
      id: 'export-jsonl',
      label: 'Export .jsonl…',
      icon: 'code',
      disabled: displayedRows.length === 0,
      onSelect: () => void exportVisibleLogs('jsonl'),
    },
    { kind: 'separator', id: 'sep-nav' },
    { id: 'top', label: 'Jump to top', icon: 'arrow-up', onSelect: () => scrollLogs('top') },
    { id: 'bottom', label: 'Jump to bottom', icon: 'arrow-down', onSelect: () => scrollLogs('bottom') },
    ...(mode === 'buffer'
      ? [
          { kind: 'separator', id: 'sep-clear' } as UiMenuItem,
          {
            id: 'clear',
            label: 'Clear buffer',
            icon: 'trash',
            danger: true,
            disabled: liveLogs.length === 0,
            onSelect: () => (confirmClear = true),
          } as UiMenuItem,
        ]
      : []),
  ]);

  function runBannerAction(kind: ActiveLogBanner['actionKind']) {
    if (kind === 'loadFile') void fs.loadFile(false);
    else if (kind === 'refreshFiles') void fs.refreshFiles(true);
    else if (kind === 'refreshGroups') void fs.refreshGroups(source, level, minLevelMode, debouncedSearch);
    else if (kind === 'refreshPresets') void fs.refreshPresets();
    else if (kind === 'stopWatch') void fs.toggleBackendWatch();
  }

  $effect(() => {
    if (groupedMode && mode === 'buffer') {
      void liveLogs.length;
      void fs.refreshGroups(source, level, minLevelMode, debouncedSearch);
    }
  });

  onMount(() => {
    void fs.refreshFiles(false);
    void fs.refreshPresets();
  });
  onDestroy(() => {
    if (searchTimer) clearTimeout(searchTimer);
    if (copyTimer) clearTimeout(copyTimer);
    fs.dispose();
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="workbench">
  <LogsToolbar
    {mode}
    displayedCount={displayedRows.length}
    baseCount={baseEntries.length}
    {paused}
    {groupedMode}
    loadingFile={fs.loadingFile}
    {level}
    {minLevelMode}
    errCount={levelCounts.err}
    warnCount={levelCounts.warn}
    {copyHint}
    {moreMenuItems}
    onModeChange={(next) => {
      if (next === mode) return;
      if (next === 'file') void fs.switchToFile();
      else fs.switchToBuffer();
    }}
    onToggleSeverityQuick={(lvl) => setSeverity(level === lvl && !minLevelMode ? 'all' : lvl)}
    onToggleGrouped={toggleGrouped}
    onTogglePause={togglePause}
    onRefreshFiles={() => void fs.refreshCurrent()}
    onCopyVisible={() =>
      void copyContent(
        displayedRows.map((r) => formatEntry(r.entry)).join('\n'),
        `${displayedRows.length} line${displayedRows.length === 1 ? '' : 's'}`,
      )}
  />

  <LogsFilterBar
    {mode}
    {source}
    {sourceItems}
    files={fs.files}
    selectedFiles={fs.selectedFiles}
    selectedParser={fs.selectedParser}
    {parserItems}
    lineCap={fs.lineCap}
    isStreaming={isStreamingSelected}
    {severityValue}
    bind:search
    bind:useRegex
    {fieldFilters}
    presets={fs.presets}
    selectedPresetId={fs.selectedPresetId}
    savingPreset={fs.savingPreset}
    bind:searchEl
    onSourceChange={(next) => (source = next)}
    onSelectSingleFile={fs.selectSingleFile}
    onToggleMergedFile={fs.toggleMergedFile}
    onParserChange={(next) => {
      fs.selectedParser = next;
      void fs.loadFile(false);
    }}
    onLineCapChange={(next) => {
      fs.lineCap = next;
      void fs.loadFile(false);
    }}
    onToggleStream={() => void fs.toggleBackendWatch()}
    onSeverityChange={setSeverity}
    {onSearchInput}
    onClearSearch={clearSearch}
    onRemoveFieldFilter={(token) => (fieldFilters = fieldFilters.filter((t) => t !== token))}
    onApplyPreset={applyPreset}
    onDeletePreset={(id) => void fs.removePresetById(id)}
    onSavePreset={() => void fs.savePreset(source, level, minLevelMode, search)}
  />

  {#if activeBanner}
    <div class="inline-banner {activeBanner.tone} row-gap-sm" role={activeBanner.tone === 'info' ? 'status' : 'alert'}>
      <span class="flex-1">{activeBanner.text}</span>
      {#if activeBanner.actionLabel && activeBanner.actionKind}
        <button class="btn btn-sm" type="button" onclick={() => runBannerAction(activeBanner.actionKind)}>
          {activeBanner.actionLabel}
        </button>
      {/if}
    </div>
  {/if}

  <LogsList
    {mode}
    loadingFile={fs.loadingFile}
    {groupedMode}
    errorGroups={fs.errorGroups}
    {displayedRows}
    {hasActiveFilter}
    filesCount={fs.files.length}
    {expandedKey}
    {selectedKey}
    activeFieldFilters={fieldFilters}
    bind:logListEl
    onExpandChange={(next) => (expandedKey = next)}
    onSelectKey={(next) => (selectedKey = next)}
    onCopyContent={(text, label) => void copyContent(text, label)}
    onToggleFieldFilter={(k, v) => (fieldFilters = toggleFieldPredicate(fieldFilters, k, v))}
    onClearFilters={clearFilters}
    onSwitchToBuffer={fs.switchToBuffer}
  />
</div>

<ConfirmModal
  open={confirmClear}
  title="Clear app events buffer?"
  message={`Clear ${liveLogs.length} buffered app event${liveLogs.length === 1 ? '' : 's'}?`}
  confirmLabel="Clear buffer"
  danger={true}
  onCancel={() => (confirmClear = false)}
  onConfirm={async () => {
    confirmClear = false;
    paused = false;
    pausedSnapshot = [];
    expandedKey = null;
    selectedKey = null;
    await onClear();
  }}
/>
