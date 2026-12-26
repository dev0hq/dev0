<script lang="ts">
  import { isProdEnv } from '../../lib/prodEnv';
  import DbBackupsPane from './DbBackupsPane.svelte';
  import type { DbController } from './dbController.svelte';
  import DbDataPane from './DbDataPane.svelte';
  import DbObjectsPane from './DbObjectsPane.svelte';
  import DbQueryWorkspace, { type QueryResultTabId } from './DbQueryWorkspace.svelte';
  import DbSchemaDiffPane from './DbSchemaDiffPane.svelte';
  import DbServerPane from './DbServerPane.svelte';
  import DbTableDesignerPane from './DbTableDesignerPane.svelte';
  import ERDiagramView from './ERDiagram.svelte';

  interface Props {
    ctrl: DbController;
    queryResultTab: QueryResultTabId;
    onOpenDdl: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { ctrl, queryResultTab = $bindable<QueryResultTabId>('results'), onOpenDdl, onLog }: Props = $props();

  let queryWorkspaceRef: DbQueryWorkspace | undefined = $state();

  export function focusQueryEditor() {
    queryWorkspaceRef?.focus();
  }
</script>

<div class="db-ws-body">
  {#if ctrl.workspaceTab === 'database'}
    <DbObjectsPane
      objects={ctrl.conn.objects}
      kindFilter={ctrl.conn.objectKindFilter}
      filterText={ctrl.conn.objectFilter}
      selectedNames={ctrl.conn.selectedObjectNames}
      schemas={ctrl.conn.pgSchemas}
      selectedSchema={ctrl.conn.selectedSchema}
      loading={ctrl.conn.loadingObjects}
      hasActive={Boolean(ctrl.conn.active)}
      activeDatabase={ctrl.conn.activeDatabase}
      isReadOnly={Boolean(ctrl.conn.active?.readOnly)}
      onKindChange={(k) => (ctrl.conn.objectKindFilter = k)}
      onFilterChange={(v) => (ctrl.conn.objectFilter = v)}
      onSelectedNamesChange={(names) => (ctrl.conn.selectedObjectNames = names)}
      onSelectSchema={(s) => void ctrl.conn.selectSchema(s)}
      onRefresh={() => void ctrl.conn.refreshObjects()}
      onNewTable={() => ctrl.openTableDesigner('', 'create')}
      onExportSql={ctrl.openTransferDialog}
      onOpenTableData={(tbl) => void ctrl.openTableData(tbl)}
      onDesignTable={(tbl) => ctrl.openTableDesigner(tbl, 'alter')}
      onInspectObjectDDL={(obj) => void ctrl.openObjectDDL(obj)}
      onMaintainTables={ctrl.requestMaintainTables}
    />
  {:else if ctrl.workspaceTab === 'table'}
    <DbTableDesignerPane
      mode={ctrl.designerMode}
      connId={ctrl.conn.active?.id ?? ''}
      database={ctrl.conn.activeDatabase}
      engine={ctrl.conn.active?.engine ?? 'sqlite'}
      table={ctrl.designerTable}
      availableTables={ctrl.conn.tables}
      isProd={isProdEnv(ctrl.conn.active?.env)}
      isReadOnly={Boolean(ctrl.conn.active?.readOnly)}
      onApplied={ctrl.handleDesignerApplied}
      onOpenInQuery={(sql) => ctrl.openSqlInQueryTab(sql, 'alter.sql')}
      {onLog}
    />
  {:else if ctrl.workspaceTab === 'data'}
    <DbDataPane
      grid={{
        hasActive: Boolean(ctrl.conn.active),
        running: Boolean(ctrl.query.runningId),
        result: ctrl.query.result,
        resultSets: ctrl.query.resultSets,
        activeResultSet: ctrl.query.activeResultSet,
        activeResultSetIdx: ctrl.query.activeResultSetIdx,
        previewRows: ctrl.query.previewRows,
        activeTable: ctrl.conn.activeTable,
        isTableMode: ctrl.query.lastGridMode === 'table',
        sortCol: ctrl.query.sortCol,
        sortDir: ctrl.query.sortDir,
        sorts: ctrl.query.sorts,
        filters: ctrl.query.filters,
        rawWhere: ctrl.query.rawWhere,
        pkCols: ctrl.conn.pkCols,
        canEditRows: ctrl.canEditRows,
        selectedRowIndices: ctrl.edit.selectedRowIndices,
        stagedEdits: ctrl.edit.stagedEdits,
        fkByColumn: ctrl.query.fkByColumn,
        onResultSetChange: (idx) => {
          ctrl.query.activeResultSetIdx = idx;
          ctrl.edit.clearTransient();
        },
        onToggleSort: ctrl.query.toggleColumnSort,
        onApplyFilters: ctrl.query.applyTableFilters,
        onApplyRawWhere: ctrl.query.setRawWhere,
        onToggleRowSelect: ctrl.edit.toggleRowSelect,
        onSelectAllVisible: ctrl.edit.selectAllVisible,
        onNewConnection: () => (ctrl.conn.formOpen = true),
        onInspectCell: ctrl.edit.openCellInspector,
        onEditCell: ctrl.edit.openCellEditor,
        onJumpFK: ctrl.query.jumpForeignKey,
        onCopyCell: (c) => void ctrl.ops.safeCopy(c == null ? 'NULL' : String(c), 'Copied cell value'),
        onCopyRowJSON: ctrl.query.copyRowJSON,
        onDeleteRow: ctrl.edit.requestDeleteRow,
      }}
      overlay={{
        inspectCell: ctrl.edit.inspectCell,
        batchPreviewSql: ctrl.edit.batchPreviewSql,
        batchApplying: ctrl.edit.batchApplying,
        exported: ctrl.ops.exported,
        exportedFormat: ctrl.ops.exportedFormat,
        onCopyText: (t, m) => void ctrl.ops.safeCopy(t, m),
        onCloseInspector: () => (ctrl.edit.inspectCell = null),
        onStageEdit: ctrl.edit.stageCellEdit,
        onSaveEditNow: () => void ctrl.edit.saveCellEditNow(),
        onCancelEdit: () => (ctrl.edit.editCell = null),
        onPreviewBatchSql: () => void ctrl.edit.previewBatchEdits(),
        onCloseBatchPreview: () => (ctrl.edit.batchPreviewSql = ''),
        onDiscardBatch: ctrl.edit.discardBatchEdits,
        onApplyBatch: ctrl.edit.requestApplyBatchEdits,
        onSaveExportFile: () => void ctrl.ops.saveExportToFile(),
        onCopyExport: () => void ctrl.ops.copyExport(),
        onCloseExport: () => (ctrl.ops.exported = ''),
      }}
      bind:editCell={ctrl.edit.editCell}
      connId={ctrl.conn.active?.id}
      database={ctrl.conn.activeDatabase}
      engine={ctrl.conn.active?.engine}
      tables={ctrl.conn.tables}
      readOnly={Boolean(ctrl.conn.active?.readOnly)}
      showingRange={ctrl.query.showingRange}
      gridOffset={ctrl.query.gridOffset}
      hasMoreRows={ctrl.query.hasMoreRows}
      pageSize={ctrl.query.pageSize}
      includeTotalCount={ctrl.query.includeTotalCount}
      canBackFK={ctrl.query.canJumpBackFK}
      canForwardFK={ctrl.query.canJumpForwardFK}
      onSelectTable={(tbl) => void ctrl.openTableData(tbl)}
      onBackFK={ctrl.query.jumpBackFK}
      onForwardFK={ctrl.query.jumpForwardFK}
      onPageSizeChange={ctrl.query.setPageSize}
      onToggleTotalCount={() => ctrl.query.setIncludeTotalCount(!ctrl.query.includeTotalCount)}
      onPageGrid={ctrl.query.pageGrid}
      onInsertRow={() => (ctrl.edit.insertOpen = true)}
      onDuplicateRow={() =>
        void ctrl.edit.duplicateSelectedRow(
          ctrl.query.activeResultSet?.columns ?? [],
          ctrl.query.activeResultSet?.rows ?? [],
          ctrl.conn.pkCols,
        )}
      onStageBulkDelete={() =>
        ctrl.edit.stageBulkDelete(
          ctrl.query.activeResultSet?.columns ?? [],
          ctrl.query.activeResultSet?.rows ?? [],
          ctrl.conn.pkCols,
        )}
      onExportAs={(fmt) => void ctrl.ops.exportAs(fmt)}
      onStreamExport={() => (ctrl.ops.streamExportOpen = true)}
    />
  {:else if ctrl.workspaceTab === 'query'}
    <DbQueryWorkspace
      bind:this={queryWorkspaceRef}
      bind:sql={ctrl.query.sql}
      bind:activeResultTab={queryResultTab}
      active={ctrl.conn.active}
      sqlTabs={ctrl.query.sqlTabs}
      activeSqlTabId={ctrl.query.activeSqlTabId}
      sqlSchema={ctrl.conn.sqlSchema}
      draggingSQL={ctrl.ops.draggingSQL}
      activeDatabase={ctrl.conn.activeDatabase}
      activeTable={ctrl.conn.activeTable}
      result={ctrl.query.result}
      resultSets={ctrl.query.resultSets}
      activeResultSet={ctrl.query.activeResultSet}
      activeResultSetIdx={ctrl.query.activeResultSetIdx}
      previewRows={ctrl.query.previewRows}
      pkCols={ctrl.conn.pkCols}
      canEditRows={ctrl.canEditRows}
      fkByColumn={ctrl.query.fkByColumn}
      queryPlan={ctrl.query.queryPlan}
      planErr={ctrl.query.planErr}
      messages={ctrl.query.messages}
      errorMsg={ctrl.query.errorMsg}
      running={Boolean(ctrl.query.runningId)}
      explaining={ctrl.query.explaining}
      txStatus={ctrl.query.txStatus}
      txBusy={ctrl.query.txBusy}
      timeoutSec={ctrl.query.queryTimeoutSec}
      connId={ctrl.conn.active?.id ?? ''}
      showingRange={ctrl.query.showingRange}
      gridOffset={ctrl.query.gridOffset}
      hasMoreRows={ctrl.query.hasMoreRows}
      pageSize={ctrl.query.pageSize}
      onTimeoutChange={(sec) => (ctrl.query.queryTimeoutSec = sec)}
      onBeginTx={() => void ctrl.query.beginTx()}
      onBeginTxWithOptions={(opts) => void ctrl.query.beginTxWithOptions(opts)}
      onCommitTx={() => void ctrl.query.commitTx()}
      onRollbackTx={() => void ctrl.query.rollbackTx()}
      onTxStatusChange={(st) => ctrl.query.setTxStatus(st)}
      onRun={(explicit) => void ctrl.query.runQuery(0, explicit)}
      onCancel={ctrl.query.cancelInFlightQuery}
      onExplain={() => {
        queryResultTab = 'plan';
        void ctrl.query.explainQuery();
      }}
      onExplainAnalyze={() => {
        queryResultTab = 'plan';
        ctrl.query.requestExplainAnalyze();
      }}
      {onOpenDdl}
      onFormat={ctrl.query.formatActiveSql}
      onSelectTab={ctrl.query.selectSqlTab}
      onAddTab={() => ctrl.query.addSqlTab()}
      onCloseTab={ctrl.query.closeSqlTab}
      onRenameTab={ctrl.query.renameSqlTab}
      onClear={() => (ctrl.query.sql = '')}
      onClearMessages={ctrl.query.clearMessages}
      onOpenImport={() => (ctrl.ops.importOpen = true)}
      onDismissError={() => (ctrl.query.errorMsg = '')}
      onResultSetChange={(idx) => {
        ctrl.query.activeResultSetIdx = idx;
        ctrl.edit.clearTransient();
      }}
      onPageGrid={ctrl.query.pageGrid}
      onPageSizeChange={ctrl.query.setPageSize}
      onNewConnection={() => (ctrl.conn.formOpen = true)}
      onInspectCell={ctrl.edit.openCellInspector}
      onEditCell={ctrl.edit.openCellEditor}
      onJumpFK={ctrl.query.jumpForeignKey}
      onCopyCell={(c) => void ctrl.ops.safeCopy(c == null ? 'NULL' : String(c), 'Copied cell value')}
      onCopyRowJSON={ctrl.query.copyRowJSON}
      onDeleteRow={ctrl.edit.requestDeleteRow}
      onExportCSV={() => void ctrl.ops.exportAs('csv')}
      onExportJSON={() => void ctrl.ops.exportAs('json')}
      onOpenTransfer={ctrl.openTransferDialog}
      {onLog}
    />
  {:else if ctrl.workspaceTab === 'er'}
    <ERDiagramView
      diagram={ctrl.ops.erDiagram}
      loading={ctrl.ops.loadingER}
      onRefresh={ctrl.conn.active ? () => void ctrl.ops.loadER() : undefined}
      onSelectTable={(tbl) => void ctrl.openTableData(tbl)}
      onCopyMermaid={(mermaid) => void ctrl.ops.safeCopy(mermaid, 'Copied Mermaid ER diagram')}
    />
  {:else if ctrl.workspaceTab === 'diff'}
    <DbSchemaDiffPane
      active={ctrl.conn.active}
      diffTargetConns={ctrl.conn.diffTargetConns}
      diffTargetId={ctrl.ops.diffTargetId}
      diffResult={ctrl.ops.diffResult}
      diffing={ctrl.ops.diffing}
      sourceDatabase={ctrl.conn.activeDatabase}
      tables={ctrl.conn.tables}
      onDiffTargetChange={(id) => (ctrl.ops.diffTargetId = id)}
      onRunDiff={ctrl.ops.runDiff}
      {onLog}
    />
  {:else if ctrl.workspaceTab === 'backups'}
    <DbBackupsPane
      active={ctrl.conn.active}
      backups={ctrl.ops.backups}
      pruning={ctrl.ops.pruning}
      onRestoreBackup={(b) => (ctrl.ops.restoreTarget = b)}
      onRestoreSQL={(b) => (ctrl.ops.restoreSQLTarget = b)}
      onDeleteBackup={(b) => (ctrl.ops.deleteBackupTarget = b)}
      onPruneBackups={() => (ctrl.ops.pruneConfirmOpen = true)}
      onEncryptedRestored={(connId) => void ctrl.conn.pickConn(connId, ctrl.conn.activeDatabase || undefined)}
      onBackupExported={() => void ctrl.ops.refreshBackups()}
      {onLog}
    />
  {:else if ctrl.workspaceTab === 'server'}
    <DbServerPane active={ctrl.conn.active} isReadOnly={Boolean(ctrl.conn.active?.readOnly)} {onLog} />
  {/if}
</div>

<style>
  .db-ws-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
</style>
