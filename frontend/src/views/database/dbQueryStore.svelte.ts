import { isProdEnv } from '../../lib/prodEnv';
import { copyText } from '../../lib/ui';
import {
  databaseApi,
  type AnalyzedQueryPlan,
  type DBTxOptions,
  type DBTxStatus,
  type QueryResultSet,
  type TableFilterInput,
  type TableSortSpec,
} from '../../modules/database/api';
import type { QueryHistoryEntry } from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import type { DBConnection, ForeignKeyEdge, QueryResult } from '../../lib/types';
import {
  buildCellPreviews,
  buildForeignKeyJumpSQL,
  isSingleReadOnlyQuery,
  TABLE_PAGE_SIZE,
  type BottomTab,
  type CellPreview,
} from './dbHelpers';
import { DbSqlTabsStore } from './dbSqlTabsStore.svelte';

export interface DbActivityLogEntry {
  connId: string;
  database: string;
  sql: string;
  durationMs: number;
  rowCount: number;
  status: 'ok' | 'err';
  error?: string;
}

export interface QueryMessageItem {
  id: number;
  ts: string;
  kind: 'ok' | 'warn' | 'err' | 'info';
  text: string;
  durationMs?: number;
  rowCount?: number;
  sql?: string;
}

export interface FKHistoryEntry {
  sql: string;
  table: string;
  database: string;
  label: string;
}

export const PAGE_SIZE_OPTIONS = [50, 100, 500, 1000] as const;
const MAX_MESSAGES = 200;

export interface DbQueryStoreCallbacks {
  getActive: () => DBConnection | null;
  getActiveTable: () => string;
  getTableFKs: () => ForeignKeyEdge[];
  getActiveDatabase?: () => string;
  onLog: (source: string, level: string, message: string) => void;
  onLogActivity?: (entry: DbActivityLogEntry) => void;
  focusEditor: () => void;
  onSchemaMutated: (connId: string) => void;
  onClearTransientRowState: () => void;
}

function nowLabel(): string {
  return new Date().toLocaleTimeString([], { hour12: false });
}

export class DbQueryStore {
  private readonly cb: DbQueryStoreCallbacks;
  readonly tabs: DbSqlTabsStore;
  private querySeq = 0;
  private planSeq = 0;
  private historySeq = 0;
  private msgSeq = 0;

  queryTimeoutSec = $state(30);
  txStatus = $state.raw<DBTxStatus | null>(null);
  txBusy = $state(false);
  result = $state.raw<QueryResult | null>(null);
  errorMsg = $state('');
  runningId = $state('');
  bottomTab = $state<BottomTab>('data');
  activeResultSetIdx = $state(0);
  queryPlan = $state.raw<AnalyzedQueryPlan | null>(null);
  explaining = $state(false);
  planErr = $state('');
  pendingProdAnalyzeConfirm = $state(false);
  historyOpen = $state(false);
  historyLoading = $state(false);
  historyItems = $state.raw<QueryHistoryEntry[]>([]);
  historyErr = $state('');
  messages = $state.raw<QueryMessageItem[]>([]);

  lastGridMode = $state<'table' | 'query' | null>(null);
  lastGridTable = $state('');
  lastGridQuery = $state('');
  pageSize = $state<number>(TABLE_PAGE_SIZE);
  gridLimit = $state(TABLE_PAGE_SIZE);
  gridOffset = $state(0);
  sorts = $state.raw<TableSortSpec[]>([]);
  rawWhere = $state('');
  includeTotalCount = $state(false);
  filters = $state.raw<TableFilterInput[]>([]);
  fkBackStack = $state.raw<FKHistoryEntry[]>([]);
  fkForwardStack = $state.raw<FKHistoryEntry[]>([]);

  sortCol = $derived(this.sorts[0]?.column ?? '');
  sortDir = $derived((this.sorts[0]?.dir ?? '') as 'ASC' | 'DESC' | '');
  totalCount = $derived(this.result?.totalCount ?? null);
  canJumpBackFK = $derived(this.fkBackStack.length > 0);
  canJumpForwardFK = $derived(this.fkForwardStack.length > 0);

