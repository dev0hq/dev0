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
    diffing?: boolean;
    loadingER?: boolean;
    pruning?: boolean;
    onDiffTargetChange: (id: string) => void;
    onRunDiff: () => void;
    onLoadER: () => void;
    onRestoreBackup: (b: BackupInfo) => void;
    onRestoreSQL?: (b: BackupInfo) => void;
    onDeleteBackup?: (b: BackupInfo) => void;
    onPruneBackups: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    active,
    diffTargetConns,
    diffTargetId,
    diffResult,
    erDiagram,
    backups,
    diffing = false,
    loadingER = false,
    pruning = false,
    onDiffTargetChange,
    onRunDiff,
    onLoadER,
    onRestoreBackup,
    onRestoreSQL,
    onDeleteBackup,
    onPruneBackups,
    onLog,
  }: Props = $props();

  let matchActiveOnly = $state(false);

  function formatBytes(bytes: number): string {
    if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
    return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
  }

  function formatTimestamp(raw: string): string {
    if (!raw) return '';
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw;
    return d.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' });
  }

  function backupExtTag(name: string): { label: string; cls: string } {
    const lower = name.toLowerCase();
    if (lower.endsWith('.sqlite.bak') || lower.endsWith('.db.bak') || lower.endsWith('.sqlite3.bak')) {
      return { label: '.sqlite.bak', cls: 'ok' };
    }
    if (lower.endsWith('.sql') || lower.endsWith('.sql.gz')) {
      return { label: '.sql', cls: 'off' };
    }
    if (lower.endsWith('.bak')) {
      return { label: '.bak', cls: 'off' };
    }
    return { label: 'file', cls: 'off' };
  }

  function matchesActiveDB(b: BackupInfo, conn: DBConnection | null): boolean {
    if (!conn) return false;
    const hay = b.name.toLowerCase();
    const candidates: string[] = [];
    if (conn.label.trim()) {
      const slug = conn.label
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '');
      candidates.push(conn.label.trim().toLowerCase());
      if (slug) candidates.push(slug);
    }
    if (conn.databaseName.trim()) {
      candidates.push(conn.databaseName.trim().toLowerCase());
    }
    if (conn.filePath.trim()) {
      const base = conn.filePath.split(/[/\\]/).pop() ?? '';
      const stem = base.replace(/\.(sqlite3|sqlite|db)$/i, '').toLowerCase();
      if (stem) candidates.push(stem);
    }
    return candidates.some((c) => c.length >= 2 && hay.includes(c));
  }

  const visibleBackups = $derived.by(() => {
    if (!matchActiveOnly || !active) return backups;
    return backups.filter((b) => matchesActiveDB(b, active));
  });

  const schemasMatch = $derived(
    Boolean(
      diffResult &&
      diffResult.missingInTarget.length === 0 &&
      diffResult.missingInSource.length === 0 &&
      diffResult.columnDiffs.length === 0 &&
      !diffResult.patchPreview.trim(),
    ),
  );

  async function handleCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    if (ok) {
      onLog('db', 'ok', okMsg);
    } else {
      onLog('db', 'warn', 'Clipboard write failed — copy manually.');
    }
  }
