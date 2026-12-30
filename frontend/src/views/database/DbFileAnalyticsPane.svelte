<script lang="ts">
  import { onDestroy } from 'svelte';
  import { UiButton, UiCodeEditor, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { databaseApi, type AnalyticsSourceSummary, type FileAnalyticsResult } from '../../modules/database/api';
  import DbFileAnalyticsTable from './DbFileAnalyticsTable.svelte';
  import { formatAnalyticsCSV, formatAnalyticsJSON } from './fileAnalyticsExport';

  interface Props {
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { onLog }: Props = $props();

  interface SourceRow {
    id: number;
    table: string;
    path: string;
    format: 'auto' | 'csv' | 'jsonl' | 'redis_jsonl' | 'parquet';
  }

  const formatItems: UiSelectItem[] = [
    { value: 'auto', label: 'Auto' },
    { value: 'csv', label: 'CSV' },
    { value: 'jsonl', label: 'JSONL' },
    { value: 'redis_jsonl', label: 'Redis JSONL' },
    { value: 'parquet', label: 'Parquet' },
  ];

  const modeItems: UiSelectItem[] = [
    { value: 'auto', label: 'Auto (vtab)' },
    { value: 'vtab', label: 'Zero-copy vtab' },
    { value: 'ingest', label: 'Ingest / Spill' },
  ];

  let nextId = 2;
  let reqSeq = 0;
  let activeQueryId = '';
  let sources = $state<SourceRow[]>([{ id: 1, table: 'data', path: '', format: 'auto' }]);
  let engineMode = $state<'auto' | 'vtab' | 'ingest'>('auto');
  let sql = $state('SELECT * FROM data LIMIT 50');
  let maxRows = $state(500);
  let timeoutSec = $state(15);
  let busy = $state(false);
  let errMsg = $state('');
  let inspected = $state.raw<Record<number, AnalyticsSourceSummary>>({});
  let result = $state.raw<FileAnalyticsResult | null>(null);

  onDestroy(() => {
    if (activeQueryId) {
      const qid = activeQueryId;
      activeQueryId = '';
      void databaseApi.cancelFileAnalyticsQuery(qid).catch(() => false);
    }
  });

  function addSource() {
    if (sources.length >= 8) return;
    sources = [...sources, { id: nextId++, table: `t${sources.length + 1}`, path: '', format: 'auto' }];
  }

  function removeSource(id: number) {
    if (sources.length <= 1) return;
    sources = sources.filter((s) => s.id !== id);
  }

  async function pickSourceFile(row: SourceRow) {
    try {
      const picked = await coreApi.pickFile(
        'Select analytics file',
        'CSV / JSONL / Parquet',
        '*.csv;*.jsonl;*.ndjson;*.json;*.parquet',
      );
      if (!picked) return;
      sources = sources.map((s) => (s.id === row.id ? { ...s, path: picked } : s));
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function inspectRow(row: SourceRow) {
    if (!row.path.trim()) return;
    const seq = ++reqSeq;
    errMsg = '';
    try {
      const info = await databaseApi.inspectAnalyticsFile(row.path.trim(), row.format);
      if (seq !== reqSeq) return;
      inspected = { ...inspected, [row.id]: info };
      onLog?.('db', 'info', `Inspected ${info.format}: ${info.rowCount} rows, ${info.columns.length} columns`);
    } catch (err) {
      if (seq === reqSeq) errMsg = String(err);
    }
  }

  function buildAnalyticsRequest(queryId?: string) {
    const valid = sources.filter((s) => s.path.trim() !== '');
    const rowCap = Math.max(1, Math.min(5000, Math.round(Number(maxRows) || 500)));
    const timeCap = Math.max(1, Math.min(60, Math.round(Number(timeoutSec) || 15)));
    return {
      queryId,
      sources: valid.map((s) => ({
        table: s.table.trim() || 'data',
        path: s.path.trim(),
        format: s.format,
      })),
      sql: sql.trim(),
      maxRows: rowCap,
      timeoutSec: timeCap,
      mode: engineMode,
    };
  }

  function cancelQuery() {
    const qid = activeQueryId;
    activeQueryId = '';
    reqSeq++;
    busy = false;
    if (qid) void databaseApi.cancelFileAnalyticsQuery(qid).catch(() => false);
    onLog?.('db', 'info', 'Cancelled file analytics query');
  }

  async function runQuery() {
    const valid = sources.filter((s) => s.path.trim() !== '');
    if (valid.length === 0 || !sql.trim() || busy) return;
    const seq = ++reqSeq;
    const qid = `fa-${Date.now()}-${seq}`;
    activeQueryId = qid;
    busy = true;
    errMsg = '';
    try {
      const res = await databaseApi.runFileAnalyticsQuery(buildAnalyticsRequest(qid));
      if (seq !== reqSeq) return;
      result = res;
      onLog?.(
        'db',
        'ok',
        `File analytics (${res.engineMode || 'vtab'}) returned ${res.rowCount} row(s) in ${res.durationMs} ms`,
      );
    } catch (err) {
      if (seq === reqSeq) errMsg = String(err);
    } finally {
      if (activeQueryId === qid) activeQueryId = '';
      if (seq === reqSeq) busy = false;
    }
  }

  async function exportResult(fmt: 'csv' | 'json') {
    if (!result) return;
    try {
      const content = fmt === 'csv' ? formatAnalyticsCSV(result) : formatAnalyticsJSON(result);
      const saved = await coreApi.saveFileWithDialog(
        `Export analytics ${fmt.toUpperCase()}`,
        `analytics-result.${fmt}`,
        fmt.toUpperCase(),
        `*.${fmt}`,
        content,
      );
      if (saved) onLog?.('db', 'ok', `Exported analytics ${fmt.toUpperCase()} to ${saved}`);
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function exportStreamingFile(fmt: 'ndjson' | 'parquet') {
    const valid = sources.filter((s) => s.path.trim() !== '');
    if (valid.length === 0 || !sql.trim() || busy) return;
    errMsg = '';
    busy = true;
    try {
      const ext = fmt === 'ndjson' ? 'ndjson' : 'parquet';
      const outPath = await coreApi.pickSavePath(`Export analytics ${fmt.toUpperCase()}`, `analytics-result.${ext}`);
      if (!outPath) return;
      const req = buildAnalyticsRequest();
      const exp =
        fmt === 'ndjson'
          ? await databaseApi.exportFileAnalyticsNDJSON(req, outPath)
          : await databaseApi.exportFileAnalyticsParquet(req, outPath);
      onLog?.('db', 'ok', `Exported ${exp.rowCount} row(s) to ${exp.path} (${exp.format})`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }
</script>

<div class="fa-root" aria-label="Pure-Go local file SQL analytics">
  <div class="fa-sources">
    <div class="fa-head">
      <span class="fa-title">Local File SQL Analytics</span>
      <span class="mono muted fa-hint">Pure-Go SQLite · Zero-copy vtab · Read-only</span>
      <UiSelect
        compact
        ariaLabel="Analytics engine mode"
        items={modeItems}
        value={engineMode}
        onValueChange={(v) => (engineMode = v as 'auto' | 'vtab' | 'ingest')}
        className="fa-mode"
      />
      <label class="fa-lim mono muted">
        Rows
        <input
          class="ui-input mono fa-num"
          type="number"
          min="1"
          max="5000"
          bind:value={maxRows}
          aria-label="Max rows"
        />
      </label>
      <label class="fa-lim mono muted">
        Timeout (s)
        <input
          class="ui-input mono fa-num"
          type="number"
          min="1"
          max="60"
          bind:value={timeoutSec}
          aria-label="Timeout seconds"
        />
      </label>
      <UiButton size="sm" variant="ghost" icon="plus" disabled={sources.length >= 8} onclick={addSource}>
        Add file
      </UiButton>
      {#if busy}
        <UiButton size="sm" variant="default" onclick={cancelQuery}>Cancel</UiButton>
      {:else}
        <UiButton size="sm" variant="primary" icon="play" disabled={!sql.trim()} onclick={() => void runQuery()}>
          Run SQL
        </UiButton>
      {/if}
    </div>

    {#each sources as row (row.id)}
      <div class="fa-src-row">
        <input
          class="ui-input mono fa-alias"
          type="text"
          aria-label="Table alias"
          bind:value={row.table}
          placeholder="alias"
        />
        <input
          class="ui-input mono fa-path"
          type="text"
          aria-label="Local file path"
          bind:value={row.path}
          placeholder="C:\dumps\users.csv, events.parquet, or redis-snapshot.jsonl"
        />
        <UiSelect
          compact
          ariaLabel="File format"
          items={formatItems}
          value={row.format}
          onValueChange={(v) => (row.format = v as SourceRow['format'])}
          className="fa-fmt"
        />
        <UiButton size="sm" variant="ghost" onclick={() => void pickSourceFile(row)}>Browse</UiButton>
        <UiButton size="sm" variant="default" disabled={!row.path.trim()} onclick={() => void inspectRow(row)}>
          Inspect
        </UiButton>
        {#if sources.length > 1}
          <UiButton
            size="sm"
            variant="icon"
            icon="close"
            ariaLabel="Remove file"
            onclick={() => removeSource(row.id)}
          />
        {/if}
      </div>
      {#if inspected[row.id]}
        <div class="fa-schema mono muted">
          {inspected[row.id].format} · {inspected[row.id].rowCount} rows · cols: {inspected[row.id].columns.join(', ')}
        </div>
      {/if}
    {/each}
  </div>

  <div class="fa-editor">
    <UiCodeEditor ariaLabel="File analytics SQL query" bind:value={sql} lang="sql" minHeight="84px" />
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  <DbFileAnalyticsTable
    {result}
    {busy}
    onExportClient={(fmt) => void exportResult(fmt)}
    onExportStream={(fmt) => void exportStreamingFile(fmt)}
  />
</div>

<style>
  .fa-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    overflow: hidden;
    background: var(--bg);
    gap: 6px;
    padding: 8px 10px;
  }
  .fa-sources {
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex: none;
  }
  .fa-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .fa-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
  }
  .fa-hint {
    font-size: 0.7143rem;
    margin-right: auto;
  }
  .fa-src-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .fa-alias {
    width: 110px;
    flex: none;
  }
  .fa-path {
    flex: 1;
    min-width: 160px;
  }
  :global(.fa-fmt) {
    width: 120px;
    flex: none;
  }
  :global(.fa-mode) {
    width: 136px;
    flex: none;
  }
  .fa-lim {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7143rem;
  }
  .fa-num {
    width: 64px;
    height: var(--input-h-sm);
    padding: 0 6px;
  }
  .fa-schema {
    font-size: 0.7143rem;
    padding: 0 2px;
  }
  .fa-editor {
    height: 92px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: hidden;
    flex: none;
  }
</style>
