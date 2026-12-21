import { DbBackupDiffStore } from './dbBackupDiffStore.svelte';
import { DbConnStore } from './dbConnStore.svelte';
import { DbEditStore } from './dbEditStore.svelte';
import { DbQueryStore } from './dbQueryStore.svelte';
import type { BottomTab } from './dbHelpers';

export interface DbControllerOptions {
  onLog: (source: string, level: string, message: string) => void;
  getIsPopout: () => boolean;
  getInitialTargetId: () => string;
  focusEditor: () => void;
}

/** Modular Database workbench facade delegating state to DbConnStore, DbQueryStore, DbEditStore, and DbBackupDiffStore. */
export class DbController {
  readonly conn: DbConnStore;
  readonly query: DbQueryStore;
  readonly edit: DbEditStore;
  readonly ops: DbBackupDiffStore;

  get canEditRows(): boolean {
    return Boolean(
      this.query.lastGridMode === 'table' &&
      this.conn.activeTable &&
      this.conn.pkCols.length > 0 &&
      this.query.activeResultSet &&
      this.conn.pkCols.every((c) => this.query.activeResultSet!.columns.includes(c)) &&
      this.conn.active &&
      !this.conn.active.readOnly,
    );
  }

  constructor(opts: DbControllerOptions) {
    this.edit = new DbEditStore({
      getActive: () => this.conn.active,
      getActiveTable: () => this.conn.activeTable,
      onLog: opts.onLog,
      onError: (msg) => {
        this.query.errorMsg = msg;
      },
      onRefreshAfterWrite: (connId, tbl) => this.query.refreshGridAfterWrite(connId, tbl),
    });

    this.query = new DbQueryStore({
      getActive: () => this.conn.active,
      getActiveTable: () => this.conn.activeTable,
      getTableFKs: () => this.conn.tableFKs,
      onLog: opts.onLog,
      focusEditor: opts.focusEditor,
      onSchemaMutated: (connId) => this.conn.refreshSchemaMetadata(connId),
      onClearTransientRowState: () => this.edit.clearTransient(),
    });

    this.ops = new DbBackupDiffStore({
      getActive: () => this.conn.active,
      getActiveTable: () => this.conn.activeTable,
      getResult: () => this.query.result,
      onLog: opts.onLog,
      onError: (msg) => {
        this.query.errorMsg = msg;
      },
      onReloadConn: (connId) => this.conn.pickConn(connId),
    });

    this.conn = new DbConnStore({
      onLog: opts.onLog,
      getIsPopout: opts.getIsPopout,
      getInitialTargetId: opts.getInitialTargetId,
      onBackupsLoaded: (backups) => {
        this.ops.backups = backups;
      },
      onResetForConnSwitch: (id) => {
        this.query.resetForConn(id);
        this.edit.resetAll();
        this.ops.resetForConn(id);
      },
      onSelectTablePreview: async (connId, tbl) => {
        this.query.bottomTab = 'data';
        this.edit.resetAll();
        await this.query.loadTablePreview(connId, tbl, 0, true);
      },
      onError: (msg) => {
        this.query.errorMsg = msg;
      },
    });
  }

  handleBottomTabChange = (next: string) => {
    const tab = next as BottomTab;
    this.query.bottomTab = tab;
    if (tab === 'er' && this.conn.active && !this.ops.erDiagram && !this.ops.loadingER) {
      void this.ops.loadER();
    }
  };
}
