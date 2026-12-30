import * as wailsDB from '../../../bindings/github.com/dev0hq/dev0/internal/app/dbapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wdb from '../../../bindings/github.com/dev0hq/dev0/internal/db/models';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import type * as wws from '../../../bindings/github.com/dev0hq/dev0/internal/workspace/models';
import { invoke } from '../../lib/invoke';
import type {
  BackupInfo,
  ColumnDetail,
  ColumnInfo,
  ConnectionTestResult,
  DatabaseInfo,
  DataDiffOptions,
  DataDiffResult,
  DBCatalogHit,
  DBConnection,
  DBObjectInfo,
  ERDiagram,
  ExportProgress,
  ExportResult,
  ForeignKeyEdge,
  ImportDataRequest,
  ImportDataResult,
  ImportPreview,
  ImportResult,
  PlanNode,
  QueryPlan,
  QueryResult,
  QueryResultSet,
  RowEdit,
  SavedQuery,
  SchemaDiff,
  ServerKV,
  ServerProcess,
  ServerSummary,
  ServerUser,
  SQLExportOptions,
  TableDDL,
  TableDetails,
  TableFullSchema,
  TableSortSpec,
} from '../../lib/types';

export interface DBTxOptions {
  isolation?: 'default' | 'read_uncommitted' | 'read_committed' | 'repeatable_read' | 'serializable' | string;
  readOnly?: boolean;
}

export interface DBTxStatus {
  active: boolean;
  connId: string;
  txId?: string;
  startedAt?: string;
  lastActivityAt?: string;
  idleTimeoutSec?: number;
  statementCount?: number;
  isolation?: string;
  readOnly?: boolean;
  savepoints?: string[];
}

export interface EncryptedBackupHeaderInfo {
  format: 'DEV0ENC1' | 'DEV0ENC2' | string;
  sizeBytes: number;
  chunkSize?: number;
}

export interface BackupKeyringRef {
  id: string;
  label: string;
  passphraseRef: string;
  createdAt: string;
}

export interface DataDiffStreamOptions {
  sourceDatabase?: string;
  targetDatabase?: string;
  table: string;
  keyColumns?: string[];
  where?: string;
  maxRows?: number;
  maxPreviewRows?: number;
  maxSyncStatements?: number;
  bidirectional?: boolean;
}

export interface DataDiffStreamResult {
  table: string;
  keyColumns: string[];
  columns: string[];
  where?: string;
  addedRows: Record<string, unknown>[];
  removedRows: Record<string, unknown>[];
  changedRows: DataDiffResult['changedRows'];
  summary: DataDiffResult['summary'];
  totalSourceRows: number;
  totalTargetRows: number;
  sourceHash: string;
  targetHash: string;
  syncSql: string[];
  reverseSyncSql?: string[];
  previewCapped?: boolean;
  syncTruncated?: boolean;
  truncated?: boolean;
  durationMs: number;
}

export { isProdEnv } from '../../lib/prodEnv';

export interface DiscoveredDBSource {
  id: string;
  kind: 'workspace' | 'remote' | string;
  label: string;
  engine: string;
  host: string;
  port: number;
  databaseName?: string;
  sourceName: string;
  env: string;
  readOnly: boolean;
}

export interface ColumnSpecInput {
  name: string;
  type: string;
  nullable: boolean;
  primaryKey: boolean;
  default?: string;
  unique?: boolean;
}

export interface TableAlterOpInput {
  kind: string;
  column: ColumnSpecInput;
  columnName?: string;
  newColumnName?: string;
  newType?: string;
  constraintName?: string;
  refTable?: string;
  refColumn?: string;
  onDelete?: string;
  onUpdate?: string;
  indexName?: string;
  indexCols?: string[];
  unique?: boolean;
  newTableName?: string;
  tableComment?: string;
  defaultValue?: string;
  nullable?: boolean | null;
}

export interface TableFilterInput {
  column: string;
  op: string;
  value?: string;
}

export interface TablePreviewOptionsInput {
  database?: string;
  sortCol?: string;
  sortDir?: 'ASC' | 'DESC' | '';
  sorts?: TableSortSpec[];
  filters?: TableFilterInput[];
  rawWhere?: string;
  includeTotalCount?: boolean;
  limit?: number;
  offset?: number;
}

export interface AnalyzedPlanNode extends PlanNode {
  actualRows?: number;
  actualTimeMs?: number;
}

export interface AnalyzedQueryPlan extends Omit<QueryPlan, 'nodes'> {
  nodes: AnalyzedPlanNode[];
  analyzed?: boolean;
  rolledBack?: boolean;
}

export type ExplainPlanNode = wdb.ExplainPlanNode;
export type ExplainPlanResult = wdb.ExplainPlanResult;
export type FKLookupOption = wdb.FKLookupOption;
export type FKLookupRequest = wdb.FKLookupRequest;
export type FKLookupResult = wdb.FKLookupResult;
export type ScheduledBackupRunResult = wdb.ScheduledBackupRunResult;
export type WorkspaceSQLQuery = wws.WorkspaceSQLQuery;
export type DBBackupSchedule = wstore.DBBackupSchedule;

