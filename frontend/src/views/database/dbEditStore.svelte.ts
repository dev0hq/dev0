import { databaseApi } from '../../modules/database/api';
import type { DBConnection } from '../../lib/types';
import {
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
  getActiveTable: () => string;
  onLog: (source: string, level: string, message: string) => void;
  onError: (msg: string) => void;
  onRefreshAfterWrite: (connId: string, table: string) => Promise<void>;
}

export class DbEditStore {
  private readonly cb: DbEditStoreCallbacks;

  editCell = $state<EditCellState | null>(null);
  stagedEdits = $state.raw<StagedRowEdit[]>([]);
  batchPreviewSql = $state('');
  batchApplying = $state(false);
  pendingProdBatchConfirm = $state(false);
  inspectCell = $state<InspectCellState | null>(null);
  deleteRowTarget = $state<DeleteRowTarget | null>(null);
  insertOpen = $state(false);

  constructor(cb: DbEditStoreCallbacks) {
    this.cb = cb;
  }

  clearTransient = () => {
    this.inspectCell = null;
    this.editCell = null;
  };

  resetAll = () => {
    this.editCell = null;
    this.stagedEdits = [];
    this.batchPreviewSql = '';
    this.pendingProdBatchConfirm = false;
    this.inspectCell = null;
    this.deleteRowTarget = null;
    this.insertOpen = false;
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
    if (active.env === 'production') {
      this.stageCellEdit();
      this.pendingProdBatchConfirm = true;
      return;
    }
    const connId = active.id;
    const ed = this.editCell;
    const newVal: unknown = ed.isNull ? null : ed.val;
    try {
      await databaseApi.updateDBRowByKey(connId, activeTable, ed.pkValues, ed.col, newVal);
      this.cb.onLog('db', 'ok', `Updated ${activeTable}.${ed.col} (${ed.pkSummary})`);
      this.editCell = null;
      await this.cb.onRefreshAfterWrite(connId, activeTable);
    } catch (err) {
      this.cb.onError(String(err));
    }
  };

  previewBatchEdits = async () => {
    const active = this.cb.getActive();
    const activeTable = this.cb.getActiveTable();
    if (!active || !activeTable || this.stagedEdits.length === 0) return;
    try {
      const payload = this.stagedEdits.map((e) => ({
        op: e.op,
        key: e.key,
        targetCol: e.targetCol,
        newVal: e.newVal,
      }));
      this.batchPreviewSql = await databaseApi.previewDBBatchEditsSQL(active.id, activeTable, payload);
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
    if (active.env === 'production') {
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
    const count = this.stagedEdits.length;
    const payload = this.stagedEdits.map((e) => ({
      op: e.op,
      key: e.key,
      targetCol: e.targetCol,
      newVal: e.newVal,
    }));
    this.batchApplying = true;
    this.cb.onError('');
    try {
      await databaseApi.applyDBBatchEditsConfirmed(connId, activeTable, payload, confirmProd);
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
      await databaseApi.deleteDBRowByKey(tgt.connId, tgt.table, tgt.pkValues);
      this.cb.onLog('db', 'ok', `Deleted row (${tgt.pkSummary}) from ${tgt.table}`);
      if (this.cb.getActive()?.id === tgt.connId) {
        await this.cb.onRefreshAfterWrite(tgt.connId, tgt.table);
      }
    } catch (err) {
      this.cb.onError(String(err));
    }
  };
}
