import { coreApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { copyText, loadPref, savePref } from '../../lib/ui';
import { databaseApi, type QueryPlan, type QueryResultSet } from '../../modules/database/api';
import { sshApi } from '../../modules/ssh/api';
import type { QueryHistoryEntry } from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import type {
  BackupInfo,
  ColumnInfo,
  DBConnection,
  ERDiagram,
  ForeignKeyEdge,
  QueryResult,
  SchemaDiff,
  SSHHost,
} from '../../lib/types';
import {
  buildCellPreviews,
  buildForeignKeyJumpSQL,
  emptyConnForm,
  formatBytes,
  formatPKSummary,
  inspectCellValue,
  isSingleReadOnlyQuery,
  MAX_SQL_DROP_BYTES,
  QUERY_PAGE_SIZE,
  serializeRowPK,
  TABLE_PAGE_SIZE,
  type BottomTab,
  type CellPreview,
  type DeleteRowTarget,
  type EditCellState,
  type InspectCellState,
  type PendingSQLImport,
  type StagedRowEdit,
} from './dbHelpers';

export interface DbControllerOptions {
  onLog: (source: string, level: string, message: string) => void;
  getIsPopout: () => boolean;
  getInitialTargetId: () => string;
  focusEditor: () => void;
}

export class DbController {
  private readonly opts: DbControllerOptions;
  private targetApplied = false;
  private dragDepth = 0;

  private querySeq = 0;
  private tablesSeq = 0;
  private describeSeq = 0;
  private erSeq = 0;
  private planSeq = 0;
  private diffSeq = 0;
  private historySeq = 0;

  connections = $state.raw<DBConnection[]>([]);
  sshHosts = $state.raw<SSHHost[]>([]);
  engines = $state.raw<string[]>(['mysql', 'postgres', 'sqlite']);
  backups = $state.raw<BackupInfo[]>([]);
  selectedId = $state(loadPref('dbConnId', ''));
  pgSchemas = $state.raw<string[]>([]);
  selectedSchema = $state('');
  tables = $state.raw<string[]>([]);
  tableFilter = $state('');
  sql = $state('');
  queryTimeoutSec = $state(30);
  result = $state.raw<QueryResult | null>(null);
  errorMsg = $state('');
  loadErr = $state('');
  formErr = $state('');
  dropNotice = $state('');
  loadingConns = $state(false);
  loadingTables = $state(false);
  runningId = $state('');
  dumping = $state(false);
  diffing = $state(false);
  loadingER = $state(false);
  pruning = $state(false);
  testingId = $state('');
  editingId = $state('');
  formOpen = $state(false);
  exported = $state('');
  exportedFormat = $state<'csv' | 'json'>('csv');
  diffTargetId = $state('');
  diffResult = $state.raw<SchemaDiff | null>(null);
  restoreTarget = $state<BackupInfo | null>(null);
  deleteBackupTarget = $state<BackupInfo | null>(null);
  restoreSQLTarget = $state<BackupInfo | null>(null);
  deleteConnTarget = $state<DBConnection | null>(null);
  pruneConfirmOpen = $state(false);
  pendingSQLImport = $state<PendingSQLImport | null>(null);
  deleteRowTarget = $state<DeleteRowTarget | null>(null);
  draggingSQL = $state(false);
  importingSQL = $state(false);
  activeTable = $state('');
  tableCols = $state.raw<ColumnInfo[]>([]);
  bottomTab = $state<BottomTab>('data');
  erDiagram = $state.raw<ERDiagram | null>(null);
  activeResultSetIdx = $state(0);
  queryPlan = $state.raw<QueryPlan | null>(null);
  explaining = $state(false);
  planErr = $state('');
  streamExportOpen = $state(false);
  editCell = $state<EditCellState | null>(null);
  stagedEdits = $state.raw<StagedRowEdit[]>([]);
  batchPreviewSql = $state('');
  batchApplying = $state(false);
  pendingProdBatchConfirm = $state(false);
  inspectCell = $state<InspectCellState | null>(null);
  sqlSchema = $state.raw<Record<string, string[]>>({});
  tableFKs = $state.raw<ForeignKeyEdge[]>([]);
  importOpen = $state(false);
  insertOpen = $state(false);
  historyOpen = $state(false);
  historyLoading = $state(false);
  historyItems = $state.raw<QueryHistoryEntry[]>([]);
  historyErr = $state('');

  lastGridMode = $state<'table' | 'query' | null>(null);
  lastGridTable = $state('');
  lastGridQuery = $state('');
  gridLimit = $state(TABLE_PAGE_SIZE);
  gridOffset = $state(0);

  form = $state<DBConnection>(emptyConnForm());
  password = $state('');

  sqlConns = $derived(this.connections.filter((c) => c.engine !== 'redis'));
  diffTargetConns = $derived(this.sqlConns.filter((c) => c.id !== this.selectedId));
  active = $derived(this.sqlConns.find((c) => c.id === this.selectedId) ?? null);
  resultSets = $derived.by<QueryResultSet[]>(() => {
    if (!this.result) return [];
    const multi = (this.result as QueryResult & { resultSets?: QueryResultSet[] }).resultSets;
    if (Array.isArray(multi) && multi.length > 0) return multi;
    return [
      {
        columns: this.result.columns,
        rows: this.result.rows,
        rowCount: this.result.rowCount,
        truncated: this.result.truncated,
        warning: this.result.warning,
      },
    ];
  });
  activeResultSet = $derived<QueryResultSet | null>(
    this.resultSets[this.activeResultSetIdx] ?? this.resultSets[0] ?? null,
  );
  pkCols = $derived(this.tableCols.filter((c) => c.primaryKey).map((c) => c.name));
  canEditRows = $derived(
    Boolean(
      this.lastGridMode === 'table' &&
      this.activeTable &&
      this.pkCols.length > 0 &&
      this.activeResultSet &&
      this.pkCols.every((c) => this.activeResultSet!.columns.includes(c)) &&
      this.active &&
      !this.active.readOnly,
    ),
  );
  filteredTables = $derived.by(() => {
    const q = this.tableFilter.trim().toLowerCase();
    if (!q) return this.tables;
    return this.tables.filter((t) => t.toLowerCase().includes(q));
  });
  fkByColumn = $derived.by(() => {
    const map = new Map<string, ForeignKeyEdge>();
    if (this.lastGridMode !== 'table') return map;
    for (const fk of this.tableFKs) map.set(fk.fromColumn.toLowerCase(), fk);
    return map;
  });
  hasMoreRows = $derived.by(() => {
    if (!this.activeResultSet) return false;
    return Boolean(this.activeResultSet.truncated) || this.activeResultSet.rows.length >= this.gridLimit;
  });
  showingRange = $derived.by(() => {
    if (!this.result || !this.activeResultSet) return '';
    if (this.activeResultSet.columns.length === 0 && this.result.affectedRows >= 0) {
      return `${this.result.affectedRows} affected`;
    }
    if (this.activeResultSet.rows.length === 0) {
      return this.gridOffset > 0 ? `Showing 0 (offset ${this.gridOffset})` : 'Showing 0 rows';
    }
    return `Showing ${this.gridOffset + 1}–${this.gridOffset + this.activeResultSet.rows.length}`;
  });
  previewRows = $derived.by<CellPreview[][]>(() => buildCellPreviews(this.activeResultSet));
  activeEnvTone = $derived<'ok' | 'warn' | 'err'>(
    this.active?.env === 'production' ? 'err' : this.active?.env === 'staging' ? 'warn' : 'ok',
  );
  importConfirmMessage = $derived.by(() => {
    if (!this.pendingSQLImport || !this.active) return '';
    const sizeText =
      this.pendingSQLImport.sizeBytes !== undefined
        ? ` (${formatBytes(this.pendingSQLImport.sizeBytes)})`
        : ' (from disk)';
    return `Import "${this.pendingSQLImport.fileName}"${sizeText} into "${this.active.label}" [${this.active.env}]? This may modify or overwrite data.`;
  });

  constructor(opts: DbControllerOptions) {
    this.opts = opts;
  }

  safeCopy = async (text: string, okMsg: string) => {
    const ok = await copyText(text);
    if (ok) this.opts.onLog('db', 'ok', okMsg);
    else this.opts.onLog('db', 'warn', 'Clipboard write failed — copy manually.');
  };

  cancelInFlightQuery = () => {
    if (!this.runningId) return;
    const prevId = this.runningId;
    this.runningId = '';
    void databaseApi.cancelDBQuery(prevId).catch(() => undefined);
  };

  refresh = async (force = false) => {
    this.loadingConns = true;
    this.loadErr = '';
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
      this.connections = nextConns;
      this.sshHosts = nextSSH;
      this.backups = nextBackups;
      if (nextEngines.length > 0) this.engines = nextEngines;
      const nextSQL = nextConns.filter((c) => c.engine !== 'redis');
      const initialTargetId = this.opts.getInitialTargetId();
      if (!this.targetApplied && initialTargetId && initialTargetId !== 'default') {
        this.targetApplied = true;
        const targetConn = nextSQL.find((c) => c.id === initialTargetId);
        if (targetConn) {
          await this.pickConn(targetConn.id);
          return;
        }
        this.opts.onLog('db', 'warn', `Requested database connection "${initialTargetId}" was not found.`);
      }
      if (nextSQL.length === 0) {
        this.selectedId = '';
        this.tables = [];
        this.result = null;
        this.activeTable = '';
        this.tableCols = [];
      } else if (!nextSQL.some((c) => c.id === this.selectedId)) {
        await this.pickConn(nextSQL[0].id);
      } else if (this.selectedId) {
        await this.pickConn(this.selectedId);
      }
    } catch (err) {
      this.loadErr = String(err);
      this.opts.onLog('db', 'err', this.loadErr);
    } finally {
      this.loadingConns = false;
    }
  };

  pickConn = async (id: string) => {
    this.selectedId = id;
    if (!this.opts.getIsPopout()) savePref('dbConnId', id);
    this.errorMsg = '';
    this.dropNotice = '';
    this.pgSchemas = [];
    this.selectedSchema = '';
    this.tables = [];
    this.tableFilter = '';
    this.result = null;
    this.activeResultSetIdx = 0;
    this.queryPlan = null;
    this.planErr = '';
    this.exported = '';
    this.erDiagram = null;
    this.diffResult = null;
    this.activeTable = '';
    this.tableCols = [];
    this.sqlSchema = {};
    this.tableFKs = [];
    this.bottomTab = 'data';
    this.editCell = null;
    this.stagedEdits = [];
    this.batchPreviewSql = '';
    this.pendingProdBatchConfirm = false;
    this.inspectCell = null;
    this.insertOpen = false;
    this.historyOpen = false;
    this.historyItems = [];
    this.deleteRowTarget = null;
    this.lastGridMode = null;
    this.lastGridTable = '';
    this.lastGridQuery = '';
    this.gridOffset = 0;
    if (this.diffTargetId === id) this.diffTargetId = '';
    this.querySeq++;
    this.describeSeq++;
    this.erSeq++;
    this.planSeq++;
    this.diffSeq++;
    this.historySeq++;
    this.cancelInFlightQuery();
    this.loadingTables = true;
    const seq = ++this.tablesSeq;
    const targetConn = this.sqlConns.find((c) => c.id === id);
    try {
      const [nextTables, nextSchemas] = await Promise.all([
        databaseApi.listDBTablesInSchema(id, ''),
        targetConn?.engine === 'postgres' ? databaseApi.listDBSchemas(id).catch(() => []) : Promise.resolve([]),
      ]);
      if (seq !== this.tablesSeq) return;
      this.tables = nextTables;
      this.pgSchemas = nextSchemas;
      void databaseApi
        .getDBSchemaCompletion(id, '')
        .then((schema) => {
          if (seq === this.tablesSeq) this.sqlSchema = schema;
        })
        .catch((err) => {
          if (seq === this.tablesSeq) this.opts.onLog('db', 'warn', `Schema autocomplete failed: ${String(err)}`);
        });
    } catch (err) {
      if (seq !== this.tablesSeq) return;
      this.tables = [];
      this.pgSchemas = [];
      this.errorMsg = String(err);
    } finally {
      if (seq === this.tablesSeq) this.loadingTables = false;
    }
  };

  selectSchema = async (schema: string) => {
    if (!this.active) return;
    const connId = this.active.id;
    this.selectedSchema = schema;
    this.loadingTables = true;
    const seq = ++this.tablesSeq;
    try {
      const nextTables = await databaseApi.listDBTablesInSchema(connId, schema);
      if (seq !== this.tablesSeq || this.active?.id !== connId) return;
      this.tables = nextTables;
    } catch (err) {
      if (seq === this.tablesSeq && this.active?.id === connId) this.errorMsg = String(err);
    } finally {
      if (seq === this.tablesSeq) this.loadingTables = false;
    }
  };

  startEditConn = (c: DBConnection) => {
    this.editingId = c.id;
    this.form = { ...c };
    this.password = '';
    this.formErr = '';
    this.formOpen = true;
  };

  cancelEditConn = () => {
    this.editingId = '';
    this.form = emptyConnForm();
    this.password = '';
    this.formErr = '';
  };

  testConn = async (c: DBConnection) => {
    this.testingId = c.id;
    this.errorMsg = '';
    try {
      await databaseApi.testDBConnection(c.id);
      this.opts.onLog('db', 'ok', `Connection "${c.label}" succeeded`);
    } catch (err) {
      this.errorMsg = `Test failed for "${c.label}": ${String(err)}`;
      this.opts.onLog('db', 'err', this.errorMsg);
    } finally {
      this.testingId = '';
    }
  };

  confirmDeleteConn = async () => {
    const tgt = this.deleteConnTarget;
    this.deleteConnTarget = null;
    if (!tgt) return;
    try {
      await databaseApi.deleteDBConnection(tgt.id);
      invalidateCache('db:connections');
      if (this.editingId === tgt.id) this.cancelEditConn();
      if (this.selectedId === tgt.id) this.selectedId = '';
      this.opts.onLog('db', 'ok', `Deleted connection "${tgt.label}"`);
      await this.refresh(false);
    } catch (err) {
      this.errorMsg = String(err);
      this.opts.onLog('db', 'err', this.errorMsg);
    }
  };

  pickSQLiteFile = async () => {
    try {
      const picked = await coreApi.pickFile('Select SQLite database', 'SQLite Database', '*.db;*.sqlite;*.sqlite3');
      if (picked) this.form.filePath = picked;
    } catch (err) {
      this.opts.onLog('db', 'err', String(err));
    }
  };

  saveConn = async () => {
    this.formErr = '';
    if (!this.form.label.trim()) return void (this.formErr = 'Enter a connection label.');
    if (this.form.engine === 'sqlite') {
      if (!this.form.filePath.trim()) return void (this.formErr = 'Select or enter a SQLite file path.');
    } else {
      if (!this.form.host.trim()) return void (this.formErr = 'Enter a database host.');
      const p = Number(this.form.port);
      if (!Number.isInteger(p) || p < 1 || p > 65535) return void (this.formErr = 'Enter a valid port (1–65535).');
      if (!this.form.username.trim()) return void (this.formErr = 'Enter a username.');
      if (!this.form.databaseName.trim()) return void (this.formErr = 'Enter a database name.');
    }
    const payload: DBConnection = {
      ...this.form,
      id: this.editingId || '',
      label: this.form.label.trim(),
      host: this.form.host.trim(),
      port: Number(this.form.port) || 0,
      username: this.form.username.trim(),
      databaseName: this.form.databaseName.trim(),
      filePath: this.form.filePath.trim(),
      readOnly: this.form.env === 'production' ? true : this.form.readOnly,
      tlsMode: this.form.engine === 'sqlite' ? '' : this.form.tlsMode || '',
    };
    const pw = this.password;
    try {
      const saved = await databaseApi.saveDBConnection(payload, pw);
      invalidateCache('db:connections');
      this.editingId = '';
      this.form = emptyConnForm();
      this.formOpen = false;
      this.opts.onLog('db', 'ok', `Saved connection "${saved.label}"`);
      await this.refresh(false);
      await this.pickConn(saved.id);
    } catch (err) {
      this.formErr = String(err);
    } finally {
      this.password = '';
    }
  };

  loadHistory = async () => {
    if (!this.active) return;
    const seq = ++this.historySeq;
    this.historyLoading = true;
    this.historyErr = '';
    try {
      const rows = await databaseApi.listQueryHistory(this.active.id);
      if (seq === this.historySeq) this.historyItems = rows;
    } catch (err) {
      if (seq === this.historySeq) this.historyErr = String(err);
    } finally {
      if (seq === this.historySeq) this.historyLoading = false;
    }
  };

  toggleHistory = () => {
    this.historyOpen = !this.historyOpen;
    if (this.historyOpen) void this.loadHistory();
  };

  restoreHistoryItem = (stmt: string) => {
    this.sql = stmt;
    this.historyOpen = false;
    queueMicrotask(() => this.opts.focusEditor());
  };

  loadER = async () => {
    if (!this.active) return;
    const connId = this.active.id;
    const seq = ++this.erSeq;
    this.loadingER = true;
    this.errorMsg = '';
    try {
      const next = await databaseApi.getDBERDiagram(connId);
      if (seq === this.erSeq) this.erDiagram = next;
    } catch (err) {
      if (seq === this.erSeq) this.errorMsg = String(err);
    } finally {
      if (seq === this.erSeq) this.loadingER = false;
    }
  };

  loadTablePreview = async (connId: string, tbl: string, offset = 0) => {
    this.cancelInFlightQuery();
    const qSeq = ++this.querySeq;
    this.errorMsg = '';
    this.inspectCell = null;
    this.editCell = null;
    this.gridLimit = TABLE_PAGE_SIZE;
    this.gridOffset = offset;
    this.lastGridMode = 'table';
    this.lastGridTable = tbl;
    this.lastGridQuery = '';
    try {
      const next = await databaseApi.previewDBTable(connId, tbl, TABLE_PAGE_SIZE, offset);
      if (qSeq !== this.querySeq || this.active?.id !== connId) return;
      this.result = next;
      this.activeResultSetIdx = 0;
    } catch (err) {
      if (qSeq !== this.querySeq || this.active?.id !== connId) return;
      this.errorMsg = String(err);
    }
  };

  selectTable = async (tbl: string) => {
    if (!this.active) return;
    const connId = this.active.id;
    const seq = ++this.describeSeq;
    this.activeTable = tbl;
    this.bottomTab = 'data';
    this.editCell = null;
    this.stagedEdits = [];
    this.batchPreviewSql = '';
    this.pendingProdBatchConfirm = false;
    this.inspectCell = null;
    this.insertOpen = false;
    this.errorMsg = '';
    const describePromise = databaseApi
      .describeDBTable(connId, tbl)
      .then((cols) => {
        if (seq === this.describeSeq && this.active?.id === connId) this.tableCols = cols;
      })
      .catch((err) => {
        if (seq === this.describeSeq && this.active?.id === connId) {
          this.tableCols = [];
          this.opts.onLog('db', 'warn', `Failed to describe ${tbl}: ${String(err)}`);
        }
      });
    const fkPromise = databaseApi
      .getDBForeignKeys(connId, '', tbl)
      .then((fks) => {
        if (seq === this.describeSeq && this.active?.id === connId) this.tableFKs = fks;
      })
      .catch((err) => {
        if (seq === this.describeSeq && this.active?.id === connId) {
          this.tableFKs = [];
          this.opts.onLog('db', 'warn', `Failed to load foreign keys for ${tbl}: ${String(err)}`);
        }
      });
    await Promise.all([describePromise, fkPromise, this.loadTablePreview(connId, tbl, 0)]);
  };

  /** Safely refreshes the grid after a row write without ever re-executing mutating editor SQL. */
  refreshGridAfterWrite = async (connId: string, table: string) => {
    if (this.lastGridMode === 'table' && this.lastGridTable === table) {
      await this.loadTablePreview(connId, table, this.gridOffset);
    } else if (this.lastGridMode === 'query' && isSingleReadOnlyQuery(this.lastGridQuery)) {
      await this.runQuery(this.gridOffset, this.lastGridQuery);
    } else if (table) {
      await this.loadTablePreview(connId, table, 0);
    }
  };

  jumpForeignKey = (fk: ForeignKeyEdge, cellVal: unknown) => {
    if (!this.active || cellVal === null || cellVal === undefined) return;
    const q = buildForeignKeyJumpSQL(this.active.engine, fk, cellVal);
    this.sql = q;
    void this.runQuery(0, q);
  };

  openCellEditor = (pkValues: Record<string, unknown>, col: string, cell: unknown) => {
    this.editCell = {
      pkValues,
      pkSummary: formatPKSummary(pkValues),
      rowKey: serializeRowPK(pkValues),
      col,
      val: cell === null ? '' : String(cell),
      isNull: cell === null,
    };
  };

  stageCellEdit = () => {
    if (!this.editCell) return;
    const ed = this.editCell;
    const newVal: unknown = ed.isNull ? null : ed.val;
    const id = `upd:${ed.rowKey}:${ed.col}`;
    const entry: StagedRowEdit = {
      id,
      op: 'update',
      rowKey: ed.rowKey,
      key: ed.pkValues,
      keySummary: ed.pkSummary,
      targetCol: ed.col,
      newVal,
    };
    this.stagedEdits = [...this.stagedEdits.filter((item) => item.id !== id), entry];
    this.batchPreviewSql = '';
    this.editCell = null;
  };

  saveCellEditNow = async () => {
    if (!this.active || !this.activeTable || !this.editCell) return;
    if (this.active.env === 'production') {
      this.stageCellEdit();
      this.pendingProdBatchConfirm = true;
      return;
    }
    const connId = this.active.id;
    const table = this.activeTable;
    const ed = this.editCell;
    const newVal: unknown = ed.isNull ? null : ed.val;
    try {
      await databaseApi.updateDBRowByKey(connId, table, ed.pkValues, ed.col, newVal);
      this.opts.onLog('db', 'ok', `Updated ${table}.${ed.col} (${ed.pkSummary})`);
      this.editCell = null;
      await this.refreshGridAfterWrite(connId, table);
    } catch (err) {
      this.errorMsg = String(err);
    }
  };

  previewBatchEdits = async () => {
    if (!this.active || !this.activeTable || this.stagedEdits.length === 0) return;
    try {
      const payload = this.stagedEdits.map((e) => ({
        op: e.op,
        key: e.key,
        targetCol: e.targetCol,
        newVal: e.newVal,
      }));
      this.batchPreviewSql = await databaseApi.previewDBBatchEditsSQL(this.active.id, this.activeTable, payload);
    } catch (err) {
      this.errorMsg = String(err);
    }
  };

  discardBatchEdits = () => {
    this.stagedEdits = [];
    this.batchPreviewSql = '';
    this.pendingProdBatchConfirm = false;
  };

  requestApplyBatchEdits = () => {
    if (!this.active || !this.activeTable || this.stagedEdits.length === 0 || this.batchApplying) return;
    if (this.active.env === 'production') {
      this.pendingProdBatchConfirm = true;
      return;
    }
    void this.applyBatchEdits(false);
  };

  applyBatchEdits = async (confirmProd: boolean) => {
    this.pendingProdBatchConfirm = false;
    if (!this.active || !this.activeTable || this.stagedEdits.length === 0 || this.batchApplying) return;
    const connId = this.active.id;
    const table = this.activeTable;
    const count = this.stagedEdits.length;
    const payload = this.stagedEdits.map((e) => ({
      op: e.op,
      key: e.key,
      targetCol: e.targetCol,
      newVal: e.newVal,
    }));
    this.batchApplying = true;
    this.errorMsg = '';
    try {
      await databaseApi.applyDBBatchEditsConfirmed(connId, table, payload, confirmProd);
      this.stagedEdits = [];
      this.batchPreviewSql = '';
      this.opts.onLog('db', 'ok', `Applied ${count} staged change${count === 1 ? '' : 's'} to ${table}`);
      await this.refreshGridAfterWrite(connId, table);
    } catch (err) {
      this.errorMsg = String(err);
    } finally {
      this.batchApplying = false;
    }
  };

  openCellInspector = (col: string, cell: unknown) => {
    this.inspectCell = inspectCellValue(col, cell);
  };

  copyRowJSON = (row: unknown[]) => {
    if (!this.activeResultSet) return;
    const obj: Record<string, unknown> = {};
    this.activeResultSet.columns.forEach((col, idx) => {
      obj[col] = row[idx];
    });
    void this.safeCopy(JSON.stringify(obj, null, 2), 'Row copied as JSON');
  };

  requestDeleteRow = (pkValues: Record<string, unknown>) => {
    if (!this.active || !this.activeTable || Object.keys(pkValues).length === 0) return;
    this.deleteRowTarget = {
      connId: this.active.id,
      connLabel: this.active.label,
      table: this.activeTable,
      pkValues,
      pkSummary: formatPKSummary(pkValues),
    };
  };

  confirmDeleteRow = async () => {
    const tgt = this.deleteRowTarget;
    this.deleteRowTarget = null;
    if (!tgt) return;
    try {
      await databaseApi.deleteDBRowByKey(tgt.connId, tgt.table, tgt.pkValues);
      this.opts.onLog('db', 'ok', `Deleted row (${tgt.pkSummary}) from ${tgt.table}`);
      if (this.active?.id === tgt.connId) await this.refreshGridAfterWrite(tgt.connId, tgt.table);
    } catch (err) {
      this.errorMsg = String(err);
    }
  };

  runQuery = async (offset = 0, explicitSql?: string) => {
    const sqlText = (explicitSql ?? this.sql).trim();
    if (!this.active || !sqlText) return;
    const connId = this.active.id;
    this.cancelInFlightQuery();
    const seq = ++this.querySeq;
    const qid = `q-${seq}`;
    this.runningId = qid;
    this.errorMsg = '';
    this.inspectCell = null;
    this.editCell = null;
    this.bottomTab = 'data';
    this.gridLimit = QUERY_PAGE_SIZE;
    this.gridOffset = offset;
    this.lastGridMode = 'query';
    this.lastGridQuery = sqlText;
    this.lastGridTable = '';
    try {
      const next = await databaseApi.runDBQueryWithTimeout(
        qid,
        connId,
        sqlText,
        QUERY_PAGE_SIZE,
        offset,
        this.queryTimeoutSec,
      );
      if (seq !== this.querySeq) return;
      this.result = next;
      this.activeResultSetIdx = 0;
      if (this.historyOpen) void this.loadHistory();
      if (!isSingleReadOnlyQuery(sqlText) && /\b(CREATE|ALTER|DROP|RENAME)\b/i.test(sqlText)) {
        const schemaSeq = this.tablesSeq;
        void Promise.all([
          databaseApi.listDBTablesInSchema(connId, this.selectedSchema),
          databaseApi.getDBSchemaCompletion(connId, ''),
        ])
          .then(([nextTables, nextSchema]) => {
            if (schemaSeq === this.tablesSeq && this.active?.id === connId) {
              this.tables = nextTables;
              this.sqlSchema = nextSchema;
            }
          })
          .catch((err) => {
            if (this.active?.id === connId) this.opts.onLog('db', 'warn', `Schema refresh failed: ${String(err)}`);
          });
      }
    } catch (err) {
      if (seq === this.querySeq) this.errorMsg = String(err);
    } finally {
      if (seq === this.querySeq) this.runningId = '';
    }
  };

  explainQuery = async () => {
    const sqlText = this.sql.trim();
    if (!this.active || !sqlText) return;
    const connId = this.active.id;
    const seq = ++this.planSeq;
    this.explaining = true;
    this.planErr = '';
    this.bottomTab = 'plan';
    try {
      const next = await databaseApi.explainDBQuery(connId, sqlText);
      if (seq === this.planSeq && this.active?.id === connId) this.queryPlan = next;
    } catch (err) {
      if (seq === this.planSeq && this.active?.id === connId) {
        this.planErr = String(err);
        this.queryPlan = null;
      }
    } finally {
      if (seq === this.planSeq) this.explaining = false;
    }
  };

  resolveExportQuery = (): string => {
    if (this.sql.trim()) return this.sql.trim();
    if (this.lastGridMode === 'query' && this.lastGridQuery.trim()) return this.lastGridQuery.trim();
    if (this.activeTable && this.active) {
      const q = this.active.engine === 'mysql' ? `\`${this.activeTable}\`` : `"${this.activeTable}"`;
      return `SELECT * FROM ${q}`;
    }
    return '';
  };

  handleBottomTabChange = (next: string) => {
    const tab = next as BottomTab;
    this.bottomTab = tab;
    if (tab === 'er' && this.active && !this.erDiagram && !this.loadingER) void this.loadER();
  };

  pageGrid = (delta: number) => {
    if (!this.active) return;
    const nextOffset = Math.max(0, this.gridOffset + delta * this.gridLimit);
    if (nextOffset === this.gridOffset) return;
    if (this.lastGridMode === 'table' && this.lastGridTable) {
      void this.loadTablePreview(this.active.id, this.lastGridTable, nextOffset);
    } else if (this.lastGridMode === 'query' && this.lastGridQuery) {
      void this.runQuery(nextOffset, this.lastGridQuery);
    }
  };

  exportAs = async (fmt: 'csv' | 'json') => {
    if (!this.result) return;
    try {
      this.exportedFormat = fmt;
      this.exported = await databaseApi.exportQuery(this.result, fmt);
    } catch (err) {
      this.errorMsg = String(err);
    }
  };

  copyExport = async () => {
    if (this.exported) await this.safeCopy(this.exported, 'Export copied to clipboard');
  };

  saveExportToFile = async () => {
    if (!this.exported) return;
    try {
      const saved = await coreApi.saveFileWithDialog(
        'Save query export',
        `${this.activeTable || 'query'}.${this.exportedFormat}`,
        this.exportedFormat.toUpperCase(),
        `*.${this.exportedFormat}`,
        this.exported,
      );
      if (saved) this.opts.onLog('db', 'ok', `Saved export to ${saved}`);
    } catch (err) {
      this.errorMsg = String(err);
    }
  };

  runDiff = async () => {
    if (!this.active || !this.diffTargetId) return;
    const seq = ++this.diffSeq;
    this.diffing = true;
    this.errorMsg = '';
    try {
      const next = await databaseApi.diffDBSchemas(this.active.id, this.diffTargetId);
      if (seq === this.diffSeq) this.diffResult = next;
    } catch (err) {
      if (seq === this.diffSeq) this.errorMsg = String(err);
    } finally {
      if (seq === this.diffSeq) this.diffing = false;
    }
  };

  snapshot = async () => {
    if (!this.active || this.dumping) return;
    this.dumping = true;
    this.errorMsg = '';
    try {
      const b = await databaseApi.dumpDatabaseNow(this.active.id);
      invalidateCache('db:backups');
      this.opts.onLog('backup', 'ok', `backup created: ${b.name}`);
      this.backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
    } catch (err) {
      this.errorMsg = String(err);
      this.opts.onLog('backup', 'err', String(err));
    } finally {
      this.dumping = false;
    }
  };

  confirmPruneBackups = async () => {
    this.pruneConfirmOpen = false;
    this.pruning = true;
    try {
      const count = await databaseApi.pruneBackupsNow();
      invalidateCache('db:backups');
      this.backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
      this.opts.onLog('backup', 'ok', `Pruned ${count} old backup${count === 1 ? '' : 's'}`);
    } catch (err) {
      this.errorMsg = String(err);
      this.opts.onLog('backup', 'err', String(err));
    } finally {
      this.pruning = false;
    }
  };

  confirmDeleteBackup = async () => {
    const tgt = this.deleteBackupTarget;
    this.deleteBackupTarget = null;
    if (!tgt) return;
    try {
      await databaseApi.deleteDBBackup(tgt.path);
      invalidateCache('db:backups');
      this.backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
      this.opts.onLog('backup', 'ok', `Deleted backup ${tgt.name}`);
    } catch (err) {
      this.errorMsg = String(err);
      this.opts.onLog('backup', 'err', String(err));
    }
  };

  confirmRestoreSQL = async () => {
    const tgt = this.restoreSQLTarget;
    this.restoreSQLTarget = null;
    if (!tgt || !this.active) return;
    const connId = this.active.id;
    try {
      const res = await databaseApi.restoreSQLDump(connId, tgt.path);
      this.opts.onLog(
        'backup',
        'ok',
        `Restored ${res.statements} SQL statements from ${tgt.name} (${res.durationMs} ms)`,
      );
      if (this.active?.id === connId) await this.pickConn(connId);
    } catch (err) {
      this.errorMsg = String(err);
      this.opts.onLog('backup', 'err', String(err));
    }
  };

  confirmRestoreBackup = async () => {
    const tgt = this.restoreTarget;
    this.restoreTarget = null;
    if (!tgt || !this.active) return;
    const connId = this.active.id;
    try {
      await databaseApi.restoreDB(connId, tgt.path);
      invalidateCache('db:backups');
      this.opts.onLog('backup', 'ok', `restored ${tgt.name}`);
      this.backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
      await this.pickConn(connId);
    } catch (err) {
      this.errorMsg = String(err);
      this.opts.onLog('backup', 'err', String(err));
    }
  };

  importSQLPicker = async () => {
    if (!this.active || this.active.readOnly) return;
    try {
      const picked = await coreApi.pickFile('Import .sql dump', 'SQL Dump', '*.sql;*.txt');
      if (!picked) return;
      const fileName = picked.split(/[/\\]/).pop() ?? picked;
      this.pendingSQLImport = { kind: 'path', filePath: picked, fileName };
    } catch (err) {
      this.opts.onLog('db', 'err', String(err));
    }
  };

  confirmSQLImport = async () => {
    const tgt = this.pendingSQLImport;
    this.pendingSQLImport = null;
    if (!tgt || !this.active) return;
    if (this.active.readOnly) return void (this.dropNotice = 'Import blocked: this connection is read-only.');
    this.importingSQL = true;
    this.errorMsg = '';
    this.dropNotice = '';
    try {
      const res =
        tgt.kind === 'path'
          ? await databaseApi.importSQLDump(this.active.id, tgt.filePath)
          : await databaseApi.importSQLText(this.active.id, tgt.fileName, tgt.sqlText);
      this.opts.onLog('db', 'ok', `Imported ${res.statements} statements from ${tgt.fileName} (${res.durationMs} ms)`);
      await this.pickConn(this.active.id);
    } catch (err) {
      this.errorMsg = String(err);
      this.opts.onLog('db', 'err', String(err));
    } finally {
      this.importingSQL = false;
    }
  };

  handleSQLDragEnter = (e: DragEvent) => {
    if (!e.dataTransfer?.types?.includes('Files')) return;
    this.dragDepth++;
    if (!this.active) return;
    e.preventDefault();
    if (this.active.readOnly) {
      this.dropNotice = 'Drop blocked: this connection is read-only.';
      this.draggingSQL = false;
    } else {
      this.dropNotice = '';
      this.draggingSQL = true;
    }
  };

  handleSQLDragOver = (e: DragEvent) => {
    if (!e.dataTransfer?.types?.includes('Files')) return;
    e.preventDefault();
  };

  handleSQLDragLeave = () => {
    if (this.dragDepth > 0) this.dragDepth--;
    if (this.dragDepth === 0) this.draggingSQL = false;
  };

  handleSQLDrop = async (e: DragEvent) => {
    e.preventDefault();
    this.dragDepth = 0;
    this.draggingSQL = false;
    if (!this.active) return;
    if (this.active.readOnly) {
      this.dropNotice = 'Drop blocked: this connection is read-only.';
      this.opts.onLog('db', 'warn', this.dropNotice);
      return;
    }
    const file = e.dataTransfer?.files?.[0];
    if (!file) return;
    if (file.size > MAX_SQL_DROP_BYTES) {
      const sizeMiB = (file.size / (1024 * 1024)).toFixed(1);
      this.errorMsg = `Dropped file "${file.name}" is ${sizeMiB} MiB (limit 16 MiB). Use "Import .sql" to stream large dumps from disk.`;
      this.opts.onLog('db', 'warn', this.errorMsg);
      return;
    }
    try {
      const sqlText = await file.text();
      this.pendingSQLImport = { kind: 'text', fileName: file.name, sizeBytes: file.size, sqlText };
    } catch (err) {
      this.errorMsg = String(err);
    }
  };
}