export type {
  ColumnDetail,
  ConnectionTestResult,
  DatabaseInfo,
  DataDiffOptions,
  DataDiffResult,
  DBCatalogHit,
  DBObjectInfo,
  ExportProgress,
  ExportResult,
  PlanNode,
  QueryPlan,
  QueryResultSet,
  ServerKV,
  ServerProcess,
  ServerSummary,
  ServerUser,
  SQLExportOptions,
  TableFullSchema,
  TableSortSpec,
};

export const databaseApi = {
  listDBConnections: () =>
    invoke<DBConnection[]>(
      'DBAPI',
      'ListDBConnections',
      () => wailsDB.ListDBConnections(),
      () => [],
    ),
  saveDBConnection: (c: DBConnection, pw: string) =>
    invoke<DBConnection>('DBAPI', 'SaveDBConnection', () =>
      wailsDB.SaveDBConnection(c as unknown as wstore.DBConnection, pw),
    ),
  deleteDBConnection: (id: string) => invoke<void>('DBAPI', 'DeleteDBConnection', () => wailsDB.DeleteDBConnection(id)),
  testDBConnection: (id: string) => invoke<void>('DBAPI', 'TestDBConnection', () => wailsDB.TestDBConnection(id)),
  testDBConnectionDetailed: (id: string) =>
    invoke<ConnectionTestResult>(
      'DBAPI',
      'TestDBConnectionDetailed',
      () => wailsDB.TestDBConnectionDetailed(id),
      () => ({
        ok: false,
        latencyMs: 0,
        engine: '',
        viaSsh: false,
        tlsActive: false,
        message: 'Unavailable in browser preview',
      }),
    ),
  testDBConnectionDraft: (c: DBConnection, password: string) =>
    invoke<ConnectionTestResult>(
      'DBAPI',
      'TestDBConnectionDraft',
      () => wailsDB.TestDBConnectionDraft(c as unknown as wstore.DBConnection, password),
      () => ({
        ok: false,
        latencyMs: 0,
        engine: c.engine,
        viaSsh: Boolean(c.sshHostId),
        tlsActive: false,
        message: 'Unavailable in browser preview',
      }),
    ),
  listDBSchemas: (id: string) =>
    invoke<string[]>(
      'DBAPI',
      'ListDBSchemas',
      () => wailsDB.ListDBSchemas(id),
      () => [],
    ),
  listDBTables: (id: string) =>
    invoke<string[]>(
      'DBAPI',
      'ListDBTables',
      () => wailsDB.ListDBTables(id),
      () => [],
    ),
  listDBTablesInSchema: (id: string, schema: string) =>
    invoke<string[]>(
      'DBAPI',
      'ListDBTablesInSchema',
      () => wailsDB.ListDBTablesInSchema(id, schema),
      () => [],
    ),
  listQueryHistory: (connId: string) =>
    invoke<wstore.QueryHistoryEntry[]>(
      'DBAPI',
      'ListQueryHistory',
      () => wailsDB.ListQueryHistory(connId),
      () => [],
    ),
  describeDBTable: (id: string, table: string) =>
    invoke<ColumnInfo[]>(
      'DBAPI',
      'DescribeDBTable',
      () => wailsDB.DescribeDBTable(id, table),
      () => [],
    ),
  previewDBTable: (connId: string, table: string, limit: number, offset: number) =>
    invoke<QueryResult>('DBAPI', 'PreviewDBTable', () => wailsDB.PreviewDBTable(connId, table, limit, offset)),
  previewDBTableWithOptions: (connId: string, table: string, opts: TablePreviewOptionsInput) =>
    invoke<QueryResult>('DBAPI', 'PreviewDBTableWithOptions', () =>
      wailsDB.PreviewDBTableWithOptions(connId, table, opts as unknown as wdb.TablePreviewOptions),
    ),
  runDBQuery: (queryId: string, connId: string, sql: string, limit: number, offset: number) =>
    invoke<QueryResult>('DBAPI', 'RunDBQuery', () => wailsDB.RunDBQuery(queryId, connId, sql, limit, offset)),
  runDBQueryWithTimeout: (
    queryId: string,
    connId: string,
    sql: string,
    limit: number,
    offset: number,
    timeoutSec: number,
  ) =>
    invoke<QueryResult>('DBAPI', 'RunDBQueryWithTimeout', () =>
      wailsDB.RunDBQueryWithTimeout(queryId, connId, sql, limit, offset, timeoutSec),
    ),
  cancelDBQuery: (queryId: string) =>
    invoke<void>(
      'DBAPI',
      'CancelDBQuery',
      () => wailsDB.CancelDBQuery(queryId),
      () => undefined,
    ),
  exportQuery: (res: QueryResult, format: 'csv' | 'json') =>
    invoke<string>('DBAPI', 'ExportQuery', () => wailsDB.ExportQuery(res as unknown as wdb.QueryResult, format)),
  diffDBSchemas: (srcId: string, tgtId: string) =>
    invoke<SchemaDiff>('DBAPI', 'DiffDBSchemas', () => wailsDB.DiffDBSchemas(srcId, tgtId)),
  snapshotDB: (connId: string) => invoke<BackupInfo>('DBAPI', 'SnapshotDB', () => wailsDB.SnapshotDB(connId)),
  restoreDB: (connId: string, path: string) =>
    invoke<void>('DBAPI', 'RestoreDB', () => wailsDB.RestoreDB(connId, path)),
  listDBBackups: () =>
    invoke<BackupInfo[]>(
      'DBAPI',
      'ListDBBackups',
      () => wailsDB.ListDBBackups(),
      () => [],
    ),
  dumpDatabaseNow: (connId: string) =>
    invoke<BackupInfo>('DBAPI', 'DumpDatabaseNow', () => wailsDB.DumpDatabaseNow(connId)),
  pruneBackupsNow: () =>
    invoke<number>(
      'DBAPI',
      'PruneBackupsNow',
      () => wailsDB.PruneBackupsNow(),
      () => 0,
    ),
  registeredDBEngines: () =>
    invoke<string[]>(
      'DBAPI',
      'RegisteredDBEngines',
      () => wailsDB.RegisteredDBEngines(),
      () => ['mysql', 'postgres', 'sqlite'],
    ),
  importSQLDump: (connId: string, filePath: string) =>
    invoke<ImportResult>('DBAPI', 'ImportSQLDump', () => wailsDB.ImportSQLDump(connId, filePath)),
  importSQLText: (connId: string, fileName: string, sqlText: string) =>
    invoke<ImportResult>('DBAPI', 'ImportSQLText', () => wailsDB.ImportSQLText(connId, fileName, sqlText)),
  getDBERDiagram: (connId: string) =>
    invoke<ERDiagram>('DBAPI', 'GetDBERDiagram', () => wailsDB.GetDBERDiagram(connId)),
  insertDBRow: (connId: string, table: string, values: Record<string, unknown>) =>
    invoke<void>('DBAPI', 'InsertDBRow', () => wailsDB.InsertDBRow(connId, table, values)),
  searchQueryHistory: (connId: string, search: string, limit: number) =>
    invoke<wstore.QueryHistoryEntry[]>(
      'DBAPI',
      'SearchQueryHistory',
      () => wailsDB.SearchQueryHistory(connId, search, limit),
      () => [],
    ),
  deleteQueryHistoryEntry: (id: number) =>
    invoke<void>('DBAPI', 'DeleteQueryHistoryEntry', () => wailsDB.DeleteQueryHistoryEntry(id)),
  clearQueryHistory: (connId: string) =>
    invoke<void>('DBAPI', 'ClearQueryHistory', () => wailsDB.ClearQueryHistory(connId)),
  beginDBTx: (connId: string) => invoke<DBTxStatus>('DBAPI', 'BeginDBTx', () => wailsDB.BeginDBTx(connId)),
  beginDBTxWithOptions: (connId: string, opts: DBTxOptions) =>
    invoke<DBTxStatus>('DBAPI', 'BeginDBTxWithOptions', () =>
      wailsDB.BeginDBTxWithOptions(connId, opts as unknown as wdb.TxOptions),
    ),
  savepointDBTx: (connId: string, name: string) =>
    invoke<DBTxStatus>('DBAPI', 'SavepointDBTx', () => wailsDB.SavepointDBTx(connId, name)),
  releaseDBSavepoint: (connId: string, name: string) =>
    invoke<DBTxStatus>('DBAPI', 'ReleaseDBSavepoint', () => wailsDB.ReleaseDBSavepoint(connId, name)),
  rollbackDBToSavepoint: (connId: string, name: string) =>
    invoke<DBTxStatus>('DBAPI', 'RollbackDBToSavepoint', () => wailsDB.RollbackDBToSavepoint(connId, name)),
  commitDBTx: (connId: string) => invoke<void>('DBAPI', 'CommitDBTx', () => wailsDB.CommitDBTx(connId)),
  rollbackDBTx: (connId: string) => invoke<void>('DBAPI', 'RollbackDBTx', () => wailsDB.RollbackDBTx(connId)),
  getDBTxStatus: (connId: string) =>
    invoke<DBTxStatus>(
      'DBAPI',
      'GetDBTxStatus',
      () => wailsDB.GetDBTxStatus(connId),
      () => ({ active: false, connId }),
    ),
  listUnifiedDBSources: () =>
    invoke<DiscoveredDBSource[]>(
      'DBAPI',
      'ListUnifiedDBSources',
      () => wailsDB.ListUnifiedDBSources(),
      () => [],
    ),
  getDBTableDetails: (connId: string, table: string) =>
    invoke<TableDetails>('DBAPI', 'GetDBTableDetails', () => wailsDB.GetDBTableDetails(connId, table)),
  updateDBRowByKey: (
    connId: string,
    table: string,
    pkValues: Record<string, unknown>,
    targetCol: string,
    newVal: unknown,
  ) =>
    invoke<void>('DBAPI', 'UpdateDBRowByKey', () =>
      wailsDB.UpdateDBRowByKey(connId, table, pkValues, targetCol, newVal),
    ),
  deleteDBRowByKey: (connId: string, table: string, pkValues: Record<string, unknown>) =>
    invoke<void>('DBAPI', 'DeleteDBRowByKey', () => wailsDB.DeleteDBRowByKey(connId, table, pkValues)),
  applyDBBatchEdits: (connId: string, table: string, edits: RowEdit[]) =>
    invoke<void>('DBAPI', 'ApplyDBBatchEdits', () =>
      wailsDB.ApplyDBBatchEdits(connId, table, edits as unknown as wdb.RowEdit[]),
    ),
  applyDBBatchEditsConfirmed: (connId: string, table: string, edits: RowEdit[], confirmProd: boolean) =>
    invoke<void>('DBAPI', 'ApplyDBBatchEditsConfirmed', () =>
      wailsDB.ApplyDBBatchEditsConfirmed(connId, table, edits as unknown as wdb.RowEdit[], confirmProd),
    ),
  previewDBBatchEditsSQL: (connId: string, table: string, edits: RowEdit[]) =>
    invoke<string>('DBAPI', 'PreviewDBBatchEditsSQL', () =>
      wailsDB.PreviewDBBatchEditsSQL(connId, table, edits as unknown as wdb.RowEdit[]),
    ),
  deleteDBBackup: (backupPath: string) =>
    invoke<void>('DBAPI', 'DeleteDBBackup', () => wailsDB.DeleteDBBackup(backupPath)),
  restoreSQLDump: (connId: string, backupPath: string) =>
    invoke<ImportResult>('DBAPI', 'RestoreSQLDump', () => wailsDB.RestoreSQLDump(connId, backupPath)),
  dumpDatabaseAdvanced: (connId: string, gzipOut: boolean, tables: string[]) =>
    invoke<BackupInfo>('DBAPI', 'DumpDatabaseAdvanced', () => wailsDB.DumpDatabaseAdvanced(connId, gzipOut, tables)),
  explainDBQuery: (connId: string, sqlText: string) =>
    invoke<AnalyzedQueryPlan>('DBAPI', 'ExplainDBQuery', () => wailsDB.ExplainDBQuery(connId, sqlText)),
  explainDBQueryAnalyze: (connId: string, sqlText: string, confirmProd: boolean) =>
    invoke<AnalyzedQueryPlan>('DBAPI', 'ExplainDBQueryAnalyze', () =>
      wailsDB.ExplainDBQueryAnalyze(connId, sqlText, confirmProd),
    ),
  exportQueryToFile: (connId: string, query: string, format: 'csv' | 'json' | 'sql', outPath: string) =>
    invoke<ExportResult>('DBAPI', 'ExportQueryToFile', () => wailsDB.ExportQueryToFile(connId, query, format, outPath)),
  previewDBImportFile: (filePath: string, format: 'csv' | 'json' | '') =>
    invoke<ImportPreview>('DBAPI', 'PreviewDBImportFile', () => wailsDB.PreviewDBImportFile(filePath, format)),
  importDBTableData: (req: ImportDataRequest) =>
    invoke<ImportDataResult>('DBAPI', 'ImportDBTableData', () =>
      wailsDB.ImportDBTableData(req as unknown as Parameters<typeof wailsDB.ImportDBTableData>[0]),
    ),
  getDBSchemaCompletion: (connId: string, database: string) =>
    invoke<Record<string, string[]>>(
      'DBAPI',
      'GetDBSchemaCompletion',
      () => wailsDB.GetDBSchemaCompletion(connId, database),
      () => ({}),
    ),
  getDBForeignKeys: (connId: string, database: string, table: string) =>
    invoke<ForeignKeyEdge[]>(
      'DBAPI',
      'GetDBForeignKeys',
      () => wailsDB.GetDBForeignKeys(connId, database, table),
      () => [],
    ),
  listSavedQueries: (connId: string) =>
    invoke<SavedQuery[]>(
      'DBAPI',
      'ListSavedQueries',
      () => wailsDB.ListSavedQueries(connId),
      () => [],
    ),
  saveQuery: (q: SavedQuery) =>
    invoke<SavedQuery>('DBAPI', 'SaveQuery', () =>
      wailsDB.SaveQuery(q as unknown as Parameters<typeof wailsDB.SaveQuery>[0]),
    ),
  deleteSavedQuery: (id: string) => invoke<void>('DBAPI', 'DeleteSavedQuery', () => wailsDB.DeleteSavedQuery(id)),
  getDBTableDDL: (connId: string, table: string) =>
    invoke<TableDDL>('DBAPI', 'GetDBTableDDL', () => wailsDB.GetDBTableDDL(connId, table)),
  previewTableCreateSQL: (engine: string, table: string, cols: ColumnSpecInput[]) =>
    invoke<string>('DBAPI', 'PreviewTableCreateSQL', () =>
      wailsDB.PreviewTableCreateSQL(engine, table, cols as unknown as wdb.ColumnSpec[]),
    ),
  previewTableAlterSQL: (engine: string, table: string, op: TableAlterOpInput) =>
    invoke<string>('DBAPI', 'PreviewTableAlterSQL', () =>
      wailsDB.PreviewTableAlterSQL(engine, table, op as unknown as wdb.TableAlterOp),
    ),
  exportSchemaDiffSQL: (engine: string, diff: SchemaDiff) =>
    invoke<string>('DBAPI', 'ExportSchemaDiffSQL', () =>
      wailsDB.ExportSchemaDiffSQL(engine, diff as unknown as wdb.SchemaDiff),
    ),
  listDBDatabases: (connId: string) =>
    invoke<DatabaseInfo[]>(
      'DBAPI',
      'ListDBDatabases',
      () => wailsDB.ListDBDatabases(connId),
      () => [],
    ),
  createDBDatabase: (connId: string, name: string, charset = '', collation = '') =>
    invoke<void>('DBAPI', 'CreateDBDatabase', () => wailsDB.CreateDBDatabase(connId, name, charset, collation)),
  createDBDatabaseConfirmed: (connId: string, name: string, charset = '', collation = '', confirmProd = false) =>
    invoke<void>('DBAPI', 'CreateDBDatabaseConfirmed', () =>
      wailsDB.CreateDBDatabaseConfirmed(connId, name, charset, collation, confirmProd),
    ),
  dropDBDatabase: (connId: string, name: string, confirmProd = false) =>
    invoke<void>('DBAPI', 'DropDBDatabase', () => wailsDB.DropDBDatabase(connId, name, confirmProd)),
  listDBObjects: (connId: string, database = '', schema = '') =>
    invoke<DBObjectInfo[]>(
      'DBAPI',
      'ListDBObjects',
      () => wailsDB.ListDBObjects(connId, database, schema),
      () => [],
    ),
  getDBObjectDDL: (connId: string, database: string, schema: string, kind: string, name: string) =>
    invoke<string>(
      'DBAPI',
      'GetDBObjectDDL',
      () => wailsDB.GetDBObjectDDL(connId, database, schema, kind, name),
      () => '',
    ),
  getDBTableFullSchema: (connId: string, database: string, table: string) =>
    invoke<TableFullSchema>('DBAPI', 'GetDBTableFullSchema', () =>
      wailsDB.GetDBTableFullSchema(connId, database, table),
    ),
  previewTableAlterBatchSQL: (engine: string, table: string, ops: TableAlterOpInput[]) =>
    invoke<string[]>(
      'DBAPI',
      'PreviewTableAlterBatchSQL',
      () => wailsDB.PreviewTableAlterBatchSQL(engine, table, ops as unknown as wdb.TableAlterOp[]),
      () => [],
    ),
  applyDBTableDDL: (connId: string, database: string, statements: string[], confirmProd = false) =>
    invoke<void>('DBAPI', 'ApplyDBTableDDL', () => wailsDB.ApplyDBTableDDL(connId, database, statements, confirmProd)),
  maintainDBTables: (connId: string, database: string, tables: string[], op: string, confirmProd = false) =>
    invoke<string[]>(
      'DBAPI',
      'MaintainDBTables',
      () => wailsDB.MaintainDBTables(connId, database, tables, op, confirmProd),
      () => [],
    ),
  formatDBRows: (
    engine: string,
    table: string,
    columns: string[],
    rows: unknown[][],
    pkCols: string[],
    format: 'insert' | 'update' | 'tsv' | 'markdown' | 'csv' | 'json' | string,
  ) =>
    invoke<string>(
      'DBAPI',
      'FormatDBRows',
      () => wailsDB.FormatDBRows(engine, table, columns, rows, pkCols, format),
      () => '',
    ),
  runDBQueryInDatabase: (
    queryId: string,
    connId: string,
    database: string,
    sqlText: string,
    limit: number,
    offset: number,
    timeoutSec: number,
  ) =>
    invoke<QueryResult>('DBAPI', 'RunDBQueryInDatabase', () =>
      wailsDB.RunDBQueryInDatabase(queryId, connId, database, sqlText, limit, offset, timeoutSec),
    ),
  describeDBTableInDatabase: (connId: string, database: string, table: string) =>
    invoke<ColumnInfo[]>(
      'DBAPI',
      'DescribeDBTableInDatabase',
      () => wailsDB.DescribeDBTableInDatabase(connId, database, table),
      () => [],
    ),
  getDBERDiagramInDatabase: (connId: string, database: string) =>
    invoke<ERDiagram>('DBAPI', 'GetDBERDiagramInDatabase', () => wailsDB.GetDBERDiagramInDatabase(connId, database)),
  explainDBQueryInDatabase: (connId: string, database: string, sqlText: string) =>
    invoke<AnalyzedQueryPlan>('DBAPI', 'ExplainDBQueryInDatabase', () =>
      wailsDB.ExplainDBQueryInDatabase(connId, database, sqlText),
    ),
  explainDBQueryAnalyzeInDatabase: (connId: string, database: string, sqlText: string, confirmProd = false) =>
    invoke<AnalyzedQueryPlan>('DBAPI', 'ExplainDBQueryAnalyzeInDatabase', () =>
      wailsDB.ExplainDBQueryAnalyzeInDatabase(connId, database, sqlText, confirmProd),
    ),
  applyDBBatchEditsInDatabase: (
    connId: string,
    database: string,
    table: string,
    edits: RowEdit[],
    confirmProd = false,
  ) =>
    invoke<void>('DBAPI', 'ApplyDBBatchEditsInDatabase', () =>
      wailsDB.ApplyDBBatchEditsInDatabase(connId, database, table, edits as unknown as wdb.RowEdit[], confirmProd),
    ),
  insertDBRowInDatabase: (connId: string, database: string, table: string, values: Record<string, unknown>) =>
    invoke<void>('DBAPI', 'InsertDBRowInDatabase', () =>
      wailsDB.InsertDBRowInDatabase(connId, database, table, values),
    ),
  updateDBRowByKeyInDatabase: (
    connId: string,
    database: string,
    table: string,
    pkValues: Record<string, unknown>,
    targetCol: string,
    newVal: unknown,
  ) =>
    invoke<void>('DBAPI', 'UpdateDBRowByKeyInDatabase', () =>
      wailsDB.UpdateDBRowByKeyInDatabase(connId, database, table, pkValues, targetCol, newVal),
    ),
  deleteDBRowByKeyInDatabase: (connId: string, database: string, table: string, pkValues: Record<string, unknown>) =>
    invoke<void>('DBAPI', 'DeleteDBRowByKeyInDatabase', () =>
      wailsDB.DeleteDBRowByKeyInDatabase(connId, database, table, pkValues),
    ),
  getDBServerSummary: (connId: string) =>
    invoke<ServerSummary>('DBAPI', 'GetDBServerSummary', () => wailsDB.GetDBServerSummary(connId)),
  listDBServerProcesses: (connId: string) =>
    invoke<ServerProcess[]>(
      'DBAPI',
      'ListDBServerProcesses',
      () => wailsDB.ListDBServerProcesses(connId),
      () => [],
    ),
  killDBServerProcess: (connId: string, processId: string, confirmProd = false) =>
    invoke<void>('DBAPI', 'KillDBServerProcess', () => wailsDB.KillDBServerProcess(connId, processId, confirmProd)),
  listDBServerVariables: (connId: string, filter = '') =>
    invoke<ServerKV[]>(
      'DBAPI',
      'ListDBServerVariables',
      () => wailsDB.ListDBServerVariables(connId, filter),
      () => [],
    ),
  listDBServerStatus: (connId: string, filter = '') =>
    invoke<ServerKV[]>(
      'DBAPI',
      'ListDBServerStatus',
      () => wailsDB.ListDBServerStatus(connId, filter),
      () => [],
    ),
  listDBServerUsers: (connId: string) =>
    invoke<ServerUser[]>(
      'DBAPI',
      'ListDBServerUsers',
      () => wailsDB.ListDBServerUsers(connId),
      () => [],
    ),
  exportDBSQLAdvanced: (connId: string, opts: SQLExportOptions) =>
    invoke<ExportResult>('DBAPI', 'ExportDBSQLAdvanced', () =>
      wailsDB.ExportDBSQLAdvanced(connId, opts as unknown as wdb.SQLExportOptions),
    ),
  diffDBTableData: (srcConnId: string, tgtConnId: string, opts: DataDiffOptions) =>
    invoke<DataDiffResult>('DBAPI', 'DiffDBTableData', () =>
      wailsDB.DiffDBTableData(srcConnId, tgtConnId, opts as unknown as wdb.DataDiffOptions),
    ),
  diffDBTableDataStream: (srcConnId: string, tgtConnId: string, opts: DataDiffStreamOptions) =>
    invoke<DataDiffStreamResult>('DBAPI', 'DiffDBTableDataStream', () =>
      wailsDB.DiffDBTableDataStream(srcConnId, tgtConnId, opts as unknown as wdb.DataDiffStreamOptions),
    ),
  applyDBDataSync: (tgtConnId: string, database: string, statements: string[], confirmProd = false) =>
    invoke<void>('DBAPI', 'ApplyDBDataSync', () =>
      wailsDB.ApplyDBDataSync(tgtConnId, database, statements, confirmProd),
    ),
  applyDBDataSyncDirection: (
    srcConnId: string,
    tgtConnId: string,
    direction: 'forward' | 'reverse',
    database: string,
    statements: string[],
    confirmProd = false,
  ) =>
    invoke<void>('DBAPI', 'ApplyDBDataSyncDirection', () =>
      wailsDB.ApplyDBDataSyncDirection(srcConnId, tgtConnId, direction, database, statements, confirmProd),
    ),
  exportEncryptedDBBackup: (connId: string, opts: SQLExportOptions, passphrase: string) =>
    invoke<ExportResult>('DBAPI', 'ExportEncryptedDBBackup', () =>
      wailsDB.ExportEncryptedDBBackup(connId, opts as unknown as wdb.SQLExportOptions, passphrase),
    ),
  restoreEncryptedDBBackup: (connId: string, encPath: string, passphrase: string, confirmProd = false) =>
    invoke<ImportResult>('DBAPI', 'RestoreEncryptedDBBackup', () =>
      wailsDB.RestoreEncryptedDBBackup(connId, encPath, passphrase, confirmProd),
    ),
  inspectEncryptedDBBackup: (encPath: string) =>
    invoke<EncryptedBackupHeaderInfo>('DBAPI', 'InspectEncryptedDBBackup', () =>
      wailsDB.InspectEncryptedDBBackup(encPath),
    ),
  exportEncryptedDBBackupV2: (connId: string, opts: SQLExportOptions, passphraseRef: string) =>
    invoke<ExportResult>('DBAPI', 'ExportEncryptedDBBackupV2', () =>
      wailsDB.ExportEncryptedDBBackupV2(connId, opts as unknown as wdb.SQLExportOptions, passphraseRef),
    ),
  restoreEncryptedDBBackupV2: (connId: string, encPath: string, passphraseRef: string, confirmProd = false) =>
    invoke<ImportResult>('DBAPI', 'RestoreEncryptedDBBackupV2', () =>
      wailsDB.RestoreEncryptedDBBackupV2(connId, encPath, passphraseRef, confirmProd),
    ),
  searchDBCatalog: (query: string, limit = 20) =>
    invoke<DBCatalogHit[]>(
      'DBAPI',
      'SearchDBCatalog',
      () => wailsDB.SearchDBCatalog(query, limit),
      () => [],
    ),
  lookupDBFKValues: (connId: string, req: FKLookupRequest) =>
    invoke<FKLookupResult>(
      'DBAPI',
      'LookupDBFKValues',
      () => wailsDB.LookupDBFKValues(connId, req as unknown as wdb.FKLookupRequest),
      () => ({ refTable: req.refTable, refColumn: req.refColumn, options: [], truncated: false }),
    ),
  explainDBQueryPlan: (connId: string, database: string, sqlText: string, analyze: boolean, confirmProd = false) =>
    invoke<ExplainPlanResult>('DBAPI', 'ExplainDBQueryPlan', () =>
      wailsDB.ExplainDBQueryPlan(connId, database, sqlText, analyze, confirmProd),
    ),
  listWorkspaceSQLQueries: (projectDir: string) =>
    invoke<WorkspaceSQLQuery[]>(
      'DBAPI',
      'ListWorkspaceSQLQueries',
      () => wailsDB.ListWorkspaceSQLQueries(projectDir),
      () => [],
    ),
  saveWorkspaceSQLQuery: (projectDir: string, q: WorkspaceSQLQuery) =>
    invoke<WorkspaceSQLQuery>('DBAPI', 'SaveWorkspaceSQLQuery', () =>
      wailsDB.SaveWorkspaceSQLQuery(projectDir, q as unknown as wws.WorkspaceSQLQuery),
    ),
  deleteWorkspaceSQLQuery: (projectDir: string, fileName: string) =>
    invoke<void>('DBAPI', 'DeleteWorkspaceSQLQuery', () => wailsDB.DeleteWorkspaceSQLQuery(projectDir, fileName)),
  listDBBackupKeyringRefs: () =>
    invoke<BackupKeyringRef[]>(
      'DBAPI',
      'ListDBBackupKeyringRefs',
      () => wailsDB.ListDBBackupKeyringRefs(),
      () => [],
    ),
  saveDBBackupKeyringRef: (label: string, passphrase: string) =>
    invoke<BackupKeyringRef>('DBAPI', 'SaveDBBackupKeyringRef', () =>
      wailsDB.SaveDBBackupKeyringRef(label, passphrase),
    ),
  deleteDBBackupKeyringRef: (id: string) =>
    invoke<void>('DBAPI', 'DeleteDBBackupKeyringRef', () => wailsDB.DeleteDBBackupKeyringRef(id)),
  listDBBackupSchedules: (connId: string) =>
    invoke<DBBackupSchedule[]>(
      'DBAPI',
      'ListDBBackupSchedules',
      () => wailsDB.ListDBBackupSchedules(connId),
      () => [],
    ),
  saveDBBackupSchedule: (sched: DBBackupSchedule, passphrase: string) =>
    invoke<DBBackupSchedule>('DBAPI', 'SaveDBBackupSchedule', () =>
      wailsDB.SaveDBBackupSchedule(sched as unknown as wstore.DBBackupSchedule, passphrase),
    ),
  deleteDBBackupSchedule: (id: string) =>
    invoke<void>('DBAPI', 'DeleteDBBackupSchedule', () => wailsDB.DeleteDBBackupSchedule(id)),
  runDBBackupScheduleNow: (id: string) =>
    invoke<ScheduledBackupRunResult>('DBAPI', 'RunDBBackupScheduleNow', () => wailsDB.RunDBBackupScheduleNow(id)),
  diffDBExplainPlans: (baseline: ExplainPlanResult, candidate: ExplainPlanResult) =>
    invoke<wdb.ExplainPlanDiff>('DBAPI', 'DiffDBExplainPlans', () =>
      wailsDB.DiffDBExplainPlans(
        baseline as unknown as wdb.ExplainPlanResult,
        candidate as unknown as wdb.ExplainPlanResult,
      ),
    ),
  inspectAnalyticsFile: (path: string, format = 'auto') =>
    invoke<AnalyticsSourceSummary>('DBAPI', 'InspectAnalyticsFile', () => wailsDB.InspectAnalyticsFile(path, format)),
  runFileAnalyticsQuery: (req: FileAnalyticsRequest) =>
    invoke<FileAnalyticsResult>('DBAPI', 'RunFileAnalyticsQuery', () =>
      wailsDB.RunFileAnalyticsQuery(req as unknown as wdb.FileAnalyticsRequest),
    ),
  cancelFileAnalyticsQuery: (queryId: string) =>
    invoke<boolean>(
      'DBAPI',
      'CancelFileAnalyticsQuery',
      () => wailsDB.CancelFileAnalyticsQuery(queryId),
      () => false,
    ),
  exportFileAnalyticsNDJSON: (req: FileAnalyticsRequest, outPath: string) =>
    invoke<FileAnalyticsExportResult>('DBAPI', 'ExportFileAnalyticsNDJSON', () =>
      wailsDB.ExportFileAnalyticsNDJSON(req as unknown as wdb.FileAnalyticsRequest, outPath),
    ),
  exportFileAnalyticsParquet: (req: FileAnalyticsRequest, outPath: string) =>
    invoke<FileAnalyticsExportResult>('DBAPI', 'ExportFileAnalyticsParquet', () =>
      wailsDB.ExportFileAnalyticsParquet(req as unknown as wdb.FileAnalyticsRequest, outPath),
    ),
  startDBCDCSession: (req: DBCDCStartRequest) =>
    invoke<CDCStatus>('DBAPI', 'StartDBCDCSession', () =>
      wailsDB.StartDBCDCSession(req as unknown as wapp.DBCDCStartRequest),
    ),
  stopDBCDCSession: (sessionId: string) =>
    invoke<void>('DBAPI', 'StopDBCDCSession', () => wailsDB.StopDBCDCSession(sessionId)),
  pollDBCDCSession: (sessionId: string) =>
    invoke<DBCDCPollResult>('DBAPI', 'PollDBCDCSession', () => wailsDB.PollDBCDCSession(sessionId)),
  listDBCDCEvents: (sessionId: string, sinceSeq: number, limit = 200) =>
    invoke<CDCEvent[]>(
      'DBAPI',
      'ListDBCDCEvents',
      () => wailsDB.ListDBCDCEvents(sessionId, sinceSeq, limit),
      () => [],
    ),
  listDBCDCSessions: () =>
    invoke<CDCStatus[]>(
      'DBAPI',
      'ListDBCDCSessions',
      () => wailsDB.ListDBCDCSessions(),
      () => [],
    ),
  captureDBPlanDriftSnapshot: (
    connId: string,
    label: string,
    trackedQueries: wdb.PlanDriftQueryEntry[],
    replaceBaseline: boolean,
  ) =>
    invoke<wdb.PlanDriftSnapshot>('DBAPI', 'CaptureDBPlanDriftSnapshot', () =>
      wailsDB.CaptureDBPlanDriftSnapshot(connId, label, trackedQueries, replaceBaseline),
    ),
  runDBPlanDriftCheck: (connId: string, trackedQueries: wdb.PlanDriftQueryEntry[]) =>
    invoke<wdb.PlanDriftReport>('DBAPI', 'RunDBPlanDriftCheck', () =>
      wailsDB.RunDBPlanDriftCheck(connId, trackedQueries),
    ),
  listDBPlanDriftAlerts: () =>
    invoke<wdb.PlanDriftReport[]>(
      'DBAPI',
      'ListDBPlanDriftAlerts',
      () => wailsDB.ListDBPlanDriftAlerts(),
      () => [],
    ),
  getDBPlanDriftBaseline: (connId: string) =>
    invoke<wdb.PlanDriftSnapshot | null>(
      'DBAPI',
      'GetDBPlanDriftBaseline',
      () => wailsDB.GetDBPlanDriftBaseline(connId),
      () => null,
    ),
  saveDBPlanDriftSnapshotFile: (connId: string, filePath: string) =>
    invoke<string>('DBAPI', 'SaveDBPlanDriftSnapshotFile', () => wailsDB.SaveDBPlanDriftSnapshotFile(connId, filePath)),
  loadDBPlanDriftSnapshotFile: (connId: string, filePath: string) =>
    invoke<wdb.PlanDriftSnapshot>('DBAPI', 'LoadDBPlanDriftSnapshotFile', () =>
      wailsDB.LoadDBPlanDriftSnapshotFile(connId, filePath),
    ),
};

