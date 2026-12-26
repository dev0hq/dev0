<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { DbController } from './dbController.svelte';

  interface Props {
    ctrl: DbController;
  }

  let { ctrl }: Props = $props();

  const dropDbIsProd = $derived(isProdEnv(ctrl.dropDbTarget?.conn.env));
  const maintIsProd = $derived(isProdEnv(ctrl.conn.active?.env));
  const maintVerb = $derived(
    ctrl.maintTarget?.op === 'drop' ? 'Drop' : ctrl.maintTarget?.op === 'optimize' ? 'Optimize' : 'Truncate',
  );
  const maintIsOptimize = $derived(ctrl.maintTarget?.op === 'optimize');
  const maintCount = $derived(ctrl.maintTarget?.tables.length ?? 0);
</script>

<ConfirmModal
  open={ctrl.conn.deleteConnTarget !== null}
  title={`Delete "${ctrl.conn.deleteConnTarget?.label ?? ''}"?`}
  message="This removes the saved connection profile and deletes its stored password from Keyring."
  confirmLabel="Delete connection"
  danger={true}
  onCancel={() => (ctrl.conn.deleteConnTarget = null)}
  onConfirm={ctrl.conn.confirmDeleteConn}
/>

<ConfirmModal
  open={ctrl.dropDbTarget !== null}
  title={`Drop database "${ctrl.dropDbTarget?.dbName ?? ''}"?`}
  message={dropDbIsProd
    ? `PRODUCTION WARNING: Permanently drop database "${ctrl.dropDbTarget?.dbName ?? ''}" on "${ctrl.dropDbTarget?.conn.label ?? ''}"? All tables and data will be destroyed.`
    : `Permanently drop database "${ctrl.dropDbTarget?.dbName ?? ''}" on "${ctrl.dropDbTarget?.conn.label ?? ''}"? All tables and data will be lost.`}
  confirmLabel={dropDbIsProd ? 'Drop production database' : 'Drop database'}
  danger={true}
  onCancel={() => (ctrl.dropDbTarget = null)}
  onConfirm={ctrl.confirmDropDatabase}
/>

<ConfirmModal
  open={ctrl.maintTarget !== null}
  title={`${maintVerb} ${maintCount} table${maintCount === 1 ? '' : 's'}?`}
  message={maintIsOptimize
    ? `PRODUCTION WARNING: Optimize ${maintCount} table${maintCount === 1 ? '' : 's'} on production connection "${ctrl.conn.active?.label ?? ''}"? This may lock or rewrite table storage.`
    : maintIsProd
      ? `PRODUCTION WARNING: ${maintVerb} ${maintCount} table${maintCount === 1 ? '' : 's'} on production connection "${ctrl.conn.active?.label ?? ''}"? This cannot be undone.`
      : `${maintVerb} ${maintCount} selected table${maintCount === 1 ? '' : 's'} in "${ctrl.conn.activeDatabase || ctrl.conn.active?.label || ''}"? This cannot be undone.`}
  detail={ctrl.maintTarget?.tables.join('\n') ?? ''}
  confirmLabel={maintIsProd ? `${maintVerb} on production` : `${maintVerb} table${maintCount === 1 ? '' : 's'}`}
  danger={true}
  onCancel={() => (ctrl.maintTarget = null)}
  onConfirm={ctrl.confirmMaintainTables}
/>

<ConfirmModal
  open={ctrl.edit.deleteRowTarget !== null}
  title="Delete database row?"
  message={`Permanently delete row (${ctrl.edit.deleteRowTarget?.pkSummary ?? ''}) from ${ctrl.edit.deleteRowTarget?.table ?? ''} on "${ctrl.edit.deleteRowTarget?.connLabel ?? ''}"?`}
  confirmLabel="Delete row"
  danger={true}
  onCancel={() => (ctrl.edit.deleteRowTarget = null)}
  onConfirm={ctrl.edit.confirmDeleteRow}
