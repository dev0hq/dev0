<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import { UiDropdownMenu, UiStatusDot, UiTabs, UiToolbar, type UiMenuItem } from '../components/ui';
  import { coreApi } from '../lib/coreApi';
  import { copyText } from '../lib/ui';
  import type { LogEntry } from '../lib/types';
  import LogsFilterBar from './logs/LogsFilterBar.svelte';
  import LogsList from './logs/LogsList.svelte';
  import { createLogsFileState } from './logs/logsFileState.svelte';
  import {
    compileLogFilter,
    fileBasename,
    filterLogEntries,
    formatEntry,
    MODE_TABS,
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
  let confirmClear = $state(false);
  let copyHint = $state('');

  let logListEl: HTMLDivElement | undefined = $state();
  let searchEl: HTMLInputElement | undefined = $state();
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let copyTimer: ReturnType<typeof setTimeout> | undefined;

  const fs = createLogsFileState({
    getMode: () => mode,
    setMode: (next) => (mode = next),
    onExpandReset: () => (expandedKey = null),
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

  function handleToggleFieldFilter(key: string, value: string) {
    fieldFilters = toggleFieldPredicate(fieldFilters, key, value);
  }

  function removeFieldFilter(token: string) {
    fieldFilters = fieldFilters.filter((t) => t !== token);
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

  async function exportVisibleLogs() {
    if (displayedRows.length === 0) return;
    const content = displayedRows.map((r) => formatEntry(r.entry)).join('\n');
    try {
      const saved = await coreApi.saveFileWithDialog(
        'Export logs',
        'dev0-logs.log',
        'Log files',
        '*.log;*.txt',
        content,
      );
      if (saved) onLog?.('logs', 'ok', `Exported ${displayedRows.length} lines to ${saved}`);
    } catch (err) {
      onLog?.('logs', 'err', `Export failed: ${String(err)}`);
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f' && !confirmClear && searchEl) {
      e.preventDefault();
      searchEl.focus();
      searchEl.select();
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
  const fileItems = $derived(fs.files.map((f) => ({ value: f, label: fileBasename(f) })));
  const parserItems = $derived(fs.parsers.map((p) => ({ value: p, label: `${p} parser` })));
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
      id: 'export',
      label: 'Export…',
      icon: 'download',
      disabled: displayedRows.length === 0,
      onSelect: () => void exportVisibleLogs(),
    },
    ...(mode === 'file'
      ? [
          {
            id: 'stream',
            label: isStreamingSelected ? 'Stop stream' : 'Stream live',
            icon: isStreamingSelected ? 'stop' : 'play',
            disabled: !fs.selectedFile,
            onSelect: () => void fs.toggleBackendWatch(),
          } satisfies UiMenuItem,
        ]
      : []),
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
    // Keep grouped error counts in sync with active filters and incoming live events.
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
  <UiToolbar title="Logs">
    {#snippet meta()}
      <span class="mono meta-count">{displayedRows.length}/{baseEntries.length}</span>
      {#if mode === 'buffer' && paused}
        <span class="meta-sep" aria-hidden="true">·</span>
        <UiStatusDot tone="warn" label="Paused" />
      {/if}
      {#if levelCounts.err > 0}
        <span class="meta-sep" aria-hidden="true">·</span>
        <button
          class="meta-filter err"
          class:active={level === 'err'}
          type="button"
          onclick={() => (level = level === 'err' ? 'all' : 'err')}
        >
          <UiStatusDot tone="err" /><span class="mono">{levelCounts.err} err</span>
        </button>
      {/if}
      {#if levelCounts.warn > 0}
        <span class="meta-sep" aria-hidden="true">·</span>
        <button
          class="meta-filter warn"
          class:active={level === 'warn'}
          type="button"
          onclick={() => (level = level === 'warn' ? 'all' : 'warn')}
        >
          <UiStatusDot tone="warn" /><span class="mono">{levelCounts.warn} warn</span>
        </button>
      {/if}
      {#if copyHint}
        <span class="meta-sep" aria-hidden="true">·</span>
        <span class="mono copy-hint" role="status">{copyHint}</span>
      {/if}
    {/snippet}

    {#snippet center()}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Log source mode"
        items={MODE_TABS}
        value={mode}
        onValueChange={(next) => {
          if (next === mode) return;
          if (next === 'file') void fs.switchToFile();
          else fs.switchToBuffer();
        }}
      />
    {/snippet}

    {#snippet actions()}
      {#if mode === 'buffer'}
        <button class="btn btn-sm" class:paused-btn={paused} type="button" aria-pressed={paused} onclick={togglePause}>
          <Icon name={paused ? 'play' : 'pause'} size={12} />
          <span>{paused ? 'Resume' : 'Pause'}</span>
        </button>
      {:else}
        <button
          class="btn-icon"
          type="button"
          disabled={fs.loadingFile}
          title="Refresh log file"
          aria-label="Refresh log file"
          onclick={() => void fs.refreshCurrent()}
        >
          <Icon name="refresh" size={14} />
        </button>
      {/if}
      <button
        class="btn-icon"
        type="button"
        disabled={displayedRows.length === 0}
        title="Copy visible lines"
        aria-label="Copy visible lines"
        onclick={() =>
          void copyContent(
            displayedRows.map((r) => formatEntry(r.entry)).join('\n'),
            `${displayedRows.length} line${displayedRows.length === 1 ? '' : 's'}`,
          )}
      >
        <Icon name="copy" size={14} />
      </button>
      <UiDropdownMenu
        triggerClass="btn-icon"
        triggerIcon="more-horizontal"
        triggerIconSize={15}
        align="end"
        ariaLabel="More log actions"
        items={moreMenuItems}
      />
    {/snippet}
  </UiToolbar>

  <LogsFilterBar
    {mode}
    {source}
    {sourceItems}
    selectedFile={fs.selectedFile}
    {fileItems}
    selectedParser={fs.selectedParser}
    {parserItems}
    lineCap={fs.lineCap}
    isStreaming={isStreamingSelected}
    {level}
    bind:minLevelMode
    bind:search
    bind:useRegex
    {groupedMode}
    {fieldFilters}
    presets={fs.presets}
    selectedPresetId={fs.selectedPresetId}
    savingPreset={fs.savingPreset}
    bind:searchEl
    onSourceChange={(next) => (source = next)}
    onFileChange={(next) => {
      fs.selectedFile = next;
      void fs.loadFile(false);
    }}
    onParserChange={(next) => {
      fs.selectedParser = next;
      void fs.loadFile(false);
    }}
    onLineCapChange={(next) => {
      fs.lineCap = next;
      void fs.loadFile(false);
    }}
    onToggleStream={() => void fs.toggleBackendWatch()}
    onLevelChange={(next) => (level = next)}
    {onSearchInput}
    onClearSearch={clearSearch}
    onRemoveFieldFilter={removeFieldFilter}
    onToggleGrouped={() => {
      groupedMode = !groupedMode;
      if (groupedMode) void fs.refreshGroups(source, level, minLevelMode, debouncedSearch);
    }}
    onApplyPreset={applyPreset}
    onDeletePreset={() => void fs.removeSelectedPreset()}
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
    activeFieldFilters={fieldFilters}
    bind:logListEl
    onExpandChange={(next) => (expandedKey = next)}
    onCopyContent={(text, label) => void copyContent(text, label)}
    onToggleFieldFilter={handleToggleFieldFilter}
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
    await onClear();
  }}
/>

<style>
  .meta-count {
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .meta-sep {
    color: var(--border-strong);
    flex: none;
  }
  .meta-filter {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 1px 5px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .meta-filter:hover {
    background: var(--surface-2);
  }
  .meta-filter.err.active {
    background: var(--red-bg);
    color: var(--red);
  }
  .meta-filter.warn.active {
    background: var(--accent-bg);
    color: var(--accent);
  }
  .copy-hint {
    font-size: 0.8571rem;
    color: var(--teal);
  }
  .paused-btn {
    background: var(--surface-2);
    border-color: var(--border-strong);
    color: var(--text);
  }
</style>
