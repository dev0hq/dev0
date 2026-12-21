<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import { UiButton, UiDropdownMenu, UiTabs, type UiMenuItem, type UiTabItem } from '../../components/ui';
  import type { DbController } from './dbController.svelte';
  import DbBackupsPane from './DbBackupsPane.svelte';
  import DbCellOverlays from './DbCellOverlays.svelte';
  import DbDataGrid from './DbDataGrid.svelte';
  import DbSchemaDiffPane from './DbSchemaDiffPane.svelte';
  import DbSchemaTable from './DbSchemaTable.svelte';
  import ERDiagramView from './ERDiagram.svelte';
  import QueryPlanView from './QueryPlanView.svelte';

  interface Props {
    ctrl: DbController;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { ctrl, onLog }: Props = $props();

  let filterBarOpen = $state(false);

  const bottomTabItems = $derived<UiTabItem[]>([
    {
      id: 'data',
      label: 'Data',
      icon: 'table',
      count: ctrl.query.activeResultSet ? ctrl.query.activeResultSet.rowCount : undefined,
    },
    { id: 'schema', label: 'Schema', icon: 'layers', count: ctrl.conn.tableCols.length || undefined },
    {
      id: 'plan',
      label: 'Plan',
      icon: 'zap',
      count: ctrl.query.queryPlan ? ctrl.query.queryPlan.nodes.length : undefined,
    },
    {
      id: 'er',
      label: 'ER',
      icon: 'git-branch',
      count: ctrl.ops.erDiagram ? ctrl.ops.erDiagram.tables.length : undefined,
    },
    { id: 'diff', label: 'Diff', icon: 'git-branch' },
    { id: 'backups', label: 'Backups', icon: 'archive', count: ctrl.ops.backups.length || undefined },
  ]);

  const exportMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'csv',
        label: 'Export CSV',
        icon: 'download',
        disabled: !ctrl.query.result,
        onSelect: () => void ctrl.ops.exportAs('csv'),
      },
      {
        id: 'json',
        label: 'Export JSON',
        icon: 'code',
        disabled: !ctrl.query.result,
        onSelect: () => void ctrl.ops.exportAs('json'),
      },
    ];
    if (coreApi.isDesktop()) {
      items.push({
        id: 'stream-export',
        label: 'Stream export to file…',
        icon: 'save',
        disabled: !ctrl.conn.active || !(ctrl.query.sql.trim() || ctrl.query.lastGridQuery || ctrl.conn.activeTable),
        onSelect: () => (ctrl.ops.streamExportOpen = true),
      });
    }
    if (ctrl.ops.exported) {
      items.push({ kind: 'separator', id: 'sep-exp' });
      if (coreApi.isDesktop()) {
        items.push({
          id: 'save-exp',
          label: 'Save export to file…',
          icon: 'save',
          onSelect: () => void ctrl.ops.saveExportToFile(),
        });
      }
      items.push(
        { id: 'copy-exp', label: 'Copy export', icon: 'copy', onSelect: () => void ctrl.ops.copyExport() },
        { id: 'hide-exp', label: 'Hide export preview', icon: 'close', onSelect: () => (ctrl.ops.exported = '') },
      );
    }
    return items;
  });
</script>

