<script lang="ts">
  import { UiButton, UiCodeEditor, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { databaseApi, type AnalyticsSourceSummary, type FileAnalyticsResult } from '../../modules/database/api';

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
  let sources = $state<SourceRow[]>([{ id: 1, table: 'data', path: '', format: 'auto' }]);
  let sql = $state('SELECT * FROM data LIMIT 50');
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

  async function inspectRow(row: SourceRow) {
    if (!row.path.trim()) return;
    errMsg = '';
    try {
      const info = await databaseApi.inspectAnalyticsFile(row.path.trim(), row.format);
      inspected = { ...inspected, [row.id]: info };
      onLog?.('db', 'info', `Inspected ${info.format}: ${info.rowCount} rows, ${info.columns.length} columns`);
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function runQuery() {
    const valid = sources.filter((s) => s.path.trim() !== '');
    if (valid.length === 0 || !sql.trim() || busy) return;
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
        maxRows: 500,
        timeoutSec: 15,
      });
      result = res;
      onLog?.('db', 'ok', `File analytics returned ${res.rowCount} row(s) in ${res.durationMs} ms`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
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
      <span class="mono muted fa-hint">Pure-Go SQLite in-memory · Read-only · No CGO/Docker · 64 MiB cap</span>
      <UiButton size="sm" variant="ghost" icon="plus" disabled={sources.length >= 8} onclick={addSource}>
        Add file
      </UiButton>
      <UiButton size="sm" variant="primary" icon="play" disabled={busy || !sql.trim()} onclick={() => void runQuery()}>
        Run SQL
      </UiButton>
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
      <div class="fa-meta mono muted">
        {result.rowCount} row(s){result.truncated ? ' (truncated)' : ''} · {result.durationMs} ms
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
  .fa-schema,
  .fa-meta {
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
