<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import DbConnectionsPanel from './database/DbConnectionsPanel.svelte';
  import SchemaErBackupsSection from './database/SchemaErBackupsSection.svelte';
  import { backend } from '../lib/backend';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import type { BackupInfo, ColumnInfo, DBConnection, ERDiagram, QueryResult, SchemaDiff, SSHHost } from '../lib/types';

  const MAX_SQL_DROP_BYTES = 16 * 1024 * 1024;
  const MAX_CELL_PREVIEW = 512;

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
  }

  let { onLog }: Props = $props();
  let connections = $state<DBConnection[]>([]);
  let sshHosts = $state<SSHHost[]>([]);
  let backups = $state<BackupInfo[]>([]);
  let selectedId = $state(loadPref('dbConnId', ''));
  let tables = $state<string[]>([]);
  let sql = $state('');
  let result = $state<QueryResult | null>(null);
  let errorMsg = $state('');
  let formErr = $state('');
  let runningId = $state('');
  let exported = $state('');
  let diffTargetId = $state('');
  let diffResult = $state<SchemaDiff | null>(null);
  let restoreTarget = $state<BackupInfo | null>(null);
  let deleteRowTarget = $state<{ connId: string; connLabel: string; table: string; pkCol: string; pkVal: unknown } | null>(null);
  let draggingSQL = $state(false);
  let importingSQL = $state(false);
  let activeTable = $state('');
  let tableCols = $state<ColumnInfo[]>([]);
  let erDiagram = $state<ERDiagram | null>(null);
  let editCell = $state<{ pkCol: string; pkVal: unknown; col: string; val: string } | null>(null);

  let querySeq = 0;
  let tablesSeq = 0;
  let describeSeq = 0;
  let erSeq = 0;
  let diffSeq = 0;

  let form = $state<DBConnection>({
    id: '', label: '', engine: 'sqlite', host: '127.0.0.1', port: 5432, username: '', databaseName: '', filePath: '', secretRef: '', sshHostId: '', env: 'local', readOnly: false, tlsMode: '',
  });
  let password = $state('');

  const sqlConns = $derived(connections.filter((c) => c.engine !== 'redis'));
  const diffTargetConns = $derived(sqlConns.filter((c) => c.id !== selectedId));
  const active = $derived(sqlConns.find((c) => c.id === selectedId) ?? null);
  const pkCol = $derived(tableCols.find((c) => c.primaryKey)?.name ?? '');
  const pkIdx = $derived(pkCol && result ? result.columns.indexOf(pkCol) : -1);
  const canEditRows = $derived(Boolean(activeTable && pkCol && pkIdx >= 0 && active && !active.readOnly));

  function cancelInFlightQuery() {
    if (!runningId) return;
    const prevId = runningId;
    runningId = '';
    void backend.cancelDBQuery(prevId).catch(() => undefined);
  }

  async function refresh() {
    connections = await backend.listDBConnections();
    sshHosts = await backend.listSSHHosts();
    backups = await backend.listDBBackups();
    if (sqlConns.length > 0 && !sqlConns.some((c) => c.id === selectedId)) {
      await pickConn(sqlConns[0].id);
    } else if (selectedId && sqlConns.some((c) => c.id === selectedId)) {
      await pickConn(selectedId);
    }
  }

  async function pickConn(id: string) {
    selectedId = id;
    savePref('dbConnId', id);
    errorMsg = '';
    tables = [];
    result = null;
    exported = '';
    erDiagram = null;
    diffResult = null;
    activeTable = '';
    tableCols = [];
    editCell = null;
    deleteRowTarget = null;
    if (diffTargetId === id) diffTargetId = '';
    querySeq++;
    describeSeq++;
    erSeq++;
    diffSeq++;
    cancelInFlightQuery();
    const seq = ++tablesSeq;
    try {
      const nextTables = await backend.listDBTables(id);
      if (seq !== tablesSeq) return;
      tables = nextTables;
    } catch (err) {
      if (seq !== tablesSeq) return;
      tables = [];
      errorMsg = String(err);
    }
  }

  async function pickSQLiteFile() {
    try {
      const picked = await backend.pickFile('Select SQLite database', 'SQLite Database', '*.db;*.sqlite;*.sqlite3');
      if (picked) form.filePath = picked;
    } catch (err) {
      onLog('db', 'err', String(err));
    }
  }

  async function copyExport() {
    if (exported && (await copyText(exported))) {
      onLog('db', 'ok', 'Export copied to clipboard');
    }
  }

  async function saveConn() {
    formErr = '';
    if (!form.label.trim()) {
      formErr = 'Enter a connection label.';
      return;
    }
    const payload: DBConnection = {
      ...form,
      readOnly: form.env === 'production' ? true : form.readOnly,
      tlsMode: form.engine === 'sqlite' ? '' : (form.tlsMode || ''),
    };
    const pw = password;
    try {
      const saved = await backend.saveDBConnection(payload, pw);
      form = { id: '', label: '', engine: 'postgres', host: '127.0.0.1', port: 5432, username: '', databaseName: '', filePath: '', secretRef: '', sshHostId: '', env: 'local', readOnly: false, tlsMode: '' };
      await refresh();
      await pickConn(saved.id);
    } catch (err) {
      formErr = String(err);
    } finally {
      password = '';
    }
  }

  async function loadER() {
    if (!active) return;
    const connId = active.id;
    const seq = ++erSeq;
    errorMsg = '';
    try {
      const next = await backend.getDBERDiagram(connId);
      if (seq !== erSeq) return;
      erDiagram = next;
    } catch (err) {
      if (seq !== erSeq) return;
      errorMsg = String(err);
    }
  }

  async function loadTablePreview(connId: string, tbl: string) {
    cancelInFlightQuery();
    const qSeq = ++querySeq;
    errorMsg = '';
    try {
      const next = await backend.previewDBTable(connId, tbl, 50, 0);
      if (qSeq !== querySeq || active?.id !== connId) return;
      result = next;
    } catch (err) {
      if (qSeq !== querySeq || active?.id !== connId) return;
      errorMsg = String(err);
    }
  }

  async function selectTable(tbl: string) {
    if (!active) return;
    const connId = active.id;
    const seq = ++describeSeq;
    activeTable = tbl;
    editCell = null;
    sql = '';
    errorMsg = '';
    try {
      const cols = await backend.describeDBTable(connId, tbl);
      if (seq !== describeSeq || active?.id !== connId) return;
      tableCols = cols;
    } catch {
      if (seq !== describeSeq || active?.id !== connId) return;
      tableCols = [];
    }
    if (seq !== describeSeq || active?.id !== connId) return;
    await loadTablePreview(connId, tbl);
  }

  async function refreshGridAfterWrite(connId: string, table: string) {
    if (sql.trim() && !sql.trimStart().startsWith('--')) {
      await runQuery();
    } else {
      await loadTablePreview(connId, table);
    }
  }

  async function saveCellEdit() {
    if (!active || !activeTable || !editCell) return;
    const connId = active.id;
    const table = activeTable;
    try {
      await backend.updateDBRow(connId, table, editCell.pkCol, editCell.pkVal, editCell.col, editCell.val);
      onLog('db', 'ok', `Updated ${table}.${editCell.col}`);
      editCell = null;
      await refreshGridAfterWrite(connId, table);
    } catch (err) {
      errorMsg = String(err);
    }
  }

  function requestDeleteRow(pkVal: unknown) {
    if (!active || !activeTable || !pkCol) return;
    deleteRowTarget = {
      connId: active.id,
      connLabel: active.label,
      table: activeTable,
      pkCol,
      pkVal,
    };
  }

  async function confirmDeleteRow() {
    const tgt = deleteRowTarget;
    deleteRowTarget = null;
    if (!tgt) return;
    try {
      await backend.deleteDBRow(tgt.connId, tgt.table, tgt.pkCol, tgt.pkVal);
      onLog('db', 'ok', `Deleted row ${tgt.pkCol}=${String(tgt.pkVal)}`);
      if (active?.id === tgt.connId) {
        await refreshGridAfterWrite(tgt.connId, tgt.table);
      }
    } catch (err) {
      errorMsg = String(err);
    }
  }

  async function runQuery() {
    if (!active) return;
    const connId = active.id;
    const sqlText = sql;
    cancelInFlightQuery();
    const seq = ++querySeq;
    const qid = `q-${seq}`;
    runningId = qid;
    errorMsg = '';
    try {
      const next = await backend.runDBQuery(qid, connId, sqlText, 200, 0);
      if (seq !== querySeq) return;
      result = next;
    } catch (err) {
      if (seq !== querySeq) return;
      errorMsg = String(err);
    } finally {
      if (seq === querySeq) runningId = '';
    }
  }

  async function exportAs(fmt: 'csv' | 'json') {
    if (!result) return;
    try {
      exported = await backend.exportQuery(result, fmt);
    } catch (err) {
      errorMsg = String(err);
    }
  }

  async function runDiff() {
    if (!active || !diffTargetId) return;
    const connId = active.id;
    const targetId = diffTargetId;
    const seq = ++diffSeq;
    errorMsg = '';
    try {
      const next = await backend.diffDBSchemas(connId, targetId);
      if (seq !== diffSeq) return;
      diffResult = next;
    } catch (err) {
      if (seq !== diffSeq) return;
      errorMsg = String(err);
    }
  }

  async function snapshot() {
    if (!active) return;
    try {
      const b = await backend.dumpDatabaseNow(active.id);
      onLog('backup', 'ok', `backup created: ${b.name}`);
      backups = await backend.listDBBackups();
    } catch (err) {
      errorMsg = String(err);
      onLog('backup', 'err', String(err));
    }
  }

  async function importSQLPicker() {
    if (!active) return;
    try {
      const picked = await backend.pickFile('Import .sql dump', 'SQL Dump', '*.sql;*.txt');
      if (!picked) return;
      importingSQL = true;
      errorMsg = '';
      const res = await backend.importSQLDump(active.id, picked);
      onLog('db', 'ok', `Imported ${res.statements} statements (${res.durationMs} ms)`);
      await pickConn(active.id);
    } catch (err) {
      errorMsg = String(err);
      onLog('db', 'err', String(err));
    } finally {
      importingSQL = false;
    }
  }

  async function handleSQLDrop(e: DragEvent) {
    e.preventDefault();
    draggingSQL = false;
    if (!active) return;
    const file = e.dataTransfer?.files?.[0];
    if (!file) return;
    if (file.size > MAX_SQL_DROP_BYTES) {
      const sizeMiB = (file.size / (1024 * 1024)).toFixed(1);
      errorMsg = `Dropped file "${file.name}" is ${sizeMiB} MiB (limit 16 MiB). Use "Import .sql" to stream large dumps from disk.`;
      onLog('db', 'warn', errorMsg);
      return;
    }
    importingSQL = true;
    errorMsg = '';
    try {
      const text = await file.text();
      const res = await backend.importSQLText(active.id, file.name, text);
      onLog('db', 'ok', `Imported ${res.statements} statements from ${file.name} (${res.durationMs} ms)`);
      await pickConn(active.id);
    } catch (err) {
      errorMsg = String(err);
      onLog('db', 'err', String(err));
    } finally {
      importingSQL = false;
    }
  }

  onMount(refresh);
  onDestroy(cancelInFlightQuery);
