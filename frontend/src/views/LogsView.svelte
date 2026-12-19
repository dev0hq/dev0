<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { backend } from '../lib/backend';
  import type { LogEntry } from '../lib/types';

  interface Props {
    liveLogs: LogEntry[];
    onClear: () => void;
  }

  let { liveLogs, onClear }: Props = $props();
  let mode = $state<'buffer' | 'file'>('buffer');
  let source = $state('all');
  let level = $state('all');
  let search = $state('');
  let debouncedSearch = $state('');
  let useRegex = $state(false);
  let files = $state<string[]>([]);
  let parsers = $state<string[]>(['plain', 'nginx', 'laravel', 'json']);
  let selectedFile = $state('');
  let selectedParser = $state('plain');
  let fileEntries = $state<LogEntry[]>([]);
  let fileErr = $state('');
  let expandedKey = $state<string | null>(null);
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let loadFileSeq = 0;

  function onSearchInput() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      debouncedSearch = search;
      searchTimer = undefined;
    }, 180);
  }

  const MAX_REGEX_LEN = 256;

  const compiledFilter = $derived.by(() => {
    const q = debouncedSearch.trim();
    if (!q) return { q: '', lower: '', re: null as RegExp | null, invalidRegex: false, regexTooLong: false };
    if (!useRegex) return { q, lower: q.toLowerCase(), re: null as RegExp | null, invalidRegex: false, regexTooLong: false };
    if (q.length > MAX_REGEX_LEN) {
      return { q, lower: q.toLowerCase(), re: null as RegExp | null, invalidRegex: false, regexTooLong: true };
    }
    try {
      return { q, lower: q.toLowerCase(), re: new RegExp(q, 'i'), invalidRegex: false, regexTooLong: false };
    } catch {
      return { q, lower: q.toLowerCase(), re: null as RegExp | null, invalidRegex: true, regexTooLong: false };
    }
  });

  const displayed = $derived.by(() => {
    const base = mode === 'file' ? fileEntries : liveLogs;
    const { q, lower, re } = compiledFilter;
    return base.filter((e) => {
      if (mode === 'buffer' && source !== 'all' && e.source !== source) return false;
      if (level !== 'all' && e.level !== level) return false;
      if (q) {
        const text = e.raw || e.message;
        if (re) {
          if (!re.test(text)) return false;
        } else if (!text.toLowerCase().includes(lower)) {
          return false;
        }
      }
      return true;
    });
  });

  function switchToBuffer() {
    loadFileSeq++;
    mode = 'buffer';
    fileEntries = [];
    fileErr = '';
    expandedKey = null;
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
  }

  async function refreshFiles() {
    try {
      files = await backend.listLogFiles();
      parsers = await backend.listLogParsers();
      if (!selectedFile && files.length > 0) selectedFile = files[0];
    } catch (err) {
      fileErr = String(err);
    }
  }

  async function loadFile() {
    if (!selectedFile) return;
    const seq = ++loadFileSeq;
    const targetFile = selectedFile;
    const targetParser = selectedParser;
    mode = 'file';
    fileErr = '';
    expandedKey = null;
    try {
      const next = await backend.tailLogFile(targetFile, targetParser, 300);
      if (seq !== loadFileSeq || mode !== 'file') return;
      fileEntries = next;
    } catch (err) {
      if (seq !== loadFileSeq || mode !== 'file') return;
      fileEntries = [];
      fileErr = String(err);
    }
  }

  onMount(refreshFiles);
  onDestroy(() => {
    if (searchTimer) clearTimeout(searchTimer);
  });
</script>

<div class="page-head">
  <div>
    <h1>Logs</h1>
    <p class="page-sub">Searchable multi-source viewer with optional regex filter, JSON pretty-print, and folded stack traces.</p>
  </div>
  <div class="actions">
    <button class="btn {mode === 'buffer' ? 'btn-primary' : ''}" type="button" onclick={switchToBuffer}>App events</button>
    <button class="btn {mode === 'file' ? 'btn-primary' : ''}" type="button" onclick={loadFile}>Log file</button>
    <button class="btn" type="button" onclick={onClear}>Clear buffer</button>
  </div>
</div>

