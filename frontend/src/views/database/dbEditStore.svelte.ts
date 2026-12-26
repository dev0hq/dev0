import { isProdEnv } from '../../lib/prodEnv';
import { copyText } from '../../lib/ui';
import { databaseApi } from '../../modules/database/api';
import type { DBConnection } from '../../lib/types';
import {
  buildRowPKValues,
  formatPKSummary,
  inspectCellValue,
  serializeRowPK,
  type DeleteRowTarget,
  type EditCellState,
  type InspectCellState,
  type StagedRowEdit,
} from './dbHelpers';

export interface DbEditStoreCallbacks {
  getActive: () => DBConnection | null;
  getActiveDatabase?: () => string;
  getActiveTable: () => string;
  onLog: (source: string, level: string, message: string) => void;
  onError: (msg: string) => void;
  onRefreshAfterWrite: (connId: string, table: string) => Promise<void>;
}

export class DbEditStore {
  private readonly cb: DbEditStoreCallbacks;

  editCell = $state<EditCellState | null>(null);
  stagedEdits = $state.raw<StagedRowEdit[]>([]);
  selectedRowIndices = $state.raw<number[]>([]);
  batchPreviewSql = $state('');
  batchApplying = $state(false);
  pendingProdBatchConfirm = $state(false);
  inspectCell = $state<InspectCellState | null>(null);
  deleteRowTarget = $state<DeleteRowTarget | null>(null);
  insertOpen = $state(false);

  constructor(cb: DbEditStoreCallbacks) {
    this.cb = cb;
  }

  private activeDatabase(): string {
    return this.cb.getActiveDatabase?.() ?? '';
  }

  clearTransient = () => {
    this.inspectCell = null;
    this.editCell = null;
    this.selectedRowIndices = [];
  };

  resetAll = () => {
    this.editCell = null;
    this.stagedEdits = [];
    this.selectedRowIndices = [];
    this.batchPreviewSql = '';
    this.pendingProdBatchConfirm = false;
    this.inspectCell = null;
    this.deleteRowTarget = null;
    this.insertOpen = false;
  };

  toggleRowSelect = (rowIdx: number, selected?: boolean) => {
    const has = this.selectedRowIndices.includes(rowIdx);
    const nextSel = selected ?? !has;
    if (nextSel && !has) {
      this.selectedRowIndices = [...this.selectedRowIndices, rowIdx].sort((a, b) => a - b);
    } else if (!nextSel && has) {
      this.selectedRowIndices = this.selectedRowIndices.filter((i) => i !== rowIdx);
    }
  };

  selectAllVisible = (indices: number[], select: boolean) => {
    if (select) {
      const merged = new Set([...this.selectedRowIndices, ...indices]);
      this.selectedRowIndices = [...merged].sort((a, b) => a - b);
    } else {
      const drop = new Set(indices);
      this.selectedRowIndices = this.selectedRowIndices.filter((i) => !drop.has(i));
    }
  };

  clearSelection = () => {
    this.selectedRowIndices = [];
  };

