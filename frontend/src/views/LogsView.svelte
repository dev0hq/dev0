<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import {
    UiDropdownMenu,
    UiEmptyState,
    UiSelect,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiTabItem,
  } from '../components/ui';
  import { coreApi } from '../lib/coreApi';
  import { logsApi } from '../modules/logs/api';
  import { cachedFetch } from '../lib/ttlCache';
  import { copyText } from '../lib/ui';
  import type { ErrorGroup, LogEntry, LogFilterPreset } from '../lib/types';

  interface Props {
    liveLogs: LogEntry[];
    onClear: () => void | Promise<void>;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { liveLogs, onClear, onLog }: Props = $props();

  const modeTabs: UiTabItem[] = [
    { id: 'buffer', label: 'Events' },
    { id: 'file', label: 'File' },
  ];

  const levelItems = [
    { value: 'all', label: 'All levels' },
    { value: 'err', label: 'error' },
    { value: 'warn', label: 'warn' },
    { value: 'ok', label: 'ok' },
    { value: 'info', label: 'info' },
    { value: 'debug', label: 'debug' },
  ];

  const capItems = [
    { value: '100', label: '100 lines' },
    { value: '300', label: '300 lines' },
    { value: '1000', label: '1000 lines' },
  ];

  let mode = $state<'buffer' | 'file'>('buffer');
  let source = $state('all');
  let level = $state('all');
  let minLevelMode = $state(false);
  let search = $state('');
  let debouncedSearch = $state('');
  let useRegex = $state(false);
  let paused = $state(false);
  let pausedSnapshot = $state.raw<LogEntry[]>([]);
  let watchedFile = $state('');
  let destroyed = false;
  let logListEl: HTMLDivElement | undefined = $state();

  let files = $state.raw<string[]>([]);
  let parsers = $state.raw<string[]>(['plain', 'nginx', 'laravel', 'json']);
  let selectedFile = $state('');
  let selectedParser = $state('plain');
  let lineCap = $state(300);
  let autoTail = $state(false);
  let fileEntries = $state.raw<LogEntry[]>([]);
  let loadingFile = $state(false);
  let listErr = $state('');
  let tailErr = $state('');
  let groupedMode = $state(false);
  let errorGroups = $state.raw<ErrorGroup[]>([]);
  let presets = $state.raw<LogFilterPreset[]>([]);
  let selectedPresetId = $state('');
  let savingPreset = $state(false);
  let expandedKey = $state<string | null>(null);
  let confirmClear = $state(false);
  let copyHint = $state('');

  let searchEl: HTMLInputElement | undefined = $state();
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let copyTimer: ReturnType<typeof setTimeout> | undefined;
  let tailTimer: ReturnType<typeof setInterval> | undefined;
  let loadFileSeq = 0;

  const MAX_REGEX_LEN = 256;

  function hashString(input: string): string {
    let h = 2166136261;
    for (let i = 0; i < input.length; i++) {
      h ^= input.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return (h >>> 0).toString(36);
  }

  function fileBasename(p: string): string {
    return p.split(/[\\/]/).pop() || p;
  }

  function levelTone(lvl: string): 'ok' | 'warn' | 'err' | 'idle' {
    if (lvl === 'err') return 'err';
    if (lvl === 'warn') return 'warn';
    if (lvl === 'ok') return 'ok';
    return 'idle';
  }

  interface EntryMeta {
    rawText: string;
    lowerText: string;
    hashKey?: string;
    isJson?: boolean;
  }

  const entryMetaCache = new WeakMap<LogEntry, EntryMeta>();

  function getEntryMeta(e: LogEntry): EntryMeta {
    let meta = entryMetaCache.get(e);
    if (!meta) {
      const rawText = e.raw || e.message;
      meta = {
        rawText,
        lowerText: rawText.toLowerCase(),
      };
      entryMetaCache.set(e, meta);
    }
    return meta;
  }

  function getEntryHashKey(e: LogEntry, meta: EntryMeta): string {
    if (!meta.hashKey) {
      meta.hashKey = `h-${hashString(`${e.id}|${e.ts}|${e.source}|${e.level}|${meta.rawText}|${e.details || ''}`)}`;
    }
    return meta.hashKey;
  }

  function looksLikeJson(details: string): boolean {
    let i = 0;
    while (i < details.length && details.charCodeAt(i) <= 32) i++;
    if (i >= details.length) return false;
    const ch = details[i];
    return ch === '{' || ch === '[';
  }

  function isJsonDetails(e: LogEntry): boolean {
    const details = e.details;
    if (!details) return false;
    const meta = getEntryMeta(e);
    if (meta.isJson !== undefined) return meta.isJson;
    let valid = false;
    if (looksLikeJson(details)) {
      try {
        JSON.parse(details);
        valid = true;
      } catch {
        valid = false;
      }
    }
    meta.isJson = valid;
    return valid;
  }

  function formatDetails(entry: LogEntry, isJson: boolean): string {
    const raw = entry.details || '';
    if (!isJson || !raw) return raw;
    try {
      return JSON.stringify(JSON.parse(raw), null, 2);
    } catch {
      return raw;
    }
  }

  function formatEntry(entry: LogEntry): string {
    return entry.raw || `${entry.ts} [${entry.source}] ${entry.level}: ${entry.message}`;
  }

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
    if (ok) {
      flashCopyHint(`Copied ${label}`);
      onLog?.('logs', 'ok', `Copied ${label}`);
    } else {
      flashCopyHint('Copy failed');
      onLog?.('logs', 'err', `Failed to copy ${label}`);
    }
  }

  function onSearchInput() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      debouncedSearch = search;
      searchTimer = undefined;
    }, 180);
  }

  function clearSearch() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = undefined;
    }
    search = '';
    debouncedSearch = '';
    searchEl?.focus();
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

  const activeBuffer = $derived(paused ? pausedSnapshot : liveLogs);
  const baseEntries = $derived(mode === 'file' ? fileEntries : activeBuffer);

  const availableSources = $derived.by(() => {
    const set = new Set<string>();
    for (const e of liveLogs) {
      if (e.source) set.add(e.source);
    }
    for (const e of pausedSnapshot) {
      if (e.source) set.add(e.source);
    }
    if (source !== 'all') set.add(source);
    return Array.from(set).sort();
  });

  const sourceItems = $derived([
    { value: 'all', label: 'All sources' },
    ...availableSources.map((src) => ({ value: src, label: src })),
  ]);

  const fileItems = $derived(files.map((f) => ({ value: f, label: fileBasename(f) })));
  const parserItems = $derived(parsers.map((p) => ({ value: p, label: `${p} parser` })));

  const LEVEL_RANK: Record<string, number> = { debug: 0, info: 1, ok: 1, warn: 2, err: 3 };

  const levelCounts = $derived.by(() => {
    let err = 0;
    let warn = 0;
    for (const e of baseEntries) {
      if (e.level === 'err') err++;
      else if (e.level === 'warn') warn++;
    }
    return { err, warn };
  });

  const compiledFilter = $derived.by(() => {
    const q = debouncedSearch.trim();
    if (!q)
      return { q: '', lower: '', re: null as RegExp | null, invalidRegex: false, regexTooLong: false, regexErr: '' };
    if (!useRegex)
      return {
        q,
        lower: q.toLowerCase(),
        re: null as RegExp | null,
        invalidRegex: false,
        regexTooLong: false,
        regexErr: '',
      };
    if (q.length > MAX_REGEX_LEN) {
      return {
        q,
        lower: q.toLowerCase(),
        re: null as RegExp | null,
        invalidRegex: false,
        regexTooLong: true,
        regexErr: '',
      };
    }
    try {
      return {
        q,
        lower: q.toLowerCase(),
        re: new RegExp(q, 'i'),
        invalidRegex: false,
        regexTooLong: false,
        regexErr: '',
      };
    } catch (err) {
      return {
        q,
        lower: q.toLowerCase(),
        re: null as RegExp | null,
        invalidRegex: true,
        regexTooLong: false,
        regexErr: err instanceof Error ? err.message : String(err),
      };
    }
  });

  const displayedRows = $derived.by(() => {
    const { q, lower, re } = compiledFilter;
    const seen = new Map<string, number>();
    const out: { entry: LogEntry; key: string }[] = [];
    const wantRank = LEVEL_RANK[level] ?? -1;
    for (const e of baseEntries) {
      if (mode === 'buffer' && source !== 'all' && e.source !== source) continue;
      if (level !== 'all') {
        if (minLevelMode) {
          if ((LEVEL_RANK[e.level] ?? 0) < wantRank) continue;
        } else if (e.level !== level) {
          continue;
        }
      }
      const meta = getEntryMeta(e);
      if (q) {
        const hay = e.details ? `${meta.rawText}\n${e.details}` : meta.rawText;
        if (re) {
          if (!re.test(hay)) continue;
        } else if (!hay.toLowerCase().includes(lower)) {
          continue;
        }
      }
      const baseKey = mode === 'buffer' && e.id ? `id-${e.id}` : getEntryHashKey(e, meta);
      const count = (seen.get(baseKey) ?? 0) + 1;
      seen.set(baseKey, count);
      const key = count === 1 ? baseKey : `${baseKey}-${count}`;
      out.push({ entry: e, key });
    }
    return out;
  });

  const hasActiveFilter = $derived(
    Boolean(search || (mode === 'buffer' && source !== 'all') || level !== 'all' || minLevelMode || useRegex),
  );

  const moreMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'export',
        label: 'Export…',
        icon: 'download',
        disabled: displayedRows.length === 0,
        onSelect: () => void exportVisibleLogs(),
      },
    ];
    if (mode === 'file') {
      const streaming = watchedFile === selectedFile && Boolean(selectedFile);
      items.push({
        id: 'stream',
        label: streaming ? 'Stop stream' : 'Stream live',
        icon: streaming ? 'stop' : 'play',
        disabled: !selectedFile,
        onSelect: () => void toggleBackendWatch(),
      });
    }
    items.push(
      { kind: 'separator', id: 'sep-nav' },
      {
        id: 'top',
        label: 'Jump to top',
        icon: 'arrow-up',
        onSelect: () => scrollLogs('top'),
      },
      {
        id: 'bottom',
        label: 'Jump to bottom',
        icon: 'arrow-down',
        onSelect: () => scrollLogs('bottom'),
      },
    );
    if (mode === 'buffer') {
      items.push(
        { kind: 'separator', id: 'sep-clear' },
        {
          id: 'clear',
          label: 'Clear buffer',
          icon: 'trash',
          danger: true,
          disabled: liveLogs.length === 0,
          onSelect: () => (confirmClear = true),
        },
      );
    }
    return items;
  });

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

  async function toggleBackendWatch() {
    const targetFile = selectedFile;
    if (!targetFile) return;
    if (watchedFile === targetFile) {
      try {
        await logsApi.stopLogFileWatch(targetFile);
      } catch {
        // Ignore teardown watch error.
      }
      if (!destroyed) {
        watchedFile = '';
        onLog?.('logs', 'info', 'Stopped streaming log file into App events');
      }
      return;
    }
    if (watchedFile) {
      const prevFile = watchedFile;
      watchedFile = '';
      try {
        await logsApi.stopLogFileWatch(prevFile);
      } catch {
        // Ignore teardown watch error.
      }
    }
    try {
      await logsApi.watchLogFile(targetFile, selectedParser);
      if (destroyed) {
        void logsApi.stopLogFileWatch(targetFile);
        return;
      }
      watchedFile = targetFile;
      onLog?.('logs', 'ok', `Streaming ${fileBasename(targetFile)} into App events`);
    } catch (err) {
      if (!destroyed) tailErr = String(err);
    }
  }

  function scrollLogs(edge: 'top' | 'bottom') {
    if (!logListEl) return;
    logListEl.scrollTop = edge === 'top' ? 0 : logListEl.scrollHeight;
  }

  function stopAutoTail() {
    if (tailTimer) {
      clearInterval(tailTimer);
      tailTimer = undefined;
    }
  }

  $effect(() => {
    stopAutoTail();
    if (mode === 'file' && autoTail && selectedFile) {
      tailTimer = setInterval(() => {
        void loadFile(true);
      }, 3000);
    }
    return stopAutoTail;
  });

  function switchToBuffer() {
    loadFileSeq++;
    mode = 'buffer';
    autoTail = false;
    loadingFile = false;
    tailErr = '';
    fileEntries = [];
    expandedKey = null;
  }

  async function switchToFile() {
    mode = 'file';
    expandedKey = null;
    tailErr = '';
    if (files.length === 0) {
      await refreshFiles();
    }
    if (selectedFile) {
      await loadFile(false);
    } else {
      fileEntries = [];
      loadingFile = false;
    }
  }

  function handleModeChange(next: string) {
    if (next === mode) return;
    if (next === 'file') {
      void switchToFile();
    } else {
      switchToBuffer();
    }
  }

  function clearFilters() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = undefined;
    }
    search = '';
    debouncedSearch = '';
    source = 'all';
    level = 'all';
    minLevelMode = false;
    useRegex = false;
  }

  async function refreshFiles(force = false) {
    listErr = '';
    try {
      const [nextFiles, nextParsers] = await Promise.all([
        cachedFetch('logs:files', 10_000, () => logsApi.listLogFiles(), force),
        cachedFetch('logs:parsers', 60_000, () => logsApi.listLogParsers(), force),
      ]);
      files = nextFiles;
      if (nextParsers.length > 0) parsers = nextParsers;
      if (!selectedFile && files.length > 0) {
        selectedFile = files[0];
      } else if (selectedFile && files.length > 0 && !files.includes(selectedFile)) {
        selectedFile = files[0];
      }
    } catch (err) {
      listErr = String(err);
    }
  }

  async function loadFile(quiet = false) {
    mode = 'file';
    if (!selectedFile) {
      fileEntries = [];
      loadingFile = false;
      return;
    }
    const seq = ++loadFileSeq;
    const targetFile = selectedFile;
    const targetParser = selectedParser;
    const targetCap = lineCap;
    tailErr = '';
    if (!quiet) {
      loadingFile = true;
      expandedKey = null;
    }
    try {
      const next = await logsApi.tailLogFile(targetFile, targetParser, targetCap);
      if (seq !== loadFileSeq || mode !== 'file') return;
      fileEntries = next;
    } catch (err) {
      if (seq !== loadFileSeq || mode !== 'file') return;
      if (!quiet) fileEntries = [];
      tailErr = String(err);
    } finally {
      if (seq === loadFileSeq && !quiet) loadingFile = false;
    }
  }

  async function refreshCurrent() {
    if (mode === 'file') {
      await refreshFiles(true);
      if (selectedFile) await loadFile(false);
    } else {
      await refreshFiles(true);
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
      if (!confirmClear && searchEl) {
        e.preventDefault();
        searchEl.focus();
        searchEl.select();
      }
    }
  }

  async function refreshPresets() {
    try {
      presets = await logsApi.listLogFilterPresets();
    } catch {
      presets = [];
    }
  }

  async function refreshGroups() {
    if (!groupedMode) return;
    try {
      errorGroups = await logsApi.groupLogEntries(source, minLevelMode ? level : '', debouncedSearch, 500);
    } catch {
      errorGroups = [];
    }
  }

  function applyPreset(id: string) {
    selectedPresetId = id;
    const p = presets.find((x) => x.id === id);
    if (!p) return;
    source = p.source || 'all';
    level = p.level || 'all';
    minLevelMode = Boolean(p.minLevel);
    search = p.search || '';
    debouncedSearch = p.search || '';
    if (groupedMode) void refreshGroups();
  }

  async function saveCurrentPreset() {
    const nameParts = [source !== 'all' ? source : 'all', level !== 'all' ? level : 'all'];
    if (search.trim()) nameParts.push(search.trim().slice(0, 18));
    const name = nameParts.join(' · ');
    savingPreset = true;
    try {
      const saved = await logsApi.saveLogFilterPreset({
        id: '',
        name,
        source,
        level,
        minLevel: minLevelMode ? level : '',
        search,
      });
      await refreshPresets();
      selectedPresetId = saved.id;
      onLog?.('logs', 'ok', `Saved log preset "${saved.name}"`);
    } catch (err) {
      onLog?.('logs', 'err', `Failed to save preset: ${String(err)}`);
    } finally {
      savingPreset = false;
    }
  }

  async function removeSelectedPreset() {
    if (!selectedPresetId) return;
    try {
      await logsApi.deleteLogFilterPreset(selectedPresetId);
      selectedPresetId = '';
      await refreshPresets();
    } catch (err) {
      onLog?.('logs', 'err', `Failed to delete preset: ${String(err)}`);
    }
  }

  onMount(() => {
    void refreshFiles(false);
    void refreshPresets();
  });
  onDestroy(() => {
    destroyed = true;
    if (searchTimer) clearTimeout(searchTimer);
    if (copyTimer) clearTimeout(copyTimer);
    if (watchedFile) void logsApi.stopLogFileWatch(watchedFile);
    stopAutoTail();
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
          <UiStatusDot tone="err" />
          <span class="mono">{levelCounts.err} err</span>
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
          <UiStatusDot tone="warn" />
          <span class="mono">{levelCounts.warn} warn</span>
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
        items={modeTabs}
        value={mode}
        onValueChange={handleModeChange}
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
          disabled={loadingFile}
          title="Refresh log file"
          aria-label="Refresh log file"
          onclick={refreshCurrent}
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

  <div class="log-filter-bar">
    {#if mode === 'buffer'}
      <UiSelect
        items={sourceItems}
        value={source}
        compact={true}
        mono={true}
        maxWidth="168px"
        ariaLabel="Filter by source"
        onValueChange={(next) => (source = next)}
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
        onValueChange={(next) => {
          selectedFile = next;
          void loadFile(false);
        }}
      />
      <UiSelect
        items={parserItems}
        value={selectedParser}
        compact={true}
        mono={true}
        ariaLabel="Select log parser"
        onValueChange={(next) => {
          selectedParser = next;
          void loadFile(false);
        }}
      />
      <UiSelect
        items={capItems}
        value={String(lineCap)}
        compact={true}
        mono={true}
        ariaLabel="Log line limit"
        onValueChange={(next) => {
          lineCap = Number(next);
          void loadFile(false);
        }}
      />
      <label class="inline-check" title="Refresh log file every 3 seconds">
        <input type="checkbox" bind:checked={autoTail} disabled={!selectedFile} />
        <span>Tail</span>
      </label>
    {/if}

    <UiSelect
      items={levelItems}
      value={level}
      compact={true}
      mono={true}
      ariaLabel="Filter by level"
      onValueChange={(next) => (level = next)}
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
        <button class="btn-icon sm search-clear" type="button" aria-label="Clear search" onclick={clearSearch}>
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
        onclick={() => {
          groupedMode = !groupedMode;
          if (groupedMode) void refreshGroups();
        }}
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
        onValueChange={applyPreset}
      />
      {#if selectedPresetId}
        <button
          class="btn-icon sm"
          type="button"
          title="Delete selected preset"
          aria-label="Delete selected preset"
          onclick={() => void removeSelectedPreset()}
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
      onclick={() => void saveCurrentPreset()}
    >
      <Icon name="plus" size={12} />
    </button>
  </div>

  {#if compiledFilter.regexTooLong}
    <div class="inline-banner warn" role="alert">Regex exceeds 256 characters — using plain substring match.</div>
  {:else if compiledFilter.invalidRegex}
    <div class="inline-banner warn" role="alert">
      Invalid regex{compiledFilter.regexErr ? ` (${compiledFilter.regexErr})` : ''} — using plain substring match.
    </div>
  {/if}
  {#if mode === 'file' && listErr}
    <div class="inline-banner err" role="alert">Failed to list log files: {listErr}</div>
  {/if}
  {#if mode === 'file' && tailErr}
    <div class="inline-banner err" role="alert">{tailErr}</div>
  {/if}

  <div class="log-list" bind:this={logListEl}>
    {#if mode === 'file' && loadingFile}
      {#each [1, 2, 3, 4, 5, 6] as n (n)}
        <div class="entry">
          <div class="row">
            <div class="skel skel-ts"></div>
            <div class="skel skel-src"></div>
            <div class="skel skel-lvl"></div>
            <div class="skel skel-msg"></div>
          </div>
        </div>
      {/each}
    {:else if groupedMode && mode === 'buffer'}
      {#if errorGroups.length === 0}
        <UiEmptyState
          icon="logs"
          title="No grouped errors"
          description="Repeated warnings and errors appear here grouped by stack fingerprint."
          centered={true}
        />
      {:else}
        {#each errorGroups as grp (grp.fingerprint)}
          {@const gKey = `grp-${grp.fingerprint}`}
          {@const isExpanded = expandedKey === gKey}
          <div class="entry" class:is-expanded={isExpanded}>
            <div class="row">
              <span class="badge {grp.level === 'err' ? 'red' : 'warn'} mono">×{grp.count}</span>
              <span class="mono src" title={grp.source}>{grp.source}</span>
              <span class="mono muted ts">{grp.lastTs}</span>
              <span class="mono msg">{grp.sampleMessage}</span>
              <div class="row-hover-actions">
                {#if grp.details}
                  <button
                    class="btn-icon sm"
                    class:active={isExpanded}
                    type="button"
                    aria-label="Toggle error group details"
                    onclick={() => (expandedKey = isExpanded ? null : gKey)}
                  >
                    <Icon name="doc" size={12} />
                  </button>
                {/if}
              </div>
            </div>
            {#if grp.details && isExpanded}
              <div class="details-wrap">
                <div class="details-head">
                  <span class="mono muted">
                    Fingerprint {grp.fingerprint} · first {grp.firstTs} · last {grp.lastTs}
                  </span>
                </div>
                <pre class="details">{grp.details}</pre>
              </div>
            {/if}
          </div>
        {/each}
      {/if}
    {:else if displayedRows.length === 0}
      <UiEmptyState
        icon="logs"
        title={hasActiveFilter
          ? 'No matching lines'
          : mode === 'file'
            ? files.length === 0
              ? 'No log files found'
              : 'Log file is empty'
            : 'No events yet'}
        description={hasActiveFilter
          ? 'Adjust filters or clear your search query.'
          : mode === 'file'
            ? 'Select a file above or switch back to Events.'
            : 'Service and app activity appears here.'}
        centered={true}
      >
        {#snippet action()}
          <div class="row-wrap">
            {#if hasActiveFilter}
              <button class="btn btn-sm" type="button" onclick={clearFilters}>Clear filters</button>
            {/if}
            {#if mode === 'file'}
              <button class="btn btn-sm" type="button" onclick={switchToBuffer}>View events</button>
            {/if}
          </div>
        {/snippet}
      </UiEmptyState>
    {:else}
      {#each displayedRows as { entry, key } (key)}
        {@const isExpanded = expandedKey === key}
        {@const isJson = entry.details ? (isExpanded ? isJsonDetails(entry) : looksLikeJson(entry.details)) : false}
        <div class="entry" class:is-expanded={isExpanded}>
          <div class="row">
            <span class="mono muted ts">{entry.ts}</span>
            <span class="mono src" title={entry.source}>{entry.source}</span>
            <span class="lvl mono lvl-{entry.level}">
              <span class="status-dot {levelTone(entry.level)}" aria-hidden="true"></span>
              <span>{entry.level}</span>
            </span>
            <span class="mono msg">{entry.message}</span>
            {#if entry.fields && Object.keys(entry.fields).length > 0}
              <div class="field-chips">
                {#each Object.entries(entry.fields).slice(0, 4) as [fk, fv] (fk)}
                  <span class="field-chip mono" title="{fk}={fv}">{fk}={fv}</span>
                {/each}
              </div>
            {/if}
            <div class="row-hover-actions">
              <button
                class="btn-icon sm"
                type="button"
                title="Copy line"
                aria-label="Copy log line"
                onclick={() => void copyContent(formatEntry(entry), 'line')}
              >
                <Icon name="copy" size={12} />
              </button>
              {#if entry.details}
                <button
                  class="btn-icon sm"
                  class:active={isExpanded}
                  type="button"
                  title={isExpanded ? (isJson ? 'Hide JSON' : 'Hide trace') : isJson ? 'View JSON' : 'View trace'}
                  aria-label={isExpanded ? (isJson ? 'Hide JSON' : 'Hide trace') : isJson ? 'View JSON' : 'View trace'}
                  aria-expanded={isExpanded}
                  onclick={() => (expandedKey = isExpanded ? null : key)}
                >
                  <Icon name={isJson ? 'code' : 'doc'} size={12} />
                </button>
              {/if}
            </div>
          </div>
          {#if entry.details && isExpanded}
            <div class="details-wrap">
              <div class="details-head">
                <span class="mono muted">{isJson ? 'JSON payload' : 'Stack trace'}</span>
                <button
                  class="btn-icon sm"
                  type="button"
                  title="Copy {isJson ? 'JSON' : 'trace'}"
                  aria-label="Copy {isJson ? 'JSON' : 'trace'}"
                  onclick={() => void copyContent(entry.details || '', isJson ? 'JSON' : 'trace')}
                >
                  <Icon name="copy" size={12} />
                </button>
              </div>
              <pre class="details">{formatDetails(entry, isJson)}</pre>
            </div>
          {/if}
        </div>
      {/each}
    {/if}
  </div>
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
    border-color: var(--accent-border);
    color: var(--accent);
  }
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
  .log-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .entry {
    padding: 5px 14px;
    border-bottom: 1px solid var(--border);
    content-visibility: auto;
    contain-intrinsic-size: 0 30px;
  }
  .entry:hover {
    background: var(--surface-hover);
  }
  .entry.is-expanded {
    background: var(--surface);
  }
  .entry.is-expanded .row-hover-actions,
  .entry:hover .row-hover-actions,
  .entry:focus-within .row-hover-actions {
    opacity: 1;
    pointer-events: auto;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 22px;
  }
  .ts {
    width: 72px;
    font-size: 0.7857rem;
    flex: none;
  }
  .src {
    width: 84px;
    font-size: 0.8571rem;
    flex: none;
    color: var(--text-2);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .lvl {
    width: 58px;
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .lvl-err {
    color: var(--red);
  }
  .lvl-warn {
    color: var(--accent);
  }
  .lvl-ok {
    color: var(--teal);
  }
  .msg {
    flex: 1;
    min-width: 0;
    font-size: 0.8571rem;
    word-break: break-word;
  }
  .details-wrap {
    margin: 6px 0 2px;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
  }
  .details-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    font-size: 0.7857rem;
  }
  .details {
    margin: 0;
    padding: 10px 12px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    overflow-x: auto;
    white-space: pre-wrap;
    color: var(--text-2);
  }
  .skel-ts {
    height: 12px;
    width: 64px;
    flex: none;
  }
  .skel-src {
    height: 12px;
    width: 72px;
    flex: none;
  }
  .skel-lvl {
    height: 12px;
    width: 44px;
    flex: none;
  }
  .skel-msg {
    height: 12px;
    flex: 1;
  }
  .grouped-active {
    background: var(--surface-2);
    border-color: var(--accent);
    color: var(--accent);
  }
  .field-chips {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 4px;
    max-width: 340px;
    overflow: hidden;
  }
  .field-chip {
    font-size: 0.7857rem;
    padding: 0 5px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--muted);
    max-width: 140px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
