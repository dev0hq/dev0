<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import Icon from '../components/Icon.svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import DbConnectionsPanel from './database/DbConnectionsPanel.svelte';
  import ERDiagramView from './database/ERDiagram.svelte';
  import QueryPlanView from './database/QueryPlanView.svelte';
  import SchemaErBackupsSection from './database/SchemaErBackupsSection.svelte';
  import { coreApi } from '../lib/coreApi';
  import {
    UiButton,
    UiCodeEditor,
    UiDialog,
    UiDropdownMenu,
    UiEmptyState,
    UiSelect,
    UiSplitPane,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    UiTooltip,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../components/ui';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import { shouldHandleWindowEvent } from '../lib/window';
  import { databaseApi, type ExportProgress, type QueryPlan, type QueryResultSet } from '../modules/database/api';
  import { sshApi } from '../modules/ssh/api';
  import type { QueryHistoryEntry } from '../../bindings/github.com/dev0hq/dev0/internal/store/models';
  import type {
    BackupInfo,
    ColumnInfo,
    DBConnection,
    DroppedFileInfo,
    ERDiagram,
    ForeignKeyEdge,
    ImportPreview,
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
  let bottomTab = $state<'data' | 'schema' | 'plan' | 'er' | 'diff' | 'backups'>('data');
  let erDiagram = $state.raw<ERDiagram | null>(null);
  let activeResultSetIdx = $state(0);
  let queryPlan = $state.raw<QueryPlan | null>(null);
  let explaining = $state(false);
  let planErr = $state('');
  let streamExportOpen = $state(false);
  let streamExportFormat = $state<'csv' | 'json' | 'sql'>('csv');
  let streamExportDir = $state('');
  let streamExportName = $state('');
  let streamExporting = $state(false);
  let streamExportErr = $state('');
  let streamExportProgress = $state.raw<ExportProgress | null>(null);
  let editCell = $state<{ pkCol: string; pkVal: unknown; col: string; val: string; isNull: boolean } | null>(null);
  let inspectCell = $state<{ col: string; raw: string; formatted: string; isJSON: boolean; isNull: boolean } | null>(
    null,
  );
  let sqlSchema = $state.raw<Record<string, string[]>>({});
  let tableFKs = $state.raw<ForeignKeyEdge[]>([]);
  let importOpen = $state(false);
  let importPath = $state('');
  let importFormat = $state<'csv' | 'json'>('csv');
  let importTable = $state('');
  let importHasHeader = $state(true);
  let importConfirmProd = $state(false);
  let importPreview = $state.raw<ImportPreview | null>(null);
  let importBusy = $state(false);
  let importErr = $state('');

  const fkByColumn = $derived.by(() => {
    const map = new Map<string, ForeignKeyEdge>();
    for (const fk of tableFKs) {
      map.set(fk.fromColumn.toLowerCase(), fk);
    }
    return map;
  });

  function quoteIdentForActive(ident: string): string {
    return active?.engine === 'mysql' ? `\`${ident.replace(/`/g, '``')}\`` : `"${ident.replace(/"/g, '""')}"`;
  }

  function jumpForeignKey(fk: ForeignKeyEdge, cellVal: unknown) {
    if (!active || cellVal === null || cellVal === undefined) return;
    const isNum =
      typeof cellVal === 'number' || (typeof cellVal === 'string' && /^-?\d+(\.\d+)?$/.test(cellVal.trim()));
    const literal = isNum ? String(cellVal).trim() : `'${String(cellVal).replace(/'/g, "''")}'`;
    const q = `SELECT * FROM ${quoteIdentForActive(fk.toTable)} WHERE ${quoteIdentForActive(fk.toColumn)} = ${literal} LIMIT 50;`;
    sql = q;
    void runQuery(0, q);
  }

  function openImportDialog() {
    importOpen = true;
    importTable = activeTable || tables[0] || '';
    importPreview = null;
    importErr = '';
    importConfirmProd = false;
  }

  async function previewImportFile() {
    if (!importPath.trim()) return;
    importBusy = true;
    importErr = '';
    try {
      importPreview = await databaseApi.previewDBImportFile(importPath.trim(), importFormat);
    } catch (err) {
      importPreview = null;
      importErr = String(err);
    } finally {
      importBusy = false;
    }
  }

  async function runDataImport() {
    if (!active || !importPath.trim() || !importTable) return;
    importBusy = true;
    importErr = '';
    try {
      const res = await databaseApi.importDBTableData({
        connectionId: active.id,
        table: importTable,
        filePath: importPath.trim(),
        format: importFormat,
        hasHeader: importHasHeader,
        confirmProd: active.env === 'production' ? importConfirmProd : false,
      });
      onLog('db', 'ok', `Imported ${res.rowsInserted} row(s) into ${importTable} (${res.durationMs} ms)`);
      importOpen = false;
      if (activeTable === importTable) {
        await loadTablePreview(active.id, importTable, 0);
      }
    } catch (err) {
      importErr = String(err);
    } finally {
      importBusy = false;
    }
  }
  let insertOpen = $state(false);
  let insertErr = $state('');
  let inserting = $state(false);
  let insertValues = $state<Record<string, { val: string; isNull: boolean; omit: boolean }>>({});

  let historyOpen = $state(false);
  let historyLoading = $state(false);
  let historyItems = $state.raw<QueryHistoryEntry[]>([]);
  let historyErr = $state('');
  let sqlEditorRef: UiCodeEditor | undefined = $state();

  let lastGridMode = $state<'table' | 'query' | null>(null);
  let lastGridTable = $state('');
  let lastGridQuery = $state('');
  let gridLimit = $state(TABLE_PAGE_SIZE);
  let gridOffset = $state(0);

  let querySeq = 0;
  let tablesSeq = 0;
  let describeSeq = 0;
  let erSeq = 0;
  let planSeq = 0;
  let diffSeq = 0;
  let historySeq = 0;

  let form = $state<DBConnection>(emptyConnForm());
  let password = $state('');

  const sqlConns = $derived(connections.filter((c) => c.engine !== 'redis'));
  const diffTargetConns = $derived(sqlConns.filter((c) => c.id !== selectedId));
  const active = $derived(sqlConns.find((c) => c.id === selectedId) ?? null);
  const resultSets = $derived.by<QueryResultSet[]>(() => {
    if (!result) return [];
    const multi = (result as QueryResult & { resultSets?: QueryResultSet[] }).resultSets;
    if (Array.isArray(multi) && multi.length > 0) return multi;
    return [
      {
        columns: result.columns,
        rows: result.rows,
        rowCount: result.rowCount,
        truncated: result.truncated,
        warning: result.warning,
      },
    ];
  });
  const activeResultSet = $derived<QueryResultSet | null>(resultSets[activeResultSetIdx] ?? resultSets[0] ?? null);
  const resultSetTabs = $derived<UiTabItem[]>(
    resultSets.map((set, idx) => ({
      id: String(idx),
      label: `Result ${idx + 1}`,
      count: set.rowCount,
    })),
  );
  const pkCol = $derived(tableCols.find((c) => c.primaryKey)?.name ?? '');
  const pkIdx = $derived(pkCol && activeResultSet ? activeResultSet.columns.indexOf(pkCol) : -1);
  const canEditRows = $derived(Boolean(activeTable && pkCol && pkIdx >= 0 && active && !active.readOnly));
  const filteredTables = $derived.by(() => {
    const q = tableFilter.trim().toLowerCase();
    if (!q) return tables;
    return tables.filter((t) => t.toLowerCase().includes(q));
  });
  const hasMoreRows = $derived.by(() => {
    if (!activeResultSet) return false;
    const truncated = Boolean(activeResultSet.truncated);
    return truncated || activeResultSet.rows.length >= gridLimit;
  });
  const showingRange = $derived.by(() => {
    if (!result || !activeResultSet) return '';
    if (activeResultSet.columns.length === 0 && result.affectedRows >= 0) {
      return `${result.affectedRows} affected`;
    }
    if (activeResultSet.rows.length === 0) {
      return gridOffset > 0 ? `Showing 0 (offset ${gridOffset})` : 'Showing 0 rows';
    }
    return `Showing ${gridOffset + 1}–${gridOffset + activeResultSet.rows.length}`;
  });
  interface CellPreview {
    isNull: boolean;
    text: string;
    isTrunc: boolean;
    length: number;
  }

  const previewRows = $derived.by<CellPreview[][]>(() => {
    if (!activeResultSet) return [];
    return activeResultSet.rows.map((row) =>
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

  const activeEnvTone = $derived<'ok' | 'warn' | 'err'>(
    active?.env === 'production' ? 'err' : active?.env === 'staging' ? 'warn' : 'ok',
  );

  const exportFormatItems: UiSelectItem[] = [
    { value: 'csv', label: 'CSV (RFC 4180)' },
    { value: 'json', label: 'JSON array' },
    { value: 'sql', label: 'SQL INSERTs' },
  ];

  const bottomTabItems = $derived<UiTabItem[]>([
    { id: 'data', label: 'Data', icon: 'table', count: activeResultSet ? activeResultSet.rowCount : undefined },
    { id: 'schema', label: 'Schema', icon: 'layers', count: tableCols.length || undefined },
    { id: 'plan', label: 'Plan', icon: 'zap', count: queryPlan ? queryPlan.nodes.length : undefined },
    { id: 'er', label: 'ER', icon: 'git-branch', count: erDiagram ? erDiagram.tables.length : undefined },
    { id: 'diff', label: 'Diff / ER', icon: 'git-branch' },
    { id: 'backups', label: 'Backups', icon: 'archive', count: backups.length || undefined },
  ]);

  const dbToolbarMenuItems = $derived.by<UiMenuItem[]>(() => [
    {
      id: 'new-conn',
      label: 'New connection',
      icon: 'plus',
      onSelect: () => {
        if (editingId) cancelEditConn();
        formOpen = true;
      },
    },
    { kind: 'separator', id: 'sep-io' },
    {
      id: 'import-sql',
      label: importingSQL ? 'Importing…' : 'Import .sql',
      icon: 'upload',
      disabled: !active || active.readOnly || importingSQL,
      onSelect: () => void importSQLPicker(),
    },
    {
      id: 'snapshot',
      label: dumping ? 'Saving…' : active?.engine === 'sqlite' ? 'Snapshot' : 'Dump .sql',
      icon: 'download',
      disabled: !active || dumping,
      onSelect: () => void snapshot(),
    },
    { kind: 'separator', id: 'sep-refresh' },
    {
      id: 'refresh',
      label: 'Refresh connections',
      icon: 'refresh',
      onSelect: () => void refresh(true),
    },
  ]);

  const exportMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'csv',
        label: 'Export CSV',
        icon: 'download',
        disabled: !result,
        onSelect: () => void exportAs('csv'),
      },
      {
        id: 'json',
        label: 'Export JSON',
        icon: 'code',
        disabled: !result,
        onSelect: () => void exportAs('json'),
      },
    ];
    if (coreApi.isDesktop()) {
      items.push({
        id: 'stream-export',
        label: 'Stream export to file…',
        icon: 'save',
        disabled: !active || !(sql.trim() || lastGridQuery || activeTable),
        onSelect: () => openStreamExportDialog(),
      });
    }
    if (exported) {
      items.push({ kind: 'separator', id: 'sep-exp' });
      if (coreApi.isDesktop()) {
        items.push({
          id: 'save-exp',
          label: 'Save export to file…',
          icon: 'save',
          onSelect: () => void saveExportToFile(),
        });
      }
      items.push(
        {
          id: 'copy-exp',
          label: 'Copy export',
          icon: 'copy',
          onSelect: () => void copyExport(),
        },
        {
          id: 'hide-exp',
          label: 'Hide export preview',
          icon: 'close',
          onSelect: () => (exported = ''),
        },
      );
    }
    return items;
  });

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
    activeResultSetIdx = 0;
    queryPlan = null;
    planErr = '';
    exported = '';
    erDiagram = null;
    diffResult = null;
    activeTable = '';
    tableCols = [];
    sqlSchema = {};
    tableFKs = [];
    bottomTab = 'data';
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
    planSeq++;
    diffSeq++;
    historySeq++;
    cancelInFlightQuery();
    loadingTables = true;
    const seq = ++tablesSeq;
    try {
      const nextTables = await databaseApi.listDBTables(id);
      if (seq !== tablesSeq) return;
      tables = nextTables;
      void databaseApi
        .getDBSchemaCompletion(id, '')
        .then((schema) => {
          if (seq === tablesSeq) sqlSchema = schema;
        })
        .catch(() => {});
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
    queueMicrotask(() => sqlEditorRef?.focus());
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
      activeResultSetIdx = 0;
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
    bottomTab = 'data';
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
    const fkPromise = databaseApi
      .getDBForeignKeys(connId, '', tbl)
      .then((fks) => {
        if (seq !== describeSeq || active?.id !== connId) return;
        tableFKs = fks;
      })
      .catch(() => {
        if (seq !== describeSeq || active?.id !== connId) return;
        tableFKs = [];
      });
    await Promise.all([describePromise, fkPromise, loadTablePreview(connId, tbl, 0)]);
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
    if (!activeResultSet) return;
    const obj: Record<string, unknown> = {};
    activeResultSet.columns.forEach((col, idx) => {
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
    bottomTab = 'data';
    gridLimit = QUERY_PAGE_SIZE;
    gridOffset = offset;
    lastGridMode = 'query';
    lastGridQuery = sqlText;
    lastGridTable = '';
    try {
      const next = await databaseApi.runDBQuery(qid, connId, sqlText, QUERY_PAGE_SIZE, offset);
      if (seq !== querySeq) return;
      result = next;
      activeResultSetIdx = 0;
      if (historyOpen) void loadHistory();
    } catch (err) {
      if (seq !== querySeq) return;
      errorMsg = String(err);
    } finally {
      if (seq === querySeq) runningId = '';
    }
  }

  async function explainQuery() {
    const sqlText = sql.trim();
    if (!active || !sqlText) return;
    const connId = active.id;
    const seq = ++planSeq;
    explaining = true;
    planErr = '';
    bottomTab = 'plan';
    try {
      const next = await databaseApi.explainDBQuery(connId, sqlText);
      if (seq !== planSeq || active?.id !== connId) return;
      queryPlan = next;
    } catch (err) {
      if (seq !== planSeq || active?.id !== connId) return;
      planErr = String(err);
      queryPlan = null;
    } finally {
      if (seq === planSeq) explaining = false;
    }
  }

  function resolveExportQuery(): string {
    if (sql.trim()) return sql.trim();
    if (lastGridMode === 'query' && lastGridQuery.trim()) return lastGridQuery.trim();
    if (activeTable && active) {
      const q = active.engine === 'mysql' ? `\`${activeTable}\`` : `"${activeTable}"`;
      return `SELECT * FROM ${q}`;
    }
    return '';
  }

  function openStreamExportDialog() {
    streamExportErr = '';
    streamExportProgress = null;
    const base = activeTable || 'query';
    streamExportName = `${base}.${streamExportFormat}`;
    streamExportOpen = true;
  }

  function updateStreamExportFormat(fmt: 'csv' | 'json' | 'sql') {
    streamExportFormat = fmt;
    const stem = streamExportName.replace(/\.(csv|json|sql)$/i, '') || activeTable || 'query';
    streamExportName = `${stem}.${fmt}`;
  }

  async function pickStreamExportDir() {
    try {
      const dir = await coreApi.pickDirectory('Choose export folder', streamExportDir);
      if (dir) streamExportDir = dir;
    } catch (err) {
      streamExportErr = String(err);
    }
  }

  function joinExportPath(dir: string, fileName: string): string {
    const d = dir.trim().replace(/[\\/]+$/, '');
    const sep = d.includes('\\') ? '\\' : '/';
    return `${d}${sep}${fileName.trim()}`;
  }

  async function submitStreamExport() {
    if (!active || streamExporting) return;
    const query = resolveExportQuery();
    if (!query) {
      streamExportErr = 'Enter a SELECT query or select a table to export.';
      return;
    }
    if (!streamExportDir.trim()) {
      streamExportErr = 'Choose an export folder.';
      return;
    }
    const name = streamExportName.trim();
    if (!name || /[\\/]|\.\./.test(name)) {
      streamExportErr = 'Enter a valid file name without path separators.';
      return;
    }
    streamExporting = true;
    streamExportErr = '';
    streamExportProgress = null;
    try {
      const outPath = joinExportPath(streamExportDir, name);
      const res = await databaseApi.exportQueryToFile(active.id, query, streamExportFormat, outPath);
      onLog(
        'db',
        'ok',
        `Streamed ${res.rows.toLocaleString()} rows (${formatBytes(res.bytes)}) to ${res.outPath} in ${res.durationMs} ms`,
      );
      streamExportOpen = false;
    } catch (err) {
      streamExportErr = String(err);
    } finally {
      streamExporting = false;
    }
  }

  function handleBottomTabChange(next: string) {
    const tab = next as 'data' | 'schema' | 'plan' | 'er' | 'diff' | 'backups';
    bottomTab = tab;
    if (tab === 'er' && active && !erDiagram && !loadingER) {
      void loadER();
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
      !streamExportOpen &&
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
  let offExportProgress: (() => void) | null = null;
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
      offExportProgress = Events.On('db:export-progress', (event) => {
        const p = event.data as ExportProgress | undefined;
        if (p && typeof p.rows === 'number') {
          streamExportProgress = p;
        }
      });
    }
  });
  onDestroy(() => {
    offFileDrop?.();
    offFileDrop = null;
    offExportProgress?.();
    offExportProgress = null;
    cancelInFlightQuery();
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="workbench">
  <UiToolbar title="Database">
    {#snippet meta()}
      {#if active}
        <UiStatusDot tone={activeEnvTone} label={active.label} title={active.env} />
        <span class="mono muted truncate">
          {active.engine}{active.engine === 'sqlite' ? '' : ` · ${active.host}:${active.port}`}
        </span>
      {:else}
        <span class="muted">No connection</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      <UiTooltip content={safeModeDefault ? 'Safe Mode ON' : 'Safe Mode OFF'} side="bottom">
        {#snippet child({ props })}
          <span {...props} class="safe-icon" class:safe-on={safeModeDefault} class:safe-off={!safeModeDefault}>
            <Icon name={safeModeDefault ? 'shield' : 'alert-triangle'} size={15} />
          </span>
        {/snippet}
      </UiTooltip>
      <UiButton
        variant="icon"
        icon="history"
        active={historyOpen}
        disabled={!active}
        title="Query history"
        ariaLabel="Query history"
        onclick={toggleHistory}
      />
      <UiButton
        size="sm"
        icon="zap"
        disabled={!active || !sql.trim() || explaining}
        loading={explaining}
        title="Explain query plan (safe read-only, no ANALYZE)"
        onclick={explainQuery}
      >
        Explain
      </UiButton>
      {#if runningId}
        <UiButton size="sm" icon="stop" onclick={cancelInFlightQuery}>Cancel</UiButton>
      {:else}
        <UiButton
          variant="primary"
          size="sm"
          icon="play"
          disabled={!active || !sql.trim()}
          title="Run query (Ctrl+Enter)"
          onclick={() => runQuery(0)}
        >
          Run
        </UiButton>
      {/if}
      <UiDropdownMenu
        triggerClass="btn-icon"
        triggerIcon="more-horizontal"
        align="end"
        ariaLabel="Database actions"
        items={dbToolbarMenuItems}
      />
    {/snippet}
  </UiToolbar>

  {#if loadErr}
    <div class="inline-banner err">
      <span class="truncate">Failed to load database state: {loadErr}</span>
      <UiButton size="sm" onclick={() => refresh(true)}>Retry</UiButton>
    </div>
  {/if}

  {#if active?.readOnly || active?.env === 'production'}
    <div class="inline-banner {active.env === 'production' ? 'err' : 'warn'}">
      <span>
        {#if active.env === 'production'}
          {active.readOnly
            ? 'Production connection (read-only locked). Safe Mode blocks writes and DDL.'
            : 'Production connection (writes unlocked). Safe Mode blocks unguarded writes and DDL.'}
        {:else}
          Read-only lock active. Safe Mode blocks writes and DDL.
        {/if}
      </span>
      <span class="mono banner-tag">
        {active.env === 'production' && active.readOnly ? 'PROD · RO' : active.readOnly ? 'RO' : 'PROD'}
      </span>
    </div>
  {/if}

  {#if dropNotice}
    <div class="inline-banner warn">{dropNotice}</div>
  {/if}

  <div class="wb-body">
    <UiSplitPane
      storageKey="dbSplit"
      defaultSize={250}
      minFirst={190}
      maxFirst={400}
      minSecond={360}
      ariaLabel="Resize database sidebar"
    >
      {#snippet first()}
        <aside class="wb-sidebar db-sidebar">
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
            {formOpen}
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

          <div class="wb-sidebar-head">
            <span class="sidebar-title">Tables</span>
            {#if tables.length > 0}
              <span class="mono muted sidebar-count">{filteredTables.length}/{tables.length}</span>
            {/if}
          </div>

          <div class="sidebar-search">
            <span class="search-ico" aria-hidden="true">
              <Icon name="search" size={13} />
            </span>
            <input
              class="search-in"
              type="text"
              aria-label="Filter tables"
              placeholder="Filter tables…"
              bind:value={tableFilter}
            />
          </div>

          <div class="wb-sidebar-list">
            {#if loadingTables}
              <div class="tbl-skel-wrap">
                <div class="skel tbl-skel"></div>
                <div class="skel tbl-skel"></div>
                <div class="skel tbl-skel"></div>
              </div>
            {:else if tables.length === 0}
              <div class="sidebar-empty-note muted">
                {active ? 'No tables found.' : 'Select a connection.'}
              </div>
            {:else if filteredTables.length === 0}
              <div class="sidebar-empty-note muted">No match for "{tableFilter}".</div>
            {:else}
              {#each filteredTables as tbl (tbl)}
                <button
                  class="list-row tbl-row"
                  class:sel-row={activeTable === tbl}
                  type="button"
                  aria-pressed={activeTable === tbl}
                  onclick={() => selectTable(tbl)}
                >
                  <span class="tbl-ico" aria-hidden="true">
                    <Icon name="table" size={13} />
                  </span>
                  <span class="mono tbl-name" title={tbl}>{tbl}</span>
                </button>
              {/each}
            {/if}
          </div>
        </aside>
      {/snippet}

      {#snippet second()}
        <section
          class="db-main-pane"
          class:drop-active={draggingSQL}
          data-file-drop-target
          aria-label="SQL editor and dump dropzone"
          ondragenter={handleSQLDragEnter}
          ondragover={handleSQLDragOver}
          ondragleave={handleSQLDragLeave}
          ondrop={handleSQLDrop}
        >
          <UiSplitPane
            direction="vertical"
            storageKey="dbEditorSplit"
            defaultSize={200}
            minFirst={110}
            maxFirst={460}
            minSecond={160}
            ariaLabel="Resize SQL editor"
          >
            {#snippet first()}
              <div class="wb-pane sql-pane">
                <div class="wb-pane-head sql-head">
                  <div class="row-gap min-w-0">
                    <span class="pane-label">
                      {draggingSQL ? 'Drop .sql to import' : activeTable ? activeTable : 'SQL'}
                    </span>
                    {#if !draggingSQL && result}
                      <span class="mono muted pane-metrics">{result.rowCount} rows · {result.durationMs} ms</span>
                    {/if}
                  </div>
                  <div class="row-gap-sm">
                    {#if sql}
                      <UiButton
                        variant="icon"
                        size="sm"
                        icon="eraser"
                        title="Clear editor"
                        ariaLabel="Clear SQL editor"
                        onclick={() => (sql = '')}
                      />
                    {/if}
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="upload"
                      disabled={!active || active.readOnly}
                      title="Import CSV or JSON into table"
                      ariaLabel="Import CSV or JSON"
                      onclick={openImportDialog}
                    />
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="history"
                      active={historyOpen}
                      disabled={!active}
                      title="Query history"
                      ariaLabel="Query history"
                      onclick={toggleHistory}
                    />
                  </div>
                </div>
                <UiCodeEditor
                  bind:this={sqlEditorRef}
                  ariaLabel="SQL query editor"
                  lang="sql"
                  {sqlSchema}
                  placeholder="Select a table on the left or write SQL (Ctrl+Enter to run)"
                  bind:value={sql}
                  onRun={() => {
                    if (active && sql.trim() && !runningId) void runQuery(0);
                  }}
                />
                {#if errorMsg}
                  <div class="inline-banner err db-err" role="alert">
                    <span class="err-text">{errorMsg}</span>
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="close"
                      ariaLabel="Dismiss error"
                      onclick={() => (errorMsg = '')}
                    />
                  </div>
                {/if}
              </div>
            {/snippet}

            {#snippet second()}
              <div class="wb-pane results-pane">
                <div class="wb-pane-head db-tabs-bar">
                  <UiTabs
                    variant="underline"
                    size="sm"
                    ariaLabel="Database result tabs"
                    items={bottomTabItems}
                    value={bottomTab}
                    onValueChange={handleBottomTabChange}
                  />
                  {#if bottomTab === 'data' && result}
                    <div class="row-gap-sm tab-bar-actions">
                      {#if activeTable && tableCols.length > 0 && active && !active.readOnly}
                        <UiButton size="sm" variant="ghost" icon="plus" onclick={openInsertModal}>Insert</UiButton>
                      {/if}
                      <span class="mono muted pane-metrics">{showingRange}</span>
                      <UiButton
                        variant="icon"
                        size="sm"
                        icon="chevron-left"
                        disabled={gridOffset === 0 || Boolean(runningId)}
                        title="Previous page"
                        ariaLabel="Previous page"
                        onclick={() => pageGrid(-1)}
                      />
                      <UiButton
                        variant="icon"
                        size="sm"
                        icon="chevron-right"
                        disabled={!hasMoreRows || Boolean(runningId)}
                        title="Next page"
                        ariaLabel="Next page"
                        onclick={() => pageGrid(1)}
                      />
                      <UiDropdownMenu
                        triggerClass="btn-icon sm"
                        triggerIcon="more-horizontal"
                        triggerIconSize={14}
                        align="end"
                        ariaLabel="Data actions"
                        items={exportMenuItems}
                      />
                    </div>
                  {/if}
                </div>

                <div class="db-tab-body">
                  {#if bottomTab === 'schema'}
                    <div class="grid-scroll">
                      {#if !activeTable || tableCols.length === 0}
                        <UiEmptyState
                          centered
                          icon="layers"
                          title="No table selected"
                          description="Select a table from the sidebar to inspect its columns and constraints."
                        />
                      {:else}
                        <table class="schema-table">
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
                                  {#if col.primaryKey}<span class="pk-tag mono">PK</span>{:else}<span class="muted">
                                      —
                                    </span>{/if}
                                </td>
                                <td class="mono muted">{col.default ?? '—'}</td>
                              </tr>
                            {/each}
                          </tbody>
                        </table>
                      {/if}
                    </div>
                  {:else if bottomTab === 'plan'}
                    <QueryPlanView
                      plan={queryPlan}
                      loading={explaining}
                      error={planErr}
                      onRunExplain={active && sql.trim() ? () => void explainQuery() : undefined}
                    />
                  {:else if bottomTab === 'er'}
                    <ERDiagramView
                      diagram={erDiagram}
                      loading={loadingER}
                      onRefresh={active ? () => void loadER() : undefined}
                      onSelectTable={(tbl) => void selectTable(tbl)}
                      onCopyMermaid={(mermaid) => void safeCopy(mermaid, 'Copied Mermaid ER diagram')}
                    />
                  {:else if bottomTab === 'diff'}
                    <SchemaErBackupsSection
                      mode="diff"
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
                  {:else if bottomTab === 'backups'}
                    <SchemaErBackupsSection
                      mode="backups"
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
                  {:else if runningId}
                    <div class="grid-skel-wrap">
                      <div class="skel row-skel"></div>
                      <div class="skel row-skel"></div>
                      <div class="skel row-skel"></div>
                    </div>
                  {:else if !result}
                    <UiEmptyState
                      centered
                      icon="table"
                      title={active ? 'No query result' : 'No connection selected'}
                      description={active
                        ? 'Select a table from the sidebar or run a query above.'
                        : 'Add a connection to browse tables and run SQL.'}
                    >
                      {#snippet action()}
                        {#if !active}
                          <UiButton
                            variant="primary"
                            size="sm"
                            icon="plus"
                            onclick={() => {
                              if (editingId) cancelEditConn();
                              formOpen = true;
                            }}
                          >
                            New connection
                          </UiButton>
                        {/if}
                      {/snippet}
                    </UiEmptyState>
                  {:else}
                    {#if resultSets.length > 1}
                      <div class="result-sets-bar">
                        <UiTabs
                          variant="segmented"
                          size="sm"
                          ariaLabel="Query result sets"
                          items={resultSetTabs}
                          value={String(activeResultSetIdx)}
                          onValueChange={(v) => {
                            activeResultSetIdx = Number(v) || 0;
                            inspectCell = null;
                            editCell = null;
                          }}
                        />
                        <span class="mono muted pane-metrics">{resultSets.length} result sets</span>
                      </div>
                    {/if}
                    {#if activeResultSet?.warning || (resultSets.length === 1 && result.warning)}
                      <div class="inline-banner warn">
                        <span>{activeResultSet?.warning || result.warning}</span>
                      </div>
                    {/if}
                    {#if activeResultSet}
                      <div class="grid-scroll">
                        <table class="data-grid">
                          <thead>
                            <tr>
                              {#each activeResultSet.columns as col, cIdx (cIdx)}<th class="mono">{col}</th>{/each}
                              <th class="col-actions-head" aria-label="Row actions"></th>
                            </tr>
                          </thead>
                          <tbody>
                            {#each activeResultSet.rows as row, rIdx (rIdx)}
                              {@const previewRow = previewRows[rIdx]}
                              <tr>
                                {#each row as cell, cIdx (cIdx)}
                                  {@const colName = activeResultSet.columns[cIdx]}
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
                                      {@const fk = activeTable ? fkByColumn.get(colName.toLowerCase()) : undefined}
                                      {preview.text}
                                      {#if fk}
                                        <button
                                          class="fk-jump-btn"
                                          type="button"
                                          title="Jump to {fk.toTable}.{fk.toColumn} = {preview.text}"
                                          aria-label="Follow foreign key to {fk.toTable}.{fk.toColumn}"
                                          onclick={(e) => {
                                            e.stopPropagation();
                                            jumpForeignKey(fk, cell);
                                          }}
                                        >
                                          <Icon name="arrow-right" size={11} />
                                        </button>
                                      {/if}
                                    {/if}
                                  </td>
                                {/each}
                                <td class="col-actions-cell">
                                  <div class="row-hover-actions">
                                    <UiButton
                                      variant="icon"
                                      size="sm"
                                      icon="copy"
                                      title="Copy row as JSON"
                                      ariaLabel="Copy row as JSON"
                                      onclick={() => copyRowJSON(row)}
                                    />
                                    {#if canEditRows}
                                      <UiButton
                                        variant="icon"
                                        size="sm"
                                        icon="trash"
                                        className="danger"
                                        title="Delete row"
                                        ariaLabel="Delete row"
                                        onclick={() => requestDeleteRow(row[pkIdx])}
                                      />
                                    {/if}
                                  </div>
                                </td>
                              </tr>
                            {/each}
                          </tbody>
                        </table>
                      </div>
                    {/if}

                    {#if inspectCell}
                      <div class="inspector-bar" role="group" aria-label={`Inspect column ${inspectCell.col}`}>
                        <div class="inspector-head">
                          <span class="mono row-gap-sm">
                            <strong>{inspectCell.col}</strong>
                            {#if inspectCell.isNull}
                              <span class="null-badge">NULL</span>
                            {:else if inspectCell.isJSON}
                              <span class="badge off">JSON</span>
                            {/if}
                          </span>
                          <div class="row-gap-sm">
                            <UiButton
                              size="sm"
                              icon="copy"
                              onclick={() => inspectCell && safeCopy(inspectCell.raw, 'Cell value copied')}
                            >
                              Copy
                            </UiButton>
                            <UiButton
                              variant="icon"
                              size="sm"
                              icon="close"
                              ariaLabel="Close inspector"
                              onclick={() => (inspectCell = null)}
                            />
                          </div>
                        </div>
                        {#if inspectCell.isJSON}
                          <div class="inspector-json">
                            <UiCodeEditor
                              ariaLabel="JSON cell inspector"
                              lang="json"
                              readOnly={true}
                              maxHeight="220px"
                              value={inspectCell.formatted}
                            />
                          </div>
                        {:else}
                          <pre class="inspector-body">{inspectCell.formatted}</pre>
                        {/if}
                      </div>
                    {/if}

                    {#if editCell}
                      <div class="editor-bar" role="region" aria-label={`Edit ${activeTable}.${editCell.col}`}>
                        <div class="editor-head">
                          <span class="mono muted">
                            {activeTable}.{editCell.col} ({editCell.pkCol}={String(editCell.pkVal)})
                          </span>
                          <label class="chk">
                            <input type="checkbox" bind:checked={editCell.isNull} />
                            <span>Set NULL</span>
                          </label>
                        </div>
                        <div class="editor-controls">
                          {#if editIsMultiline}
                            <textarea
                              use:autofocusNode
                              class="ui-textarea mono flex-1 editor-ta"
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
                              class="ui-input mono flex-1"
                              aria-label={`New value for ${activeTable}.${editCell.col}`}
                              disabled={editCell.isNull}
                              bind:value={editCell.val}
                              onkeydown={(e) => {
                                if (e.key === 'Enter') void saveCellEdit();
                                if (e.key === 'Escape') editCell = null;
                              }}
                            />
                          {/if}
                          <UiButton variant="primary" size="sm" onclick={saveCellEdit}>Save</UiButton>
                          <UiButton size="sm" onclick={() => (editCell = null)}>Cancel</UiButton>
                        </div>
                      </div>
                    {/if}

                    {#if exported}
                      <div class="export-bar">
                        <span class="mono muted flex-1">Export preview ({exportedFormat.toUpperCase()})</span>
                        {#if coreApi.isDesktop()}
                          <UiButton variant="primary" size="sm" icon="save" onclick={saveExportToFile}>
                            Save file…
                          </UiButton>
                        {/if}
                        <UiButton size="sm" icon="copy" onclick={copyExport}>Copy</UiButton>
                        <UiButton
                          variant="icon"
                          size="sm"
                          icon="close"
                          ariaLabel="Hide export preview"
                          onclick={() => (exported = '')}
                        />
                      </div>
                      <textarea class="export-ta" aria-label="Export preview" readonly value={exported}></textarea>
                    {/if}
                  {/if}
                </div>
              </div>
            {/snippet}
          </UiSplitPane>
        </section>
      {/snippet}
    </UiSplitPane>
  </div>
</div>

<UiDialog open={importOpen} onClose={() => (importOpen = false)} title="Import CSV / JSON" width="600px">
  <div class="insert-fields">
    <div class="insert-row">
      <label class="muted" for="imp-table">Target table</label>
      <UiSelect
        items={tables.map((t) => ({ value: t, label: t }))}
        value={importTable}
        mono={true}
        ariaLabel="Target table for import"
        onValueChange={(next) => (importTable = next)}
      />
    </div>
    <div class="insert-row">
      <label class="muted" for="imp-format">Format</label>
      <UiSelect
        items={[
          { value: 'csv', label: 'CSV' },
          { value: 'json', label: 'JSON / NDJSON' },
        ]}
        value={importFormat}
        ariaLabel="Import file format"
        onValueChange={(next) => (importFormat = next === 'json' ? 'json' : 'csv')}
      />
    </div>
    <div class="insert-row">
      <label class="muted" for="imp-path">Local file path</label>
      <input id="imp-path" class="ui-input mono" type="text" placeholder="C:\data\users.csv" bind:value={importPath} />
    </div>
    {#if importFormat === 'csv'}
      <label class="check-row">
        <input type="checkbox" bind:checked={importHasHeader} />
        <span>First row contains column headers</span>
      </label>
    {/if}
    {#if active?.env === 'production'}
      <label class="check-row">
        <input type="checkbox" bind:checked={importConfirmProd} />
        <span>I confirm importing into production connection "{active.label}"</span>
      </label>
    {/if}
    {#if importErr}
      <div class="field-error" role="alert">{importErr}</div>
    {/if}
    {#if importPreview}
      <div class="mono muted import-est">
        {importPreview.columns.length} column(s) · ~{importPreview.totalEstimate} row(s)
      </div>
      <div class="import-preview-wrap">
        <table class="grid mono">
          <thead>
            <tr>
              {#each importPreview.columns as c (c)}<th>{c}</th>{/each}
            </tr>
          </thead>
          <tbody>
            {#each importPreview.sampleRows as sr, ri (ri)}
              <tr>
                {#each sr as val, ci (ci)}<td>{val}</td>{/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
    <div class="row-gap-sm import-actions">
      <UiButton size="sm" disabled={importBusy || !importPath.trim()} onclick={previewImportFile}>Preview</UiButton>
      <UiButton
        variant="primary"
        size="sm"
        disabled={importBusy ||
          !importPath.trim() ||
          !importTable ||
          (active?.env === 'production' && !importConfirmProd)}
        onclick={runDataImport}
      >
        {importBusy ? 'Importing…' : 'Import rows'}
      </UiButton>
      <UiButton size="sm" variant="ghost" onclick={() => (importOpen = false)}>Cancel</UiButton>
    </div>
  </div>
</UiDialog>

<UiDialog open={historyOpen} onClose={() => (historyOpen = false)} title="Query history" width="620px">
  {#if historyLoading}
    <div class="stack-sm">
      <div class="skel hist-skel"></div>
      <div class="skel hist-skel"></div>
      <div class="skel hist-skel"></div>
    </div>
  {:else if historyErr}
    <div class="field-error" role="alert">{historyErr}</div>
  {:else if historyItems.length === 0}
    <UiEmptyState
      centered
      icon="history"
      title="No saved queries"
      description="Executed queries for this connection appear here."
    />
  {:else}
    <div class="history-list">
      {#each historyItems as item (item.id)}
        <button class="list-row history-item" type="button" onclick={() => restoreHistoryItem(item.statement)}>
          <span class="mono history-sql">{item.statement}</span>
          <span class="mono muted history-meta">{item.durationMs} ms</span>
        </button>
      {/each}
    </div>
  {/if}
</UiDialog>

<UiDialog
  open={insertOpen}
  onClose={() => {
    if (!inserting) insertOpen = false;
  }}
  title={`Insert row — ${activeTable}`}
  level="modal"
  width="560px"
  dismissible={!inserting}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void submitInsertRow();
    }}
  >
    <div class="insert-fields">
      {#each tableCols as col (col.name)}
        {#if insertValues[col.name]}
          <div class="insert-row">
            <label for={`ins-${col.name}`} class="mono">
              {col.name} <span class="muted">({col.type}{col.primaryKey ? ', PK' : ''})</span>
            </label>
            <input
              id={`ins-${col.name}`}
              class="ui-input mono"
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
                <span>Omit</span>
              </label>
              <label class="chk">
                <input
                  type="checkbox"
                  disabled={insertValues[col.name].omit}
                  bind:checked={insertValues[col.name].isNull}
                />
                <span>NULL</span>
              </label>
            </div>
          </div>
        {/if}
      {/each}
    </div>
    {#if insertErr}<div class="field-error" role="alert">{insertErr}</div>{/if}
    <div class="form-actions">
      <UiButton disabled={inserting} onclick={() => (insertOpen = false)}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" disabled={inserting} loading={inserting}>
        {inserting ? 'Inserting…' : 'Insert row'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<UiDialog
  open={streamExportOpen}
  onClose={() => {
    if (!streamExporting) streamExportOpen = false;
  }}
  title="Stream export query to file"
  level="modal"
  width="520px"
  dismissible={!streamExporting}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void submitStreamExport();
    }}
  >
    <div class="form-field">
      <span class="form-label">Format</span>
      <UiSelect
        ariaLabel="Export format"
        items={exportFormatItems}
        value={streamExportFormat}
        onValueChange={(v) => updateStreamExportFormat((v as 'csv' | 'json' | 'sql') || 'csv')}
      />
    </div>
    <div class="form-field">
      <label class="form-label" for="stream-export-dir">Destination folder</label>
      <div class="row-gap-sm">
        <input
          id="stream-export-dir"
          class="ui-input mono flex-1"
          disabled={streamExporting}
          placeholder="Select folder…"
          bind:value={streamExportDir}
        />
        <UiButton size="sm" disabled={streamExporting} onclick={pickStreamExportDir}>Browse…</UiButton>
      </div>
    </div>
    <div class="form-field">
      <label class="form-label" for="stream-export-name">File name</label>
      <input
        id="stream-export-name"
        class="ui-input mono"
        disabled={streamExporting}
        placeholder={`query.${streamExportFormat}`}
        bind:value={streamExportName}
      />
    </div>
    {#if streamExportProgress}
      <div class="export-progress mono muted">
        {streamExportProgress.rows.toLocaleString()} rows · {formatBytes(streamExportProgress.bytes)}
        {streamExportProgress.done ? ' · Done' : ''}
      </div>
    {/if}
    {#if streamExportErr}<div class="field-error" role="alert">{streamExportErr}</div>{/if}
    <div class="form-actions">
      <UiButton disabled={streamExporting} onclick={() => (streamExportOpen = false)}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" disabled={streamExporting} loading={streamExporting}>
        {streamExporting ? 'Exporting…' : 'Export'}
      </UiButton>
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
  .safe-icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 26px;
    height: 26px;
  }
  .safe-icon.safe-on {
    color: var(--teal);
  }
  .safe-icon.safe-off {
    color: var(--accent);
  }
  .banner-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .db-sidebar {
    height: 100%;
  }
  .sidebar-title {
    font-size: 0.7857rem;
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--muted);
  }
  .sidebar-count {
    font-size: 0.7857rem;
  }
  .sidebar-search {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 10px;
    height: 32px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex: none;
  }
  .search-ico {
    color: var(--muted);
    display: inline-flex;
    flex: none;
  }
  .search-in {
    flex: 1;
    min-width: 0;
    border: none;
    background: transparent;
    color: var(--text);
    font-size: 0.8571rem;
    padding: 0;
    outline: none;
  }
  .search-in::placeholder {
    color: var(--muted);
  }
  .tbl-skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px;
  }
  .tbl-skel {
    height: 24px;
    width: 100%;
  }
  .sidebar-empty-note {
    padding: 12px;
    font-size: 0.8571rem;
  }
  .tbl-row {
    width: 100%;
    text-align: left;
    gap: 7px;
    padding: 6px 10px;
    cursor: pointer;
  }
  .tbl-ico {
    color: var(--muted);
    display: inline-flex;
    flex: none;
  }
  .tbl-row.sel-row .tbl-ico {
    color: var(--accent);
  }
  .tbl-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .db-main-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    height: 100%;
    overflow: hidden;
  }
  .db-main-pane.drop-active {
    outline: 2px dashed var(--accent);
    outline-offset: -2px;
  }
  .sql-pane,
  .results-pane {
    height: 100%;
  }
  .sql-head {
    min-height: 34px;
  }
  .pane-label {
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .pane-metrics {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .db-err {
    border-top: 1px solid var(--red-border);
    border-bottom: none;
    max-height: 88px;
    overflow-y: auto;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
  .db-tabs-bar {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .tab-bar-actions {
    flex: none;
    min-width: 0;
  }
  .db-tab-body {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .result-sets-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .export-progress {
    font-size: 0.7857rem;
    padding: 6px 10px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .grid-skel-wrap {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .row-skel {
    height: 24px;
    width: 100%;
  }
  .grid-scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .grid-scroll thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg-ctx);
    padding: 7px 12px;
    white-space: nowrap;
  }
  .data-grid tbody tr {
    content-visibility: auto;
    contain-intrinsic-size: 0 28px;
  }
  .data-grid tbody tr:hover {
    background: var(--row-hover);
  }
  .data-grid td,
  .schema-table td {
    padding: 5px 12px;
  }
  .cell-td {
    cursor: pointer;
    max-width: 320px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .cell-td.editable:hover {
    background: var(--surface-2);
  }
  .null-badge {
    font-style: italic;
    color: var(--muted);
    background: var(--surface-2);
    padding: 1px 5px;
    border-radius: var(--radius-xs);
    font-size: 0.7857rem;
  }
  .pk-tag {
    color: var(--accent);
    font-size: 0.7857rem;
    font-weight: 600;
  }
  .col-actions-head,
  .col-actions-cell {
    width: 62px;
    text-align: right;
    white-space: nowrap;
  }
  .inspector-bar,
  .editor-bar {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px 14px;
    background: var(--bg-ctx);
    border-top: 1px solid var(--border-strong);
    flex: none;
  }
  .inspector-head,
  .editor-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
  }
  .inspector-body {
    margin: 0;
    max-height: 150px;
    overflow: auto;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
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
    gap: 8px;
  }
  .editor-ta {
    min-height: 70px;
    resize: vertical;
  }
  .export-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 14px;
    background: var(--bg-ctx);
    border-top: 1px solid var(--border);
    font-size: 0.8571rem;
    flex: none;
  }
  .export-ta {
    width: 100%;
    height: 120px;
    padding: 8px 14px;
    border: none;
    border-top: 1px solid var(--border);
    background: var(--bg-deep);
    color: var(--text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    resize: vertical;
    flex: none;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
    cursor: pointer;
  }
  .chk input {
    margin: 0;
  }
  .hist-skel {
    height: 30px;
    width: 100%;
  }
  .history-list {
    display: flex;
    flex-direction: column;
    max-height: 55dvh;
    overflow-y: auto;
    border-top: 1px solid var(--border);
  }
  .history-item {
    width: 100%;
    text-align: left;
    cursor: pointer;
    justify-content: space-between;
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
  .insert-flags {
    display: flex;
    gap: 12px;
  }
  .fk-jump-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-left: 6px;
    padding: 1px 3px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--accent);
    cursor: pointer;
    vertical-align: middle;
  }
  .fk-jump-btn:hover {
    background: var(--surface-hover);
  }
  .inspector-json {
    border-top: 1px solid var(--border);
    max-height: 240px;
    overflow: auto;
  }
  .import-est {
    font-size: 0.7857rem;
  }
  .import-preview-wrap {
    max-height: 180px;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .import-actions {
    justify-content: flex-end;
    padding-top: 4px;
  }
</style>
