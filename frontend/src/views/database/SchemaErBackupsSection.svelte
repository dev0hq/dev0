<script lang="ts">
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import { databaseApi } from '../../modules/database/api';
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
    mode?: 'both' | 'diff' | 'backups';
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
    mode = 'both',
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

  const targetItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Select target connection…' },
    ...diffTargetConns.map((c) => ({ value: c.id, label: c.label })),
  ]);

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

  function backupExtTag(name: string): string {
    const lower = name.toLowerCase();
    if (lower.endsWith('.sqlite.bak') || lower.endsWith('.db.bak') || lower.endsWith('.sqlite3.bak')) {
      return '.sqlite.bak';
    }
    if (lower.endsWith('.sql.gz')) return '.sql.gz';
    if (lower.endsWith('.sql')) return '.sql';
    if (lower.endsWith('.bak')) return '.bak';
    return 'file';
  }

  function isSQLDump(name: string): boolean {
    const lower = name.toLowerCase();
    return lower.endsWith('.sql') || lower.endsWith('.sql.gz');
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

  async function exportMigrationSQL() {
    if (!active || !diffResult) return;
    try {
      const sqlScript = await databaseApi.exportSchemaDiffSQL(active.engine, diffResult);
      if (coreApi.isDesktop()) {
        const saved = await coreApi.saveFileWithDialog(
          'Export schema diff migration SQL',
          `${active.label.replace(/[^a-zA-Z0-9_-]+/g, '_') || 'schema'}_migration.sql`,
          'SQL Migration',
          '*.sql',
          sqlScript,
        );
        if (saved) {
          onLog('db', 'ok', `Exported schema migration SQL to ${saved}`);
        }
      } else {
        await handleCopy(sqlScript, 'Copied schema diff migration SQL');
      }
    } catch (err) {
      onLog('db', 'err', `Failed to export migration SQL: ${String(err)}`);
    }
  }
</script>

<div class="sec-root" class:split-both={mode === 'both'}>
  {#if mode === 'both' || mode === 'diff'}
    <section class="wb-pane diff-pane">
      <div class="sub-bar">
        <div class="row-gap-sm flex-1 min-w-0">
          <UiSelect
            compact
            ariaLabel="Diff target connection"
            placeholder="Target connection…"
            items={targetItems}
            value={diffTargetId}
            onValueChange={onDiffTargetChange}
            className="diff-select"
          />
          <UiButton
            variant="primary"
            size="sm"
            disabled={!active || !diffTargetId || diffing}
            loading={diffing}
            onclick={onRunDiff}
          >
            {diffing ? 'Comparing…' : 'Compare'}
          </UiButton>
        </div>
        <UiButton size="sm" icon="git-branch" disabled={!active || loadingER} loading={loadingER} onclick={onLoadER}>
          {loadingER ? 'Generating…' : 'Generate ER'}
        </UiButton>
      </div>

      <div class="sec-scroll">
        {#if diffing}
          <div class="skel-pad">
            <div class="skel block-skel"></div>
          </div>
        {:else if diffResult}
          {#if schemasMatch}
            <div class="inline-banner ok">
              <span>Schemas match. No table or column differences detected.</span>
            </div>
          {:else}
            <div class="diff-block">
              {#if diffResult.missingInTarget.length > 0}
                <div class="diff-row">
                  <span class="diff-label text-warn">Missing in target ({diffResult.missingInTarget.length})</span>
                  <div class="mono diff-items">{diffResult.missingInTarget.join(', ')}</div>
                </div>
              {/if}
              {#if diffResult.missingInSource.length > 0}
                <div class="diff-row">
                  <span class="diff-label text-err">Missing in source ({diffResult.missingInSource.length})</span>
                  <div class="mono diff-items">{diffResult.missingInSource.join(', ')}</div>
                </div>
              {/if}
              {#if diffResult.columnDiffs.length > 0}
                <div class="diff-row">
                  <span class="diff-label text-2">Column diffs ({diffResult.columnDiffs.length})</span>
                  <ul class="mono diff-list">
                    {#each diffResult.columnDiffs as item, idx (`${item}:${idx}`)}
                      <li>{item}</li>
                    {/each}
                  </ul>
                </div>
              {/if}
            </div>
            {#if diffResult.patchPreview.trim()}
              <div class="sub-bar patch-bar">
                <span class="sub-heading">SQL patch</span>
                <div class="row-gap-sm">
                  <UiButton size="sm" icon="download" onclick={() => void exportMigrationSQL()}>
                    Export .sql migration
                  </UiButton>
                  <UiButton
                    size="sm"
                    icon="copy"
                    onclick={() => diffResult && handleCopy(diffResult.patchPreview, 'Copied schema diff patch')}
                  >
                    Copy patch
                  </UiButton>
                </div>
              </div>
              <pre class="sql-preview">{diffResult.patchPreview}</pre>
            {/if}
          {/if}
        {/if}

        {#if loadingER}
          <div class="skel-pad">
            <div class="skel block-skel"></div>
          </div>
        {:else if erDiagram}
          <div class="sub-bar er-bar">
            <span class="sub-heading">ER schema ({erDiagram.tables.length} tables)</span>
            <UiButton
              size="sm"
              icon="copy"
              onclick={() => erDiagram && handleCopy(erDiagram.mermaid, 'Copied Mermaid ER diagram')}
            >
              Copy Mermaid
            </UiButton>
          </div>
          <table class="er-table">
            <thead>
              <tr>
                <th>Table</th>
                <th>Column</th>
                <th>Type</th>
                <th>Key</th>
              </tr>
            </thead>
            <tbody>
              {#each erDiagram.tables as t (t.name)}
                {#each t.columns as col, cIdx (col.name)}
                  <tr class:tbl-start={cIdx === 0}>
                    <td class="mono er-tbl">{cIdx === 0 ? t.name : ''}</td>
                    <td class="mono">{col.name}</td>
                    <td class="mono muted">{col.type}</td>
                    <td class="mono">{col.primaryKey ? 'PK' : '—'}</td>
                  </tr>
                {/each}
              {/each}
            </tbody>
          </table>
          {#if erDiagram.edges.length > 0}
            <div class="er-edges">
              <div class="sub-heading">Relations ({erDiagram.edges.length})</div>
              {#each erDiagram.edges as edge, idx (`${edge.fromTable}.${edge.fromColumn}->${edge.toTable}.${edge.toColumn}:${idx}`)}
                <div class="kv-row mono">
                  <span class="kv-val">{edge.fromTable}.{edge.fromColumn} → {edge.toTable}.{edge.toColumn}</span>
                </div>
              {/each}
            </div>
          {/if}
        {:else if !diffing && !diffResult}
          <UiEmptyState
            centered
            icon="git-branch"
            title="Schema diff & ER"
            description="Choose a target connection to compare schemas, or generate an ER diagram for the active database."
          />
        {/if}
      </div>
    </section>
  {/if}

  {#if mode === 'both' || mode === 'backups'}
    <section class="wb-pane backups-pane">
      <div class="sub-bar">
        <span class="mono muted sub-meta">
          {visibleBackups.length}{matchActiveOnly ? ` / ${backups.length}` : ''} backup{visibleBackups.length === 1
            ? ''
            : 's'}
        </span>
        <div class="row-gap-sm">
          {#if active}
            <UiButton
              size="sm"
              variant={matchActiveOnly ? 'primary' : 'ghost'}
              ariaPressed={matchActiveOnly}
              onclick={() => (matchActiveOnly = !matchActiveOnly)}
            >
              Active DB
            </UiButton>
          {/if}
          <UiButton size="sm" disabled={backups.length === 0 || pruning} loading={pruning} onclick={onPruneBackups}>
            {pruning ? 'Pruning…' : 'Prune old'}
          </UiButton>
        </div>
      </div>

      <div class="sec-scroll">
        {#if backups.length === 0}
          <UiEmptyState
            centered
            icon="archive"
            title="No backups yet"
            description="Create a Snapshot or SQL dump from the Database toolbar."
          />
        {:else if visibleBackups.length === 0}
          <UiEmptyState
            centered
            icon="archive"
            title="No matching backups"
            description={`None matched "${active?.label ?? ''}".`}
          >
            {#snippet action()}
              <UiButton size="sm" onclick={() => (matchActiveOnly = false)}>Show all backups</UiButton>
            {/snippet}
          </UiEmptyState>
        {:else}
          {#each visibleBackups as b (b.path)}
            {@const ext = backupExtTag(b.name)}
            {@const sqlDump = isSQLDump(b.name)}
            {@const isActiveMatch = matchesActiveDB(b, active)}
            <div class="list-row">
              <div class="list-row-main">
                <div class="row-gap-sm min-w-0">
                  <span class="list-row-title mono" title={b.name}>{b.name}</span>
                  {#if isActiveMatch}
                    <span class="active-dot-tag">active</span>
                  {/if}
                </div>
                <div class="list-row-sub mono">
                  {ext} · {formatBytes(b.size)}{b.createdAt ? ` · ${formatTimestamp(b.createdAt)}` : ''}
                </div>
              </div>
              <div class="row-gap-sm backup-actions">
                {#if active?.engine === 'sqlite' && !sqlDump}
                  <UiButton
                    size="sm"
                    disabled={active.readOnly}
                    title={active.readOnly ? 'Restore disabled on read-only connection' : `Restore ${b.name}`}
                    onclick={() => onRestoreBackup(b)}
                  >
                    Restore
                  </UiButton>
                {:else if active && onRestoreSQL && sqlDump}
                  <UiButton
                    size="sm"
                    disabled={active.readOnly}
                    title={active.readOnly ? 'Restore disabled on read-only connection' : `Restore SQL dump ${b.name}`}
                    onclick={() => onRestoreSQL(b)}
                  >
                    Restore SQL
                  </UiButton>
                {/if}
                {#if onDeleteBackup}
                  <div class="row-hover-actions">
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="trash"
                      className="danger"
                      title={`Delete ${b.name}`}
                      ariaLabel={`Delete backup ${b.name}`}
                      onclick={() => onDeleteBackup(b)}
                    />
                  </div>
                {/if}
              </div>
            </div>
          {/each}
        {/if}
      </div>
    </section>
  {/if}
</div>

<style>
  .sec-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .sec-root.split-both {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .sec-root.split-both .diff-pane {
    border-right: 1px solid var(--border);
  }
  .sub-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 36px;
    padding: 4px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .sub-meta {
    font-size: 0.8571rem;
  }
  .sub-heading {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  :global(.diff-select) {
    min-width: 170px;
    max-width: 280px;
  }
  .sec-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
  }
  .skel-pad {
    padding: 12px;
  }
  .block-skel {
    height: 76px;
    width: 100%;
  }
  .diff-block {
    display: flex;
    flex-direction: column;
  }
  .diff-row {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
  }
  .diff-label {
    font-size: 0.8571rem;
    font-weight: 600;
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
  .patch-bar,
  .er-bar {
    border-top: 1px solid var(--border);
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
    max-height: 220px;
    overflow: auto;
  }
  .er-table {
    font-size: 0.8571rem;
  }
  .er-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    padding: 6px 12px;
  }
  .er-table td {
    padding: 5px 12px;
  }
  .er-table tr.tbl-start td {
    border-top: 1px solid var(--border-strong);
  }
  .er-tbl {
    font-weight: 600;
    color: var(--text);
  }
  .er-edges {
    padding: 10px 14px;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .active-dot-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--accent);
    flex: none;
  }
  .backup-actions {
    flex: none;
  }
  @media (max-width: 980px) {
    .sec-root.split-both {
      grid-template-columns: minmax(0, 1fr);
    }
    .sec-root.split-both .diff-pane {
      border-right: none;
      border-bottom: 1px solid var(--border);
    }
  }
</style>