<div class="wb-pane results-pane">
  <div class="wb-pane-head db-tabs-bar">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Database result tabs"
      items={bottomTabItems}
      value={ctrl.query.bottomTab}
      onValueChange={ctrl.handleBottomTabChange}
    />
    {#if ctrl.query.bottomTab === 'data' && ctrl.query.result}
      <div class="row-gap-sm tab-bar-actions">
        {#if ctrl.query.lastGridMode === 'table'}
          <UiButton
            size="sm"
            variant={filterBarOpen || ctrl.query.filters.length > 0 ? 'default' : 'ghost'}
            icon="search"
            ariaPressed={filterBarOpen}
            onclick={() => (filterBarOpen = !filterBarOpen)}
          >
            Filter{ctrl.query.filters.length > 0 ? ` (${ctrl.query.filters.length})` : ''}
          </UiButton>
        {/if}
        {#if ctrl.conn.activeTable && ctrl.conn.tableCols.length > 0 && ctrl.conn.active && !ctrl.conn.active.readOnly}
          <UiButton size="sm" variant="ghost" icon="plus" onclick={() => (ctrl.edit.insertOpen = true)}>
            Insert
          </UiButton>
        {/if}
        <span class="mono muted pane-metrics">{ctrl.query.showingRange}</span>
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-left"
          disabled={ctrl.query.gridOffset === 0 || Boolean(ctrl.query.runningId)}
          title="Previous page"
          ariaLabel="Previous page"
          onclick={() => ctrl.query.pageGrid(-1)}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-right"
          disabled={!ctrl.query.hasMoreRows || Boolean(ctrl.query.runningId)}
          title="Next page"
          ariaLabel="Next page"
          onclick={() => ctrl.query.pageGrid(1)}
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel="Data actions"
          items={exportMenuItems}
        />
      </div>
    {/if}
  </div>

  <div class="db-tab-body">
    {#if ctrl.query.bottomTab === 'schema'}
      <DbSchemaTable activeTable={ctrl.conn.activeTable} tableCols={ctrl.conn.tableCols} />
    {:else if ctrl.query.bottomTab === 'plan'}
      <QueryPlanView
        plan={ctrl.query.queryPlan}
        loading={ctrl.query.explaining}
        error={ctrl.query.planErr}
        isProd={ctrl.conn.active?.env === 'production'}
        onRunExplain={ctrl.conn.active && ctrl.query.sql.trim() ? () => void ctrl.query.explainQuery() : undefined}
        onRunAnalyze={ctrl.conn.active && ctrl.query.sql.trim() ? () => ctrl.query.requestExplainAnalyze() : undefined}
      />
    {:else if ctrl.query.bottomTab === 'er'}
      <ERDiagramView
        diagram={ctrl.ops.erDiagram}
        loading={ctrl.ops.loadingER}
        onRefresh={ctrl.conn.active ? () => void ctrl.ops.loadER() : undefined}
        onSelectTable={(tbl) => void ctrl.conn.selectTable(tbl)}
        onCopyMermaid={(mermaid) => void ctrl.ops.safeCopy(mermaid, 'Copied Mermaid ER diagram')}
      />
    {:else if ctrl.query.bottomTab === 'diff'}
      <DbSchemaDiffPane
        active={ctrl.conn.active}
        diffTargetConns={ctrl.conn.diffTargetConns}
        diffTargetId={ctrl.ops.diffTargetId}
        diffResult={ctrl.ops.diffResult}
        diffing={ctrl.ops.diffing}
        onDiffTargetChange={(id) => (ctrl.ops.diffTargetId = id)}
        onRunDiff={ctrl.ops.runDiff}
        {onLog}
      />
    {:else if ctrl.query.bottomTab === 'backups'}
      <DbBackupsPane
        active={ctrl.conn.active}
        backups={ctrl.ops.backups}
        pruning={ctrl.ops.pruning}
        onRestoreBackup={(b) => (ctrl.ops.restoreTarget = b)}
        onRestoreSQL={(b) => (ctrl.ops.restoreSQLTarget = b)}
        onDeleteBackup={(b) => (ctrl.ops.deleteBackupTarget = b)}
        onPruneBackups={() => (ctrl.ops.pruneConfirmOpen = true)}
      />
    {:else}
      <DbDataGrid
        hasActive={Boolean(ctrl.conn.active)}
        running={Boolean(ctrl.query.runningId)}
        result={ctrl.query.result}
        resultSets={ctrl.query.resultSets}
        activeResultSet={ctrl.query.activeResultSet}
        activeResultSetIdx={ctrl.query.activeResultSetIdx}
        previewRows={ctrl.query.previewRows}
        activeTable={ctrl.conn.activeTable}
        isTableMode={ctrl.query.lastGridMode === 'table'}
        sortCol={ctrl.query.sortCol}
        sortDir={ctrl.query.sortDir}
        filters={ctrl.query.filters}
        {filterBarOpen}
        pkCols={ctrl.conn.pkCols}
        canEditRows={ctrl.canEditRows}
        stagedEdits={ctrl.edit.stagedEdits}
        fkByColumn={ctrl.query.fkByColumn}
        onResultSetChange={(idx) => {
          ctrl.query.activeResultSetIdx = idx;
          ctrl.edit.clearTransient();
        }}
        onToggleSort={ctrl.query.toggleColumnSort}
        onApplyFilters={ctrl.query.applyTableFilters}
        onNewConnection={() => {
          if (ctrl.conn.editingId) ctrl.conn.cancelEditConn();
          ctrl.conn.formOpen = true;
        }}
        onInspectCell={ctrl.edit.openCellInspector}
        onEditCell={ctrl.edit.openCellEditor}
        onJumpFK={ctrl.query.jumpForeignKey}
        onCopyCell={(cell) =>
          void ctrl.ops.safeCopy(cell === null || cell === undefined ? 'NULL' : String(cell), 'Copied cell value')}
        onCopyRowJSON={ctrl.query.copyRowJSON}
        onDeleteRow={ctrl.edit.requestDeleteRow}
      />
      {#if !ctrl.query.runningId && ctrl.query.result}
        <DbCellOverlays
          activeTable={ctrl.conn.activeTable}
          inspectCell={ctrl.edit.inspectCell}
          bind:editCell={ctrl.edit.editCell}
          stagedCount={ctrl.edit.stagedEdits.length}
          batchPreviewSql={ctrl.edit.batchPreviewSql}
          batchApplying={ctrl.edit.batchApplying}
          exported={ctrl.ops.exported}
          exportedFormat={ctrl.ops.exportedFormat}
          onCopyText={(t, m) => void ctrl.ops.safeCopy(t, m)}
          onCloseInspector={() => (ctrl.edit.inspectCell = null)}
          onStageEdit={ctrl.edit.stageCellEdit}
          onSaveEditNow={() => void ctrl.edit.saveCellEditNow()}
          onCancelEdit={() => (ctrl.edit.editCell = null)}
          onPreviewBatchSql={() => void ctrl.edit.previewBatchEdits()}
          onCloseBatchPreview={() => (ctrl.edit.batchPreviewSql = '')}
          onDiscardBatch={ctrl.edit.discardBatchEdits}
          onApplyBatch={ctrl.edit.requestApplyBatchEdits}
          onSaveExportFile={() => void ctrl.ops.saveExportToFile()}
          onCopyExport={() => void ctrl.ops.copyExport()}
          onCloseExport={() => (ctrl.ops.exported = '')}
        />
      {/if}
    {/if}
  </div>
</div>

<style>
  .results-pane {
    height: 100%;
  }
  .pane-metrics {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .db-tabs-bar {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .tab-bar-actions {
    flex: none;
    min-width: 0;
  }
  .db-tab-body {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
</style>
