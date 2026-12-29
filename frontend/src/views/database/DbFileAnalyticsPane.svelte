<script lang="ts">
  import { UiButton, UiCodeEditor, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { databaseApi, type AnalyticsSourceSummary, type FileAnalyticsResult } from '../../modules/database/api';
  import { formatAnalyticsCSV, formatAnalyticsJSON } from './fileAnalyticsExport';

  interface Props {
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { onLog }: Props = $props();

  interface SourceRow {
    id: number;
    table: string;
    path: string;
    format: 'auto' | 'csv' | 'jsonl' | 'redis_jsonl';
  }

  const formatItems: UiSelectItem[] = [
    { value: 'auto', label: 'Auto' },
    { value: 'csv', label: 'CSV' },
    { value: 'jsonl', label: 'JSONL' },
    { value: 'redis_jsonl', label: 'Redis JSONL' },
  ];

  let nextId = 2;
  let reqSeq = 0;
  let sources = $state<SourceRow[]>([{ id: 1, table: 'data', path: '', format: 'auto' }]);
  let sql = $state('SELECT * FROM data LIMIT 50');
  let maxRows = $state(500);
  let timeoutSec = $state(15);
  let busy = $state(false);
  let errMsg = $state('');
  let inspected = $state.raw<Record<number, AnalyticsSourceSummary>>({});
  let result = $state.raw<FileAnalyticsResult | null>(null);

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
      const picked = await coreApi.pickFile('Select analytics file', 'CSV / JSONL', '*.csv;*.jsonl;*.ndjson;*.json');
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

  function cancelQuery() {
    reqSeq++;
    busy = false;
    onLog?.('db', 'info', 'Cancelled file analytics query');
  }

  async function runQuery() {
    const valid = sources.filter((s) => s.path.trim() !== '');
    if (valid.length === 0 || !sql.trim() || busy) return;
    const seq = ++reqSeq;
    const rowCap = Math.max(1, Math.min(5000, Math.round(Number(maxRows) || 500)));
    const timeCap = Math.max(1, Math.min(60, Math.round(Number(timeoutSec) || 15)));
    busy = true;
    errMsg = '';
    try {
      const res = await databaseApi.runFileAnalyticsQuery({
        sources: valid.map((s) => ({
          table: s.table.trim() || 'data',
          path: s.path.trim(),
          format: s.format,
        })),
        sql: sql.trim(),
        maxRows: rowCap,
        timeoutSec: timeCap,
      });
      if (seq !== reqSeq) return;
      result = res;
      onLog?.('db', 'ok', `File analytics returned ${res.rowCount} row(s) in ${res.durationMs} ms`);
    } catch (err) {
      if (seq === reqSeq) errMsg = String(err);
    } finally {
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

  function formatCell(v: unknown): string {
    if (v === null || v === undefined) return 'NULL';
    if (typeof v === 'object') return JSON.stringify(v);
    return String(v);
  }
</script>

<div class="fa-root" aria-label="Pure-Go local file SQL analytics">
  <div class="fa-sources">
    <div class="fa-head">
      <span class="fa-title">Local File SQL Analytics</span>
      <span class="mono muted fa-hint">Pure-Go SQLite · Read-only · 64 MiB cap</span>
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
          placeholder="C:\dumps\users.csv or redis-snapshot.jsonl (no UNC/traversal)"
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

  <div class="fa-results">
    {#if !result}
      <UiEmptyState
        centered
        icon="table"
        title="Join local CSV, JSONL, and Redis snapshots"
        description="Mount exported files as temporary tables and run read-only SELECT/WITH queries without Docker or DuckDB."
      />
    {:else}
      <div class="fa-meta-bar mono muted">
        <span>{result.rowCount} row(s){result.truncated ? ' (truncated)' : ''} · {result.durationMs} ms</span>
        <div class="row-gap-sm">
          <UiButton size="sm" variant="ghost" onclick={() => void exportResult('csv')}>Export CSV</UiButton>
          <UiButton size="sm" variant="ghost" onclick={() => void exportResult('json')}>Export JSON</UiButton>
        </div>
      </div>
      <div class="fa-table-wrap">
        <table class="fa-table mono">
          <thead>
            <tr>
              {#each result.columns as col (col)}
                <th>{col}</th>
              {/each}
            </tr>
          </thead>
          <tbody>
            {#each result.rows as r, ri (ri)}
              <tr>
                {#each r as cell, ci (ci)}
                  <td>{formatCell(cell)}</td>
                {/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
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
  .fa-meta-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 0.7143rem;
    padding: 3px 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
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
  .fa-results {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: hidden;
  }
  .fa-table-wrap {
    flex: 1;
    overflow: auto;
  }
  .fa-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.7857rem;
  }
  .fa-table th,
  .fa-table td {
    text-align: left;
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
  }
  .fa-table th {
    position: sticky;
    top: 0;
    background: var(--surface);
    color: var(--text-2);
    font-weight: 600;
  }
</style>
