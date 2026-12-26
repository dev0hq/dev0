import { isProdEnv } from '../../lib/prodEnv';
import { databaseApi, type DBCatalogHit, type DBObjectInfo } from '../../modules/database/api';
import type { DBConnection } from '../../lib/types';
import { DbActivityLogStore } from './dbActivityLogStore.svelte';
import { DbBackupDiffStore } from './dbBackupDiffStore.svelte';
import { DbConnStore } from './dbConnStore.svelte';
import { DbEditStore } from './dbEditStore.svelte';
import { DbQueryStore } from './dbQueryStore.svelte';
import type { WorkspaceTab } from './DbWorkspaceTabs.svelte';

export type { WorkspaceTab };
export type TableMaintOp = 'analyze' | 'optimize' | 'check' | 'truncate' | 'drop';

export interface DbControllerOptions {
  onLog: (source: string, level: string, message: string) => void;
  getIsPopout: () => boolean;
  getInitialTargetId: () => string;
  focusEditor: () => void;
}

/** Modular HeidiSQL Database workbench facade coordinating stores and workspace tab navigation. */
export class DbController {
  readonly conn: DbConnStore;
  readonly query: DbQueryStore;
  readonly edit: DbEditStore;
  readonly ops: DbBackupDiffStore;
  readonly activityLog: DbActivityLogStore;

  workspaceTab = $state<WorkspaceTab>('database');
  designerMode = $state<'alter' | 'create'>('alter');
  designerTable = $state('');
  sqlLogOpen = $state(false);
  createDbOpen = $state(false);
  createDbTargetConn = $state<DBConnection | null>(null);
  transferOpen = $state(false);
  dropDbTarget = $state<{ conn: DBConnection; dbName: string } | null>(null);
  maintTarget = $state<{ tables: string[]; op: 'optimize' | 'truncate' | 'drop' } | null>(null);

  private readonly logFn: (source: string, level: string, message: string) => void;
  private readonly focusEditorFn: () => void;

  get canEditRows(): boolean {
    return Boolean(
      this.query.lastGridMode === 'table' &&
      this.conn.activeTable &&
      this.query.lastGridTable === this.conn.activeTable &&
      this.conn.pkCols.length > 0 &&
      this.query.activeResultSet &&
      this.conn.pkCols.every((c) => this.query.activeResultSet!.columns.includes(c)) &&
      this.conn.active &&
      !this.conn.active.readOnly,
    );
  }

  constructor(opts: DbControllerOptions) {
    this.logFn = opts.onLog;
    this.focusEditorFn = opts.focusEditor;
    this.activityLog = new DbActivityLogStore();

    this.edit = new DbEditStore({
      getActive: () => this.conn.active,
      getActiveDatabase: () => this.conn.activeDatabase,
      getActiveTable: () => this.conn.activeTable,
      onLog: opts.onLog,
      onError: (msg) => {
        this.query.errorMsg = msg;
      },
      onRefreshAfterWrite: (connId, tbl) => this.query.refreshGridAfterWrite(connId, tbl),
    });

    this.query = new DbQueryStore({
      getActive: () => this.conn.active,
      getActiveDatabase: () => this.conn.activeDatabase,
      getActiveTable: () => this.conn.activeTable,
      getTableFKs: () => this.conn.tableFKs,
      onLog: opts.onLog,
      onLogActivity: (entry) => this.activityLog.record(entry),
      focusEditor: opts.focusEditor,
      onSchemaMutated: (connId) => this.conn.refreshSchemaMetadata(connId),
      onClearTransientRowState: () => this.edit.clearTransient(),
    });

    this.ops = new DbBackupDiffStore({
      getActive: () => this.conn.active,
      getActiveDatabase: () => this.conn.activeDatabase,
      getActiveTable: () => this.conn.activeTable,
      getResult: () => this.query.result,
      onLog: opts.onLog,
      onError: (msg) => {
        this.query.errorMsg = msg;
      },
      onReloadConn: (connId) => this.conn.pickConn(connId, this.conn.activeDatabase || undefined),
    });

    this.conn = new DbConnStore({
      onLog: opts.onLog,
      onLogActivity: (entry) => this.activityLog.record(entry),
      getIsPopout: opts.getIsPopout,
      getInitialTargetId: opts.getInitialTargetId,
      onBackupsLoaded: (backups) => {
        this.ops.backups = backups;
      },
      onResetForConnSwitch: (id) => {
        this.query.resetForConn(id);
        this.edit.resetAll();
        this.ops.resetForConn(id);
        this.designerMode = 'alter';
        this.designerTable = '';
        this.workspaceTab = 'database';
      },
      onDatabaseSelected: () => {
        this.edit.resetAll();
        this.query.result = null;
        this.query.activeResultSetIdx = 0;
        this.query.lastGridMode = null;
        this.query.lastGridTable = '';
        this.ops.erDiagram = null;
        this.designerMode = 'alter';
        this.designerTable = '';
        this.workspaceTab = 'database';
      },
      onSelectTablePreview: async (connId, tbl) => {
        this.edit.resetAll();
        this.workspaceTab = 'data';
        await this.query.loadTablePreview(connId, tbl, 0, true);
      },
      onError: (msg) => {
        this.query.errorMsg = msg;
      },
    });
  }

