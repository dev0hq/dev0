import { copyText } from '../../lib/ui';
import {
  databaseApi,
  type AnalyzedQueryPlan,
  type DBTxStatus,
  type QueryResultSet,
  type TableFilterInput,
} from '../../modules/database/api';
import type { QueryHistoryEntry } from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import type { DBConnection, ForeignKeyEdge, QueryResult } from '../../lib/types';
import {
  buildCellPreviews,
  buildForeignKeyJumpSQL,
  isSingleReadOnlyQuery,
  QUERY_PAGE_SIZE,
  TABLE_PAGE_SIZE,
  type BottomTab,
  type CellPreview,
} from './dbHelpers';
import { DbSqlTabsStore } from './dbSqlTabsStore.svelte';

export interface DbQueryStoreCallbacks {
  getActive: () => DBConnection | null;
  getActiveTable: () => string;
  getTableFKs: () => ForeignKeyEdge[];
  onLog: (source: string, level: string, message: string) => void;
  focusEditor: () => void;
  onSchemaMutated: (connId: string) => void;
  onClearTransientRowState: () => void;
}

export class DbQueryStore {
  private readonly cb: DbQueryStoreCallbacks;
  readonly tabs: DbSqlTabsStore;
  private querySeq = 0;
  private planSeq = 0;
  private historySeq = 0;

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

  lastGridMode = $state<'table' | 'query' | null>(null);
  lastGridTable = $state('');
  lastGridQuery = $state('');
  gridLimit = $state(TABLE_PAGE_SIZE);
  gridOffset = $state(0);
  sortCol = $state('');
  sortDir = $state<'ASC' | 'DESC' | ''>('');
  filters = $state.raw<TableFilterInput[]>([]);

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
    if (this.activeResultSet.rows.length === 0) {
      return this.gridOffset > 0 ? `Showing 0 (offset ${this.gridOffset})` : 'Showing 0 rows';
    }
    return `Showing ${this.gridOffset + 1}–${this.gridOffset + this.activeResultSet.rows.length}`;
  });
  previewRows = $derived.by<CellPreview[][]>(() => buildCellPreviews(this.activeResultSet));

  constructor(cb: DbQueryStoreCallbacks) {
    this.cb = cb;
    this.tabs = new DbSqlTabsStore(() => cb.getActive()?.id ?? '', cb.focusEditor);
  }

  addSqlTab = (initialSql = '', title = '') => this.tabs.addTab(initialSql, title);
  selectSqlTab = (id: string) => this.tabs.selectTab(id);
  closeSqlTab = (id: string) => this.tabs.closeTab(id);
  formatActiveSql = () => this.tabs.formatActive();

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
    this.lastGridMode = null;
    this.lastGridTable = '';
    this.lastGridQuery = '';
    this.gridOffset = 0;
    this.sortCol = '';
    this.sortDir = '';
    this.filters = [];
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

  beginTx = async () => {
    const active = this.cb.getActive();
    if (!active || active.readOnly || this.txBusy) return;
    this.txBusy = true;
    this.errorMsg = '';
    try {
      const st = await databaseApi.beginDBTx(active.id);
      if (this.cb.getActive()?.id === active.id) this.txStatus = st;
      this.cb.onLog('db', 'info', `Started transaction on "${active.label}" (5m idle auto-rollback)`);
    } catch (err) {
      this.errorMsg = String(err);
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
      this.cb.onSchemaMutated(active.id);
    } catch (err) {
      this.errorMsg = String(err);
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
    } catch (err) {
      this.errorMsg = String(err);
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

  loadTablePreview = async (connId: string, tbl: string, offset = 0, resetFilters = false) => {
    this.cancelInFlightQuery();
    if (resetFilters) {
      this.sortCol = '';
      this.sortDir = '';
      this.filters = [];
    }
    const qSeq = ++this.querySeq;
    this.errorMsg = '';
    this.cb.onClearTransientRowState();
    this.gridLimit = TABLE_PAGE_SIZE;
    this.gridOffset = offset;
    this.lastGridMode = 'table';
    this.lastGridTable = tbl;
    this.lastGridQuery = '';
    try {
      const hasOpts = Boolean(this.sortCol || this.filters.length > 0);
      const next = hasOpts
        ? await databaseApi.previewDBTableWithOptions(connId, tbl, {
            sortCol: this.sortCol,
            sortDir: this.sortDir,
            filters: this.filters,
            limit: TABLE_PAGE_SIZE,
            offset,
          })
        : await databaseApi.previewDBTable(connId, tbl, TABLE_PAGE_SIZE, offset);
      if (qSeq !== this.querySeq || this.cb.getActive()?.id !== connId) return;
      this.result = next;
      this.activeResultSetIdx = 0;
    } catch (err) {
      if (qSeq !== this.querySeq || this.cb.getActive()?.id !== connId) return;
      this.errorMsg = String(err);
    }
  };

  toggleColumnSort = (col: string) => {
    const active = this.cb.getActive();
    if (!active || this.lastGridMode !== 'table' || !this.lastGridTable) return;
    if (this.sortCol !== col) {
      this.sortCol = col;
      this.sortDir = 'ASC';
    } else if (this.sortDir === 'ASC') {
      this.sortDir = 'DESC';
    } else {
      this.sortCol = '';
      this.sortDir = '';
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

  jumpForeignKey = (fk: ForeignKeyEdge, cellVal: unknown) => {
    const active = this.cb.getActive();
    if (!active || cellVal === null || cellVal === undefined) return;
    const q = buildForeignKeyJumpSQL(active.engine, fk, cellVal);
    this.sql = q;
    void this.runQuery(0, q);
  };

  runQuery = async (offset = 0, explicitSql?: string) => {
    const active = this.cb.getActive();
    const sqlText = (explicitSql ?? this.sql).trim();
    if (!active || !sqlText) return;
    const connId = active.id;
    this.cancelInFlightQuery();
    const seq = ++this.querySeq;
    const qid = `q-${seq}`;
    this.runningId = qid;
    this.errorMsg = '';
    this.cb.onClearTransientRowState();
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
      if (this.txStatus?.active) void this.refreshTxStatus(connId);
      if (!isSingleReadOnlyQuery(sqlText) && /\b(CREATE|ALTER|DROP|RENAME)\b/i.test(sqlText)) {
        this.cb.onSchemaMutated(connId);
      }
    } catch (err) {
      if (seq === this.querySeq) this.errorMsg = String(err);
    } finally {
      if (seq === this.querySeq) this.runningId = '';
    }
  };

  private runExplain = async (analyze: boolean, confirmProd: boolean) => {
    const active = this.cb.getActive();
    const sqlText = this.sql.trim();
    if (!active || !sqlText) return;
    const connId = active.id;
    const seq = ++this.planSeq;
    this.explaining = true;
    this.planErr = '';
    this.bottomTab = 'plan';
    try {
      const next = analyze
        ? await databaseApi.explainDBQueryAnalyze(connId, sqlText, confirmProd)
        : await databaseApi.explainDBQuery(connId, sqlText);
      if (seq === this.planSeq && this.cb.getActive()?.id === connId) this.queryPlan = next;
    } catch (err) {
      if (seq === this.planSeq && this.cb.getActive()?.id === connId) {
        this.planErr = String(err);
        this.queryPlan = null;
      }
    } finally {
      if (seq === this.planSeq) this.explaining = false;
    }
  };

  explainQuery = () => this.runExplain(false, false);

  requestExplainAnalyze = () => {
    const active = this.cb.getActive();
    if (!active || !this.sql.trim() || this.explaining) return;
    if (active.env === 'production') {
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
