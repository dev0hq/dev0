<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import { UiButton, UiDropdownMenu, UiTabs, type UiMenuItem, type UiTabItem } from '../../components/ui';
  import type { DbController } from './dbController.svelte';
  import DbCellOverlays from './DbCellOverlays.svelte';
  import DbDataGrid from './DbDataGrid.svelte';
  import DbSchemaTable from './DbSchemaTable.svelte';
  import ERDiagramView from './ERDiagram.svelte';
  import QueryPlanView from './QueryPlanView.svelte';
  import SchemaErBackupsSection from './SchemaErBackupsSection.svelte';

  interface Props {
    ctrl: DbController;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { ctrl, onLog }: Props = $props();

  const bottomTabItems = $derived<UiTabItem[]>([
    {
      id: 'data',
      label: 'Data',
      icon: 'table',
      count: ctrl.activeResultSet ? ctrl.activeResultSet.rowCount : undefined,
    },
    { id: 'schema', label: 'Schema', icon: 'layers', count: ctrl.tableCols.length || undefined },
    { id: 'plan', label: 'Plan', icon: 'zap', count: ctrl.queryPlan ? ctrl.queryPlan.nodes.length : undefined },
    { id: 'er', label: 'ER', icon: 'git-branch', count: ctrl.erDiagram ? ctrl.erDiagram.tables.length : undefined },
    { id: 'diff', label: 'Diff / ER', icon: 'git-branch' },
    { id: 'backups', label: 'Backups', icon: 'archive', count: ctrl.backups.length || undefined },
  ]);

  const exportMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'csv',
        label: 'Export CSV',
        icon: 'download',
        disabled: !ctrl.result,
        onSelect: () => void ctrl.exportAs('csv'),
      },
      {
        id: 'json',
        label: 'Export JSON',
        icon: 'code',
        disabled: !ctrl.result,
        onSelect: () => void ctrl.exportAs('json'),
      },
    ];
    if (coreApi.isDesktop()) {
      items.push({
        id: 'stream-export',
        label: 'Stream export to file…',
        icon: 'save',
        disabled: !ctrl.active || !(ctrl.sql.trim() || ctrl.lastGridQuery || ctrl.activeTable),
        onSelect: () => (ctrl.streamExportOpen = true),
      });
    }
    if (ctrl.exported) {
      items.push({ kind: 'separator', id: 'sep-exp' });
      if (coreApi.isDesktop()) {
        items.push({
          id: 'save-exp',
          label: 'Save export to file…',
          icon: 'save',
          onSelect: () => void ctrl.saveExportToFile(),
        });
      }
      items.push(
        {
          id: 'copy-exp',
          label: 'Copy export',
          icon: 'copy',
          onSelect: () => void ctrl.copyExport(),
        },
        {
          id: 'hide-exp',
          label: 'Hide export preview',
          icon: 'close',
          onSelect: () => (ctrl.exported = ''),
        },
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
      value={ctrl.bottomTab}
      onValueChange={ctrl.handleBottomTabChange}
    />
    {#if ctrl.bottomTab === 'data' && ctrl.result}
      <div class="row-gap-sm tab-bar-actions">
        {#if ctrl.activeTable && ctrl.tableCols.length > 0 && ctrl.active && !ctrl.active.readOnly}
          <UiButton size="sm" variant="ghost" icon="plus" onclick={() => (ctrl.insertOpen = true)}>Insert</UiButton>
        {/if}
        <span class="mono muted pane-metrics">{ctrl.showingRange}</span>
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-left"
          disabled={ctrl.gridOffset === 0 || Boolean(ctrl.runningId)}
          title="Previous page"
          ariaLabel="Previous page"
          onclick={() => ctrl.pageGrid(-1)}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-right"
          disabled={!ctrl.hasMoreRows || Boolean(ctrl.runningId)}
          title="Next page"
          ariaLabel="Next page"
          onclick={() => ctrl.pageGrid(1)}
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
    {#if ctrl.bottomTab === 'schema'}
      <DbSchemaTable activeTable={ctrl.activeTable} tableCols={ctrl.tableCols} />
    {:else if ctrl.bottomTab === 'plan'}
      <QueryPlanView
        plan={ctrl.queryPlan}
        loading={ctrl.explaining}
        error={ctrl.planErr}
        onRunExplain={ctrl.active && ctrl.sql.trim() ? () => void ctrl.explainQuery() : undefined}
      />
    {:else if ctrl.bottomTab === 'er'}
      <ERDiagramView
        diagram={ctrl.erDiagram}
        loading={ctrl.loadingER}
        onRefresh={ctrl.active ? () => void ctrl.loadER() : undefined}
        onSelectTable={(tbl) => void ctrl.selectTable(tbl)}
        onCopyMermaid={(mermaid) => void ctrl.safeCopy(mermaid, 'Copied Mermaid ER diagram')}
      />
    {:else if ctrl.bottomTab === 'diff' || ctrl.bottomTab === 'backups'}
      <SchemaErBackupsSection
        mode={ctrl.bottomTab}
        active={ctrl.active}
        diffTargetConns={ctrl.diffTargetConns}
        diffTargetId={ctrl.diffTargetId}
        diffResult={ctrl.diffResult}
        erDiagram={ctrl.erDiagram}
        backups={ctrl.backups}
        diffing={ctrl.diffing}
        loadingER={ctrl.loadingER}
        pruning={ctrl.pruning}
        onDiffTargetChange={(id) => (ctrl.diffTargetId = id)}
        onRunDiff={ctrl.runDiff}
        onLoadER={ctrl.loadER}
        onRestoreBackup={(b) => (ctrl.restoreTarget = b)}
        onRestoreSQL={(b) => (ctrl.restoreSQLTarget = b)}
        onDeleteBackup={(b) => (ctrl.deleteBackupTarget = b)}
        onPruneBackups={() => (ctrl.pruneConfirmOpen = true)}
        {onLog}
      />
    {:else}
      <DbDataGrid
        hasActive={Boolean(ctrl.active)}
        running={Boolean(ctrl.runningId)}
        result={ctrl.result}
        resultSets={ctrl.resultSets}
        activeResultSet={ctrl.activeResultSet}
        activeResultSetIdx={ctrl.activeResultSetIdx}
        previewRows={ctrl.previewRows}
        activeTable={ctrl.activeTable}
        pkCols={ctrl.pkCols}
        canEditRows={ctrl.canEditRows}
        stagedEdits={ctrl.stagedEdits}
        fkByColumn={ctrl.fkByColumn}
        onResultSetChange={(idx) => {
          ctrl.activeResultSetIdx = idx;
          ctrl.inspectCell = null;
          ctrl.editCell = null;
        }}
        onNewConnection={() => {
          if (ctrl.editingId) ctrl.cancelEditConn();
          ctrl.formOpen = true;
        }}
        onInspectCell={ctrl.openCellInspector}
        onEditCell={ctrl.openCellEditor}
        onJumpFK={ctrl.jumpForeignKey}
        onCopyRowJSON={ctrl.copyRowJSON}
        onDeleteRow={ctrl.requestDeleteRow}
      />
      {#if !ctrl.runningId && ctrl.result}
        <DbCellOverlays
          activeTable={ctrl.activeTable}
          inspectCell={ctrl.inspectCell}
          bind:editCell={ctrl.editCell}
          stagedCount={ctrl.stagedEdits.length}
          batchPreviewSql={ctrl.batchPreviewSql}
          batchApplying={ctrl.batchApplying}
          exported={ctrl.exported}
          exportedFormat={ctrl.exportedFormat}
          onCopyText={(t, m) => void ctrl.safeCopy(t, m)}
          onCloseInspector={() => (ctrl.inspectCell = null)}
          onStageEdit={ctrl.stageCellEdit}
          onSaveEditNow={() => void ctrl.saveCellEditNow()}
          onCancelEdit={() => (ctrl.editCell = null)}
          onPreviewBatchSql={() => void ctrl.previewBatchEdits()}
          onCloseBatchPreview={() => (ctrl.batchPreviewSql = '')}
          onDiscardBatch={ctrl.discardBatchEdits}
          onApplyBatch={ctrl.requestApplyBatchEdits}
          onSaveExportFile={() => void ctrl.saveExportToFile()}
          onCopyExport={() => void ctrl.copyExport()}
          onCloseExport={() => (ctrl.exported = '')}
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