</script>

<div class="page-head">
  <div>
    <h1>Databases</h1>
    <p class="page-sub">MySQL, PostgreSQL, and SQLite (direct or over SSH tunnel) with Safe Mode, backups, and schema diff.</p>
  </div>
  <div class="actions">
    <button class="btn" type="button" disabled={!active || active.readOnly || importingSQL} onclick={importSQLPicker}>
      {importingSQL ? 'Importing…' : 'Import .sql'}
    </button>
    {#if active}
      <button class="btn" type="button" onclick={snapshot}>
        {active.engine === 'sqlite' ? 'Snapshot' : 'Dump .sql'}
      </button>
    {/if}
    {#if runningId}
      <button class="btn" type="button" onclick={cancelInFlightQuery}>Cancel query</button>
    {:else}
      <button class="btn btn-primary" type="button" disabled={!active} onclick={runQuery}>Run query</button>
    {/if}
  </div>
</div>

{#if active?.readOnly || active?.env === 'production'}
  <div class="banner prod">
    <span>
      {#if active.env === 'production'}
        {active.readOnly
          ? 'Production connection (read-only locked). Safe Mode blocks writes and DDL.'
          : 'Production connection (writes UNLOCKED). Safe Mode blocks unguarded writes and DDL.'}
      {:else}
        Read-only lock active. Safe Mode blocks writes and DDL.
      {/if}
    </span>
    <span class="badge red">{active.readOnly ? 'READ-ONLY' : 'PRODUCTION'}</span>
  </div>
{/if}

<div class="split-2">
  <DbConnectionsPanel
    {sqlConns}
    {sshHosts}
    {selectedId}
    bind:form
    {password}
    {formErr}
    onPickConn={pickConn}
    onPickSQLiteFile={pickSQLiteFile}
    onPasswordChange={(v) => (password = v)}
    onSave={saveConn}
  />

  <section
    class="panel"
    class:drop-active={draggingSQL}
    aria-label="SQL editor and dump dropzone"
    ondragover={(e) => { if (active && !active.readOnly) { e.preventDefault(); draggingSQL = true; } }}
    ondragleave={() => (draggingSQL = false)}
    ondrop={handleSQLDrop}
  >
    <div class="panel-head">
      <span>{draggingSQL ? 'Drop .sql file to import' : `Tables (${tables.length}) and SQL editor`}</span>
      {#if result}<span class="mono muted">{result.rowCount} rows in {result.durationMs} ms</span>{/if}
    </div>
    <div class="tbl-chips">
      {#each tables as tbl (tbl)}
        <button class="btn btn-sm" class:btn-primary={activeTable === tbl} type="button" onclick={() => selectTable(tbl)}>{tbl}</button>
      {/each}
    </div>
    <textarea class="sql" aria-label="SQL query editor" placeholder="Select a table above or enter a SQL query (e.g. SELECT 1;)" bind:value={sql}></textarea>
    {#if errorMsg}<div class="err">{errorMsg}</div>{/if}
    {#if result}
      <div class="export-bar">
        <button class="btn btn-sm" type="button" onclick={() => exportAs('csv')}>Export CSV</button>
        <button class="btn btn-sm" type="button" onclick={() => exportAs('json')}>Export JSON</button>
      </div>
      <div class="grid-scroll">
        <table>
          <thead>
            <tr>
              {#each result.columns as col, cIdx (cIdx)}<th>{col}</th>{/each}
              {#if canEditRows}<th></th>{/if}
            </tr>
          </thead>
          <tbody>
            {#each result.rows as row, rIdx (rIdx)}
              <tr>
                {#each row as cell, cIdx (cIdx)}
                  {@const colName = result.columns[cIdx]}
                  {@const rawStr = cell === null ? 'NULL' : String(cell)}
                  {@const isTrunc = cell !== null && rawStr.length > MAX_CELL_PREVIEW}
                  {@const cellEditable = canEditRows && colName !== pkCol}
                  <td
                    class="mono"
                    title={isTrunc ? `${cellEditable ? 'Double-click to edit full value · ' : ''}${rawStr.length <= 4096 ? rawStr : `${rawStr.slice(0, 4096)}… (${rawStr.length} chars)`}` : cellEditable ? 'Double-click to edit cell' : undefined}
                    ondblclick={() => {
                      if (cellEditable) {
                        editCell = { pkCol, pkVal: row[pkIdx], col: colName, val: cell === null ? '' : rawStr };
                      }
                    }}
                  >
                    {isTrunc ? `${rawStr.slice(0, MAX_CELL_PREVIEW)}… (${rawStr.length} chars)` : rawStr}
                  </td>
                {/each}
                {#if canEditRows}
                  <td><button class="btn btn-sm" type="button" onclick={() => requestDeleteRow(row[pkIdx])}>Del</button></td>
                {/if}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if editCell}
        <div class="export-bar" style="align-items:center;">
          <span class="mono muted">{activeTable}.{editCell.col} ({editCell.pkCol}={String(editCell.pkVal)}):</span>
          <input style="flex:1;" bind:value={editCell.val} onkeydown={(e) => { if (e.key === 'Enter') saveCellEdit(); if (e.key === 'Escape') editCell = null; }} />
          <button class="btn btn-sm btn-primary" type="button" onclick={saveCellEdit}>Save</button>
          <button class="btn btn-sm" type="button" onclick={() => (editCell = null)}>Cancel</button>
        </div>
      {/if}
    {/if}
    {#if exported}
      <div class="export-bar">
        <span class="mono muted" style="flex:1;">Export preview</span>
        <button class="btn btn-sm" type="button" onclick={copyExport}>Copy export</button>
        <button class="btn btn-sm" type="button" onclick={() => (exported = '')}>Hide</button>
      </div>
      <textarea class="sql" readonly value={exported}></textarea>
    {/if}
  </section>
</div>

<SchemaErBackupsSection
  {active}
  {diffTargetConns}
  {diffTargetId}
  {diffResult}
  {erDiagram}
  {backups}
  onDiffTargetChange={(id) => (diffTargetId = id)}
  onRunDiff={runDiff}
  onLoadER={loadER}
  onRestoreBackup={(b) => (restoreTarget = b)}
  {onLog}
/>

<ConfirmModal
  open={deleteRowTarget !== null}
  title="Delete database row?"
  message={`Permanently delete row ${deleteRowTarget?.pkCol ?? ''}=${String(deleteRowTarget?.pkVal ?? '')} from ${deleteRowTarget?.table ?? ''} on "${deleteRowTarget?.connLabel ?? ''}"?`}
  confirmLabel="Delete row"
  danger={true}
  onCancel={() => (deleteRowTarget = null)}
  onConfirm={confirmDeleteRow}
/>

<ConfirmModal
  open={restoreTarget !== null}
  title="Restore SQLite snapshot?"
  message={`Overwrite "${active?.label ?? ''}" with ${restoreTarget?.name ?? ''}? A .pre-restore.bak copy will be saved first.`}
  confirmLabel="Restore snapshot"
  danger={true}
  onCancel={() => (restoreTarget = null)}
  onConfirm={() => {
    const tgt = restoreTarget;
    restoreTarget = null;
    if (tgt && active) {
      backend.restoreDB(active.id, tgt.path).then(() => onLog('backup', 'ok', `restored ${tgt.name}`)).catch((e) => onLog('backup', 'err', String(e)));
    }
  }}
/>

<style>
  .split-2 { display: grid; grid-template-columns: 340px 1fr; gap: 16px; }
  .tbl-chips { display: flex; gap: 6px; flex-wrap: wrap; padding: 10px 14px; border-bottom: 1px solid var(--border); }
  .sql { width: 100%; min-height: 92px; padding: 12px 14px; border: none; border-bottom: 1px solid var(--border); background: var(--bg-deep); color: var(--text); font-family: var(--font-mono); font-size: 13px; margin: 0; }
  .export-bar { display: flex; gap: 8px; padding: 8px 14px; border-bottom: 1px solid var(--border); }
  .grid-scroll { overflow-x: auto; max-height: 280px; }
  .err { padding: 10px 14px; background: var(--red-bg); color: var(--red); font-size: 13px; border-bottom: 1px solid var(--border); }
  .banner.prod { display: flex; justify-content: space-between; align-items: center; padding: 10px 14px; border-radius: 5px; background: var(--red-bg); border: 1px solid var(--banner-prod-border); color: var(--banner-prod-fg); }
  .drop-active { outline: 2px dashed var(--accent); outline-offset: -2px; }
  @media (max-width: 1080px) { .split-2 { grid-template-columns: 1fr; } }
</style>
