<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { FileAnalyticsResult } from '../../modules/database/api';

  interface Props {
    result: FileAnalyticsResult | null;
    busy: boolean;
    onExportClient: (fmt: 'csv' | 'json') => void;
    onExportStream: (fmt: 'ndjson' | 'parquet') => void;
  }

  let { result, busy, onExportClient, onExportStream }: Props = $props();

  function formatCell(v: unknown): string {
    if (v === null || v === undefined) return 'NULL';
    if (typeof v === 'object') return JSON.stringify(v);
    return String(v);
  }
</script>

<div class="fa-results">
  {#if !result}
    <UiEmptyState
      centered
      icon="table"
      title="Join local CSV, JSONL, Parquet, and Redis snapshots"
      description="Mount exported files as temporary tables and run read-only SELECT/WITH queries without Docker or DuckDB."
    />
  {:else}
    <div class="fa-meta-bar mono muted">
      <span>{result.rowCount} row(s){result.truncated ? ' (truncated)' : ''} · {result.durationMs} ms</span>
      <div class="row-gap-sm">
        <UiButton size="sm" variant="ghost" onclick={() => onExportClient('csv')}>Export CSV</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => onExportClient('json')}>Export JSON</UiButton>
        <UiButton size="sm" variant="ghost" disabled={busy} onclick={() => onExportStream('ndjson')}>NDJSON</UiButton>
        <UiButton size="sm" variant="ghost" disabled={busy} onclick={() => onExportStream('parquet')}>
          Parquet
        </UiButton>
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

<style>
  .fa-results {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: hidden;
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