</script>

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>Schema diff & ER diagram</span>
      <button class="btn btn-sm" type="button" disabled={!active || loadingER} onclick={onLoadER}>
        {loadingER ? 'Generating…' : 'Generate ER'}
      </button>
    </div>
    <div class="panel-body stack">
      <div class="inline">
        <select
          aria-label="Diff target connection"
          style="flex:1;min-width:0;"
          value={diffTargetId}
          onchange={(e) => onDiffTargetChange((e.currentTarget as HTMLSelectElement).value)}
        >
          <option value="">Select target connection</option>
          {#each diffTargetConns as c (c.id)}
            <option value={c.id}>{c.label}</option>
          {/each}
        </select>
        <button
          class="btn btn-sm btn-primary"
          type="button"
          disabled={!active || !diffTargetId || diffing}
          onclick={onRunDiff}
        >
          {diffing ? 'Comparing…' : 'Compare'}
        </button>
      </div>
      {#if diffing}
        <div class="skel block-skel"></div>
      {:else if diffResult}
        {#if schemasMatch}
          <div class="match-banner">
            <span class="badge ok">Schemas match</span>
            <span class="muted">No table or column differences detected.</span>
          </div>
        {:else}
          <div class="diff-summary">
            {#if diffResult.missingInTarget.length > 0}
              <div class="diff-group">
                <span class="badge warn">Missing in target ({diffResult.missingInTarget.length})</span>
                <div class="mono diff-items">{diffResult.missingInTarget.join(', ')}</div>
              </div>
            {/if}
            {#if diffResult.missingInSource.length > 0}
              <div class="diff-group">
                <span class="badge red">Missing in source ({diffResult.missingInSource.length})</span>
                <div class="mono diff-items">{diffResult.missingInSource.join(', ')}</div>
              </div>
            {/if}
            {#if diffResult.columnDiffs.length > 0}
              <div class="diff-group">
                <span class="badge off">Column diffs ({diffResult.columnDiffs.length})</span>
                <ul class="mono diff-list">
                  {#each diffResult.columnDiffs as item, idx (`${item}:${idx}`)}
                    <li>{item}</li>
                  {/each}
                </ul>
              </div>
            {/if}
          </div>
          {#if diffResult.patchPreview.trim()}
            <div class="inline" style="justify-content:space-between;">
              <span class="mono muted" style="font-size:0.8571rem;">Read-only patch preview</span>
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => diffResult && handleCopy(diffResult.patchPreview, 'Copied schema diff patch')}
              >
                Copy patch
              </button>
            </div>
            <pre class="sql">{diffResult.patchPreview}</pre>
          {/if}
        {/if}
      {/if}
      {#if loadingER}
        <div class="skel block-skel"></div>
      {:else if erDiagram}
        <div class="er-grid">
          {#each erDiagram.tables as t (t.name)}
            <div class="er-card">
              <strong class="mono">{t.name}</strong>
              {#each t.columns as col (col.name)}
                <div class="mono muted" style="font-size:0.8571rem;">
                  {col.primaryKey ? 'PK ' : ''}{col.name}: {col.type}
                </div>
              {/each}
            </div>
          {/each}
        </div>
        {#if erDiagram.edges.length > 0}
          <div class="mono muted" style="font-size:0.8571rem;overflow-wrap:anywhere;">
            Relations: {erDiagram.edges
              .map((e) => `${e.fromTable}.${e.fromColumn} -> ${e.toTable}.${e.toColumn}`)
              .join(' · ')}
          </div>
        {/if}
        <div class="inline">
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => erDiagram && handleCopy(erDiagram.mermaid, 'Copied Mermaid ER diagram')}
          >
            Copy Mermaid
          </button>
        </div>
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <span>Local backups ({visibleBackups.length}{matchActiveOnly ? ` / ${backups.length}` : ''})</span>
      <div class="inline">
        {#if active}
          <button
            class="btn btn-sm"
            class:btn-primary={matchActiveOnly}
            type="button"
            aria-pressed={matchActiveOnly}
            onclick={() => (matchActiveOnly = !matchActiveOnly)}
          >
            Active DB
          </button>
        {/if}
        <button class="btn btn-sm" type="button" disabled={backups.length === 0 || pruning} onclick={onPruneBackups}>
          {pruning ? 'Pruning…' : 'Prune old'}
        </button>
      </div>
    </div>
    <div class="panel-body stack">
      {#if backups.length === 0}
        <div class="muted">No backups yet. Click Snapshot on a SQLite connection to create one.</div>
      {:else if visibleBackups.length === 0}
        <div class="empty-state" style="padding:8px 0;">
          <p>No backups matched "{active?.label ?? ''}".</p>
          <button class="btn btn-sm" type="button" onclick={() => (matchActiveOnly = false)}>Show all backups</button>
        </div>
      {:else}
        {#each visibleBackups as b (b.path)}
          {@const ext = backupExtTag(b.name)}
          {@const isActiveMatch = matchesActiveDB(b, active)}
          <div class="row-card">
            <div class="backup-meta">
              <div class="backup-name-row">
                <span class="mono backup-name" title={b.name}>{b.name}</span>
                <span class="badge {ext.cls}">{ext.label}</span>
                {#if isActiveMatch}
                  <span class="badge warn">active</span>
                {/if}
              </div>
              <div class="mono muted backup-sub">
                {formatBytes(b.size)}{b.createdAt ? ` · ${formatTimestamp(b.createdAt)}` : ''}
              </div>
            </div>
            <div class="inline" style="gap:6px;flex:none;">
              {#if active?.engine === 'sqlite' && !b.name.toLowerCase().endsWith('.sql') && !b.name
                  .toLowerCase()
                  .endsWith('.sql.gz')}
                <button
                  class="btn btn-sm"
                  type="button"
                  disabled={active.readOnly}
                  title={active.readOnly ? 'Restore disabled on read-only connection' : `Restore ${b.name}`}
                  onclick={() => onRestoreBackup(b)}
                >
                  Restore
                </button>
              {:else if active && onRestoreSQL && (b.name.toLowerCase().endsWith('.sql') || b.name
                    .toLowerCase()
                    .endsWith('.sql.gz'))}
                <button
                  class="btn btn-sm"
                  type="button"
                  disabled={active.readOnly}
                  title={active.readOnly ? 'Restore disabled on read-only connection' : `Restore SQL dump ${b.name}`}
                  onclick={() => onRestoreSQL(b)}
                >
                  Restore SQL
                </button>
              {/if}
              {#if onDeleteBackup}
                <button class="btn btn-sm btn-danger" type="button" onclick={() => onDeleteBackup(b)}>Delete</button>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </section>
</div>

<style>
  .split-2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px;
  }
  .stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    padding: var(--panel-pad);
  }
  .inline {
    display: flex;
    gap: var(--control-gap);
    align-items: center;
    flex-wrap: wrap;
  }
  .block-skel {
    height: 76px;
    width: 100%;
  }
  .match-banner {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 5px;
    background: var(--teal-bg);
    border: 1px solid var(--border);
    font-size: 0.9286rem;
  }
  .diff-summary {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .diff-group {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
  }
  .diff-items {
    font-size: 0.8571rem;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .diff-list {
    margin: 0;
    padding-left: 18px;
    font-size: 0.8571rem;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .sql {
    margin: 0;
    padding: 10px 12px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: 5px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    max-height: 220px;
    overflow: auto;
  }
  .row-card {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    min-width: 0;
  }
  .backup-meta {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
    flex: 1;
  }
  .backup-name-row {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    flex-wrap: wrap;
  }
  .backup-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
    font-size: 0.8571rem;
  }
  .backup-sub {
    font-size: 0.7857rem;
  }
  .er-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
    gap: 8px;
  }
  .er-card {
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    overflow-wrap: anywhere;
  }
  select {
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
  }
  @media (max-width: 1040px) {
    .split-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
