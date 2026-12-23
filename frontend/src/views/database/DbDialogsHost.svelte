<script lang="ts">
  import DbConfirmModals from './DbConfirmModals.svelte';
  import DbCreateDatabaseDialog from './DbCreateDatabaseDialog.svelte';
  import DbImportDialog from './DbImportDialog.svelte';
  import DbInsertRowDialog from './DbInsertRowDialog.svelte';
  import DbQueryHistoryDialog from './DbQueryHistoryDialog.svelte';
  import DbStreamExportDialog from './DbStreamExportDialog.svelte';
  import DbTransferDialog from './DbTransferDialog.svelte';
  import TableDdlDesignerModal from './TableDdlDesignerModal.svelte';
  import TableDdlModal from './TableDdlModal.svelte';
  import type { DbController } from './dbController.svelte';

  interface Props {
    ctrl: DbController;
    ddlModalOpen: boolean;
    ddlDesignerOpen: boolean;
    onCloseDdlModal: () => void;
    onCloseDdlDesigner: () => void;
    onLoadSql: (sql: string, closeDesigner?: boolean) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { ctrl, ddlModalOpen, ddlDesignerOpen, onCloseDdlModal, onCloseDdlDesigner, onLoadSql, onLog }: Props = $props();
</script>

<DbCreateDatabaseDialog
  open={ctrl.createDbOpen}
  conn={ctrl.createDbTargetConn ?? ctrl.conn.active}
  onClose={() => (ctrl.createDbOpen = false)}
  onCreate={(connId, name, charset, collation, confirmProd) =>
    ctrl.conn.createDatabase(connId, name, charset, collation, confirmProd)}
/>

<DbTransferDialog
  open={ctrl.transferOpen}
  active={ctrl.conn.active}
  database={ctrl.conn.activeDatabase}
  tables={ctrl.conn.tables}
  onClose={() => (ctrl.transferOpen = false)}
  {onLog}
/>

<TableDdlModal
  open={ddlModalOpen}
  connId={ctrl.conn.active?.id ?? ''}
  table={ctrl.conn.activeTable}
  onClose={onCloseDdlModal}
  onLoadSql={(sql) => onLoadSql(sql, false)}
  {onLog}
/>

<TableDdlDesignerModal
  open={ddlDesignerOpen}
  engine={ctrl.conn.active?.engine ?? 'sqlite'}
  table={ctrl.conn.activeTable}
  onClose={onCloseDdlDesigner}
  onLoadSql={(sql) => onLoadSql(sql, true)}
  {onLog}
/>

<DbImportDialog
  open={ctrl.ops.importOpen}
  active={ctrl.conn.active}
  tables={ctrl.conn.tables}
  activeTable={ctrl.conn.activeTable}
  onClose={() => (ctrl.ops.importOpen = false)}
  onImported={(connId, table) =>
    ctrl.conn.activeTable === table ? ctrl.query.loadTablePreview(connId, table, 0) : ctrl.conn.selectTable(table)}
  {onLog}
/>

<DbQueryHistoryDialog
  open={ctrl.query.historyOpen}
  loading={ctrl.query.historyLoading}
  error={ctrl.query.historyErr}
  items={ctrl.query.historyItems}
  onClose={() => (ctrl.query.historyOpen = false)}
  onRestore={ctrl.query.restoreHistoryItem}
/>

<DbInsertRowDialog
  open={ctrl.edit.insertOpen}
  active={ctrl.conn.active}
  activeTable={ctrl.conn.activeTable}
  tableCols={ctrl.conn.tableCols}
  onClose={() => (ctrl.edit.insertOpen = false)}
  onInserted={(connId, table) => ctrl.query.refreshGridAfterWrite(connId, table)}
  {onLog}
/>

<DbStreamExportDialog
  open={ctrl.ops.streamExportOpen}
  active={ctrl.conn.active}
  activeTable={ctrl.conn.activeTable}
  resolveQuery={ctrl.query.resolveExportQuery}
  onClose={() => (ctrl.ops.streamExportOpen = false)}
  {onLog}
/>

<DbConfirmModals {ctrl} />
