import { coreApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { copyText } from '../../lib/ui';
import { databaseApi } from '../../modules/database/api';
import type { BackupInfo, DBConnection, ERDiagram, QueryResult, SchemaDiff } from '../../lib/types';
import { formatBytes, MAX_SQL_DROP_BYTES, type PendingSQLImport } from './dbHelpers';

export interface DbBackupDiffCallbacks {
  getActive: () => DBConnection | null;
  getActiveDatabase?: () => string;
  getActiveTable: () => string;
  getResult: () => QueryResult | null;
  onLog: (source: string, level: string, message: string) => void;
  onError: (msg: string) => void;
  onReloadConn: (connId: string) => Promise<void>;
}

export class DbBackupDiffStore {
  private readonly cb: DbBackupDiffCallbacks;
  private dragDepth = 0;
  private erSeq = 0;
  private diffSeq = 0;

  backups = $state.raw<BackupInfo[]>([]);
  dumping = $state(false);
  diffing = $state(false);
  loadingER = $state(false);
  pruning = $state(false);
  exported = $state('');
  exportedFormat = $state<'csv' | 'json'>('csv');
  diffTargetId = $state('');
  diffResult = $state.raw<SchemaDiff | null>(null);
  erDiagram = $state.raw<ERDiagram | null>(null);
  restoreTarget = $state<BackupInfo | null>(null);
  deleteBackupTarget = $state<BackupInfo | null>(null);
  restoreSQLTarget = $state<BackupInfo | null>(null);
  pruneConfirmOpen = $state(false);
  pendingSQLImport = $state<PendingSQLImport | null>(null);
  draggingSQL = $state(false);
  importingSQL = $state(false);
  dropNotice = $state('');
  importOpen = $state(false);
  streamExportOpen = $state(false);

  importConfirmMessage = $derived.by(() => {
    const active = this.cb.getActive();
    if (!this.pendingSQLImport || !active) return '';
    const sizeText =
      this.pendingSQLImport.sizeBytes !== undefined
        ? ` (${formatBytes(this.pendingSQLImport.sizeBytes)})`
        : ' (from disk)';
    return `Import "${this.pendingSQLImport.fileName}"${sizeText} into "${active.label}" [${active.env}]? This may modify or overwrite data.`;
  });

  constructor(cb: DbBackupDiffCallbacks) {
    this.cb = cb;
  }

  resetForConn = (id: string) => {
    this.dropNotice = '';
    this.exported = '';
    this.erDiagram = null;
    this.diffResult = null;
    if (this.diffTargetId === id) this.diffTargetId = '';
    this.erSeq++;
    this.diffSeq++;
  };

  safeCopy = async (text: string, okMsg: string) => {
    const ok = await copyText(text);
    if (ok) this.cb.onLog('db', 'ok', okMsg);
    else this.cb.onLog('db', 'warn', 'Clipboard write failed — copy manually.');
  };

  loadER = async () => {
    const active = this.cb.getActive();
    if (!active) return;
    const connId = active.id;
    const seq = ++this.erSeq;
    this.loadingER = true;
    this.cb.onError('');
    try {
      const dbName = this.cb.getActiveDatabase?.()?.trim() ?? '';
      const next = dbName
        ? await databaseApi.getDBERDiagramInDatabase(connId, dbName)
        : await databaseApi.getDBERDiagram(connId);
      if (seq === this.erSeq) this.erDiagram = next;
    } catch (err) {
      if (seq === this.erSeq) this.cb.onError(String(err));
    } finally {
      if (seq === this.erSeq) this.loadingER = false;
    }
  };

  exportAs = async (fmt: 'csv' | 'json') => {
    const result = this.cb.getResult();
    if (!result) return;
    try {
      this.exportedFormat = fmt;
      this.exported = await databaseApi.exportQuery(result, fmt);
    } catch (err) {
      this.cb.onError(String(err));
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
        `${this.cb.getActiveTable() || 'query'}.${this.exportedFormat}`,
        this.exportedFormat.toUpperCase(),
        `*.${this.exportedFormat}`,
        this.exported,
      );
      if (saved) this.cb.onLog('db', 'ok', `Saved export to ${saved}`);
    } catch (err) {
      this.cb.onError(String(err));
    }
  };

  runDiff = async () => {
    const active = this.cb.getActive();
    if (!active || !this.diffTargetId) return;
    const seq = ++this.diffSeq;
    this.diffing = true;
    this.cb.onError('');
    try {
      const next = await databaseApi.diffDBSchemas(active.id, this.diffTargetId);
      if (seq === this.diffSeq) this.diffResult = next;
    } catch (err) {
      if (seq === this.diffSeq) this.cb.onError(String(err));
    } finally {
      if (seq === this.diffSeq) this.diffing = false;
    }
  };

  refreshBackups = async () => {
    invalidateCache('db:backups');
    try {
      this.backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
    } catch (err) {
      this.cb.onError(String(err));
    }
  };

  snapshot = async () => {
    const active = this.cb.getActive();
    if (!active || this.dumping) return;
    this.dumping = true;
    this.cb.onError('');
    try {
      const b = await databaseApi.dumpDatabaseNow(active.id);
      invalidateCache('db:backups');
      this.cb.onLog('backup', 'ok', `backup created: ${b.name}`);
      this.backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
    } catch (err) {
      this.cb.onError(String(err));
      this.cb.onLog('backup', 'err', String(err));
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
      this.cb.onLog('backup', 'ok', `Pruned ${count} old backup${count === 1 ? '' : 's'}`);
    } catch (err) {
      this.cb.onError(String(err));
      this.cb.onLog('backup', 'err', String(err));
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
      this.cb.onLog('backup', 'ok', `Deleted backup ${tgt.name}`);
    } catch (err) {
      this.cb.onError(String(err));
      this.cb.onLog('backup', 'err', String(err));
    }
  };

  confirmRestoreSQL = async () => {
    const tgt = this.restoreSQLTarget;
    const active = this.cb.getActive();
    this.restoreSQLTarget = null;
    if (!tgt || !active) return;
    const connId = active.id;
    try {
      const res = await databaseApi.restoreSQLDump(connId, tgt.path);
      this.cb.onLog(
        'backup',
        'ok',
        `Restored ${res.statements} SQL statements from ${tgt.name} (${res.durationMs} ms)`,
      );
      if (this.cb.getActive()?.id === connId) await this.cb.onReloadConn(connId);
    } catch (err) {
      this.cb.onError(String(err));
      this.cb.onLog('backup', 'err', String(err));
    }
  };

  confirmRestoreBackup = async () => {
    const tgt = this.restoreTarget;
    const active = this.cb.getActive();
    this.restoreTarget = null;
    if (!tgt || !active) return;
    const connId = active.id;
    try {
      await databaseApi.restoreDB(connId, tgt.path);
      invalidateCache('db:backups');
      this.cb.onLog('backup', 'ok', `restored ${tgt.name}`);
      this.backups = await cachedFetch('db:backups', 30_000, () => databaseApi.listDBBackups(), true);
      await this.cb.onReloadConn(connId);
    } catch (err) {
      this.cb.onError(String(err));
      this.cb.onLog('backup', 'err', String(err));
    }
  };

  importSQLPicker = async () => {
    const active = this.cb.getActive();
    if (!active || active.readOnly) return;
    try {
      const picked = await coreApi.pickFile('Import .sql dump', 'SQL Dump', '*.sql;*.txt');
      if (!picked) return;
      const fileName = picked.split(/[/\\]/).pop() ?? picked;
      this.pendingSQLImport = { kind: 'path', filePath: picked, fileName };
    } catch (err) {
      this.cb.onLog('db', 'err', String(err));
    }
  };

  confirmSQLImport = async () => {
    const tgt = this.pendingSQLImport;
    const active = this.cb.getActive();
    this.pendingSQLImport = null;
    if (!tgt || !active) return;
    if (active.readOnly) return void (this.dropNotice = 'Import blocked: this connection is read-only.');
    this.importingSQL = true;
    this.cb.onError('');
    this.dropNotice = '';
    try {
      const res =
        tgt.kind === 'path'
          ? await databaseApi.importSQLDump(active.id, tgt.filePath)
          : await databaseApi.importSQLText(active.id, tgt.fileName, tgt.sqlText);
      this.cb.onLog('db', 'ok', `Imported ${res.statements} statements from ${tgt.fileName} (${res.durationMs} ms)`);
      await this.cb.onReloadConn(active.id);
    } catch (err) {
      this.cb.onError(String(err));
      this.cb.onLog('db', 'err', String(err));
    } finally {
      this.importingSQL = false;
    }
  };

  handleSQLDragEnter = (e: DragEvent) => {
    if (!e.dataTransfer?.types.includes('Files')) return;
    e.preventDefault();
    this.dragDepth += 1;
    this.draggingSQL = true;
  };

  handleSQLDragOver = (e: DragEvent) => {
    if (!e.dataTransfer?.types.includes('Files')) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
  };

  handleSQLDragLeave = (e: DragEvent) => {
    if (!e.dataTransfer?.types.includes('Files')) return;
    e.preventDefault();
    this.dragDepth = Math.max(0, this.dragDepth - 1);
    if (this.dragDepth === 0) this.draggingSQL = false;
  };

  handleSQLDrop = async (e: DragEvent) => {
    e.preventDefault();
    this.dragDepth = 0;
    this.draggingSQL = false;
    const active = this.cb.getActive();
    if (!active) return;
    const files = Array.from(e.dataTransfer?.files ?? []);
    const sqlFile = files.find((f) => f.name.toLowerCase().endsWith('.sql'));
    if (!sqlFile) return;
    if (active.readOnly) {
      this.dropNotice = `Drop blocked: "${active.label}" is read-only.`;
      this.cb.onLog('db', 'warn', this.dropNotice);
      return;
    }
    if (sqlFile.size > MAX_SQL_DROP_BYTES) {
      this.dropNotice = `"${sqlFile.name}" (${formatBytes(sqlFile.size)}) exceeds inline drop limit (16 MiB). Use "Import .sql" instead.`;
      this.cb.onLog('db', 'warn', this.dropNotice);
      return;
    }
    try {
      const sqlText = await sqlFile.text();
      this.pendingSQLImport = { kind: 'text', fileName: sqlFile.name, sizeBytes: sqlFile.size, sqlText };
    } catch (err) {
      this.cb.onError(`Failed to read dropped SQL file: ${String(err)}`);
    }
  };
}
