import { coreApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { loadPref, savePref } from '../../lib/ui';
import { databaseApi, type DiscoveredDBSource } from '../../modules/database/api';
import { sshApi } from '../../modules/ssh/api';
import type { BackupInfo, ColumnInfo, DBConnection, ForeignKeyEdge, SSHHost } from '../../lib/types';
import { emptyConnForm } from './dbHelpers';

export interface DbConnStoreCallbacks {
  onLog: (source: string, level: string, message: string) => void;
  getIsPopout: () => boolean;
  getInitialTargetId: () => string;
  onBackupsLoaded: (backups: BackupInfo[]) => void;
  onResetForConnSwitch: (id: string) => void;
  onSelectTablePreview: (connId: string, tbl: string) => Promise<void>;
  onError: (msg: string) => void;
}

export class DbConnStore {
  private readonly cb: DbConnStoreCallbacks;
  private targetApplied = false;
  tablesSeq = 0;
  private describeSeq = 0;

  connections = $state.raw<DBConnection[]>([]);
  unifiedSources = $state.raw<DiscoveredDBSource[]>([]);
  sshHosts = $state.raw<SSHHost[]>([]);
  engines = $state.raw<string[]>(['mysql', 'postgres', 'sqlite']);
  selectedId = $state(loadPref('dbConnId', ''));
  pgSchemas = $state.raw<string[]>([]);
  selectedSchema = $state('');
  tables = $state.raw<string[]>([]);
  tableFilter = $state('');
  activeTable = $state('');
  tableCols = $state.raw<ColumnInfo[]>([]);
  tableFKs = $state.raw<ForeignKeyEdge[]>([]);
  sqlSchema = $state.raw<Record<string, string[]>>({});
  loadErr = $state('');
  formErr = $state('');
  loadingConns = $state(false);
  loadingTables = $state(false);
  testingId = $state('');
  editingId = $state('');
  formOpen = $state(false);
  deleteConnTarget = $state<DBConnection | null>(null);
  form = $state<DBConnection>(emptyConnForm());
  password = $state('');

  sqlConns = $derived(this.connections.filter((c) => c.engine !== 'redis'));
  diffTargetConns = $derived(this.sqlConns.filter((c) => c.id !== this.selectedId));
  active = $derived(this.sqlConns.find((c) => c.id === this.selectedId) ?? null);
  pkCols = $derived(this.tableCols.filter((c) => c.primaryKey).map((c) => c.name));
  filteredTables = $derived.by(() => {
    const q = this.tableFilter.trim().toLowerCase();
    if (!q) return this.tables;
    return this.tables.filter((t) => t.toLowerCase().includes(q));
  });
  activeEnvTone = $derived<'ok' | 'warn' | 'err'>(
    this.active?.env === 'production' ? 'err' : this.active?.env === 'staging' ? 'warn' : 'ok',
  );

  constructor(cb: DbConnStoreCallbacks) {
    this.cb = cb;
  }

  refresh = async (force = false) => {
    this.loadingConns = true;
    this.loadErr = '';
    try {
      const [nextConns, nextSSH, nextBackups, nextEngines, nextUnified] = await Promise.all([
        cachedFetch('db:connections', 45_000, () => databaseApi.listDBConnections(), force),
        cachedFetch('ssh:hosts', 45_000, () => sshApi.listSSHHosts(), force),
        cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), force),
        cachedFetch(
          'db:engines',
          60_000,
          () => databaseApi.registeredDBEngines().catch(() => ['mysql', 'postgres', 'sqlite']),
          force,
        ),
        cachedFetch('db:unified-sources', 30_000, () => databaseApi.listUnifiedDBSources().catch(() => []), force),
      ]);
      this.connections = nextConns;
      this.unifiedSources = nextUnified;
      this.sshHosts = nextSSH;
      this.cb.onBackupsLoaded(nextBackups);
      if (nextEngines.length > 0) this.engines = nextEngines;
      const nextSQL = nextConns.filter((c) => c.engine !== 'redis');
      const initialTargetId = this.cb.getInitialTargetId();
      if (!this.targetApplied && initialTargetId && initialTargetId !== 'default') {
        this.targetApplied = true;
        const targetConn = nextSQL.find((c) => c.id === initialTargetId);
        if (targetConn) {
          await this.pickConn(targetConn.id);
          return;
        }
        this.cb.onLog('db', 'warn', `Requested database connection "${initialTargetId}" was not found.`);
      }
      if (nextSQL.length === 0) {
        this.selectedId = '';
        this.tables = [];
        this.activeTable = '';
        this.tableCols = [];
        this.cb.onResetForConnSwitch('');
      } else if (!nextSQL.some((c) => c.id === this.selectedId)) {
        await this.pickConn(nextSQL[0].id);
      } else if (this.selectedId) {
        await this.pickConn(this.selectedId);
      }
    } catch (err) {
      this.loadErr = String(err);
      this.cb.onLog('db', 'err', this.loadErr);
    } finally {
      this.loadingConns = false;
    }
  };

  pickConn = async (id: string) => {
    this.selectedId = id;
    if (!this.cb.getIsPopout()) savePref('dbConnId', id);
    this.pgSchemas = [];
    this.selectedSchema = '';
    this.tables = [];
    this.tableFilter = '';
    this.activeTable = '';
    this.tableCols = [];
    this.sqlSchema = {};
    this.tableFKs = [];
    this.describeSeq++;
    this.cb.onResetForConnSwitch(id);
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
          if (seq === this.tablesSeq) this.cb.onLog('db', 'warn', `Schema autocomplete failed: ${String(err)}`);
        });
    } catch (err) {
      if (seq !== this.tablesSeq) return;
      this.tables = [];
      this.pgSchemas = [];
      this.cb.onError(String(err));
    } finally {
      if (seq === this.tablesSeq) this.loadingTables = false;
    }
  };

  refreshSchemaMetadata = (connId: string) => {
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
        if (this.active?.id === connId) this.cb.onLog('db', 'warn', `Schema refresh failed: ${String(err)}`);
      });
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
      if (seq === this.tablesSeq && this.active?.id === connId) this.cb.onError(String(err));
    } finally {
      if (seq === this.tablesSeq) this.loadingTables = false;
    }
  };

  selectTable = async (tbl: string) => {
    if (!this.active) return;
    const connId = this.active.id;
    const seq = ++this.describeSeq;
    this.activeTable = tbl;
    const describePromise = databaseApi
      .describeDBTable(connId, tbl)
      .then((cols) => {
        if (seq === this.describeSeq && this.active?.id === connId) this.tableCols = cols;
      })
      .catch((err) => {
        if (seq === this.describeSeq && this.active?.id === connId) {
          this.tableCols = [];
          this.cb.onLog('db', 'warn', `Failed to describe ${tbl}: ${String(err)}`);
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
          this.cb.onLog('db', 'warn', `Failed to load foreign keys for ${tbl}: ${String(err)}`);
        }
      });
    await Promise.all([describePromise, fkPromise, this.cb.onSelectTablePreview(connId, tbl)]);
  };

  adoptUnifiedSource = (src: DiscoveredDBSource) => {
    this.editingId = '';
    this.form = {
      ...emptyConnForm(),
      label: src.label,
      engine: src.engine,
      host: src.host,
      port: src.port,
      databaseName: src.databaseName ?? '',
      env: src.env === 'production' || src.env === 'staging' ? src.env : 'local',
      readOnly: src.readOnly,
    };
    this.password = '';
    this.formErr = '';
    this.formOpen = true;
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
    this.cb.onError('');
    try {
      await databaseApi.testDBConnection(c.id);
      this.cb.onLog('db', 'ok', `Connection "${c.label}" succeeded`);
    } catch (err) {
      const msg = `Test failed for "${c.label}": ${String(err)}`;
      this.cb.onError(msg);
      this.cb.onLog('db', 'err', msg);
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
      this.cb.onLog('db', 'ok', `Deleted connection "${tgt.label}"`);
      await this.refresh(false);
    } catch (err) {
      this.cb.onError(String(err));
      this.cb.onLog('db', 'err', String(err));
    }
  };

  pickSQLiteFile = async () => {
    try {
      const picked = await coreApi.pickFile('Select SQLite database', 'SQLite Database', '*.db;*.sqlite;*.sqlite3');
      if (picked) this.form.filePath = picked;
    } catch (err) {
      this.cb.onLog('db', 'err', String(err));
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
      this.cb.onLog('db', 'ok', `Saved connection "${saved.label}"`);
      await this.refresh(false);
      await this.pickConn(saved.id);
    } catch (err) {
      this.formErr = String(err);
    } finally {
      this.password = '';
    }
  };
}