<div class="filter-bar">
  {#if mode === 'buffer'}
    <select bind:value={source}>
      <option value="all">All sources</option>
      <option value="app">app</option>
      <option value="config">config</option>
      <option value="services">services</option>
      <option value="sites">sites</option>
      <option value="ssh">ssh</option>
      <option value="tls">tls</option>
      <option value="backup">backup</option>
      <option value="reviews">reviews</option>
    </select>
  {:else}
    <select bind:value={selectedFile} onchange={loadFile}>
      {#if files.length === 0}
        <option value="">No log files yet</option>
      {/if}
      {#each files as f (f)}
        <option value={f}>{f}</option>
      {/each}
    </select>
    <select bind:value={selectedParser} onchange={loadFile}>
      {#each parsers as p (p)}
        <option value={p}>{p} parser</option>
      {/each}
    </select>
  {/if}
  <select bind:value={level}>
    <option value="all">All levels</option>
    <option value="err">error</option>
    <option value="warn">warn</option>
    <option value="ok">ok</option>
    <option value="info">info</option>
    <option value="debug">debug</option>
  </select>
  <input
    type="text"
    placeholder={useRegex ? 'Regex filter (e.g. port|FATAL)' : 'Search logs...'}
    style="flex:1;"
    bind:value={search}
    oninput={onSearchInput}
  />
  <label class="regex-toggle" title="Toggle regular expression matching">
    <input type="checkbox" bind:checked={useRegex} />
    <span>Regex</span>
  </label>
</div>

{#if compiledFilter.regexTooLong}
  <div class="filter-note">Regex exceeds 256 characters — falling back to plain substring match.</div>
{:else if compiledFilter.invalidRegex}
  <div class="filter-note">Invalid regex — falling back to plain substring match.</div>
{/if}
{#if mode === 'file' && fileErr}
  <div class="err-box">{fileErr}</div>
{/if}

<div class="panel">
  <div class="panel-head">
    <span>{mode === 'file' ? (selectedFile || 'Select log file') : 'Live event stream'}</span>
    <span class="mono muted">{displayed.length} lines</span>
  </div>
  <div class="log-list">
    {#if displayed.length === 0}
      <div class="empty-state">
        <p>{search || source !== 'all' || level !== 'all' ? 'No log lines match the active filters.' : mode === 'file' ? 'No log file loaded yet.' : 'No app events recorded yet.'}</p>
        <div class="actions">
          {#if search || source !== 'all' || level !== 'all'}
            <button class="btn btn-sm" type="button" onclick={clearFilters}>Clear filters</button>
          {/if}
          {#if mode === 'file'}
            <button class="btn btn-sm" type="button" onclick={switchToBuffer}>View live events</button>
          {/if}
        </div>
      </div>
    {:else}
      {#each displayed as entry, idx (`${idx}-${entry.id}-${entry.ts}`)}
        {@const rowKey = `${idx}-${entry.id}-${entry.ts}`}
        <div class="entry">
          <div class="row">
            <span class="mono muted ts">{entry.ts}</span>
            <span class="mono src">{entry.source}</span>
            <span class="badge {entry.level === 'err' ? 'red' : entry.level === 'warn' ? 'warn' : entry.level === 'ok' ? 'ok' : 'off'}">{entry.level}</span>
            <span class="mono msg">{entry.message}</span>
            {#if entry.details}
              <button class="btn btn-sm" type="button" onclick={() => (expandedKey = expandedKey === rowKey ? null : rowKey)}>
                {expandedKey === rowKey ? 'Hide trace' : 'Details'}
              </button>
            {/if}
          </div>
          {#if entry.details && expandedKey === rowKey}
            <pre class="details">{entry.details}</pre>
          {/if}
        </div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .filter-bar { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
  .filter-bar select, .filter-bar input[type='text'] {
    padding: 8px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px;
  }
  .regex-toggle { display: inline-flex; align-items: center; gap: 6px; padding: 0 10px; height: 34px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text-2); font-size: 13px; cursor: pointer; }
  .filter-note { font-size: 12px; color: var(--banner-warn-fg); }
  .err-box { padding: 10px 14px; border-radius: 5px; background: var(--red-bg); color: var(--red); border: 1px solid var(--red-border); font-size: 13px; }
  .log-list { max-height: 520px; overflow-y: auto; }
  .entry { padding: 8px 14px; border-bottom: 1px solid var(--border); }
  .entry:last-child { border-bottom: none; }
  .row { display: flex; align-items: center; gap: 10px; }
  .ts { width: 74px; flex: none; }
  .src { width: 84px; flex: none; color: var(--text-2); }
  .msg { flex: 1; word-break: break-word; }
  .details { margin: 8px 0 2px; padding: 10px 12px; background: var(--bg-deep); border: 1px solid var(--border); border-radius: 4px; font-family: var(--font-mono); font-size: 12px; overflow-x: auto; white-space: pre-wrap; color: var(--text-2); }
</style>
