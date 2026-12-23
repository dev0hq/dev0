import { coreApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { loadPref, savePref } from '../../lib/ui';
import {
  databaseApi,
  type ConnectionTestResult,
  type DatabaseInfo,
  type DBObjectInfo,
  type DiscoveredDBSource,
} from '../../modules/database/api';
import { sshApi } from '../../modules/ssh/api';
import type { ColumnInfo, DBConnection, ForeignKeyEdge, SSHHost } from '../../lib/types';
import { extractUniqueFolders, type ConnGroupMode } from './dbConnGrouping';
import {
  buildConnPayload,
  loadCollapsedGroups,
  loadConnGroupMode,
  loadPinnedDbs,
  validateConnForm,
  type DbConnStoreCallbacks,
  type ObjectKindFilter,
} from './dbConnHelpers';
import { emptyConnForm } from './dbHelpers';

export type { DbConnStoreCallbacks, ObjectKindFilter };

export class DbConnStore {
  private readonly cb: DbConnStoreCallbacks;
  private targetApplied = false;
  tablesSeq = 0;
  private describeSeq = 0;
  private objectsSeq = 0;

  connections = $state.raw<DBConnection[]>([]);
  unifiedSources = $state.raw<DiscoveredDBSource[]>([]);
  sshHosts = $state.raw<SSHHost[]>([]);
  engines = $state.raw<string[]>(['mysql', 'postgres', 'sqlite']);
  selectedId = $state(loadPref('dbConnId', ''));
  activeDatabase = $state('');
  serverDatabasesByConn = $state.raw<Record<string, DatabaseInfo[]>>({});
  expandedConns = $state.raw<Record<string, boolean>>({});
  loadingDbsByConn = $state.raw<Record<string, boolean>>({});
  showSystemDbs = $state(loadPref('dbShowSystemDbs', '0') === '1');
  pinnedDatabases = $state.raw<Record<string, boolean>>(loadPinnedDbs());
  connGroupMode = $state<ConnGroupMode>(loadConnGroupMode());
  collapsedGroups = $state.raw<Record<string, boolean>>(loadCollapsedGroups());
  objects = $state.raw<DBObjectInfo[]>([]);
  objectKindFilter = $state<ObjectKindFilter>('all');
  objectFilter = $state('');
  loadingObjects = $state(false);
  selectedObjectNames = $state.raw<string[]>([]);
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
  existingFolders = $derived(extractUniqueFolders(this.sqlConns));
  diffTargetConns = $derived(this.sqlConns.filter((c) => c.id !== this.selectedId));
  active = $derived(this.sqlConns.find((c) => c.id === this.selectedId) ?? null);
  pkCols = $derived(this.tableCols.filter((c) => c.primaryKey).map((c) => c.name));
  filteredTables = $derived.by(() => {
    const q = this.tableFilter.trim().toLowerCase();
    return q ? this.tables.filter((t) => t.toLowerCase().includes(q)) : this.tables;
  });
  activeEnvTone = $derived<'ok' | 'warn' | 'err'>(
    this.active?.env === 'production' ? 'err' : this.active?.env === 'staging' ? 'warn' : 'ok',
  );

  constructor(cb: DbConnStoreCallbacks) {
    this.cb = cb;
  }

  private fail(err: unknown): string {
    const msg = String(err);
    this.cb.onError(msg);
    this.cb.onLog('db', 'err', msg);
    return msg;
  }

  private async runDbOp<T>(
    connId: string,
    db: string,
    sql: string,
    fn: () => Promise<T>,
    fallback: T,
    okMsg: string,
  ): Promise<T> {
    const t0 = performance.now();
    try {
      const res = await fn();
      const durationMs = Math.max(0, Math.round(performance.now() - t0));
      this.cb.onLogActivity?.({ connId, database: db, sql, durationMs, rowCount: 0, status: 'ok' });
      this.cb.onLog('db', 'ok', okMsg);
      return res;
    } catch (err) {
      const durationMs = Math.max(0, Math.round(performance.now() - t0));
      this.cb.onLogActivity?.({
        connId,
        database: db,
        sql,
        durationMs,
        rowCount: 0,
        status: 'err',
        error: this.fail(err),
      });
      return fallback;
    }
  }

  refresh = async (force = false) => {
    this.loadingConns = true;
    this.loadErr = '';
    try {
      const [conns, ssh, backups, engs, unified] = await Promise.all([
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
      Object.assign(this, { connections: conns, unifiedSources: unified, sshHosts: ssh });
      this.cb.onBackupsLoaded(backups);
      if (engs.length > 0) this.engines = engs;
      const nextSQL = conns.filter((c) => c.engine !== 'redis');
      const initId = this.cb.getInitialTargetId();
      if (!this.targetApplied && initId && initId !== 'default') {
        this.targetApplied = true;
        const target = nextSQL.find((c) => c.id === initId);
        if (target) return void (await this.pickConn(target.id));
        this.cb.onLog('db', 'warn', `Requested database connection "${initId}" was not found.`);
      }
      if (nextSQL.length === 0) {
        Object.assign(this, {
          selectedId: '',
          activeDatabase: '',
          tables: [],
          objects: [],
          activeTable: '',
          tableCols: [],
          selectedObjectNames: [],
        });
        this.cb.onResetForConnSwitch('');
      } else if (!nextSQL.some((c) => c.id === this.selectedId)) {
        await this.pickConn(nextSQL[0].id);
      } else if (this.selectedId) {
        await this.pickConn(this.selectedId, this.activeDatabase || undefined);
      }
    } catch (err) {
      this.loadErr = String(err);
      this.cb.onLog('db', 'err', this.loadErr);
    } finally {
      this.loadingConns = false;
    }
  };

  toggleExpandConn = async (connId: string) => {
    const nextOpen = !this.expandedConns[connId];
    this.expandedConns = { ...this.expandedConns, [connId]: nextOpen };
    if (nextOpen && !this.serverDatabasesByConn[connId]) await this.loadDatabasesForConn(connId, false);
  };

  loadDatabasesForConn = async (connId: string, force = false) => {
    if (!force && this.serverDatabasesByConn[connId]) return;
    this.loadingDbsByConn = { ...this.loadingDbsByConn, [connId]: true };
    try {
      const dbs = await databaseApi.listDBDatabases(connId);
      this.serverDatabasesByConn = { ...this.serverDatabasesByConn, [connId]: dbs };
    } catch (err) {
      this.cb.onLog('db', 'err', `Failed to list databases: ${err}`);
    } finally {
      this.loadingDbsByConn = { ...this.loadingDbsByConn, [connId]: false };
    }
  };

  togglePinDatabase = (connId: string, dbName: string) => {
    const key = `${connId}:${dbName}`;
    const next = { ...this.pinnedDatabases };
    if (next[key]) delete next[key];
    else next[key] = true;
    this.pinnedDatabases = next;
    savePref('dbPinnedDatabases', JSON.stringify(Object.keys(next)));
  };

  toggleShowSystemDbs = () => {
    this.showSystemDbs = !this.showSystemDbs;
    savePref('dbShowSystemDbs', this.showSystemDbs ? '1' : '0');
  };

  setConnGroupMode = (mode: ConnGroupMode) => {
    this.connGroupMode = mode;
    savePref('dbConnGroupMode', mode);
  };

  toggleGroupCollapse = (key: string) => {
    const next = { ...this.collapsedGroups };
    if (next[key]) delete next[key];
    else next[key] = true;
    this.collapsedGroups = next;
    savePref('dbConnCollapsedGroups', JSON.stringify(next));
  };

  selectDatabase = async (connId: string, dbName: string) => {
    if (connId !== this.selectedId) return void (await this.pickConn(connId, dbName));
    Object.assign(this, {
      activeDatabase: dbName,
      activeTable: '',
      tableCols: [],
      tableFKs: [],
      selectedObjectNames: [],
    });
    this.cb.onDatabaseSelected?.(connId, dbName);
    this.refreshSchemaMetadata(connId);
  };

  pickConn = async (id: string, initialDb?: string) => {
    const target = this.sqlConns.find((c) => c.id === id);
    const dbName = initialDb ?? target?.databaseName ?? '';
    Object.assign(this, {
      selectedId: id,
      activeDatabase: dbName,
      pgSchemas: [],
      selectedSchema: '',
      tables: [],
      objects: [],
      selectedObjectNames: [],
      tableFilter: '',
      objectFilter: '',
      activeTable: '',
      tableCols: [],
      sqlSchema: {},
      tableFKs: [],
      loadingTables: true,
    });
    if (!this.cb.getIsPopout()) savePref('dbConnId', id);
    this.describeSeq++;
    this.cb.onResetForConnSwitch(id);
    if (initialDb !== undefined) this.cb.onDatabaseSelected?.(id, dbName);
    const seq = ++this.tablesSeq;
    void this.refreshObjects(id, dbName, '');
    try {
      const [nextTables, nextSchemas] = await Promise.all([
        databaseApi.listDBTablesInSchema(id, ''),
        target?.engine === 'postgres' ? databaseApi.listDBSchemas(id).catch(() => []) : Promise.resolve([]),
      ]);
      if (seq !== this.tablesSeq) return;
      Object.assign(this, { tables: nextTables, pgSchemas: nextSchemas });
      void databaseApi
        .getDBSchemaCompletion(id, dbName)
        .then((s) => seq === this.tablesSeq && (this.sqlSchema = s))
        .catch((err) => seq === this.tablesSeq && this.cb.onLog('db', 'warn', `Schema autocomplete failed: ${err}`));
    } catch (err) {
      if (seq !== this.tablesSeq) return;
      Object.assign(this, { tables: [], pgSchemas: [] });
      this.cb.onError(String(err));
    } finally {
      if (seq === this.tablesSeq) this.loadingTables = false;
    }
  };

  refreshObjects = async (connId = this.selectedId, db = this.activeDatabase, sch = this.selectedSchema) => {
    if (!connId) return void (this.objects = []);
    const seq = ++this.objectsSeq;
    this.loadingObjects = true;
    try {
      const list = await databaseApi.listDBObjects(connId, db, sch);
      if (seq !== this.objectsSeq || this.selectedId !== connId) return;
      this.objects = list;
      const tbls = list.filter((o) => o.kind === 'table').map((o) => o.name);
      if (tbls.length > 0 || db !== '') this.tables = tbls;
    } catch (err) {
      if (seq === this.objectsSeq && this.selectedId === connId)
        this.cb.onLog('db', 'warn', `Failed to list objects: ${err}`);
    } finally {
      if (seq === this.objectsSeq) this.loadingObjects = false;
    }
  };

  refreshSchemaMetadata = (connId: string) => {
    const seq = this.tablesSeq;
    const db = this.activeDatabase;
    void this.refreshObjects(connId, db, this.selectedSchema);
    void Promise.all([
      databaseApi.listDBTablesInSchema(connId, this.selectedSchema),
      databaseApi.getDBSchemaCompletion(connId, db),
    ])
      .then(([tbls, schema]) => {
        if (seq !== this.tablesSeq || this.active?.id !== connId) return;
        if (this.objects.length === 0 && !db) this.tables = tbls;
        this.sqlSchema = schema;
      })
      .catch((err) => this.active?.id === connId && this.cb.onLog('db', 'warn', `Schema refresh failed: ${err}`));
  };

  selectSchema = async (schema: string) => {
    if (!this.active) return;
    const connId = this.active.id;
    this.selectedSchema = schema;
    this.loadingTables = true;
    const seq = ++this.tablesSeq;
    void this.refreshObjects(connId, this.activeDatabase, schema);
    try {
      const tbls = await databaseApi.listDBTablesInSchema(connId, schema);
      if (seq === this.tablesSeq && this.active?.id === connId) this.tables = tbls;
    } catch (err) {
      if (seq === this.tablesSeq && this.active?.id === connId) this.cb.onError(String(err));
    } finally {
      if (seq === this.tablesSeq) this.loadingTables = false;
    }
  };

  selectTable = async (tbl: string) => {
    if (!this.active) return;
    const connId = this.active.id;
    const db = this.activeDatabase;
    const seq = ++this.describeSeq;
    this.activeTable = tbl;
    const ok = () => seq === this.describeSeq && this.active?.id === connId;
    await Promise.all([
      databaseApi
        .describeDBTableInDatabase(connId, db, tbl)
        .then((cols) => ok() && (this.tableCols = cols))
        .catch(
          (err) => ok() && ((this.tableCols = []), this.cb.onLog('db', 'warn', `Failed to describe ${tbl}: ${err}`)),
        ),
      databaseApi
        .getDBForeignKeys(connId, db, tbl)
        .then((fks) => ok() && (this.tableFKs = fks))
        .catch(
          (err) =>
            ok() &&
            ((this.tableFKs = []), this.cb.onLog('db', 'warn', `Failed to load foreign keys for ${tbl}: ${err}`)),
        ),
      this.cb.onSelectTablePreview(connId, tbl),
    ]);
  };

  createDatabase = (connId: string, name: string, charset = '', collation = '', confirmProd = false) =>
    this.runDbOp(
      connId,
      name,
      `CREATE DATABASE ${name}${charset ? ` CHARACTER SET ${charset}` : ''}${collation ? ` COLLATE ${collation}` : ''};`,
      async () => {
        await databaseApi.createDBDatabaseConfirmed(connId, name, charset, collation, confirmProd);
        await this.loadDatabasesForConn(connId, true);
        return true;
      },
      false,
      `Created database "${name}"`,
    );

  dropDatabase = (connId: string, name: string, confirmProd = false) =>
    this.runDbOp(
      connId,
      name,
      `DROP DATABASE ${name};`,
      async () => {
        await databaseApi.dropDBDatabase(connId, name, confirmProd);
        if (this.selectedId === connId && this.activeDatabase === name)
          Object.assign(this, {
            activeDatabase: '',
            activeTable: '',
            tables: [],
            objects: [],
            selectedObjectNames: [],
          });
        await this.loadDatabasesForConn(connId, true);
        return true;
      },
      false,
      `Dropped database "${name}"`,
    );

  maintainTables = async (tables: string[], op: string, confirmProd = false): Promise<string[]> => {
    if (!this.active || tables.length === 0) return [];
    const { id: connId } = this.active;
    const db = this.activeDatabase;
    return this.runDbOp(
      connId,
      db,
      `${op.toUpperCase()} TABLE ${tables.join(', ')};`,
      async () => {
        const res = await databaseApi.maintainDBTables(connId, db, tables, op, confirmProd);
        if (op === 'drop' || op === 'truncate') this.selectedObjectNames = [];
        await this.refreshObjects(connId, db, this.selectedSchema);
        return res;
      },
      [],
      `${op} completed on ${tables.length} table(s)`,
    );
  };

  adoptUnifiedSource = (src: DiscoveredDBSource) => {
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
    Object.assign(this, { editingId: '', password: '', formErr: '', formOpen: true });
  };

  startEditConn = (c: DBConnection) =>
    void Object.assign(this, { editingId: c.id, form: { ...c }, password: '', formErr: '', formOpen: true });

  cancelEditConn = () => void Object.assign(this, { editingId: '', form: emptyConnForm(), password: '', formErr: '' });

  testConn = async (c: DBConnection) => {
    this.testingId = c.id;
    this.cb.onError('');
    try {
      const res = await databaseApi.testDBConnectionDetailed(c.id);
      if (!res.ok) {
        this.fail(`Test failed for "${c.label}": ${res.message || 'Connection failed'}`);
        return;
      }
      const ver = res.serverVersion ? ` (${res.serverVersion})` : '';
      this.cb.onLog('db', 'ok', `Connected "${c.label}" in ${res.latencyMs} ms${ver}${res.viaSsh ? ' via SSH' : ''}`);
    } catch (err) {
      this.fail(`Test failed for "${c.label}": ${err}`);
    } finally {
      this.testingId = '';
    }
  };

  testConnDraft = async (form: DBConnection, password: string): Promise<ConnectionTestResult> => {
    const payload = buildConnPayload(form, this.editingId || form.id || '');
    return databaseApi.testDBConnectionDraft(payload, password);
  };

  handleSshHostCreated = (host: SSHHost) => {
    const exists = this.sshHosts.some((h) => h.id === host.id);
    this.sshHosts = exists ? this.sshHosts.map((h) => (h.id === host.id ? host : h)) : [...this.sshHosts, host];
    invalidateCache('ssh:hosts');
    this.form.sshHostId = host.id;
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
      this.fail(err);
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
    this.formErr = validateConnForm(this.form);
    if (this.formErr) return;
    const payload = buildConnPayload(this.form, this.editingId);
    const pw = this.password;
    try {
      const saved = await databaseApi.saveDBConnection(payload, pw);
      invalidateCache('db:connections');
      Object.assign(this, { editingId: '', form: emptyConnForm(), formOpen: false });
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