  get sqlTabs() {
    return this.tabs.sqlTabs;
  }
  get activeSqlTabId() {
    return this.tabs.activeSqlTabId;
  }
  get sql(): string {
    return this.tabs.sql;
  }
  set sql(next: string) {
    this.tabs.sql = next;
  }

  private activeDatabase(): string {
    return this.cb.getActiveDatabase?.()?.trim() ?? '';
  }

  private pushMessage(kind: QueryMessageItem['kind'], text: string, extra?: Partial<QueryMessageItem>) {
    const entry: QueryMessageItem = { id: ++this.msgSeq, ts: nowLabel(), kind, text, ...extra };
    this.messages = [entry, ...this.messages].slice(0, MAX_MESSAGES);
  }

  private logActivity(entry: DbActivityLogEntry) {
    this.cb.onLogActivity?.(entry);
  }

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
  fkByColumn = $derived.by(() => {
    const map = new Map<string, ForeignKeyEdge>();
    if (this.lastGridMode !== 'table') return map;
    for (const fk of this.cb.getTableFKs()) map.set(fk.fromColumn.toLowerCase(), fk);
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
    const suffix = this.totalCount !== null ? ` of ${this.totalCount.toLocaleString()}` : '';
    if (this.activeResultSet.rows.length === 0) {
      return this.gridOffset > 0 ? `Showing 0 (offset ${this.gridOffset})${suffix}` : `Showing 0 rows${suffix}`;
    }
    return `Showing ${this.gridOffset + 1}–${this.gridOffset + this.activeResultSet.rows.length}${suffix}`;
  });
  previewRows = $derived.by<CellPreview[][]>(() => buildCellPreviews(this.activeResultSet));

  constructor(cb: DbQueryStoreCallbacks) {
    this.cb = cb;
    this.tabs = new DbSqlTabsStore(() => cb.getActive()?.id ?? '', cb.focusEditor);
  }

  addSqlTab = (initialSql = '', title = '') => this.tabs.addTab(initialSql, title);
  selectSqlTab = (id: string) => this.tabs.selectTab(id);
  closeSqlTab = (id: string) => this.tabs.closeTab(id);
  renameSqlTab = (id: string, title: string) => this.tabs.renameTab(id, title);
  formatActiveSql = () => this.tabs.formatActive();
  clearMessages = () => {
    this.messages = [];
  };

  resetForConn = (connId: string) => {
    this.errorMsg = '';
    this.result = null;
    this.activeResultSetIdx = 0;
    this.queryPlan = null;
    this.planErr = '';
    this.pendingProdAnalyzeConfirm = false;
    this.bottomTab = 'data';
    this.historyOpen = false;
    this.historyItems = [];
    this.messages = [];
    this.lastGridMode = null;
    this.lastGridTable = '';
    this.lastGridQuery = '';
    this.gridOffset = 0;
    this.sorts = [];
    this.rawWhere = '';
    this.filters = [];
    this.fkBackStack = [];
    this.fkForwardStack = [];
    this.querySeq++;
    this.planSeq++;
    this.historySeq++;
    this.cancelInFlightQuery();
    this.tabs.restoreForConn(connId);
    this.txStatus = null;
    if (connId) void this.refreshTxStatus(connId);
  };

  refreshTxStatus = async (connId?: string) => {
    const id = connId ?? this.cb.getActive()?.id ?? '';
    if (!id) {
      this.txStatus = null;
      return;
    }
    try {
      const st = await databaseApi.getDBTxStatus(id);
      if (this.cb.getActive()?.id === id) this.txStatus = st.active ? st : null;
    } catch {
      if (this.cb.getActive()?.id === id) this.txStatus = null;
    }
  };

  beginTx = () => this.beginTxWithOptions({});

  setTxStatus = (st: DBTxStatus | null) => {
    this.txStatus = st?.active ? st : null;
  };

