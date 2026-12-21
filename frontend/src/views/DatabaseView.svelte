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
        if (ctrl.editingId) ctrl.cancelEditConn();
        ctrl.formOpen = true;
      },
    },
    {
      id: 'new-table',
      label: 'New table…',
      icon: 'code',
      disabled: !ctrl.active,
      onSelect: () => (ddlDesignerOpen = true),
    },
    { kind: 'separator', id: 'sep-io' },
    {
      id: 'import-sql',
      label: ctrl.importingSQL ? 'Importing…' : 'Import .sql',
      icon: 'upload',
      disabled: !ctrl.active || ctrl.active.readOnly || ctrl.importingSQL,
      onSelect: () => void ctrl.importSQLPicker(),
    },
    {
      id: 'snapshot',
      label: ctrl.dumping ? 'Saving…' : ctrl.active?.engine === 'sqlite' ? 'Snapshot' : 'Dump .sql',
      icon: 'download',
      disabled: !ctrl.active || ctrl.dumping,
      onSelect: () => void ctrl.snapshot(),
    },
    { kind: 'separator', id: 'sep-refresh' },
    {
      id: 'refresh',
      label: 'Refresh connections',
      icon: 'refresh',
      onSelect: () => void ctrl.refresh(true),
    },
  ]);

  function handleWindowKeydown(e: KeyboardEvent) {
    if (
      e.key === 'Escape' &&
      !ctrl.insertOpen &&
      !ctrl.streamExportOpen &&
      !ctrl.deleteConnTarget &&
      !ctrl.deleteRowTarget &&
      !ctrl.restoreTarget &&
      !ctrl.pruneConfirmOpen &&
      !ctrl.pendingSQLImport
    ) {
      if (ctrl.historyOpen) ctrl.historyOpen = false;
      else if (ctrl.inspectCell) ctrl.inspectCell = null;
    }
  }

  $effect(() => {
    if (!isPopout || !onPopoutTitleChange) return;
    onPopoutTitleChange(ctrl.active?.label ?? '');
  });

  let offFileDrop: (() => void) | null = null;
  onMount(() => {
    void ctrl.refresh(false);
    void PluginDbRunner.listActiveDbDriverPlugins()
      .then((list) => {
        dbDriverPlugins = list;
      })
      .catch(() => {
        dbDriverPlugins = [];
      });
    if (coreApi.isDesktop()) {
      offFileDrop = Events.On('shell:files-dropped', (event) => {
        if (!ctrl.active) return;
        const payload = (event.data ?? {}) as { window?: string; files?: DroppedFileInfo[] };
        if (!shouldHandleWindowEvent(payload.window, currentWindowName)) return;
        const sqlFile = payload.files?.find((f) => f.kind === 'sql');
        if (!sqlFile) return;
        if (ctrl.active.readOnly) {
          ctrl.dropNotice = `Drop blocked: "${ctrl.active.label}" is read-only.`;
          onLog('db', 'warn', ctrl.dropNotice);
          return;
        }
        ctrl.pendingSQLImport = { kind: 'path', filePath: sqlFile.path, fileName: sqlFile.name };
      });
    }
  });
  onDestroy(() => {
    offFileDrop?.();
    offFileDrop = null;
    ctrl.cancelInFlightQuery();
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="workbench">
  <UiToolbar title="Database">
    {#snippet meta()}
      {#if ctrl.active}
        <UiStatusDot tone={ctrl.activeEnvTone} label={ctrl.active.label} title={ctrl.active.env} />
        <UiMetaRow
          mono
          items={[
            ctrl.active.engine,
            ctrl.active.engine === 'sqlite' ? null : `${ctrl.active.host}:${ctrl.active.port}`,
          ]}
        />
      {:else}
        <span class="muted">No connection</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      <UiSafeModeBadge enabled={safeModeDefault} />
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
        size="sm"
        icon="code"
        disabled={!ctrl.active}
        title={ctrl.activeTable ? 'Inspect table DDL and indexes' : 'Open Visual DDL Designer (New table…)'}
        onclick={() => {
          if (ctrl.activeTable) ddlModalOpen = true;
          else ddlDesignerOpen = true;
        }}
      >
        DDL
      </UiButton>
      <UiButton
        variant="icon"
        icon="history"
        active={ctrl.historyOpen}
        disabled={!ctrl.active}
        title="Query history"
        ariaLabel="Query history"
        onclick={ctrl.toggleHistory}
      />
      <UiButton
        size="sm"
        icon="zap"
        disabled={!ctrl.active || !ctrl.sql.trim() || ctrl.explaining}
        loading={ctrl.explaining}
        title="Explain query plan (safe read-only, no ANALYZE)"
        onclick={ctrl.explainQuery}
      >
        Explain
      </UiButton>
      {#if ctrl.runningId}
        <UiButton size="sm" icon="stop" onclick={ctrl.cancelInFlightQuery}>Cancel</UiButton>
      {:else}
        <UiButton
          variant="primary"
          size="sm"
          icon="play"
          disabled={!ctrl.active || !ctrl.sql.trim()}
          title="Run query (Ctrl+Enter)"
          onclick={() => ctrl.runQuery(0)}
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

  {#if ctrl.loadErr}
    <div class="inline-banner err">
      <span class="truncate">Failed to load database state: {ctrl.loadErr}</span>
      <UiButton size="sm" onclick={() => ctrl.refresh(true)}>Retry</UiButton>
    </div>
  {/if}

  {#if ctrl.active?.readOnly || ctrl.active?.env === 'production'}
    <div class="inline-banner {ctrl.active.env === 'production' ? 'err' : 'warn'}">
      <span>
        {#if ctrl.active.env === 'production'}
          {ctrl.active.readOnly
            ? 'Production connection (read-only locked). Safe Mode blocks writes and DDL.'
            : 'Production connection (writes unlocked). Safe Mode blocks unguarded writes and DDL.'}
        {:else}
          Read-only lock active. Safe Mode blocks writes and DDL.
        {/if}
      </span>
      <span class="mono banner-tag">
        {ctrl.active.env === 'production' && ctrl.active.readOnly ? 'PROD RO' : ctrl.active.readOnly ? 'RO' : 'PROD'}
      </span>
    </div>
  {/if}

  {#if ctrl.dropNotice}
    <div class="inline-banner warn">{ctrl.dropNotice}</div>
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
              sqlConns={ctrl.sqlConns}
              sshHosts={ctrl.sshHosts}
              engines={ctrl.engines}
              selectedId={ctrl.selectedId}
              loading={ctrl.loadingConns}
              bind:form={ctrl.form}
              password={ctrl.password}
              formErr={ctrl.formErr}
              editingId={ctrl.editingId}
              testingId={ctrl.testingId}
              formOpen={ctrl.formOpen}
              onPickConn={ctrl.pickConn}
              onPopOutConn={coreApi.isDesktop() ? (c) => void coreApi.openModuleWindow('database', c.id) : undefined}
              onEditConn={ctrl.startEditConn}
              onCancelEdit={ctrl.cancelEditConn}
              onTestConn={ctrl.testConn}
              onDeleteConn={(c) => (ctrl.deleteConnTarget = c)}
              onToggleForm={() => {
                if (ctrl.formOpen && ctrl.editingId) ctrl.cancelEditConn();
                ctrl.formOpen = !ctrl.formOpen;
              }}
              onPickSQLiteFile={ctrl.pickSQLiteFile}
              onPasswordChange={(v) => (ctrl.password = v)}
              onSave={ctrl.saveConn}
            />
            <DbTablesSidebar
              hasActive={Boolean(ctrl.active)}
              schemas={ctrl.pgSchemas}
              selectedSchema={ctrl.selectedSchema}
              tables={ctrl.tables}
              filteredTables={ctrl.filteredTables}
              bind:tableFilter={ctrl.tableFilter}
              activeTable={ctrl.activeTable}
              loadingTables={ctrl.loadingTables}
              onSelectSchema={(s) => void ctrl.selectSchema(s)}
              onSelectTable={ctrl.selectTable}
            />
          </aside>
        {/snippet}

        {#snippet second()}
          <section
            class="db-main-pane"
            class:drop-active={ctrl.draggingSQL}
            data-file-drop-target
            aria-label="SQL editor and dump dropzone"
            ondragenter={ctrl.handleSQLDragEnter}
            ondragover={ctrl.handleSQLDragOver}
            ondragleave={ctrl.handleSQLDragLeave}
            ondrop={ctrl.handleSQLDrop}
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
                  bind:sql={ctrl.sql}
                  sqlSchema={ctrl.sqlSchema}
                  draggingSQL={ctrl.draggingSQL}
                  activeTable={ctrl.activeTable}
                  result={ctrl.result}
                  errorMsg={ctrl.errorMsg}
                  hasActive={Boolean(ctrl.active)}
                  isReadOnly={Boolean(ctrl.active?.readOnly)}
                  historyOpen={ctrl.historyOpen}
                  running={Boolean(ctrl.runningId)}
                  timeoutSec={ctrl.queryTimeoutSec}
                  onTimeoutChange={(sec) => (ctrl.queryTimeoutSec = sec)}
                  onRun={() => void ctrl.runQuery(0)}
                  onClear={() => (ctrl.sql = '')}
                  onOpenImport={() => (ctrl.importOpen = true)}
                  onToggleHistory={ctrl.toggleHistory}
                  onDismissError={() => (ctrl.errorMsg = '')}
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
      connId={ctrl.active?.id ?? ''}
      currentSql={ctrl.sql}
      onLoadSql={(sqlText, title) => {
        ctrl.sql = sqlText;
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
  connId={ctrl.active?.id ?? ''}
  table={ctrl.activeTable}
  onClose={() => (ddlModalOpen = false)}
  onLoadSql={(sql) => {
    ctrl.sql = sql;
    sqlEditorPaneRef?.focus();
    onLog('db', 'info', 'Loaded DDL preview into SQL editor');
  }}
  {onLog}
/>

<TableDdlDesignerModal
  open={ddlDesignerOpen}
  engine={ctrl.active?.engine ?? 'sqlite'}
  table=""
  onClose={() => (ddlDesignerOpen = false)}
  onLoadSql={(sql) => {
    ctrl.sql = sql;
    ddlDesignerOpen = false;
    sqlEditorPaneRef?.focus();
    onLog('db', 'info', 'Loaded DDL preview into SQL editor');
  }}
  {onLog}
/>

<DbImportDialog
  open={ctrl.importOpen}
  active={ctrl.active}
  tables={ctrl.tables}
  activeTable={ctrl.activeTable}
  onClose={() => (ctrl.importOpen = false)}
  onImported={(connId, table) =>
    ctrl.activeTable === table ? ctrl.loadTablePreview(connId, table, 0) : ctrl.selectTable(table)}
  {onLog}
/>

<DbQueryHistoryDialog
  open={ctrl.historyOpen}
  loading={ctrl.historyLoading}
  error={ctrl.historyErr}
  items={ctrl.historyItems}
  onClose={() => (ctrl.historyOpen = false)}
  onRestore={ctrl.restoreHistoryItem}
/>

<DbInsertRowDialog
  open={ctrl.insertOpen}
  active={ctrl.active}
  activeTable={ctrl.activeTable}
  tableCols={ctrl.tableCols}
  onClose={() => (ctrl.insertOpen = false)}
  onInserted={(connId, table) => ctrl.refreshGridAfterWrite(connId, table)}
  {onLog}
/>

<DbStreamExportDialog
  open={ctrl.streamExportOpen}
  active={ctrl.active}
  activeTable={ctrl.activeTable}
  resolveQuery={ctrl.resolveExportQuery}
  onClose={() => (ctrl.streamExportOpen = false)}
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
