<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import { coreApi } from '../lib/coreApi';
  import { logsApi } from '../modules/logs/api';
  import { cachedFetch } from '../lib/ttlCache';
  import { copyText } from '../lib/ui';
  import type { LogEntry } from '../lib/types';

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

  onMount(() => {
    void refreshFiles(false);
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

<div class="page-head">
  <div>
    <h1>Logs</h1>
    <p class="page-sub">
      Searchable multi-source viewer with optional regex filter, JSON pretty-print, and folded stack traces.
    </p>
  </div>
  <div class="actions">
    <button
      class="btn {mode === 'buffer' ? 'btn-primary' : ''}"
      type="button"
      aria-pressed={mode === 'buffer'}
      onclick={switchToBuffer}
    >
      App events
    </button>
    <button
      class="btn {mode === 'file' ? 'btn-primary' : ''}"
      type="button"
      aria-pressed={mode === 'file'}
      onclick={switchToFile}
    >
      Log file
    </button>
    {#if mode === 'buffer'}
      <button class="btn" type="button" aria-pressed={paused} onclick={togglePause}>
        {paused ? 'Resume' : 'Pause'}
      </button>
    {:else}
      <button class="btn" type="button" disabled={loadingFile} onclick={refreshCurrent}>Refresh</button>
    {/if}
    <button
      class="btn"
      type="button"
      disabled={displayedRows.length === 0}
      onclick={() =>
        void copyContent(
          displayedRows.map((r) => formatEntry(r.entry)).join('\n'),
          `${displayedRows.length} line${displayedRows.length === 1 ? '' : 's'}`,
        )}
    >
      Copy visible
    </button>
    <button class="btn" type="button" disabled={displayedRows.length === 0} onclick={() => void exportVisibleLogs()}>
      Export
    </button>
    {#if mode === 'buffer'}
      <button class="btn" type="button" disabled={liveLogs.length === 0} onclick={() => (confirmClear = true)}>
        Clear buffer
      </button>
    {/if}
  </div>
</div>

<div class="filter-bar">
  {#if mode === 'buffer'}
    <select aria-label="Filter by source" bind:value={source}>
      <option value="all">All sources</option>
      {#each availableSources as src (src)}
        <option value={src}>{src}</option>
      {/each}
    </select>
  {:else}
    <select aria-label="Select log file" bind:value={selectedFile} onchange={() => void loadFile(false)}>
      {#if files.length === 0}
        <option value="">No log files yet</option>
      {/if}
      {#each files as f (f)}
        <option value={f} title={f}>{fileBasename(f)}</option>
      {/each}
    </select>
    <select aria-label="Select log parser" bind:value={selectedParser} onchange={() => void loadFile(false)}>
      {#each parsers as p (p)}
        <option value={p}>{p} parser</option>
      {/each}
    </select>
    <select aria-label="Log line limit" bind:value={lineCap} onchange={() => void loadFile(false)}>
      <option value={100}>100 lines</option>
      <option value={300}>300 lines</option>
      <option value={1000}>1000 lines</option>
    </select>
    <label class="toggle-chip" title="Refresh log file every 3 seconds">
      <input type="checkbox" bind:checked={autoTail} disabled={!selectedFile} />
      <span>Auto-tail</span>
    </label>
    <button
      class="btn btn-sm {watchedFile === selectedFile && selectedFile ? 'btn-primary' : ''}"
      type="button"
      disabled={!selectedFile}
      onclick={() => void toggleBackendWatch()}
    >
      {watchedFile === selectedFile && selectedFile ? 'Stop stream' : 'Stream live'}
    </button>
  {/if}
  <select aria-label="Filter by level" bind:value={level}>
    <option value="all">All levels</option>
    <option value="err">error</option>
    <option value="warn">warn</option>
    <option value="ok">ok</option>
    <option value="info">info</option>
    <option value="debug">debug</option>
  </select>
  <label class="toggle-chip" title="Include higher-severity levels (e.g. warn shows warn + error)">
    <input type="checkbox" bind:checked={minLevelMode} disabled={level === 'all'} />
    <span>&ge; level</span>
  </label>
  <div class="search-wrap">
    <input
      bind:this={searchEl}
      type="text"
      aria-label="Search logs"
      placeholder={useRegex ? 'Regex filter (e.g. port|FATAL)' : 'Search logs… (Ctrl+F)'}
      bind:value={search}
      oninput={onSearchInput}
    />
    {#if search}
      <button class="search-clear" type="button" aria-label="Clear search" onclick={clearSearch}>
        <Icon name="close" size={12} />
      </button>
    {/if}
  </div>
  <label class="toggle-chip" title="Toggle regular expression matching">
    <input type="checkbox" bind:checked={useRegex} />
    <span>Regex</span>
  </label>
</div>

{#if compiledFilter.regexTooLong}
  <div class="filter-note" role="alert">Regex exceeds 256 characters — falling back to plain substring match.</div>
{:else if compiledFilter.invalidRegex}
  <div class="filter-note" role="alert">
    Invalid regex{compiledFilter.regexErr ? ` (${compiledFilter.regexErr})` : ''} — falling back to plain substring match.
  </div>
{/if}
{#if mode === 'file' && listErr}
  <div class="err-box" role="alert">Failed to list log files: {listErr}</div>
{/if}
{#if mode === 'file' && tailErr}
  <div class="err-box" role="alert">{tailErr}</div>
{/if}

<div class="panel logs-panel">
  <div class="panel-head">
    <span class="head-title" title={mode === 'file' ? selectedFile : ''}>
      {mode === 'file' ? (selectedFile ? fileBasename(selectedFile) : 'Select log file') : 'App events stream'}
    </span>
    <div class="actions">
      {#if copyHint}
        <span class="mono muted" role="status" style="font-size:0.8571rem;">{copyHint}</span>
      {/if}
      {#if mode === 'buffer' && paused}
        <span class="badge warn">Paused</span>
      {/if}
      {#if levelCounts.err > 0}
        <button class="badge red" type="button" onclick={() => (level = level === 'err' ? 'all' : 'err')}>
          {levelCounts.err} err
        </button>
      {/if}
      {#if levelCounts.warn > 0}
        <button class="badge warn" type="button" onclick={() => (level = level === 'warn' ? 'all' : 'warn')}>
          {levelCounts.warn} warn
        </button>
      {/if}
      <button class="btn btn-sm" type="button" onclick={() => scrollLogs('top')}>Top</button>
      <button class="btn btn-sm" type="button" onclick={() => scrollLogs('bottom')}>Bottom</button>
      <span class="mono muted" style="font-size:0.8571rem;">{displayedRows.length} / {baseEntries.length} lines</span>
    </div>
  </div>
  <div class="log-list" bind:this={logListEl}>
    {#if mode === 'file' && loadingFile}
      {#each [1, 2, 3, 4, 5, 6] as n (n)}
        <div class="entry">
          <div class="row">
            <div class="skel" style="height:12px;width:64px;flex:none;"></div>
            <div class="skel" style="height:12px;width:72px;flex:none;"></div>
            <div class="skel" style="height:16px;width:44px;flex:none;"></div>
            <div class="skel" style="height:12px;flex:1;"></div>
          </div>
        </div>
      {/each}
    {:else if displayedRows.length === 0}
      <div class="empty-state">
        <p>
          {hasActiveFilter
            ? 'No log lines match the active filters.'
            : mode === 'file'
              ? files.length === 0
                ? 'No log files found yet.'
                : 'No lines in the selected log file.'
              : 'No app events recorded yet.'}
        </p>
        <div class="actions">
          {#if hasActiveFilter}
            <button class="btn btn-sm" type="button" onclick={clearFilters}>Clear filters</button>
          {/if}
          {#if mode === 'file'}
            <button class="btn btn-sm" type="button" onclick={switchToBuffer}>View app events</button>
          {/if}
        </div>
      </div>
    {:else}
      {#each displayedRows as { entry, key } (key)}
        {@const isExpanded = expandedKey === key}
        {@const isJson = entry.details ? (isExpanded ? isJsonDetails(entry) : looksLikeJson(entry.details)) : false}
        <div class="entry">
          <div class="row">
            <span class="mono muted ts">{entry.ts}</span>
            <span class="mono src">{entry.source}</span>
            <span
              class="badge {entry.level === 'err'
                ? 'red'
                : entry.level === 'warn'
                  ? 'warn'
                  : entry.level === 'ok'
                    ? 'ok'
                    : 'off'}"
            >
              {entry.level}
            </span>
            <span class="mono msg">{entry.message}</span>
            <div class="row-btns">
              <button
                class="btn btn-sm"
                type="button"
                aria-label="Copy log line"
                onclick={() => void copyContent(formatEntry(entry), 'line')}
              >
                Copy
              </button>
              {#if entry.details}
                <button
                  class="btn btn-sm"
                  type="button"
                  aria-expanded={isExpanded}
                  onclick={() => (expandedKey = isExpanded ? null : key)}
                >
                  {isExpanded ? (isJson ? 'Hide JSON' : 'Hide trace') : isJson ? 'JSON' : 'Trace'}
                </button>
              {/if}
            </div>
          </div>
          {#if entry.details && isExpanded}
            <div class="details-wrap">
              <div class="details-head">
                <span class="mono muted">{isJson ? 'JSON payload' : 'Stack trace / details'}</span>
                <button
                  class="btn btn-sm"
                  type="button"
                  onclick={() => void copyContent(entry.details || '', isJson ? 'JSON' : 'trace')}
                >
                  Copy trace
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
  .filter-bar {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
  }
  .filter-bar select,
  .filter-bar input[type='text'] {
    padding: 8px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    flex: 1;
    min-width: 180px;
  }
  .search-wrap input {
    width: 100%;
    padding-right: 30px;
  }
  .search-clear {
    position: absolute;
    right: 6px;
    width: 22px;
    height: 22px;
    border-radius: 4px;
    color: var(--muted);
    display: grid;
    place-items: center;
    font-size: 1.0714rem;
    line-height: 1;
  }
  .search-clear:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .toggle-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 0 10px;
    height: 34px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text-2);
    font-size: 0.9286rem;
    cursor: pointer;
  }
  .filter-note {
    font-size: 0.8571rem;
    color: var(--banner-warn-fg);
  }
  .err-box {
    padding: 10px 14px;
    border-radius: 5px;
    background: var(--red-bg);
    color: var(--red);
    border: 1px solid var(--red-border);
    font-size: 0.9286rem;
  }
  .logs-panel {
    flex: 1;
    min-height: 180px;
  }
  .head-title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .log-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .entry {
    padding: var(--list-row-pad);
    border-bottom: 1px solid var(--border);
    content-visibility: auto;
    contain-intrinsic-size: 0 36px;
  }
  .entry:last-child {
    border-bottom: none;
  }
  .row {
    display: flex;
    align-items: center;
    gap: var(--control-gap);
  }
  .row-btns {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
  .ts {
    width: 74px;
    flex: none;
  }
  .src {
    width: 84px;
    flex: none;
    color: var(--text-2);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .msg {
    flex: 1;
    min-width: 0;
    word-break: break-word;
  }
  .details-wrap {
    margin: var(--row-pad-y) 0 2px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: 4px;
    overflow: hidden;
  }
  .details-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 10px;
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
</style>