export interface AnalyticsSourceSpec {
  table: string;
  path: string;
  format?: 'auto' | 'csv' | 'jsonl' | 'redis_jsonl' | 'parquet';
}

export interface AnalyticsSourceSummary {
  table: string;
  path: string;
  format: string;
  sizeBytes: number;
  rowCount: number;
  columns: string[];
  truncated?: boolean;
}

export interface FileAnalyticsRequest {
  queryId?: string;
  sources: AnalyticsSourceSpec[];
  sql: string;
  maxRows?: number;
  timeoutSec?: number;
  mode?: 'auto' | 'vtab' | 'ingest';
}

export interface FileAnalyticsResult {
  columns: string[];
  rows: unknown[][];
  rowCount: number;
  truncated?: boolean;
  durationMs: number;
  engineMode?: string;
  zeroCopy?: boolean;
  spilled?: boolean;
  rowsScanned?: number;
  bytesRead?: number;
  sources: AnalyticsSourceSummary[];
}

export interface FileAnalyticsExportResult {
  path: string;
  format: string;
  rowCount: number;
}

export type CDCEvent = wdb.CDCEvent;
export type CDCStatus = wdb.CDCStatus;
export type DBCDCPollResult = wapp.DBCDCPollResult;

export interface DBCDCStartRequest {
  sessionId?: string;
  connId: string;
  table: string;
  streamKey?: string;
  pkColumn?: string;
  cursorColumn?: string;
  pollIntervalMs?: number;
  maxBatch?: number;
  redactSecrets?: boolean | null;
  slotName?: string;
  publicationName?: string;
  allowPollFallback?: boolean | null;
}
