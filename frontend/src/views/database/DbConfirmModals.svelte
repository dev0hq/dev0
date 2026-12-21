<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import type { DbController } from './dbController.svelte';

  interface Props {
    ctrl: DbController;
  }

  let { ctrl }: Props = $props();
</script>

<ConfirmModal
  open={ctrl.deleteConnTarget !== null}
  title={`Delete "${ctrl.deleteConnTarget?.label ?? ''}"?`}
  message="This removes the saved connection profile and deletes its stored password from Keyring."
  confirmLabel="Delete connection"
  danger={true}
  onCancel={() => (ctrl.deleteConnTarget = null)}
  onConfirm={ctrl.confirmDeleteConn}
/>

<ConfirmModal
  open={ctrl.deleteRowTarget !== null}
  title="Delete database row?"
  message={`Permanently delete row (${ctrl.deleteRowTarget?.pkSummary ?? ''}) from ${ctrl.deleteRowTarget?.table ?? ''} on "${ctrl.deleteRowTarget?.connLabel ?? ''}"?`}
  confirmLabel="Delete row"
  danger={true}
  onCancel={() => (ctrl.deleteRowTarget = null)}
  onConfirm={ctrl.confirmDeleteRow}
/>

<ConfirmModal
  open={ctrl.pendingProdBatchConfirm}
  title={`Apply ${ctrl.stagedEdits.length} staged change${ctrl.stagedEdits.length === 1 ? '' : 's'} to production?`}
  message={`Commit ${ctrl.stagedEdits.length} staged edit${ctrl.stagedEdits.length === 1 ? '' : 's'} to "${ctrl.activeTable}" on production connection "${ctrl.active?.label ?? ''}"? All changes execute inside a single transaction.`}
  confirmLabel="Apply to production"
  danger={true}
  onCancel={() => (ctrl.pendingProdBatchConfirm = false)}
  onConfirm={() => void ctrl.applyBatchEdits(true)}
/>

<ConfirmModal
  open={ctrl.restoreTarget !== null}
  title="Restore SQLite snapshot?"
  message={`Overwrite "${ctrl.active?.label ?? ''}" with ${ctrl.restoreTarget?.name ?? ''}? A .pre-restore.bak copy will be saved first.`}
  confirmLabel="Restore snapshot"
  danger={true}
  onCancel={() => (ctrl.restoreTarget = null)}
  onConfirm={ctrl.confirmRestoreBackup}
/>

<ConfirmModal
  open={ctrl.restoreSQLTarget !== null}
  title="Restore SQL dump?"
  message={`Execute SQL dump "${ctrl.restoreSQLTarget?.name ?? ''}" against "${ctrl.active?.label ?? ''}" [${ctrl.active?.env ?? ''}]? This may modify or overwrite data.`}
  confirmLabel="Restore SQL"
  danger={true}
  onCancel={() => (ctrl.restoreSQLTarget = null)}
  onConfirm={ctrl.confirmRestoreSQL}
/>

<ConfirmModal
  open={ctrl.deleteBackupTarget !== null}
  title="Delete backup file?"
  message={`Permanently delete "${ctrl.deleteBackupTarget?.name ?? ''}" from disk?`}
  confirmLabel="Delete backup"
  danger={true}
  onCancel={() => (ctrl.deleteBackupTarget = null)}
  onConfirm={ctrl.confirmDeleteBackup}
/>

<ConfirmModal
  open={ctrl.pruneConfirmOpen}
  title="Prune old backups?"
  message="Delete local backup snapshots older than your configured backup retention count?"
  confirmLabel="Prune old"
  danger={true}
  onCancel={() => (ctrl.pruneConfirmOpen = false)}
  onConfirm={ctrl.confirmPruneBackups}
/>

<ConfirmModal
  open={ctrl.pendingSQLImport !== null}
  title="Import SQL file?"
  message={ctrl.importConfirmMessage}
  confirmLabel="Import SQL"
  danger={ctrl.active?.env === 'production' || ctrl.active?.env === 'staging'}
  onCancel={() => (ctrl.pendingSQLImport = null)}
  onConfirm={ctrl.confirmSQLImport}
/>