  beginTxWithOptions = async (opts: DBTxOptions) => {
    const active = this.cb.getActive();
    if (!active || (active.readOnly && !opts.readOnly) || this.txBusy) return;
    this.txBusy = true;
    this.errorMsg = '';
    try {
      const st = await databaseApi.beginDBTxWithOptions(active.id, opts);
      if (this.cb.getActive()?.id === active.id) this.txStatus = st;
      const mode = st.readOnly ? 'RO' : 'RW';
      this.cb.onLog('db', 'info', `Started ${mode} transaction on "${active.label}" (5m idle auto-rollback)`);
      this.pushMessage('info', `Started ${mode} transaction on "${active.label}"`);
    } catch (err) {
      this.errorMsg = String(err);
      this.pushMessage('err', String(err));
    } finally {
      this.txBusy = false;
    }
  };

  commitTx = async () => {
    const active = this.cb.getActive();
    if (!active || this.txBusy) return;
    this.txBusy = true;
    this.errorMsg = '';
    try {
      await databaseApi.commitDBTx(active.id);
      this.txStatus = null;
      this.cb.onLog('db', 'ok', `Committed transaction on "${active.label}"`);
      this.pushMessage('ok', `Committed transaction on "${active.label}"`);
      this.cb.onSchemaMutated(active.id);
    } catch (err) {
      this.errorMsg = String(err);
      this.pushMessage('err', String(err));
      void this.refreshTxStatus(active.id);
    } finally {
      this.txBusy = false;
    }
  };

  rollbackTx = async () => {
    const active = this.cb.getActive();
    if (!active || this.txBusy) return;
    this.txBusy = true;
    this.errorMsg = '';
    try {
      await databaseApi.rollbackDBTx(active.id);
      this.txStatus = null;
      this.cb.onLog('db', 'warn', `Rolled back transaction on "${active.label}"`);
      this.pushMessage('warn', `Rolled back transaction on "${active.label}"`);
    } catch (err) {
      this.errorMsg = String(err);
      this.pushMessage('err', String(err));
      void this.refreshTxStatus(active.id);
    } finally {
      this.txBusy = false;
    }
  };

  cancelInFlightQuery = () => {
    if (!this.runningId) return;
    const prevId = this.runningId;
    this.runningId = '';
    void databaseApi.cancelDBQuery(prevId).catch(() => undefined);
  };

