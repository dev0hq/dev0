<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import DbConnectionsPanel from './database/DbConnectionsPanel.svelte';
  import SchemaErBackupsSection from './database/SchemaErBackupsSection.svelte';
  import { coreApi } from '../lib/coreApi';
  import { UiDialog } from '../components/ui';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import { shouldHandleWindowEvent } from '../lib/window';
  import { databaseApi } from '../modules/database/api';
  import { sshApi } from '../modules/ssh/api';
  import type { QueryHistoryEntry } from '../../bindings/github.com/dev0hq/dev0/internal/store/models';
  import type {
    BackupInfo,
    ColumnInfo,
    DBConnection,
    DroppedFileInfo,
    ERDiagram,
    QueryResult,
    SchemaDiff,
    SSHHost,
  } from '../lib/types';

  const MAX_SQL_DROP_BYTES = 16 * 1024 * 1024;
  const MAX_CELL_PREVIEW = 512;
  const TABLE_PAGE_SIZE = 50;
  const QUERY_PAGE_SIZE = 200;

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
    safeModeDefault?: boolean;
    windowName?: string;
    initialTargetId?: string;
    onPopoutTitleChange?: (suffix: string) => void;
  }

  type PendingSQLImport =
    | { kind: 'path'; filePath: string; fileName: string; sizeBytes?: number }
    | { kind: 'text'; fileName: string; sizeBytes: number; sqlText: string };

  let {
    onLog,
    safeModeDefault = true,
    windowName = 'main',
    initialTargetId = '',
    onPopoutTitleChange,
  }: Props = $props();

  const currentWindowName = $derived(windowName.trim() || 'main');
  const isPopout = $derived(currentWindowName !== 'main');
  let targetApplied = false;

  function emptyConnForm(): DBConnection {
    return {
      id: '',
      label: '',
      engine: 'postgres',
      host: '127.0.0.1',
      port: 5432,
      username: '',
      databaseName: '',
      filePath: '',
      secretRef: '',
      sshHostId: '',
      env: 'local',
      readOnly: false,
      tlsMode: '',
    };
  }

  let connections = $state.raw<DBConnection[]>([]);
  let sshHosts = $state.raw<SSHHost[]>([]);
  let engines = $state.raw<string[]>(['mysql', 'postgres', 'sqlite']);
  let backups = $state.raw<BackupInfo[]>([]);
  let selectedId = $state(loadPref('dbConnId', ''));
  let tables = $state.raw<string[]>([]);
  let tableFilter = $state('');
  let sql = $state('');
  let result = $state.raw<QueryResult | null>(null);
  let errorMsg = $state('');
  let loadErr = $state('');
  let formErr = $state('');
  let dropNotice = $state('');
  let loadingConns = $state(false);
  let loadingTables = $state(false);
  let runningId = $state('');
  let dumping = $state(false);
  let diffing = $state(false);
  let loadingER = $state(false);
  let pruning = $state(false);
  let testingId = $state('');
  let editingId = $state('');
  let formOpen = $state(false);
  let exported = $state('');
  let exportedFormat = $state<'csv' | 'json'>('csv');
  let diffTargetId = $state('');
  let diffResult = $state.raw<SchemaDiff | null>(null);
  let restoreTarget = $state<BackupInfo | null>(null);
  let deleteConnTarget = $state<DBConnection | null>(null);
  let pruneConfirmOpen = $state(false);
  let pendingSQLImport = $state<PendingSQLImport | null>(null);
  let deleteRowTarget = $state<{
    connId: string;
    connLabel: string;
    table: string;
    pkCol: string;
    pkVal: unknown;
  } | null>(null);
  let draggingSQL = $state(false);
  let dragDepth = 0;
  let importingSQL = $state(false);
  let activeTable = $state('');
  let tableCols = $state.raw<ColumnInfo[]>([]);
  let gridView = $state<'data' | 'schema'>('data');
  let erDiagram = $state.raw<ERDiagram | null>(null);
  let editCell = $state<{ pkCol: string; pkVal: unknown; col: string; val: string; isNull: boolean } | null>(null);
  let inspectCell = $state<{ col: string; raw: string; formatted: string; isJSON: boolean; isNull: boolean } | null>(
    null,
  );
  let insertOpen = $state(false);
  let insertErr = $state('');
  let inserting = $state(false);
  let insertValues = $state<Record<string, { val: string; isNull: boolean; omit: boolean }>>({});

  let historyOpen = $state(false);
  let historyLoading = $state(false);
  let historyItems = $state.raw<QueryHistoryEntry[]>([]);
  let historyErr = $state('');
  let sqlInputEl: HTMLTextAreaElement | undefined = $state();

  let lastGridMode = $state<'table' | 'query' | null>(null);
  let lastGridTable = $state('');
  let lastGridQuery = $state('');
  let gridLimit = $state(TABLE_PAGE_SIZE);
  let gridOffset = $state(0);

  let querySeq = 0;
  let tablesSeq = 0;
  let describeSeq = 0;
  let erSeq = 0;
  let diffSeq = 0;
  let historySeq = 0;

  let form = $state<DBConnection>(emptyConnForm());
  let password = $state('');

  const sqlConns = $derived(connections.filter((c) => c.engine !== 'redis'));
  const diffTargetConns = $derived(sqlConns.filter((c) => c.id !== selectedId));
  const active = $derived(sqlConns.find((c) => c.id === selectedId) ?? null);
  const pkCol = $derived(tableCols.find((c) => c.primaryKey)?.name ?? '');
  const pkIdx = $derived(pkCol && result ? result.columns.indexOf(pkCol) : -1);
  const canEditRows = $derived(Boolean(activeTable && pkCol && pkIdx >= 0 && active && !active.readOnly));
  const filteredTables = $derived.by(() => {
    const q = tableFilter.trim().toLowerCase();
    if (!q) return tables;
    return tables.filter((t) => t.toLowerCase().includes(q));
  });
  const hasMoreRows = $derived.by(() => {
    if (!result) return false;
    const truncated = Boolean((result as QueryResult & { truncated?: boolean }).truncated);
    return truncated || result.rows.length >= gridLimit;
  });
  const showingRange = $derived.by(() => {
    if (!result) return '';
    if (result.columns.length === 0 && result.affectedRows >= 0) {
      return `${result.affectedRows} affected`;
    }
    if (result.rows.length === 0) {
      return gridOffset > 0 ? `Showing 0 (offset ${gridOffset})` : 'Showing 0 rows';
    }
    return `Showing ${gridOffset + 1}–${gridOffset + result.rows.length}`;
  });
  interface CellPreview {
    isNull: boolean;
    text: string;
    isTrunc: boolean;
    length: number;
  }

  const previewRows = $derived.by<CellPreview[][]>(() => {
    if (!result) return [];
    return result.rows.map((row) =>
      row.map((cell) => {
        if (cell === null) return { isNull: true, text: 'NULL', isTrunc: false, length: 4 };
        const rawStr = String(cell);
        const isTrunc = rawStr.length > MAX_CELL_PREVIEW;
        return {
          isNull: false,
          text: isTrunc ? `${rawStr.slice(0, MAX_CELL_PREVIEW)}… (${rawStr.length})` : rawStr,
          isTrunc,
          length: rawStr.length,
        };
      }),
    );
  });
  const editIsMultiline = $derived(Boolean(editCell && (editCell.val.includes('\n') || editCell.val.length > 80)));

  function autofocusNode(node: HTMLElement) {
    queueMicrotask(() => {
      if (node.isConnected) node.focus();
    });
  }

  function formatBytes(bytes: number): string {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
    return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
  }

  /** Strips SQL comments and string literals to safely check for a single read-only statement. */
  function isSingleReadOnlyQuery(raw: string): boolean {
    let out = '';
    let i = 0;
    while (i < raw.length) {
      const ch = raw[i];
      const next = raw[i + 1];
      if (ch === '-' && next === '-') {
        while (i < raw.length && raw[i] !== '\n') i++;
        out += ' ';
        continue;
      }
      if (ch === '/' && next === '*') {
        i += 2;
        while (i < raw.length && !(raw[i] === '*' && raw[i + 1] === '/')) i++;
        i += 2;
        out += ' ';
        continue;
      }
      if (ch === "'" || ch === '"' || ch === '`') {
        const quote = ch;
        i++;
        while (i < raw.length) {
          if (raw[i] === quote) {
            if (raw[i + 1] === quote) {
              i += 2;
              continue;
            }
            i++;
            break;
          }
          i++;
        }
        out += ' ';
        continue;
      }
      out += ch;
      i++;
    }
    const cleaned = out
      .trim()
      .replace(/;+\s*$/, '')
      .trim();
    if (!cleaned || cleaned.includes(';')) return false;
    if (/^(SELECT|EXPLAIN)\b/i.test(cleaned)) return true;
    if (/^WITH\b/i.test(cleaned)) {
      return !/\b(INSERT|UPDATE|DELETE|MERGE|REPLACE|DROP|ALTER|CREATE|TRUNCATE)\b/i.test(cleaned);
    }
    return false;
  }

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    if (ok) {
      onLog('db', 'ok', okMsg);
    } else {
      onLog('db', 'warn', 'Clipboard write failed — copy manually.');
    }
  }

  function cancelInFlightQuery() {
    if (!runningId) return;
    const prevId = runningId;
    runningId = '';
    void databaseApi.cancelDBQuery(prevId).catch(() => undefined);
  }

  async function refresh(force = false) {
    loadingConns = true;
    loadErr = '';
    try {
      const [nextConns, nextSSH, nextBackups, nextEngines] = await Promise.all([
        cachedFetch('db:connections', 45_000, () => databaseApi.listDBConnections(), force),
        cachedFetch('ssh:hosts', 45_000, () => sshApi.listSSHHosts(), force),
        cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), force),
        cachedFetch(
          'db:engines',
          60_000,
          () => databaseApi.registeredDBEngines().catch(() => ['mysql', 'postgres', 'sqlite']),
          force,
        ),
      ]);
      connections = nextConns;
      sshHosts = nextSSH;
      backups = nextBackups;
      if (nextEngines.length > 0) engines = nextEngines;
      const nextSQL = nextConns.filter((c) => c.engine !== 'redis');
      if (!targetApplied && initialTargetId && initialTargetId !== 'default') {
        targetApplied = true;
        const targetConn = nextSQL.find((c) => c.id === initialTargetId);
        if (targetConn) {
          await pickConn(targetConn.id);
          return;
        }
        onLog('db', 'warn', `Requested database connection "${initialTargetId}" was not found.`);
      }
      if (nextSQL.length === 0) {
        selectedId = '';
        tables = [];
        result = null;
        activeTable = '';
        tableCols = [];
        formOpen = true;
      } else if (!nextSQL.some((c) => c.id === selectedId)) {
        await pickConn(nextSQL[0].id);
      } else if (selectedId) {
        await pickConn(selectedId);
      }
    } catch (err) {
      loadErr = String(err);
      onLog('db', 'err', loadErr);
    } finally {
      loadingConns = false;
    }
  }

  async function pickConn(id: string) {
    selectedId = id;
    if (!isPopout) savePref('dbConnId', id);
    errorMsg = '';
    dropNotice = '';
    tables = [];
    tableFilter = '';
    result = null;
    exported = '';
    erDiagram = null;
    diffResult = null;
    activeTable = '';
    tableCols = [];
    gridView = 'data';
    editCell = null;
    inspectCell = null;
    insertOpen = false;
    historyOpen = false;
    historyItems = [];
    deleteRowTarget = null;
    lastGridMode = null;
    lastGridTable = '';
    lastGridQuery = '';
    gridOffset = 0;
    if (diffTargetId === id) diffTargetId = '';
    querySeq++;
    describeSeq++;
    erSeq++;
    diffSeq++;
    historySeq++;
    cancelInFlightQuery();
    loadingTables = true;
    const seq = ++tablesSeq;
    try {
      const nextTables = await databaseApi.listDBTables(id);
      if (seq !== tablesSeq) return;
      tables = nextTables;
    } catch (err) {
      if (seq !== tablesSeq) return;
      tables = [];
      errorMsg = String(err);
    } finally {
      if (seq === tablesSeq) loadingTables = false;
    }
  }

  function startEditConn(c: DBConnection) {
    editingId = c.id;
    form = { ...c };
    password = '';
    formErr = '';
    formOpen = true;
  }

  function cancelEditConn() {
    editingId = '';
    form = emptyConnForm();
    password = '';
    formErr = '';
  }

  async function testConn(c: DBConnection) {
    testingId = c.id;
    errorMsg = '';
    try {
      await databaseApi.testDBConnection(c.id);
      onLog('db', 'ok', `Connection "${c.label}" succeeded`);
    } catch (err) {
      errorMsg = `Test failed for "${c.label}": ${String(err)}`;
      onLog('db', 'err', errorMsg);
    } finally {
      testingId = '';
    }
  }

  async function confirmDeleteConn() {
    const tgt = deleteConnTarget;
    deleteConnTarget = null;
    if (!tgt) return;
    try {
      await databaseApi.deleteDBConnection(tgt.id);
      invalidateCache('db:connections');
      if (editingId === tgt.id) cancelEditConn();
      if (selectedId === tgt.id) selectedId = '';
      onLog('db', 'ok', `Deleted connection "${tgt.label}"`);
      await refresh(false);
    } catch (err) {
      errorMsg = String(err);
      onLog('db', 'err', errorMsg);
    }
  }

  async function pickSQLiteFile() {
    try {
      const picked = await coreApi.pickFile('Select SQLite database', 'SQLite Database', '*.db;*.sqlite;*.sqlite3');
      if (picked) form.filePath = picked;
    } catch (err) {
      onLog('db', 'err', String(err));
    }
  }

  async function copyExport() {
    if (exported) await safeCopy(exported, 'Export copied to clipboard');
  }

  async function saveConn() {
    formErr = '';
    if (!form.label.trim()) {
      formErr = 'Enter a connection label.';
      return;
    }
    if (form.engine === 'sqlite') {
      if (!form.filePath.trim()) {
        formErr = 'Select or enter a SQLite file path.';
        return;
      }
    } else {
      if (!form.host.trim()) {
        formErr = 'Enter a database host.';
        return;
      }
      const p = Number(form.port);
      if (!Number.isInteger(p) || p < 1 || p > 65535) {
        formErr = 'Enter a valid port (1–65535).';
        return;
      }
      if (!form.username.trim()) {
        formErr = 'Enter a username.';
        return;
      }
      if (!form.databaseName.trim()) {
        formErr = 'Enter a database name.';
        return;
      }
    }
    const payload: DBConnection = {
      ...form,
      id: editingId || '',
      label: form.label.trim(),
      host: form.host.trim(),
      port: Number(form.port) || 0,
      username: form.username.trim(),
      databaseName: form.databaseName.trim(),
      filePath: form.filePath.trim(),
      readOnly: form.env === 'production' ? true : form.readOnly,
      tlsMode: form.engine === 'sqlite' ? '' : form.tlsMode || '',
    };
    const pw = password;
    try {
      const saved = await databaseApi.saveDBConnection(payload, pw);
      invalidateCache('db:connections');
      editingId = '';
      form = emptyConnForm();
      formOpen = false;
      onLog('db', 'ok', `Saved connection "${saved.label}"`);
      await refresh(false);
      await pickConn(saved.id);
    } catch (err) {
      formErr = String(err);
    } finally {
      password = '';
    }
  }

  async function loadHistory() {
    if (!active) return;
    const seq = ++historySeq;
    historyLoading = true;
    historyErr = '';
    try {
      const rows = await databaseApi.listQueryHistory(active.id);
      if (seq !== historySeq) return;
      historyItems = rows;
    } catch (err) {
      if (seq !== historySeq) return;
      historyErr = String(err);
    } finally {
      if (seq === historySeq) historyLoading = false;
    }
  }

  function toggleHistory() {
    historyOpen = !historyOpen;
    if (historyOpen) void loadHistory();
  }

  function restoreHistoryItem(stmt: string) {
    sql = stmt;
    historyOpen = false;
    queueMicrotask(() => sqlInputEl?.focus());
  }

  async function loadER() {
    if (!active) return;
    const connId = active.id;
    const seq = ++erSeq;
    loadingER = true;
    errorMsg = '';
    try {
      const next = await databaseApi.getDBERDiagram(connId);
      if (seq !== erSeq) return;
      erDiagram = next;
    } catch (err) {
      if (seq !== erSeq) return;
      errorMsg = String(err);
    } finally {
      if (seq === erSeq) loadingER = false;
    }
  }

  async function loadTablePreview(connId: string, tbl: string, offset = 0) {
    cancelInFlightQuery();
    const qSeq = ++querySeq;
    errorMsg = '';
    inspectCell = null;
    editCell = null;
    gridLimit = TABLE_PAGE_SIZE;
    gridOffset = offset;
    lastGridMode = 'table';
    lastGridTable = tbl;
    lastGridQuery = '';
    try {
      const next = await databaseApi.previewDBTable(connId, tbl, TABLE_PAGE_SIZE, offset);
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
    inspectCell = null;
    insertOpen = false;
    errorMsg = '';
    const describePromise = databaseApi
      .describeDBTable(connId, tbl)
      .then((cols) => {
        if (seq !== describeSeq || active?.id !== connId) return;
        tableCols = cols;
      })
      .catch(() => {
        if (seq !== describeSeq || active?.id !== connId) return;
        tableCols = [];
      });
    await Promise.all([describePromise, loadTablePreview(connId, tbl, 0)]);
  }

  /** Safely refreshes the grid after a row write without ever re-executing mutating editor SQL. */
  async function refreshGridAfterWrite(connId: string, table: string) {
    if (lastGridMode === 'table' && lastGridTable === table) {
      await loadTablePreview(connId, table, gridOffset);
    } else if (lastGridMode === 'query' && isSingleReadOnlyQuery(lastGridQuery)) {
      await runQuery(gridOffset, lastGridQuery);
    } else if (table) {
      await loadTablePreview(connId, table, 0);
    }
  }

  function openCellEditor(pkVal: unknown, col: string, cell: unknown) {
    editCell = {
      pkCol,
      pkVal,
      col,
      val: cell === null ? '' : String(cell),
      isNull: cell === null,
    };
  }

  async function saveCellEdit() {
    if (!active || !activeTable || !editCell) return;
    const connId = active.id;
    const table = activeTable;
    const newVal: unknown = editCell.isNull ? null : editCell.val;
    try {
      await databaseApi.updateDBRow(connId, table, editCell.pkCol, editCell.pkVal, editCell.col, newVal);
      onLog('db', 'ok', `Updated ${table}.${editCell.col}`);
      editCell = null;
      await refreshGridAfterWrite(connId, table);
    } catch (err) {
      errorMsg = String(err);
    }
  }

  function openInsertModal() {
    if (!active || !activeTable || tableCols.length === 0 || active.readOnly) return;
    const init: Record<string, { val: string; isNull: boolean; omit: boolean }> = {};
    for (const col of tableCols) {
      init[col.name] = {
        val: '',
        isNull: false,
        omit: col.primaryKey || col.default !== undefined,
      };
    }
    insertValues = init;
    insertErr = '';
    insertOpen = true;
  }

  async function submitInsertRow() {
    if (!active || !activeTable || inserting) return;
    const values: Record<string, unknown> = {};
    for (const col of tableCols) {
      const entry = insertValues[col.name];
      if (!entry || entry.omit) continue;
      values[col.name] = entry.isNull ? null : entry.val;
    }
    if (Object.keys(values).length === 0) {
      insertErr = 'Provide at least one column value (or uncheck Omit).';
      return;
    }
    inserting = true;
    insertErr = '';
    try {
      const connId = active.id;
      const table = activeTable;
      await databaseApi.insertDBRow(connId, table, values);
      onLog('db', 'ok', `Inserted row into ${table}`);
      insertOpen = false;
      await refreshGridAfterWrite(connId, table);
    } catch (err) {
      insertErr = String(err);
    } finally {
      inserting = false;
    }
  }

  function openCellInspector(col: string, cell: unknown) {
    if (cell === null) {
      inspectCell = { col, raw: 'NULL', formatted: 'SQL NULL (no value)', isJSON: false, isNull: true };
      return;
    }
    const raw = String(cell);
    let formatted = raw;
    let isJSON = false;
    const trimmed = raw.trim();
    if ((trimmed.startsWith('{') && trimmed.endsWith('}')) || (trimmed.startsWith('[') && trimmed.endsWith(']'))) {
      try {
        formatted = JSON.stringify(JSON.parse(trimmed), null, 2);
        isJSON = true;
      } catch {
        // Keep raw string.
      }
    }
    inspectCell = { col, raw, formatted, isJSON, isNull: false };
  }

  function copyRowJSON(row: unknown[]) {
    if (!result) return;
    const obj: Record<string, unknown> = {};
    result.columns.forEach((col, idx) => {
      obj[col] = row[idx];
    });
    void safeCopy(JSON.stringify(obj, null, 2), 'Row copied as JSON');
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
      await databaseApi.deleteDBRow(tgt.connId, tgt.table, tgt.pkCol, tgt.pkVal);
      onLog('db', 'ok', `Deleted row ${tgt.pkCol}=${String(tgt.pkVal)}`);
      if (active?.id === tgt.connId) {
        await refreshGridAfterWrite(tgt.connId, tgt.table);
      }
    } catch (err) {
      errorMsg = String(err);
    }
  }

  async function runQuery(offset = 0, explicitSql?: string) {
    const sqlText = (explicitSql ?? sql).trim();
    if (!active || !sqlText) return;
    const connId = active.id;
    cancelInFlightQuery();
    const seq = ++querySeq;
    const qid = `q-${seq}`;
    runningId = qid;
    errorMsg = '';
    inspectCell = null;
    editCell = null;
    gridView = 'data';
    gridLimit = QUERY_PAGE_SIZE;
    gridOffset = offset;
    lastGridMode = 'query';
    lastGridQuery = sqlText;
    lastGridTable = '';
    try {
      const next = await databaseApi.runDBQuery(qid, connId, sqlText, QUERY_PAGE_SIZE, offset);
      if (seq !== querySeq) return;
      result = next;
      if (historyOpen) void loadHistory();
    } catch (err) {
      if (seq !== querySeq) return;
      errorMsg = String(err);
    } finally {
      if (seq === querySeq) runningId = '';
    }
  }

  function pageGrid(delta: number) {
    if (!active) return;
    const nextOffset = Math.max(0, gridOffset + delta * gridLimit);
    if (nextOffset === gridOffset) return;
    if (lastGridMode === 'table' && lastGridTable) {
      void loadTablePreview(active.id, lastGridTable, nextOffset);
    } else if (lastGridMode === 'query' && lastGridQuery) {
      void runQuery(nextOffset, lastGridQuery);
    }
  }

  async function exportAs(fmt: 'csv' | 'json') {
    if (!result) return;
    try {
      exportedFormat = fmt;
      exported = await databaseApi.exportQuery(result, fmt);
    } catch (err) {
      errorMsg = String(err);
    }
  }

  async function saveExportToFile() {
    if (!exported) return;
    try {
      const saved = await coreApi.saveFileWithDialog(
        'Save query export',
        `${activeTable || 'query'}.${exportedFormat}`,
        exportedFormat.toUpperCase(),
        `*.${exportedFormat}`,
        exported,
      );
      if (saved) onLog('db', 'ok', `Saved export to ${saved}`);
    } catch (err) {
      errorMsg = String(err);
    }
  }

  async function runDiff() {
    if (!active || !diffTargetId) return;
    const connId = active.id;
    const targetId = diffTargetId;
    const seq = ++diffSeq;
    diffing = true;
    errorMsg = '';
    try {
      const next = await databaseApi.diffDBSchemas(connId, targetId);
      if (seq !== diffSeq) return;
      diffResult = next;
    } catch (err) {
      if (seq !== diffSeq) return;
      errorMsg = String(err);
    } finally {
      if (seq === diffSeq) diffing = false;
    }
  }

  async function snapshot() {
    if (!active || dumping) return;
    dumping = true;
    errorMsg = '';
    try {
      const b = await databaseApi.dumpDatabaseNow(active.id);
      invalidateCache('db:backups');
      onLog('backup', 'ok', `backup created: ${b.name}`);
      backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
    } catch (err) {
      errorMsg = String(err);
      onLog('backup', 'err', String(err));
    } finally {
      dumping = false;
    }
  }

  async function confirmPruneBackups() {
    pruneConfirmOpen = false;
    pruning = true;
    try {
      const count = await databaseApi.pruneBackupsNow();
      invalidateCache('db:backups');
      backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
      onLog('backup', 'ok', `Pruned ${count} old backup${count === 1 ? '' : 's'}`);
    } catch (err) {
      errorMsg = String(err);
      onLog('backup', 'err', String(err));
    } finally {
      pruning = false;
    }
  }

  let deleteBackupTarget = $state<BackupInfo | null>(null);
  let restoreSQLTarget = $state<BackupInfo | null>(null);

  async function confirmDeleteBackup() {
    const tgt = deleteBackupTarget;
    deleteBackupTarget = null;
    if (!tgt) return;
    try {
      await databaseApi.deleteDBBackup(tgt.path);
      invalidateCache('db:backups');
      backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
      onLog('backup', 'ok', `Deleted backup ${tgt.name}`);
    } catch (err) {
      errorMsg = String(err);
      onLog('backup', 'err', String(err));
    }
  }

  async function confirmRestoreSQL() {
    const tgt = restoreSQLTarget;
    restoreSQLTarget = null;
    if (!tgt || !active) return;
    const connId = active.id;
    try {
      const res = await databaseApi.restoreSQLDump(connId, tgt.path);
      onLog('backup', 'ok', `Restored ${res.statements} SQL statements from ${tgt.name} (${res.durationMs} ms)`);
      if (active?.id === connId) {
        await pickConn(connId);
      }
    } catch (err) {
      errorMsg = String(err);
      onLog('backup', 'err', String(err));
    }
  }

  async function confirmRestoreBackup() {
    const tgt = restoreTarget;
    restoreTarget = null;
    if (!tgt || !active) return;
    const connId = active.id;
    try {
      await databaseApi.restoreDB(connId, tgt.path);
      invalidateCache('db:backups');
      onLog('backup', 'ok', `restored ${tgt.name}`);
      backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
      await pickConn(connId);
    } catch (err) {
      errorMsg = String(err);
      onLog('backup', 'err', String(err));
    }
  }

  async function importSQLPicker() {
    if (!active || active.readOnly) return;
    try {
      const picked = await coreApi.pickFile('Import .sql dump', 'SQL Dump', '*.sql;*.txt');
      if (!picked) return;
      const fileName = picked.split(/[/\\]/).pop() ?? picked;
      pendingSQLImport = { kind: 'path', filePath: picked, fileName };
    } catch (err) {
      onLog('db', 'err', String(err));
    }
  }

  async function confirmSQLImport() {
    const tgt = pendingSQLImport;
    pendingSQLImport = null;
    if (!tgt || !active) return;
    if (active.readOnly) {
      dropNotice = 'Import blocked: this connection is read-only.';
      return;
    }
    importingSQL = true;
    errorMsg = '';
    dropNotice = '';
    try {
      const res =
        tgt.kind === 'path'
          ? await databaseApi.importSQLDump(active.id, tgt.filePath)
          : await databaseApi.importSQLText(active.id, tgt.fileName, tgt.sqlText);
      onLog('db', 'ok', `Imported ${res.statements} statements from ${tgt.fileName} (${res.durationMs} ms)`);
      await pickConn(active.id);
    } catch (err) {
      errorMsg = String(err);
      onLog('db', 'err', String(err));
    } finally {
      importingSQL = false;
    }
  }

  function handleSQLDragEnter(e: DragEvent) {
    if (!e.dataTransfer?.types?.includes('Files')) return;
    dragDepth++;
    if (!active) return;
    e.preventDefault();
    if (active.readOnly) {
      dropNotice = 'Drop blocked: this connection is read-only.';
      draggingSQL = false;
    } else {
      dropNotice = '';
      draggingSQL = true;
    }
  }

  function handleSQLDragOver(e: DragEvent) {
    if (!e.dataTransfer?.types?.includes('Files')) return;
    e.preventDefault();
  }

  function handleSQLDragLeave() {
    if (dragDepth > 0) dragDepth--;
    if (dragDepth === 0) draggingSQL = false;
  }

  async function handleSQLDrop(e: DragEvent) {
    e.preventDefault();
    dragDepth = 0;
    draggingSQL = false;
    if (!active) return;
    if (active.readOnly) {
      dropNotice = 'Drop blocked: this connection is read-only.';
      onLog('db', 'warn', dropNotice);
      return;
    }
    const file = e.dataTransfer?.files?.[0];
    if (!file) return;
    if (file.size > MAX_SQL_DROP_BYTES) {
      const sizeMiB = (file.size / (1024 * 1024)).toFixed(1);
      errorMsg = `Dropped file "${file.name}" is ${sizeMiB} MiB (limit 16 MiB). Use "Import .sql" to stream large dumps from disk.`;
      onLog('db', 'warn', errorMsg);
      return;
    }
    try {
      const sqlText = await file.text();
      pendingSQLImport = { kind: 'text', fileName: file.name, sizeBytes: file.size, sqlText };
    } catch (err) {
      errorMsg = String(err);
    }
  }

  const importConfirmMessage = $derived.by(() => {
    if (!pendingSQLImport || !active) return '';
    const sizeText =
      pendingSQLImport.sizeBytes !== undefined ? ` (${formatBytes(pendingSQLImport.sizeBytes)})` : ' (from disk)';
    return `Import "${pendingSQLImport.fileName}"${sizeText} into "${active.label}" [${active.env}]? This may modify or overwrite data.`;
  });

  function handleWindowKeydown(e: KeyboardEvent) {
    if (
      e.key === 'Escape' &&
      !insertOpen &&
      !deleteConnTarget &&
      !deleteRowTarget &&
      !restoreTarget &&
      !pruneConfirmOpen &&
      !pendingSQLImport
    ) {
      if (historyOpen) historyOpen = false;
      else if (inspectCell) inspectCell = null;
    }
  }

  $effect(() => {
    if (!isPopout || !onPopoutTitleChange) return;
    onPopoutTitleChange(active?.label ?? '');
  });

  let offFileDrop: (() => void) | null = null;
  onMount(() => {
    void refresh(false);
    if (coreApi.isDesktop()) {
      offFileDrop = Events.On('shell:files-dropped', (event) => {
        if (!active) return;
        const payload = (event.data ?? {}) as { window?: string; files?: DroppedFileInfo[] };
        if (!shouldHandleWindowEvent(payload.window, currentWindowName)) return;
        const sqlFile = payload.files?.find((f) => f.kind === 'sql');
        if (!sqlFile) return;
        if (active.readOnly) {
          dropNotice = `Drop blocked: "${active.label}" is read-only.`;
          onLog('db', 'warn', dropNotice);
          return;
        }
        pendingSQLImport = { kind: 'path', filePath: sqlFile.path, fileName: sqlFile.name };
      });
    }
  });
  onDestroy(() => {
    offFileDrop?.();
    offFileDrop = null;
    cancelInFlightQuery();
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="page-head">
  <div>
    <h1>Databases</h1>
    <p class="page-sub">
      MySQL, PostgreSQL, and SQLite (direct or over SSH tunnel) with Safe Mode, backups, and schema diff.
    </p>
  </div>
  <div class="actions">
    <span class="badge {safeModeDefault ? 'ok' : 'warn'}">
      {safeModeDefault ? 'Safe Mode ON' : 'Safe Mode OFF'}
    </span>
    <button class="btn" type="button" disabled={!active || active.readOnly || importingSQL} onclick={importSQLPicker}>
      {importingSQL ? 'Importing…' : 'Import .sql'}
    </button>
    {#if active}
      <button class="btn" type="button" disabled={dumping} onclick={snapshot}>
        {dumping ? 'Saving…' : active.engine === 'sqlite' ? 'Snapshot' : 'Dump .sql'}
      </button>
    {/if}
    {#if runningId}
      <button class="btn" type="button" onclick={cancelInFlightQuery}>Cancel query</button>
    {:else}
      <button class="btn btn-primary" type="button" disabled={!active || !sql.trim()} onclick={() => runQuery(0)}>
        Run query
      </button>
    {/if}
  </div>
</div>

{#if loadErr}
  <div class="banner err-banner">
    <span>Failed to load database state: {loadErr}</span>
    <button class="btn btn-sm" type="button" onclick={() => refresh(true)}>Retry</button>
  </div>
{/if}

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
    <span class="badge red">
      {active.env === 'production' && active.readOnly
        ? 'PRODUCTION · READ-ONLY'
        : active.readOnly
          ? 'READ-ONLY'
          : 'PRODUCTION'}
    </span>
  </div>
{/if}

<div class="split-2">
  <DbConnectionsPanel
    {sqlConns}
    {sshHosts}
    {engines}
    {selectedId}
    loading={loadingConns}
    bind:form
    {password}
    {formErr}
    {editingId}
    {testingId}
    formOpen={formOpen || sqlConns.length === 0}
    onPickConn={pickConn}
    onPopOutConn={coreApi.isDesktop() ? (c) => void coreApi.openModuleWindow('database', c.id) : undefined}
    onEditConn={startEditConn}
    onCancelEdit={cancelEditConn}
    onTestConn={testConn}
    onDeleteConn={(c) => (deleteConnTarget = c)}
    onToggleForm={() => {
      if (formOpen && editingId) cancelEditConn();
      formOpen = !formOpen;
    }}
    onPickSQLiteFile={pickSQLiteFile}
    onPasswordChange={(v) => (password = v)}
    onSave={saveConn}
  />

  <section
    class="panel"
    class:drop-active={draggingSQL}
    data-file-drop-target
    aria-label="SQL editor and dump dropzone"
    ondragenter={handleSQLDragEnter}
    ondragover={handleSQLDragOver}
    ondragleave={handleSQLDragLeave}
    ondrop={handleSQLDrop}
  >
    <div class="panel-head">
      <span>{draggingSQL ? 'Drop .sql file to import' : `Tables (${tables.length}) and SQL editor`}</span>
      <div class="head-tools">
        {#if result}
          <span class="mono muted" style="font-size:0.8571rem;">
            {result.rowCount} rows in {result.durationMs} ms
          </span>
        {/if}
        <button class="btn btn-sm" type="button" disabled={!active} aria-expanded={historyOpen} onclick={toggleHistory}>
          History
        </button>
      </div>
    </div>

    {#if dropNotice}
      <div class="notice">{dropNotice}</div>
    {/if}

    {#if historyOpen}
      <div class="history-pop" role="group" aria-label="Query history">
        <div class="history-head">
          <span class="mono muted" style="font-size:0.8571rem;">Recent queries</span>
          <button class="btn btn-sm" type="button" onclick={() => (historyOpen = false)}>Close</button>
        </div>
        {#if historyLoading}
          <div class="skel hist-skel"></div>
          <div class="skel hist-skel"></div>
        {:else if historyErr}
          <div class="err-inline">{historyErr}</div>
        {:else if historyItems.length === 0}
          <div class="muted" style="font-size:0.8571rem;">No saved queries for this connection yet.</div>
        {:else}
          <div class="history-list">
            {#each historyItems as item (item.id)}
              <button class="history-item" type="button" onclick={() => restoreHistoryItem(item.statement)}>
                <span class="mono history-sql">{item.statement}</span>
                <span class="mono muted history-meta">{item.durationMs} ms</span>
              </button>
            {/each}
          </div>
        {/if}
      </div>
    {/if}

    <div class="tbl-bar">
      <input
        class="tbl-filter"
        type="text"
        aria-label="Filter tables"
        placeholder="Filter tables…"
        bind:value={tableFilter}
      />
      {#if tables.length > 0}
        <span class="mono muted" style="font-size:0.8571rem;">{filteredTables.length}/{tables.length}</span>
      {/if}
    </div>
    <div class="tbl-chips">
      {#if loadingTables}
        <div class="skel chip-skel"></div>
        <div class="skel chip-skel"></div>
        <div class="skel chip-skel"></div>
      {:else if tables.length === 0}
        <span class="muted" style="font-size:0.8571rem;">
          {active ? 'No tables found in this database.' : 'Select a connection to browse tables.'}
        </span>
      {:else if filteredTables.length === 0}
        <span class="muted" style="font-size:0.8571rem;">No tables match "{tableFilter}".</span>
      {:else}
        {#each filteredTables as tbl (tbl)}
          <button
            class="btn btn-sm"
            class:btn-primary={activeTable === tbl}
            type="button"
            onclick={() => selectTable(tbl)}
          >
            {tbl}
          </button>
        {/each}
      {/if}
    </div>

    <textarea
      bind:this={sqlInputEl}
      class="sql"
      aria-label="SQL query editor"
      placeholder="Select a table above or enter a SQL query (Ctrl+Enter to run)"
      bind:value={sql}
      onkeydown={(e) => {
        if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && active && sql.trim() && !runningId) {
          e.preventDefault();
          void runQuery(0);
        }
      }}></textarea>

    {#if errorMsg}<div class="err">{errorMsg}</div>{/if}

    {#if activeTable || result}
      <div class="export-bar">
        <div class="seg" role="group" aria-label="Grid view">
          <button
            class="btn btn-sm"
            class:btn-primary={gridView === 'data'}
            type="button"
            aria-pressed={gridView === 'data'}
            onclick={() => (gridView = 'data')}
          >
            Data
          </button>
          <button
            class="btn btn-sm"
            class:btn-primary={gridView === 'schema'}
            type="button"
            aria-pressed={gridView === 'schema'}
            disabled={!activeTable}
            onclick={() => (gridView = 'schema')}
          >
            Schema{tableCols.length > 0 ? ` (${tableCols.length})` : ''}
          </button>
        </div>

        {#if gridView === 'data' && result}
          <button class="btn btn-sm" type="button" onclick={() => exportAs('csv')}>CSV</button>
          <button class="btn btn-sm" type="button" onclick={() => exportAs('json')}>JSON</button>
          {#if activeTable && tableCols.length > 0 && active && !active.readOnly}
            <button class="btn btn-sm" type="button" onclick={openInsertModal}>Insert row</button>
          {/if}
          <div class="pager">
            <span class="mono muted" style="font-size:0.8571rem;">{showingRange}</span>
            <button
              class="btn btn-sm"
              type="button"
              disabled={gridOffset === 0 || Boolean(runningId)}
              onclick={() => pageGrid(-1)}
            >
              Prev
            </button>
            <button
              class="btn btn-sm"
              type="button"
              disabled={!hasMoreRows || Boolean(runningId)}
              onclick={() => pageGrid(1)}
            >
              Next
            </button>
          </div>
        {/if}
      </div>
    {/if}

    {#if gridView === 'schema'}
      <div class="grid-scroll">
        {#if !activeTable || tableCols.length === 0}
          <div class="empty-state">
            <p>Select a table to inspect its columns and constraints.</p>
          </div>
        {:else}
          <table>
            <thead>
              <tr>
                <th>Column</th>
                <th>Type</th>
                <th>Nullable</th>
                <th>PK</th>
                <th>Default</th>
              </tr>
            </thead>
            <tbody>
              {#each tableCols as col (col.name)}
                <tr>
                  <td class="mono">{col.name}</td>
                  <td class="mono muted">{col.type}</td>
                  <td>{col.nullable ? 'yes' : 'no'}</td>
                  <td>
                    {#if col.primaryKey}<span class="badge warn">PK</span>{:else}<span class="muted">—</span>{/if}
                  </td>
                  <td class="mono muted">{col.default ?? '—'}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        {/if}
      </div>
    {:else if runningId}
      <div style="padding:12px 14px;display:flex;flex-direction:column;gap:8px;">
        <div class="skel row-skel"></div>
        <div class="skel row-skel"></div>
        <div class="skel row-skel"></div>
      </div>
    {:else if result}
      <div class="grid-scroll">
        <table class="data-grid">
          <thead>
            <tr>
              {#each result.columns as col, cIdx (cIdx)}<th>{col}</th>{/each}
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            {#each result.rows as row, rIdx (rIdx)}
              {@const previewRow = previewRows[rIdx]}
              <tr>
                {#each row as cell, cIdx (cIdx)}
                  {@const colName = result.columns[cIdx]}
                  {@const preview = previewRow[cIdx]}
                  {@const cellEditable = canEditRows && colName !== pkCol}
                  <td
                    class="mono cell-td"
                    class:editable={cellEditable}
                    title={preview.isNull
                      ? 'SQL NULL'
                      : preview.isTrunc
                        ? `${cellEditable ? 'Double-click to edit · ' : ''}Click to inspect (${preview.length} chars)`
                        : cellEditable
                          ? 'Click to inspect · Double-click to edit'
                          : 'Click to inspect'}
                    onclick={() => openCellInspector(colName, cell)}
                    ondblclick={() => {
                      if (cellEditable) openCellEditor(row[pkIdx], colName, cell);
                    }}
                  >
                    {#if preview.isNull}
                      <span class="null-badge">NULL</span>
                    {:else}
                      {preview.text}
                    {/if}
                  </td>
                {/each}
                <td class="row-btns">
                  <button class="btn btn-sm" type="button" onclick={() => copyRowJSON(row)}>Copy</button>
                  {#if canEditRows}
                    <button class="btn btn-sm btn-danger" type="button" onclick={() => requestDeleteRow(row[pkIdx])}>
                      Del
                    </button>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>

      {#if inspectCell}
        <div class="inspector-bar" role="group" aria-label={`Inspect column ${inspectCell.col}`}>
          <div class="inspector-head">
            <span class="mono">
              <strong>{inspectCell.col}</strong>
              {#if inspectCell.isNull}
                <span class="null-badge">NULL</span>
              {:else if inspectCell.isJSON}
                <span class="badge off">JSON</span>
              {/if}
            </span>
            <div class="inline">
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => inspectCell && safeCopy(inspectCell.raw, 'Cell value copied')}
              >
                Copy cell
              </button>
              <button class="btn btn-sm" type="button" onclick={() => (inspectCell = null)}>Close</button>
            </div>
          </div>
          <pre class="inspector-body">{inspectCell.formatted}</pre>
        </div>
      {/if}

      {#if editCell}
        <div class="editor-bar" role="region" aria-label={`Edit ${activeTable}.${editCell.col}`}>
          <div class="editor-head">
            <span class="mono muted">{activeTable}.{editCell.col} ({editCell.pkCol}={String(editCell.pkVal)})</span>
            <label class="chk">
              <input type="checkbox" bind:checked={editCell.isNull} />
              Set NULL
            </label>
          </div>
          <div class="editor-controls">
            {#if editIsMultiline}
              <textarea
                use:autofocusNode
                class="editor-ta"
                aria-label={`New value for ${activeTable}.${editCell.col}`}
                disabled={editCell.isNull}
                bind:value={editCell.val}
                onkeydown={(e) => {
                  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
                    e.preventDefault();
                    void saveCellEdit();
                  }
                  if (e.key === 'Escape') editCell = null;
                }}></textarea>
            {:else}
              <input
                use:autofocusNode
                class="editor-in"
                aria-label={`New value for ${activeTable}.${editCell.col}`}
                disabled={editCell.isNull}
                bind:value={editCell.val}
                onkeydown={(e) => {
                  if (e.key === 'Enter') void saveCellEdit();
                  if (e.key === 'Escape') editCell = null;
                }}
              />
            {/if}
            <button class="btn btn-sm btn-primary" type="button" onclick={saveCellEdit}>Save</button>
            <button class="btn btn-sm" type="button" onclick={() => (editCell = null)}>Cancel</button>
          </div>
        </div>
      {/if}
    {/if}

    {#if exported}
      <div class="export-bar">
        <span class="mono muted" style="flex:1;">Export preview ({exportedFormat.toUpperCase()})</span>
        {#if coreApi.isDesktop()}
          <button class="btn btn-sm btn-primary" type="button" onclick={saveExportToFile}>Save to file…</button>
        {/if}
        <button class="btn btn-sm" type="button" onclick={copyExport}>Copy export</button>
        <button class="btn btn-sm" type="button" onclick={() => (exported = '')}>Hide</button>
      </div>
      <textarea class="sql" aria-label="Export preview" readonly value={exported}></textarea>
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
  {diffing}
  {loadingER}
  {pruning}
  onDiffTargetChange={(id) => (diffTargetId = id)}
  onRunDiff={runDiff}
  onLoadER={loadER}
  onRestoreBackup={(b) => (restoreTarget = b)}
  onRestoreSQL={(b) => (restoreSQLTarget = b)}
  onDeleteBackup={(b) => (deleteBackupTarget = b)}
  onPruneBackups={() => (pruneConfirmOpen = true)}
  {onLog}
/>

<UiDialog
  open={insertOpen}
  onClose={() => {
    if (!inserting) insertOpen = false;
  }}
  ariaLabel={`Insert row into ${activeTable}`}
  level="modal"
  width="560px"
  padding="18px"
  dismissible={!inserting}
>
  <form
    class="insert-form"
    onsubmit={(e) => {
      e.preventDefault();
      void submitInsertRow();
    }}
  >
    <h2>Insert row — {activeTable}</h2>
    <div class="insert-fields">
      {#each tableCols as col (col.name)}
        {#if insertValues[col.name]}
          <div class="insert-row">
            <label for={`ins-${col.name}`} class="mono">
              {col.name} <span class="muted">({col.type}{col.primaryKey ? ', PK' : ''})</span>
            </label>
            <input
              id={`ins-${col.name}`}
              disabled={insertValues[col.name].omit || insertValues[col.name].isNull}
              placeholder={insertValues[col.name].omit
                ? 'Use default / auto'
                : insertValues[col.name].isNull
                  ? 'NULL'
                  : col.type}
              bind:value={insertValues[col.name].val}
            />
            <div class="insert-flags">
              <label class="chk">
                <input type="checkbox" bind:checked={insertValues[col.name].omit} />
                Omit
              </label>
              <label class="chk">
                <input
                  type="checkbox"
                  disabled={insertValues[col.name].omit}
                  bind:checked={insertValues[col.name].isNull}
                />
                NULL
              </label>
            </div>
          </div>
        {/if}
      {/each}
    </div>
    {#if insertErr}<div class="err-inline" role="alert">{insertErr}</div>{/if}
    <div class="actions" style="justify-content:flex-end;">
      <button class="btn" type="button" disabled={inserting} onclick={() => (insertOpen = false)}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={inserting}>
        {inserting ? 'Inserting…' : 'Insert row'}
      </button>
    </div>
  </form>
</UiDialog>

<ConfirmModal
  open={deleteConnTarget !== null}
  title={`Delete "${deleteConnTarget?.label ?? ''}"?`}
  message="This removes the saved connection profile and deletes its stored password from Keyring."
  confirmLabel="Delete connection"
  danger={true}
  onCancel={() => (deleteConnTarget = null)}
  onConfirm={confirmDeleteConn}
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
  onConfirm={confirmRestoreBackup}
/>

<ConfirmModal
  open={restoreSQLTarget !== null}
  title="Restore SQL dump?"
  message={`Execute SQL dump "${restoreSQLTarget?.name ?? ''}" against "${active?.label ?? ''}" [${active?.env ?? ''}]? This may modify or overwrite data.`}
  confirmLabel="Restore SQL"
  danger={true}
  onCancel={() => (restoreSQLTarget = null)}
  onConfirm={confirmRestoreSQL}
/>

<ConfirmModal
  open={deleteBackupTarget !== null}
  title="Delete backup file?"
  message={`Permanently delete "${deleteBackupTarget?.name ?? ''}" from disk?`}
  confirmLabel="Delete backup"
  danger={true}
  onCancel={() => (deleteBackupTarget = null)}
  onConfirm={confirmDeleteBackup}
/>

<ConfirmModal
  open={pruneConfirmOpen}
  title="Prune old backups?"
  message="Delete local backup snapshots older than your configured backup retention count?"
  confirmLabel="Prune old"
  danger={true}
  onCancel={() => (pruneConfirmOpen = false)}
  onConfirm={confirmPruneBackups}
/>

<ConfirmModal
  open={pendingSQLImport !== null}
  title="Import SQL file?"
  message={importConfirmMessage}
  confirmLabel="Import SQL"
  danger={active?.env === 'production' || active?.env === 'staging'}
  onCancel={() => (pendingSQLImport = null)}
  onConfirm={confirmSQLImport}
/>

<style>
  .split-2 {
    display: grid;
    grid-template-columns: 360px minmax(0, 1fr);
    gap: 16px;
    align-items: start;
  }
  .head-tools {
    display: flex;
    align-items: center;
    gap: var(--control-gap);
  }
  .inline {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .tbl-bar {
    display: flex;
    align-items: center;
    gap: var(--control-gap);
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
  }
  .tbl-filter {
    flex: 1;
    min-width: 0;
    padding: 5px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .tbl-chips {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
    padding: 8px 14px;
    max-height: 112px;
    overflow-y: auto;
    border-bottom: 1px solid var(--border);
  }
  .chip-skel {
    width: 78px;
    height: 28px;
  }
  .row-skel {
    height: 24px;
    width: 100%;
  }
  .hist-skel {
    height: 28px;
    width: 100%;
  }
  .history-pop {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 10px 14px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
  }
  .history-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .history-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-height: 180px;
    overflow-y: auto;
  }
  .history-item {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: 6px 8px;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--bg-deep);
    text-align: left;
    min-width: 0;
  }
  .history-item:hover {
    border-color: var(--accent);
  }
  .history-sql {
    font-size: 0.8571rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
    flex: 1;
  }
  .history-meta {
    font-size: 0.7857rem;
    flex: none;
  }
  .sql {
    width: 100%;
    min-height: 92px;
    padding: 12px 14px;
    border: none;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    color: var(--text);
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    margin: 0;
    resize: vertical;
  }
  .export-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: var(--control-gap);
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
  }
  .seg {
    display: inline-flex;
    gap: 4px;
  }
  .pager {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-left: auto;
  }
  .grid-scroll {
    overflow: auto;
    max-height: 320px;
  }
  .grid-scroll thead th {
    position: sticky;
    top: 0;
    z-index: 1;
    background: var(--bg-ctx);
  }
  .data-grid tbody tr {
    content-visibility: auto;
    contain-intrinsic-size: 0 28px;
  }
  .cell-td {
    cursor: pointer;
    max-width: 340px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .cell-td.editable:hover {
    background: var(--surface-hover);
  }
  .null-badge {
    font-style: italic;
    color: var(--muted);
    background: var(--surface-2);
    padding: 1px 6px;
    border-radius: 3px;
    font-size: 0.7857rem;
  }
  .row-btns {
    display: flex;
    gap: 4px;
    white-space: nowrap;
  }
  .inspector-bar,
  .editor-bar {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 14px;
    background: var(--bg-ctx);
    border-top: 1px solid var(--border-strong);
  }
  .inspector-head,
  .editor-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .inspector-body {
    margin: 0;
    max-height: 180px;
    overflow: auto;
    padding: 8px 10px;
    border-radius: 4px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .editor-controls {
    display: flex;
    align-items: flex-end;
    gap: var(--control-gap);
  }
  .editor-in,
  .editor-ta {
    flex: 1;
    min-width: 0;
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-family: var(--font-mono);
    font-size: 0.9286rem;
  }
  .editor-ta {
    min-height: 76px;
    resize: vertical;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .notice {
    padding: 8px 14px;
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
    border-bottom: 1px solid var(--accent-border);
    font-size: 0.9286rem;
  }
  .err {
    padding: 10px 14px;
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.9286rem;
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  .err-inline {
    font-size: 0.8571rem;
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .banner {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    border-radius: 5px;
  }
  .banner.prod {
    background: var(--red-bg);
    border: 1px solid var(--banner-prod-border);
    color: var(--banner-prod-fg);
  }
  .banner.err-banner {
    background: var(--red-bg);
    border: 1px solid var(--red-border);
    color: var(--red);
  }
  .drop-active {
    outline: 2px dashed var(--accent);
    outline-offset: -2px;
  }
  .insert-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .insert-fields {
    display: flex;
    flex-direction: column;
    gap: 10px;
    max-height: 55dvh;
    overflow-y: auto;
  }
  .insert-row {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.8571rem;
  }
  .insert-row input:not([type='checkbox']) {
    padding: 6px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-family: var(--font-mono);
  }
  .insert-flags {
    display: flex;
    gap: 12px;
  }
  @media (max-width: 1080px) {
    .split-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
