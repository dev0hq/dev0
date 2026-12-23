<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { DataDiffResult } from '../../lib/types';

  interface Props {
    diffResult: DataDiffResult;
    previewTab: 'changes' | 'sql';
    syncSqlText: string;
    onCopySql: () => void;
  }

  const MAX_PREVIEW_ROWS = 50;
  let { diffResult, previewTab, syncSqlText, onCopySql }: Props = $props();

  const fmtObj = (obj?: Record<string, unknown>) =>
    obj
      ? Object.entries(obj)
          .map(([k, v]) => `${k}=${v === null ? 'NULL' : String(v)}`)
          .join(', ')
      : '{}';
</script>

{#if previewTab === 'sql'}
  <div class="dd-sql-bar">
    <span class="sub-heading">Generated sync SQL ({diffResult.syncSql.length})</span>
    <UiButton size="sm" icon="copy" disabled={!syncSqlText} onclick={onCopySql}>Copy SQL</UiButton>
  </div>
  <pre class="sql-preview">{syncSqlText}</pre>
{:else}
  <div class="dd-changes">
    {#if diffResult.changedRows.length > 0}
      <div class="dd-section">
        <div class="dd-sec-head text-warn">Changed rows ({diffResult.changedRows.length})</div>
        {#each diffResult.changedRows.slice(0, MAX_PREVIEW_ROWS) as row, idx (`chg:${idx}`)}
          <div class="dd-row mono">
            <span class="dd-key">{fmtObj(row.key)}</span>
            <span class="muted">[{row.changedCols.join(', ')}]</span>
            <span>
              {row.changedCols
                .map((c) => `${c}: ${String(row.before[c] ?? 'NULL')} → ${String(row.after[c] ?? 'NULL')}`)
                .join(' · ')}
            </span>
          </div>
        {/each}
      </div>
    {/if}
    {#if diffResult.addedRows.length > 0}
      <div class="dd-section">
        <div class="dd-sec-head text-ok">Added rows ({diffResult.addedRows.length})</div>
        {#each diffResult.addedRows.slice(0, MAX_PREVIEW_ROWS) as row, idx (`add:${idx}`)}
          <div class="dd-row mono">{fmtObj(row)}</div>
        {/each}
      </div>
    {/if}
    {#if diffResult.removedRows.length > 0}
      <div class="dd-section">
        <div class="dd-sec-head text-err">Removed rows ({diffResult.removedRows.length})</div>
        {#each diffResult.removedRows.slice(0, MAX_PREVIEW_ROWS) as row, idx (`rem:${idx}`)}
          <div class="dd-row mono">{fmtObj(row)}</div>
        {/each}
      </div>
    {/if}
  </div>
{/if}

<style>
  .dd-sql-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .sub-heading {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .dd-changes {
    display: flex;
    flex-direction: column;
  }
  .dd-section {
    border-bottom: 1px solid var(--border);
  }
  .dd-sec-head {
    padding: 7px 14px;
    font-size: 0.8571rem;
    font-weight: 600;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  .text-ok {
    color: var(--teal);
  }
  .dd-row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 6px 14px;
    font-size: 0.7857rem;
    color: var(--text-2);
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  .dd-row:last-child {
    border-bottom: none;
  }
  .dd-key {
    color: var(--text);
    font-weight: 600;
  }
  .sql-preview {
    margin: 0;
    padding: 10px 14px;
    background: var(--bg-deep);
    border-bottom: 1px solid var(--border);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    overflow: auto;
  }
</style>