  loadHistory = async () => {
    const active = this.cb.getActive();
    if (!active) return;
    const seq = ++this.historySeq;
    this.historyLoading = true;
    this.historyErr = '';
    try {
      const rows = await databaseApi.listQueryHistory(active.id);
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
    queueMicrotask(() => this.cb.focusEditor());
  };

  setPageSize = (nextSize: number) => {
    const valid = PAGE_SIZE_OPTIONS.includes(nextSize as (typeof PAGE_SIZE_OPTIONS)[number])
      ? nextSize
      : TABLE_PAGE_SIZE;
    if (this.pageSize === valid) return;
    this.pageSize = valid;
    this.gridLimit = valid;
    const active = this.cb.getActive();
    if (!active) return;
    if (this.lastGridMode === 'table' && this.lastGridTable) {
      void this.loadTablePreview(active.id, this.lastGridTable, 0, false);
    } else if (this.lastGridMode === 'query' && this.lastGridQuery) {
      void this.runQuery(0, this.lastGridQuery);
    }
  };

  setRawWhere = (expr: string) => {
    this.rawWhere = expr;
    const active = this.cb.getActive();
    if (!active || this.lastGridMode !== 'table' || !this.lastGridTable) return;
    void this.loadTablePreview(active.id, this.lastGridTable, 0, false);
  };

  setIncludeTotalCount = (on: boolean) => {
    this.includeTotalCount = on;
    const active = this.cb.getActive();
    if (!active || this.lastGridMode !== 'table' || !this.lastGridTable) return;
    void this.loadTablePreview(active.id, this.lastGridTable, this.gridOffset, false);
  };

  loadTablePreview = async (connId: string, tbl: string, offset = 0, resetFilters = false) => {
    this.cancelInFlightQuery();
    if (resetFilters) {
      this.sorts = [];
      this.rawWhere = '';
      this.filters = [];
    }
    const qSeq = ++this.querySeq;
    const database = this.activeDatabase();
    this.errorMsg = '';
    this.cb.onClearTransientRowState();
    this.gridLimit = this.pageSize;
    this.gridOffset = offset;
    this.lastGridMode = 'table';
    this.lastGridTable = tbl;
    this.lastGridQuery = '';
    try {
      const hasOpts = Boolean(
        database ||
        this.sorts.length > 0 ||
        this.filters.length > 0 ||
        this.rawWhere.trim() ||
        this.includeTotalCount ||
        this.pageSize !== TABLE_PAGE_SIZE,
      );
      const next = hasOpts
        ? await databaseApi.previewDBTableWithOptions(connId, tbl, {
            database: database || undefined,
            sortCol: this.sortCol,
            sortDir: this.sortDir,
            sorts: this.sorts.length > 0 ? this.sorts : undefined,
            filters: this.filters,
            rawWhere: this.rawWhere.trim() || undefined,
            includeTotalCount: this.includeTotalCount || undefined,
            limit: this.pageSize,
            offset,
          })
        : await databaseApi.previewDBTable(connId, tbl, this.pageSize, offset);
      if (qSeq !== this.querySeq || this.cb.getActive()?.id !== connId) return;
      this.result = next;
      this.activeResultSetIdx = 0;
      this.logActivity({
        connId,
        database,
        sql: next.executedSql || `SELECT * FROM ${tbl}`,
        durationMs: next.durationMs,
        rowCount: next.rowCount,
        status: 'ok',
      });
    } catch (err) {
      if (qSeq !== this.querySeq || this.cb.getActive()?.id !== connId) return;
      const msg = String(err);
      this.errorMsg = msg;
      this.pushMessage('err', msg, { sql: `SELECT * FROM ${tbl}` });
      this.logActivity({
        connId,
        database,
        sql: `SELECT * FROM ${tbl}`,
        durationMs: 0,
        rowCount: 0,
        status: 'err',
        error: msg,
      });
    }
  };

  toggleColumnSort = (col: string, additive = false) => {
    const active = this.cb.getActive();
    if (!active || this.lastGridMode !== 'table' || !this.lastGridTable) return;
    const idx = this.sorts.findIndex((s) => s.column === col);
    const curDir = idx >= 0 ? this.sorts[idx].dir : '';
    const nextDir = curDir === '' ? 'ASC' : curDir === 'ASC' ? 'DESC' : '';
    if (additive) {
      const next = [...this.sorts];
      if (!nextDir) {
        if (idx >= 0) next.splice(idx, 1);
      } else if (idx >= 0) {
        next[idx] = { column: col, dir: nextDir };
      } else {
        next.push({ column: col, dir: nextDir });
      }
      this.sorts = next;
    } else {
      this.sorts = nextDir ? [{ column: col, dir: nextDir }] : [];
    }
    void this.loadTablePreview(active.id, this.lastGridTable, 0, false);
  };

  applyTableFilters = (nextFilters: TableFilterInput[]) => {
    const active = this.cb.getActive();
    if (!active || this.lastGridMode !== 'table' || !this.lastGridTable) return;
    this.filters = nextFilters;
    void this.loadTablePreview(active.id, this.lastGridTable, 0, false);
  };

  refreshGridAfterWrite = async (connId: string, table: string) => {
    if (this.lastGridMode === 'table' && this.lastGridTable === table) {
      await this.loadTablePreview(connId, table, this.gridOffset, false);
    } else if (this.lastGridMode === 'query' && isSingleReadOnlyQuery(this.lastGridQuery)) {
      await this.runQuery(this.gridOffset, this.lastGridQuery);
    } else if (table) {
      await this.loadTablePreview(connId, table, 0, false);
    }
  };

  private snapshotFKEntry(label: string): FKHistoryEntry | null {
    const sqlText = this.lastGridMode === 'query' ? this.lastGridQuery : this.sql;
    if (!sqlText && !this.lastGridTable) return null;
    return { sql: sqlText, table: this.lastGridTable, database: this.activeDatabase(), label };
  }

  private applyFKEntry(entry: FKHistoryEntry) {
    const active = this.cb.getActive();
    if (!active) return;
    if (entry.sql) {
      this.sql = entry.sql;
      void this.runQuery(0, entry.sql);
    } else if (entry.table) {
      void this.loadTablePreview(active.id, entry.table, 0, false);
    }
  }

  jumpForeignKey = (fk: ForeignKeyEdge, cellVal: unknown) => {
    const active = this.cb.getActive();
    if (!active || cellVal === null || cellVal === undefined) return;
    const prev = this.snapshotFKEntry(this.lastGridTable || 'Previous query');
    if (prev) this.fkBackStack = [...this.fkBackStack.slice(-19), prev];
    this.fkForwardStack = [];
    const q = buildForeignKeyJumpSQL(active.engine, fk, cellVal);
    this.sql = q;
    this.pushMessage('info', `Followed FK → ${fk.toTable}.${fk.toColumn} = ${String(cellVal)}`);
    void this.runQuery(0, q);
  };

  jumpBackFK = () => {
    if (this.fkBackStack.length === 0) return;
    const target = this.fkBackStack[this.fkBackStack.length - 1];
    const cur = this.snapshotFKEntry(this.lastGridTable || 'Current query');
    this.fkBackStack = this.fkBackStack.slice(0, -1);
    if (cur) this.fkForwardStack = [...this.fkForwardStack.slice(-19), cur];
    this.applyFKEntry(target);
  };

  jumpForwardFK = () => {
    if (this.fkForwardStack.length === 0) return;
    const target = this.fkForwardStack[this.fkForwardStack.length - 1];
    const cur = this.snapshotFKEntry(this.lastGridTable || 'Current query');
    this.fkForwardStack = this.fkForwardStack.slice(0, -1);
    if (cur) this.fkBackStack = [...this.fkBackStack.slice(-19), cur];
    this.applyFKEntry(target);
  };

  runQuery = async (offset = 0, explicitSql?: string) => {
    const active = this.cb.getActive();
    const sqlText = (explicitSql ?? this.sql).trim();
    if (!active || !sqlText) return;
    const connId = active.id;
    const database = this.activeDatabase();
    this.cancelInFlightQuery();
    const seq = ++this.querySeq;
    const qid = `q-${seq}`;
    this.runningId = qid;
    this.errorMsg = '';
    this.cb.onClearTransientRowState();
    this.bottomTab = 'data';
    this.gridLimit = this.pageSize;
    this.gridOffset = offset;
    this.lastGridMode = 'query';
    this.lastGridQuery = sqlText;
    this.lastGridTable = '';
    try {
      const next = database
        ? await databaseApi.runDBQueryInDatabase(
            qid,
            connId,
            database,
            sqlText,
            this.pageSize,
            offset,
            this.queryTimeoutSec,
          )
        : await databaseApi.runDBQueryWithTimeout(qid, connId, sqlText, this.pageSize, offset, this.queryTimeoutSec);
      if (seq !== this.querySeq) return;
      this.result = next;
      this.activeResultSetIdx = 0;
      const summary =
        next.columns.length === 0 && next.affectedRows >= 0
          ? `${next.affectedRows} row(s) affected`
          : `${next.rowCount} row(s) returned`;
      this.pushMessage('ok', summary, { durationMs: next.durationMs, rowCount: next.rowCount, sql: sqlText });
      if (next.warning) this.pushMessage('warn', next.warning, { sql: sqlText });
      this.logActivity({
        connId,
        database,
        sql: sqlText,
        durationMs: next.durationMs,
        rowCount: next.rowCount,
        status: 'ok',
      });
      if (this.historyOpen) void this.loadHistory();
      if (this.txStatus?.active) void this.refreshTxStatus(connId);
      if (!isSingleReadOnlyQuery(sqlText) && /\b(CREATE|ALTER|DROP|RENAME)\b/i.test(sqlText)) {
        this.cb.onSchemaMutated(connId);
      }
    } catch (err) {
      if (seq === this.querySeq) {
        const msg = String(err);
        this.errorMsg = msg;
        this.pushMessage('err', msg, { sql: sqlText });
        this.logActivity({ connId, database, sql: sqlText, durationMs: 0, rowCount: 0, status: 'err', error: msg });
      }
    } finally {
      if (seq === this.querySeq) this.runningId = '';
    }
  };

  private runExplain = async (analyze: boolean, confirmProd: boolean) => {
    const active = this.cb.getActive();
    const sqlText = this.sql.trim();
    if (!active || !sqlText) return;
    const connId = active.id;
    const database = this.activeDatabase();
    const seq = ++this.planSeq;
    this.explaining = true;
    this.planErr = '';
    this.bottomTab = 'plan';
    try {
      const next = database
        ? analyze
          ? await databaseApi.explainDBQueryAnalyzeInDatabase(connId, database, sqlText, confirmProd)
          : await databaseApi.explainDBQueryInDatabase(connId, database, sqlText)
        : analyze
          ? await databaseApi.explainDBQueryAnalyze(connId, sqlText, confirmProd)
          : await databaseApi.explainDBQuery(connId, sqlText);
      if (seq === this.planSeq && this.cb.getActive()?.id === connId) {
        this.queryPlan = next;
        this.pushMessage('info', `EXPLAIN${analyze ? ' ANALYZE' : ''}: ${next.nodes.length} plan steps`, {
          durationMs: next.durationMs,
        });
      }
    } catch (err) {
      if (seq === this.planSeq && this.cb.getActive()?.id === connId) {
        this.planErr = String(err);
        this.queryPlan = null;
        this.pushMessage('err', String(err));
      }
    } finally {
      if (seq === this.planSeq) this.explaining = false;
    }
  };

  explainQuery = () => this.runExplain(false, false);

  requestExplainAnalyze = () => {
    const active = this.cb.getActive();
    if (!active || !this.sql.trim() || this.explaining) return;
    if (isProdEnv(active.env)) {
      this.pendingProdAnalyzeConfirm = true;
      return;
    }
    void this.runExplain(true, false);
  };

  explainQueryAnalyze = (confirmProd: boolean) => {
    this.pendingProdAnalyzeConfirm = false;
    return this.runExplain(true, confirmProd);
  };

  resolveExportQuery = (): string => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (this.sql.trim()) return this.sql.trim();
    if (this.lastGridMode === 'query' && this.lastGridQuery.trim()) return this.lastGridQuery.trim();
    if (activeTable && active) {
      const q = active.engine === 'mysql' ? `\`${activeTable}\`` : `"${activeTable}"`;
      return `SELECT * FROM ${q}`;
    }
    return '';
  };

  pageGrid = (delta: number) => {
    const active = this.cb.getActive();
    if (!active) return;
    const nextOffset = Math.max(0, this.gridOffset + delta * this.gridLimit);
    if (nextOffset === this.gridOffset) return;
    if (this.lastGridMode === 'table' && this.lastGridTable) {
      void this.loadTablePreview(active.id, this.lastGridTable, nextOffset, false);
    } else if (this.lastGridMode === 'query' && this.lastGridQuery) {
      void this.runQuery(nextOffset, this.lastGridQuery);
    }
  };

  copyRowJSON = (row: unknown[]) => {
    if (!this.activeResultSet) return;
    const obj: Record<string, unknown> = {};
    this.activeResultSet.columns.forEach((col, idx) => {
      obj[col] = row[idx];
    });
    void copyText(JSON.stringify(obj, null, 2)).then((ok) => {
      this.cb.onLog('db', ok ? 'ok' : 'warn', ok ? 'Row copied as JSON' : 'Clipboard write failed — copy manually.');
    });
  };
}