/>

<ConfirmModal
  open={ctrl.edit.pendingProdBatchConfirm}
  title={`Apply ${ctrl.edit.stagedEdits.length} staged change${ctrl.edit.stagedEdits.length === 1 ? '' : 's'} to production?`}
  message={`Commit ${ctrl.edit.stagedEdits.length} staged edit${ctrl.edit.stagedEdits.length === 1 ? '' : 's'} to "${ctrl.conn.activeTable}" on production connection "${ctrl.conn.active?.label ?? ''}"? All changes execute inside a single transaction.`}
  confirmLabel="Apply to production"
  danger={true}
  onCancel={() => (ctrl.edit.pendingProdBatchConfirm = false)}
  onConfirm={() => void ctrl.edit.applyBatchEdits(true)}
/>

<ConfirmModal
  open={ctrl.query.pendingProdAnalyzeConfirm}
  title="Run EXPLAIN ANALYZE on production?"
  message={`Execute rollback-wrapped EXPLAIN ANALYZE against production connection "${ctrl.conn.active?.label ?? ''}"? The statement runs inside a read-only transaction and rolls back, but it executes the query plan and consumes server CPU/IO.`}
  confirmLabel="Run EXPLAIN ANALYZE"
  danger={true}
  onCancel={() => (ctrl.query.pendingProdAnalyzeConfirm = false)}
  onConfirm={() => void ctrl.query.explainQueryAnalyze(true)}
/>

<ConfirmModal
  open={ctrl.ops.restoreTarget !== null}
  title="Restore SQLite snapshot?"
  message={`Overwrite "${ctrl.conn.active?.label ?? ''}" with ${ctrl.ops.restoreTarget?.name ?? ''}? A .pre-restore.bak copy will be saved first.`}
  confirmLabel="Restore snapshot"
  danger={true}
  onCancel={() => (ctrl.ops.restoreTarget = null)}
  onConfirm={ctrl.ops.confirmRestoreBackup}
/>

<ConfirmModal
  open={ctrl.ops.restoreSQLTarget !== null}
  title="Restore SQL dump?"
  message={`Execute SQL dump "${ctrl.ops.restoreSQLTarget?.name ?? ''}" against "${ctrl.conn.active?.label ?? ''}" [${ctrl.conn.active?.env ?? ''}]? This may modify or overwrite data.`}
  confirmLabel="Restore SQL"
  danger={true}
  onCancel={() => (ctrl.ops.restoreSQLTarget = null)}
  onConfirm={ctrl.ops.confirmRestoreSQL}
/>

<ConfirmModal
  open={ctrl.ops.deleteBackupTarget !== null}
  title="Delete backup file?"
  message={`Permanently delete "${ctrl.ops.deleteBackupTarget?.name ?? ''}" from disk?`}
  confirmLabel="Delete backup"
  danger={true}
  onCancel={() => (ctrl.ops.deleteBackupTarget = null)}
  onConfirm={ctrl.ops.confirmDeleteBackup}
/>

<ConfirmModal
  open={ctrl.ops.pruneConfirmOpen}
  title="Prune old backups?"
  message="Delete local backup snapshots older than your configured backup retention count?"
  confirmLabel="Prune old"
  danger={true}
  onCancel={() => (ctrl.ops.pruneConfirmOpen = false)}
  onConfirm={ctrl.ops.confirmPruneBackups}
/>

<ConfirmModal
  open={ctrl.ops.pendingSQLImport !== null}
  title="Import SQL file?"
  message={ctrl.ops.importConfirmMessage}
  confirmLabel="Import SQL"
  danger={isProdEnv(ctrl.conn.active?.env) || ctrl.conn.active?.env === 'staging'}
  onCancel={() => (ctrl.ops.pendingSQLImport = null)}
  onConfirm={ctrl.ops.confirmSQLImport}
/>
