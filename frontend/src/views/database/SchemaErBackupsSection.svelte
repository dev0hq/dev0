<script lang="ts">
  import { copyText } from '../../lib/ui';
  import type { BackupInfo, DBConnection, ERDiagram, SchemaDiff } from '../../lib/types';

  interface Props {
    active: DBConnection | null;
    diffTargetConns: DBConnection[];
    diffTargetId: string;
    diffResult: SchemaDiff | null;
    erDiagram: ERDiagram | null;
    backups: BackupInfo[];
    onDiffTargetChange: (id: string) => void;
    onRunDiff: () => void;
    onLoadER: () => void;
    onRestoreBackup: (b: BackupInfo) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    active,
    diffTargetConns,
    diffTargetId,
    diffResult,
    erDiagram,
    backups,
    onDiffTargetChange,
    onRunDiff,
    onLoadER,
    onRestoreBackup,
    onLog,
  }: Props = $props();
</script>

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>Schema diff & ER diagram</span>
      <button class="btn btn-sm" type="button" disabled={!active} onclick={onLoadER}>Generate ER</button>
    </div>
    <div class="panel-body stack">
      <div class="inline">
        <select style="flex:1;" value={diffTargetId} onchange={(e) => onDiffTargetChange((e.currentTarget as HTMLSelectElement).value)}>
          <option value="">Select target connection</option>
          {#each diffTargetConns as c (c.id)}
            <option value={c.id}>{c.label}</option>
          {/each}
        </select>
        <button class="btn btn-sm btn-primary" type="button" disabled={!active || !diffTargetId} onclick={onRunDiff}>Compare</button>
      </div>
      {#if diffResult}
        <pre class="sql">{diffResult.patchPreview}</pre>
      {/if}
      {#if erDiagram}
        <div class="er-grid">
          {#each erDiagram.tables as t (t.name)}
            <div class="er-card">
              <strong class="mono">{t.name}</strong>
              {#each t.columns as col (col.name)}
                <div class="mono muted" style="font-size:12px;">{col.primaryKey ? 'PK ' : ''}{col.name}: {col.type}</div>
              {/each}
            </div>
          {/each}
        </div>
        {#if erDiagram.edges.length > 0}
          <div class="mono muted" style="font-size:12px;">
            Relations: {erDiagram.edges.map((e) => `${e.fromTable}.${e.fromColumn} → ${e.toTable}.${e.toColumn}`).join(' · ')}
          </div>
        {/if}
        <div class="inline">
          <button class="btn btn-sm" type="button" onclick={() => erDiagram && copyText(erDiagram.mermaid).then(() => onLog('db', 'ok', 'Copied Mermaid ER diagram'))}>Copy Mermaid</button>
        </div>
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head"><span>Local backups</span><span class="mono muted">{backups.length} files</span></div>
    <div class="panel-body stack">
      {#if backups.length === 0}
        <div class="muted">No backups yet. Click Snapshot on a SQLite connection to create one.</div>
      {:else}
        {#each backups as b (b.path)}
          <div class="row-card">
            <span class="mono">{b.name}</span>
            {#if active?.engine === 'sqlite'}
              <button class="btn btn-sm" type="button" onclick={() => onRestoreBackup(b)}>Restore</button>
            {/if}
          </div>
        {/each}
      {/if}
    </div>
  </section>
</div>

<style>
  .split-2 { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }
  .stack { display: flex; flex-direction: column; gap: 10px; }
  .inline { display: flex; gap: 8px; align-items: center; }
  .sql { margin: 0; padding: 10px 12px; background: var(--bg-deep); border: 1px solid var(--border); border-radius: 5px; font-family: var(--font-mono); font-size: 12px; white-space: pre-wrap; max-height: 220px; overflow: auto; }
  .row-card { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 8px 10px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); }
  .er-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(180px, 1fr)); gap: 8px; }
  .er-card { padding: 8px 10px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); }
  select { padding: 7px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px; }
  @media (max-width: 1040px) { .split-2 { grid-template-columns: 1fr; } }
</style>