  openCellInspector = (col: string, cell: unknown) => {
    this.inspectCell = inspectCellValue(col, cell);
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
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable || !this.editCell) return;
    if (isProdEnv(active.env)) {
      this.stageCellEdit();
      this.pendingProdBatchConfirm = true;
      return;
    }
    const connId = active.id;
    const dbName = this.activeDatabase();
    const ed = this.editCell;
    const newVal: unknown = ed.isNull ? null : ed.val;
    try {
      if (dbName) {
        await databaseApi.updateDBRowByKeyInDatabase(connId, dbName, activeTable, ed.pkValues, ed.col, newVal);
      } else {
        await databaseApi.updateDBRowByKey(connId, activeTable, ed.pkValues, ed.col, newVal);
      }
      this.cb.onLog('db', 'ok', `Updated ${activeTable}.${ed.col} (${ed.pkSummary})`);
      this.editCell = null;
      await this.cb.onRefreshAfterWrite(connId, activeTable);
    } catch (err) {
      this.cb.onError(String(err));
    }
  };

  insertRow = async (values: Record<string, unknown>): Promise<boolean> => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable) return false;
    const dbName = this.activeDatabase();
    try {
      if (dbName) {
        await databaseApi.insertDBRowInDatabase(active.id, dbName, activeTable, values);
      } else {
        await databaseApi.insertDBRow(active.id, activeTable, values);
      }
      this.cb.onLog('db', 'ok', `Inserted row into ${activeTable}`);
      await this.cb.onRefreshAfterWrite(active.id, activeTable);
      return true;
    } catch (err) {
      this.cb.onError(String(err));
      return false;
    }
  };

  duplicateSelectedRow = async (columns: string[], rows: unknown[][], pkCols: string[]): Promise<boolean> => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable || active.readOnly || this.selectedRowIndices.length !== 1) return false;
    if (isProdEnv(active.env)) {
      this.cb.onError('Duplicate row is disabled for direct insert on production — use Insert instead.');
      return false;
    }
    const row = rows[this.selectedRowIndices[0]];
    if (!row) return false;
    const pkSet = new Set(pkCols.map((c) => c.toLowerCase()));
    const values: Record<string, unknown> = {};
    columns.forEach((col, idx) => {
      if (!pkSet.has(col.toLowerCase())) values[col] = row[idx];
    });
    const ok = await this.insertRow(values);
    if (ok) this.selectedRowIndices = [];
    return ok;
  };

  stageBulkDelete = (columns: string[], rows: unknown[][], pkCols: string[]): number => {
    if (pkCols.length === 0 || this.selectedRowIndices.length === 0) return 0;
    const additions: StagedRowEdit[] = [];
    const seenIds = new Set<string>();
    for (const idx of this.selectedRowIndices) {
      const row = rows[idx];
      if (!row) continue;
      const pkValues = buildRowPKValues(pkCols, columns, row);
      if (!pkValues) continue;
      const rowKey = serializeRowPK(pkValues);
      const id = `del:${rowKey}`;
      if (seenIds.has(id)) continue;
      seenIds.add(id);
      additions.push({
        id,
        op: 'delete',
        rowKey,
        key: pkValues,
        keySummary: formatPKSummary(pkValues),
      });
    }
    if (additions.length === 0) return 0;
    const dropIds = new Set(additions.map((a) => a.id));
    this.stagedEdits = [...this.stagedEdits.filter((item) => !dropIds.has(item.id)), ...additions];
    this.batchPreviewSql = '';
    this.selectedRowIndices = [];
    return additions.length;
  };

  copySelectedAs = async (format: string, columns: string[], rows: unknown[][], pkCols: string[]) => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    const targetRows =
      this.selectedRowIndices.length > 0
        ? this.selectedRowIndices.map((idx) => rows[idx]).filter((r): r is unknown[] => Boolean(r))
        : rows;
    if (columns.length === 0 || targetRows.length === 0) return false;
    try {
      const formatted = await databaseApi.formatDBRows(
        active?.engine ?? 'postgres',
        activeTable || 'table',
        columns,
        targetRows,
        pkCols,
        format,
      );
      if (!formatted) {
        this.cb.onLog('db', 'warn', `No output generated for ${format.toUpperCase()} copy`);
        return false;
      }
      const ok = await copyText(formatted);
      const msg = ok ? `Copied ${targetRows.length} rows as ${format.toUpperCase()}` : 'Clipboard write failed.';
      this.cb.onLog('db', ok ? 'ok' : 'warn', msg);
      return ok;
    } catch (err) {
      this.cb.onError(String(err));
      return false;
    }
  };

  private buildEditPayload() {
    return this.stagedEdits.map((e) => ({ op: e.op, key: e.key, targetCol: e.targetCol, newVal: e.newVal }));
  }

  previewBatchEdits = async () => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable || this.stagedEdits.length === 0) return;
    try {
      this.batchPreviewSql = await databaseApi.previewDBBatchEditsSQL(active.id, activeTable, this.buildEditPayload());
    } catch (err) {
      this.cb.onError(String(err));
    }
  };

  discardBatchEdits = () => {
    this.stagedEdits = [];
    this.batchPreviewSql = '';
    this.pendingProdBatchConfirm = false;
  };

  requestApplyBatchEdits = () => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable || this.stagedEdits.length === 0 || this.batchApplying) return;
    if (isProdEnv(active.env)) {
      this.pendingProdBatchConfirm = true;
      return;
    }
    void this.applyBatchEdits(false);
  };

  applyBatchEdits = async (confirmProd: boolean) => {
    this.pendingProdBatchConfirm = false;
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable || this.stagedEdits.length === 0 || this.batchApplying) return;
    const connId = active.id;
    const dbName = this.activeDatabase();
    const count = this.stagedEdits.length;
    const payload = this.buildEditPayload();
    this.batchApplying = true;
    this.cb.onError('');
    try {
      if (dbName) {
        await databaseApi.applyDBBatchEditsInDatabase(connId, dbName, activeTable, payload, confirmProd);
      } else {
        await databaseApi.applyDBBatchEditsConfirmed(connId, activeTable, payload, confirmProd);
      }
      this.stagedEdits = [];
      this.batchPreviewSql = '';
      this.cb.onLog('db', 'ok', `Applied ${count} staged change${count === 1 ? '' : 's'} to ${activeTable}`);
      await this.cb.onRefreshAfterWrite(connId, activeTable);
    } catch (err) {
      this.cb.onError(String(err));
    } finally {
      this.batchApplying = false;
    }
  };

  requestDeleteRow = (pkValues: Record<string, unknown>) => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable || Object.keys(pkValues).length === 0) return;
    this.deleteRowTarget = {
      connId: active.id,
      connLabel: active.label,
      database: this.activeDatabase(),
      table: activeTable,
      pkValues,
      pkSummary: formatPKSummary(pkValues),
    };
  };

  confirmDeleteRow = async () => {
    const tgt = this.deleteRowTarget;
    this.deleteRowTarget = null;
    if (!tgt) return;
    try {
      if (tgt.database) {
        await databaseApi.deleteDBRowByKeyInDatabase(tgt.connId, tgt.database, tgt.table, tgt.pkValues);
      } else {
        await databaseApi.deleteDBRowByKey(tgt.connId, tgt.table, tgt.pkValues);
      }
      this.cb.onLog('db', 'ok', `Deleted row (${tgt.pkSummary}) from ${tgt.table}`);
      if (this.cb.getActive()?.id === tgt.connId) {
        await this.cb.onRefreshAfterWrite(tgt.connId, tgt.table);
      }
    } catch (err) {
      this.cb.onError(String(err));
    }
  };
}