  toggleSqlLog = () => {
    this.sqlLogOpen = !this.sqlLogOpen;
  };

  handleWorkspaceTabChange = (tab: WorkspaceTab) => {
    this.workspaceTab = tab;
    if (tab === 'er' && this.conn.active && !this.ops.erDiagram && !this.ops.loadingER) {
      void this.ops.loadER();
    } else if (tab === 'query') {
      queueMicrotask(() => this.focusEditorFn());
    }
  };

  openTableData = async (tbl: string) => {
    if (!tbl) return;
    await this.conn.selectTable(tbl);
    this.workspaceTab = 'data';
  };

  openTableDesigner = (tbl: string, mode: 'alter' | 'create' = 'alter') => {
    this.designerMode = mode;
    this.designerTable = mode === 'alter' ? tbl : '';
    if (mode === 'alter' && tbl) this.conn.activeTable = tbl;
    this.workspaceTab = 'table';
  };

  openSqlInQueryTab = (sql: string, title = '') => {
    if (sql.trim()) {
      this.query.addSqlTab(sql, title);
    }
    this.workspaceTab = 'query';
    queueMicrotask(() => this.focusEditorFn());
  };

  openObjectDDL = async (obj: DBObjectInfo) => {
    const active = this.conn.active;
    if (!active) return;
    try {
      const ddl = await databaseApi.getDBObjectDDL(
        active.id,
        this.conn.activeDatabase,
        obj.schema || this.conn.selectedSchema,
        obj.kind,
        obj.name,
      );
      if (ddl && ddl.trim()) {
        this.openSqlInQueryTab(ddl, `${obj.name}.sql`);
        this.logFn('db', 'info', `Loaded DDL for ${obj.kind} "${obj.name}"`);
      } else {
        this.logFn('db', 'warn', `No DDL returned for ${obj.kind} "${obj.name}"`);
      }
    } catch (err) {
      const msg = String(err);
      this.query.errorMsg = msg;
      this.logFn('db', 'err', `Failed to load DDL for ${obj.name}: ${msg}`);
    }
  };

  openTransferDialog = () => {
    if (!this.conn.active) return;
    this.transferOpen = true;
  };

  openCreateDbDialog = (conn?: DBConnection) => {
    this.createDbTargetConn = conn ?? this.conn.active;
    if (!this.createDbTargetConn) return;
    this.createDbOpen = true;
  };

  requestDropDatabase = (conn: DBConnection, dbName: string) => {
    if (!dbName) return;
    this.dropDbTarget = { conn, dbName };
  };

  confirmDropDatabase = async () => {
    const target = this.dropDbTarget;
    this.dropDbTarget = null;
    if (!target) return;
    const isProd = isProdEnv(target.conn.env);
    await this.conn.dropDatabase(target.conn.id, target.dbName, isProd);
  };

  requestMaintainTables = (tables: string[], op: TableMaintOp) => {
    if (!this.conn.active || tables.length === 0) return;
    if (op === 'truncate' || op === 'drop' || (op === 'optimize' && isProdEnv(this.conn.active.env))) {
      this.maintTarget = { tables: [...tables], op };
      return;
    }
    void this.conn.maintainTables(tables, op, false);
  };

  confirmMaintainTables = async () => {
    const target = this.maintTarget;
    this.maintTarget = null;
    if (!target || !this.conn.active) return;
    const isProd = isProdEnv(this.conn.active.env);
    await this.conn.maintainTables(target.tables, target.op, isProd);
  };

  handleDesignerApplied = (savedTableName: string) => {
    if (!this.conn.active) return;
    const connId = this.conn.active.id;
    this.conn.refreshSchemaMetadata(connId);
    if (savedTableName) {
      this.designerMode = 'alter';
      this.designerTable = savedTableName;
      this.conn.activeTable = savedTableName;
    }
  };

  jumpToCatalogHit = async (hit: DBCatalogHit) => {
    if (hit.kind === 'connection') {
      await this.conn.pickConn(hit.connId);
      return;
    }
    if (hit.kind === 'database') {
      await this.conn.selectDatabase(hit.connId, hit.database || hit.name);
      return;
    }
    if (hit.connId !== this.conn.selectedId || (hit.database && hit.database !== this.conn.activeDatabase)) {
      await this.conn.pickConn(hit.connId, hit.database || undefined);
    }
    await this.openTableData(hit.name);
  };
}
