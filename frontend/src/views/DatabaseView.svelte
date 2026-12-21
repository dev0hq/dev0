<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import DbBottomPane from './database/DbBottomPane.svelte';
  import DbConfirmModals from './database/DbConfirmModals.svelte';
  import DbConnectionsPanel from './database/DbConnectionsPanel.svelte';
  import { DbController } from './database/dbController.svelte';
  import DbImportDialog from './database/DbImportDialog.svelte';
  import DbInsertRowDialog from './database/DbInsertRowDialog.svelte';
  import DbQueryHistoryDialog from './database/DbQueryHistoryDialog.svelte';
  import DbSqlEditorPane from './database/DbSqlEditorPane.svelte';
  import DbStreamExportDialog from './database/DbStreamExportDialog.svelte';
  import DbTablesSidebar from './database/DbTablesSidebar.svelte';
  import SavedQueriesPanel from './database/SavedQueriesPanel.svelte';
  import TableDdlDesignerModal from './database/TableDdlDesignerModal.svelte';
  import TableDdlModal from './database/TableDdlModal.svelte';
  import PluginDbQueryDrawer from '../modules/plugins/PluginDbQueryDrawer.svelte';
  import { PluginDbRunner } from '../modules/plugins/pluginDbRunner';
  import type { PluginInfo } from '../modules/plugins/api';
  import { coreApi } from '../lib/coreApi';
  import { shouldHandleWindowEvent } from '../lib/window';
  import type { DroppedFileInfo } from '../lib/types';
  import {
    UiButton,
    UiDropdownMenu,
    UiMetaRow,
    UiSafeModeBadge,
    UiSplitPane,
    UiStatusDot,
    UiToolbar,
    type UiMenuItem,
  } from '../components/ui';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
    safeModeDefault?: boolean;
    windowName?: string;
    initialTargetId?: string;
    onPopoutTitleChange?: (suffix: string) => void;
  }

  let {
    onLog,
    safeModeDefault = true,
    windowName = 'main',
    initialTargetId = '',
    onPopoutTitleChange,
  }: Props = $props();

  const currentWindowName = $derived(windowName.trim() || 'main');
  const isPopout = $derived(currentWindowName !== 'main');
  let sqlEditorPaneRef: DbSqlEditorPane | undefined = $state();
  let savedQueriesOpen = $state(false);
  let ddlModalOpen = $state(false);
  let ddlDesignerOpen = $state(false);
  let dbDriverPlugins = $state<PluginInfo[]>([]);
  let pluginDbOpen = $state(false);

  const ctrl = new DbController({
    onLog: (source, level, message) => onLog(source, level, message),
    getIsPopout: () => isPopout,
    getInitialTargetId: () => initialTargetId,
    focusEditor: () => sqlEditorPaneRef?.focus(),
  });

  const dbToolbarMenuItems = $derived.by<UiMenuItem[]>(() => [
    {
      id: 'new-conn',
      label: 'New connection',
      icon: 'plus',
      onSelect: () => {
        if (ctrl.conn.editingId) ctrl.conn.cancelEditConn();
        ctrl.conn.formOpen = true;
      },
    },
    {
      id: 'table-ddl',
      label: ctrl.conn.activeTable ? 'Inspect table DDL…' : 'New table / DDL…',
      icon: 'code',
      disabled: !ctrl.conn.active,
      onSelect: () => {
        if (ctrl.conn.activeTable) ddlModalOpen = true;
        else ddlDesignerOpen = true;
      },
    },
    {
      id: 'new-table',
      label: 'Visual DDL Designer…',
      icon: 'layers',
      disabled: !ctrl.conn.active,
      onSelect: () => (ddlDesignerOpen = true),
    },
    { kind: 'separator', id: 'sep-io' },
    {
      id: 'import-sql',
      label: ctrl.ops.importingSQL ? 'Importing…' : 'Import .sql',
      icon: 'upload',
      disabled: !ctrl.conn.active || ctrl.conn.active.readOnly || ctrl.ops.importingSQL,
      onSelect: () => void ctrl.ops.importSQLPicker(),
    },
    {
      id: 'snapshot',
      label: ctrl.ops.dumping ? 'Saving…' : ctrl.conn.active?.engine === 'sqlite' ? 'Snapshot' : 'Dump .sql',
      icon: 'download',
      disabled: !ctrl.conn.active || ctrl.ops.dumping,
      onSelect: () => void ctrl.ops.snapshot(),
    },
    { kind: 'separator', id: 'sep-refresh' },
    {
      id: 'refresh',
      label: 'Refresh connections',
      icon: 'refresh',
      onSelect: () => void ctrl.conn.refresh(true),
    },
  ]);

  function handleWindowKeydown(e: KeyboardEvent) {
    if (
      e.key === 'Escape' &&
      !ctrl.edit.insertOpen &&
      !ctrl.ops.streamExportOpen &&
      !ctrl.conn.deleteConnTarget &&
      !ctrl.edit.deleteRowTarget &&
      !ctrl.ops.restoreTarget &&
      !ctrl.ops.pruneConfirmOpen &&
      !ctrl.ops.pendingSQLImport
    ) {
      if (ctrl.query.historyOpen) ctrl.query.historyOpen = false;
      else if (ctrl.edit.inspectCell) ctrl.edit.inspectCell = null;
    }
  }

  $effect(() => {
    if (!isPopout || !onPopoutTitleChange) return;
    onPopoutTitleChange(ctrl.conn.active?.label ?? '');
  });

  let offFileDrop: (() => void) | null = null;
  onMount(() => {
    void ctrl.conn.refresh(false);
    void PluginDbRunner.listActiveDbDriverPlugins()
      .then((list) => {
        dbDriverPlugins = list;
      })
      .catch(() => {
        dbDriverPlugins = [];
      });
    if (coreApi.isDesktop()) {
      offFileDrop = Events.On('shell:files-dropped', (event) => {
        if (!ctrl.conn.active) return;
        const payload = (event.data ?? {}) as { window?: string; files?: DroppedFileInfo[] };
        if (!shouldHandleWindowEvent(payload.window, currentWindowName)) return;
        const sqlFile = payload.files?.find((f) => f.kind === 'sql');
        if (!sqlFile) return;
        if (ctrl.conn.active.readOnly) {
          ctrl.ops.dropNotice = `Drop blocked: "${ctrl.conn.active.label}" is read-only.`;
          onLog('db', 'warn', ctrl.ops.dropNotice);
          return;
        }
        ctrl.ops.pendingSQLImport = { kind: 'path', filePath: sqlFile.path, fileName: sqlFile.name };
      });
    }
  });
  onDestroy(() => {
    offFileDrop?.();
    offFileDrop = null;
    ctrl.query.cancelInFlightQuery();
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="workbench">
  <UiToolbar title="Database">
    {#snippet meta()}
      {#if ctrl.conn.active}
        <UiStatusDot tone={ctrl.conn.activeEnvTone} label={ctrl.conn.active.label} title={ctrl.conn.active.env} />
        <UiMetaRow
          mono
          items={[
            ctrl.conn.active.engine,
            ctrl.conn.active.engine === 'sqlite' ? null : `${ctrl.conn.active.host}:${ctrl.conn.active.port}`,
          ]}
        />
      {:else}
        <span class="muted">No connection</span>
      {/if}
      <UiSafeModeBadge enabled={safeModeDefault} />
    {/snippet}
    {#snippet actions()}
      {#if dbDriverPlugins.length > 0}
        <UiButton
          size="sm"
          icon="plug"
          active={pluginDbOpen}
          title="Query approved db:driver plugins"
          onclick={() => (pluginDbOpen = !pluginDbOpen)}
        >
          Plugin DB
        </UiButton>
      {/if}
      <UiButton
        variant="icon"
        icon="bookmark"
        active={savedQueriesOpen}
        title="Saved queries"
        ariaLabel="Saved queries"
        onclick={() => (savedQueriesOpen = !savedQueriesOpen)}
      />
      <UiButton
        variant="icon"
        icon="history"
        active={ctrl.query.historyOpen}
        disabled={!ctrl.conn.active}
        title="Query history"
        ariaLabel="Query history"
        onclick={ctrl.query.toggleHistory}
      />
      <UiButton
        size="sm"
        icon="zap"
        disabled={!ctrl.conn.active || !ctrl.query.sql.trim() || ctrl.query.explaining}
        loading={ctrl.query.explaining}
        title="Explain query plan"
        onclick={ctrl.query.explainQuery}
      >
        Explain
      </UiButton>
      {#if ctrl.query.runningId}
        <UiButton size="sm" icon="stop" onclick={ctrl.query.cancelInFlightQuery}>Cancel</UiButton>
      {:else}
        <UiButton
          variant="primary"
          size="sm"
          icon="play"
          disabled={!ctrl.conn.active || !ctrl.query.sql.trim()}
          title="Run query (Ctrl+Enter)"
          onclick={() => ctrl.query.runQuery(0)}
        >
          Run
        </UiButton>
      {/if}
      <UiDropdownMenu
        triggerClass="btn-icon"
        triggerIcon="more-horizontal"
        align="end"
        ariaLabel="Database actions"
        items={dbToolbarMenuItems}
      />
    {/snippet}
  </UiToolbar>

  {#if ctrl.conn.loadErr}
    <div class="inline-banner err">
      <span class="truncate">Failed to load database state: {ctrl.conn.loadErr}</span>
      <UiButton size="sm" onclick={() => ctrl.conn.refresh(true)}>Retry</UiButton>
    </div>
  {/if}

  {#if ctrl.conn.active?.readOnly || ctrl.conn.active?.env === 'production'}
    <div class="inline-banner {ctrl.conn.active.env === 'production' ? 'err' : 'warn'}">
      <span>
        {#if ctrl.conn.active.env === 'production'}
          {ctrl.conn.active.readOnly
            ? 'Production connection (read-only locked). Safe Mode blocks writes and DDL.'
            : 'Production connection (writes unlocked). Safe Mode blocks unguarded writes and DDL.'}
        {:else}
          Read-only lock active. Safe Mode blocks writes and DDL.
        {/if}
      </span>
      <span class="mono banner-tag">
        {ctrl.conn.active.env === 'production' && ctrl.conn.active.readOnly
          ? 'PROD RO'
          : ctrl.conn.active.readOnly
            ? 'RO'
            : 'PROD'}
      </span>
    </div>
  {/if}

  {#if ctrl.ops.dropNotice}
    <div class="inline-banner warn">{ctrl.ops.dropNotice}</div>
  {/if}

  {#if pluginDbOpen && dbDriverPlugins.length > 0}
    <div class="db-plugin-drawer-wrap">
      <PluginDbQueryDrawer plugin={null} plugins={dbDriverPlugins} onClose={() => (pluginDbOpen = false)} {onLog} />
    </div>
  {/if}

  <div class="wb-body db-wb-row">
    <div class="db-split-wrap">
      <UiSplitPane
        storageKey="dbSplit"
        defaultSize={250}
        minFirst={190}
        maxFirst={400}
        minSecond={360}
        ariaLabel="Resize database sidebar"
      >
        {#snippet first()}
          <aside class="wb-sidebar db-sidebar">
            <DbConnectionsPanel
              sqlConns={ctrl.conn.sqlConns}
              sshHosts={ctrl.conn.sshHosts}
              engines={ctrl.conn.engines}
              selectedId={ctrl.conn.selectedId}
              loading={ctrl.conn.loadingConns}
              bind:form={ctrl.conn.form}
              password={ctrl.conn.password}
              formErr={ctrl.conn.formErr}
              editingId={ctrl.conn.editingId}
              testingId={ctrl.conn.testingId}
              formOpen={ctrl.conn.formOpen}
              onPickConn={ctrl.conn.pickConn}
              onPopOutConn={coreApi.isDesktop() ? (c) => void coreApi.openModuleWindow('database', c.id) : undefined}
              onEditConn={ctrl.conn.startEditConn}
              onCancelEdit={ctrl.conn.cancelEditConn}
              onTestConn={ctrl.conn.testConn}
              onDeleteConn={(c) => (ctrl.conn.deleteConnTarget = c)}
              onToggleForm={() => {
                if (ctrl.conn.formOpen && ctrl.conn.editingId) ctrl.conn.cancelEditConn();
                ctrl.conn.formOpen = !ctrl.conn.formOpen;
              }}
              onPickSQLiteFile={ctrl.conn.pickSQLiteFile}
              onPasswordChange={(v) => (ctrl.conn.password = v)}
              onSave={ctrl.conn.saveConn}
            />
            <DbTablesSidebar
              hasActive={Boolean(ctrl.conn.active)}
              schemas={ctrl.conn.pgSchemas}
              selectedSchema={ctrl.conn.selectedSchema}
              tables={ctrl.conn.tables}
              filteredTables={ctrl.conn.filteredTables}
              bind:tableFilter={ctrl.conn.tableFilter}
              activeTable={ctrl.conn.activeTable}
              loadingTables={ctrl.conn.loadingTables}
              onSelectSchema={(s) => void ctrl.conn.selectSchema(s)}
              onSelectTable={ctrl.conn.selectTable}
            />
          </aside>
        {/snippet}

        {#snippet second()}
          <section
            class="db-main-pane"
            class:drop-active={ctrl.ops.draggingSQL}
            data-file-drop-target
            aria-label="SQL editor and dump dropzone"
            ondragenter={ctrl.ops.handleSQLDragEnter}
            ondragover={ctrl.ops.handleSQLDragOver}
            ondragleave={ctrl.ops.handleSQLDragLeave}
            ondrop={ctrl.ops.handleSQLDrop}
          >
            <UiSplitPane
              direction="vertical"
              storageKey="dbEditorSplit"
              defaultSize={200}
              minFirst={110}
              maxFirst={460}
              minSecond={160}
              ariaLabel="Resize SQL editor"
            >
              {#snippet first()}
                <DbSqlEditorPane
                  bind:this={sqlEditorPaneRef}
                  bind:sql={ctrl.query.sql}
                  sqlTabs={ctrl.query.sqlTabs}
                  activeSqlTabId={ctrl.query.activeSqlTabId}
                  sqlSchema={ctrl.conn.sqlSchema}
                  draggingSQL={ctrl.ops.draggingSQL}
                  activeTable={ctrl.conn.activeTable}
                  result={ctrl.query.result}
                  errorMsg={ctrl.query.errorMsg}
                  hasActive={Boolean(ctrl.conn.active)}
                  isReadOnly={Boolean(ctrl.conn.active?.readOnly)}
                  running={Boolean(ctrl.query.runningId)}
                  timeoutSec={ctrl.query.queryTimeoutSec}
                  onTimeoutChange={(sec) => (ctrl.query.queryTimeoutSec = sec)}
                  onRun={(explicit) => void ctrl.query.runQuery(0, explicit)}
                  onFormat={ctrl.query.formatActiveSql}
                  onSelectTab={ctrl.query.selectSqlTab}
                  onAddTab={() => ctrl.query.addSqlTab()}
                  onCloseTab={ctrl.query.closeSqlTab}
                  onClear={() => (ctrl.query.sql = '')}
                  onOpenImport={() => (ctrl.ops.importOpen = true)}
                  onDismissError={() => (ctrl.query.errorMsg = '')}
                />
              {/snippet}

              {#snippet second()}
                <DbBottomPane {ctrl} {onLog} />
              {/snippet}
            </UiSplitPane>
          </section>
        {/snippet}
      </UiSplitPane>
    </div>
    <SavedQueriesPanel
      open={savedQueriesOpen}
      connId={ctrl.conn.active?.id ?? ''}
      currentSql={ctrl.query.sql}
      onLoadSql={(sqlText, title) => {
        ctrl.query.sql = sqlText;
        sqlEditorPaneRef?.focus();
        onLog('db', 'info', `Loaded saved query "${title}"`);
      }}
      onClose={() => (savedQueriesOpen = false)}
      {onLog}
    />
  </div>
</div>

<TableDdlModal
  open={ddlModalOpen}
  connId={ctrl.conn.active?.id ?? ''}
  table={ctrl.conn.activeTable}
  onClose={() => (ddlModalOpen = false)}
  onLoadSql={(sql) => {
    ctrl.query.sql = sql;
    sqlEditorPaneRef?.focus();
    onLog('db', 'info', 'Loaded DDL preview into SQL editor');
  }}
  {onLog}
/>

<TableDdlDesignerModal
  open={ddlDesignerOpen}
  engine={ctrl.conn.active?.engine ?? 'sqlite'}
  table={ctrl.conn.activeTable}
  onClose={() => (ddlDesignerOpen = false)}
  onLoadSql={(sql) => {
    ctrl.query.sql = sql;
    ddlDesignerOpen = false;
    sqlEditorPaneRef?.focus();
    onLog('db', 'info', 'Loaded DDL preview into SQL editor');
  }}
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

<style>
  .db-plugin-drawer-wrap {
    padding: 8px 12px 0;
  }
  .banner-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .db-wb-row {
    display: flex;
    flex-direction: row;
    min-width: 0;
  }
  .db-split-wrap {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
  }
  .db-sidebar {
    height: 100%;
  }
  .db-main-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    height: 100%;
    overflow: hidden;
  }
  .db-main-pane.drop-active {
    outline: 2px dashed var(--accent);
    outline-offset: -2px;
  }
</style>
