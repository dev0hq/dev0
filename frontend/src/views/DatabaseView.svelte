<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import DbConnectionsPanel from './database/DbConnectionsPanel.svelte';
  import { DbController } from './database/dbController.svelte';
  import DbDialogsHost from './database/DbDialogsHost.svelte';
  import DbQuickJumpDialog from './database/DbQuickJumpDialog.svelte';
  import type { QueryResultTabId } from './database/DbQueryWorkspace.svelte';
  import DbSqlActivityLog from './database/DbSqlActivityLog.svelte';
  import { buildDbToolbarMenuItems } from './database/dbToolbarMenu';
  import DbWorkspaceHost from './database/DbWorkspaceHost.svelte';
  import DbWorkspaceTabs from './database/DbWorkspaceTabs.svelte';
  import SavedQueriesPanel from './database/SavedQueriesPanel.svelte';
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
  let workspaceHostRef: DbWorkspaceHost | undefined = $state();
  let queryResultTab = $state<QueryResultTabId>('results');
  let savedQueriesOpen = $state(false);
  let ddlModalOpen = $state(false);
  let ddlDesignerOpen = $state(false);
  let quickJumpOpen = $state(false);
  let dbDriverPlugins = $state<PluginInfo[]>([]);
  let pluginDbOpen = $state(false);

  const ctrl = new DbController({
    onLog: (source, level, message) => onLog(source, level, message),
    getIsPopout: () => isPopout,
    getInitialTargetId: () => initialTargetId,
    focusEditor: () => workspaceHostRef?.focusQueryEditor(),
  });

  function openDdlView() {
    if (!ctrl.conn.active) return;
    if (ctrl.conn.activeTable) ddlModalOpen = true;
    else ddlDesignerOpen = true;
  }

  const activeSshMeta = $derived.by(() => {
    const sshId = ctrl.conn.active?.sshHostId;
    if (!sshId) return null;
    const host = ctrl.conn.sshHosts.find((s) => s.id === sshId);
    return host?.label ? `via SSH: ${host.label}` : 'via SSH';
  });

  const dbToolbarMenuItems = $derived<UiMenuItem[]>(
    buildDbToolbarMenuItems({
      active: ctrl.conn.active,
      activeTable: ctrl.conn.activeTable,
      importingSQL: ctrl.ops.importingSQL,
      dumping: ctrl.ops.dumping,
      pluginCount: dbDriverPlugins.length,
      pluginDbOpen,
      onNewConn: () => {
        if (ctrl.conn.editingId) ctrl.conn.cancelEditConn();
        ctrl.conn.formOpen = true;
      },
      onNewDatabase: () => ctrl.openCreateDbDialog(),
      onNewTable: () => ctrl.openTableDesigner('', 'create'),
      onOpenDdl: openDdlView,
      onOpenDesigner: () => (ddlDesignerOpen = true),
      onTogglePluginDb: () => (pluginDbOpen = !pluginDbOpen),
      onExportSQL: ctrl.openTransferDialog,
      onImportSQL: () => void ctrl.ops.importSQLPicker(),
      onSnapshot: () => void ctrl.ops.snapshot(),
      onRefresh: () => void ctrl.conn.refresh(true),
    }),
  );

  function handleWindowKeydown(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'p') {
      e.preventDefault();
      quickJumpOpen = true;
      return;
    }
    if (
      e.key === 'Escape' &&
      !ctrl.edit.insertOpen &&
      !ctrl.ops.streamExportOpen &&
      !ctrl.createDbOpen &&
      !ctrl.transferOpen &&
      !ctrl.conn.deleteConnTarget &&
      !ctrl.dropDbTarget &&
      !ctrl.maintTarget &&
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
      .then((list) => (dbDriverPlugins = list))
      .catch(() => (dbDriverPlugins = []));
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
            activeSshMeta,
          ]}
        />
      {:else}
        <span class="muted">No connection</span>
      {/if}
      <UiSafeModeBadge enabled={safeModeDefault} />
    {/snippet}
    {#snippet actions()}
      <UiButton
        variant="icon"
        icon="search"
        title="Quick jump (Ctrl+P)"
        ariaLabel="Quick jump"
        onclick={() => (quickJumpOpen = true)}
      />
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
      {#if ctrl.query.runningId}
        <UiButton size="sm" icon="stop" onclick={ctrl.query.cancelInFlightQuery}>Cancel</UiButton>
      {:else}
        <UiButton
          variant="primary"
          size="sm"
          icon="play"
          disabled={!ctrl.conn.active || !ctrl.query.sql.trim()}
          title="Run query (Ctrl+Enter)"
          onclick={() => {
            ctrl.workspaceTab = 'query';
            queryResultTab = 'results';
            void ctrl.query.runQuery(0);
          }}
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
        maxFirst={420}
        minSecond={400}
        ariaLabel="Resize database sidebar"
      >
        {#snippet first()}
          <aside class="wb-sidebar db-sidebar">
            <DbConnectionsPanel
              sqlConns={ctrl.conn.sqlConns}
              sshHosts={ctrl.conn.sshHosts}
              engines={ctrl.conn.engines}
              pluginDrivers={dbDriverPlugins}
              unifiedSources={ctrl.conn.unifiedSources}
              selectedId={ctrl.conn.selectedId}
              activeDatabase={ctrl.conn.activeDatabase}
              serverDatabasesByConn={ctrl.conn.serverDatabasesByConn}
              expandedConns={ctrl.conn.expandedConns}
              loadingDbsByConn={ctrl.conn.loadingDbsByConn}
              pinnedDatabases={ctrl.conn.pinnedDatabases}
              showSystemDbs={ctrl.conn.showSystemDbs}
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
              onOpenPluginDb={() => (pluginDbOpen = true)}
              onAdoptUnifiedSource={ctrl.conn.adoptUnifiedSource}
              onToggleExpandConn={(id) => void ctrl.conn.toggleExpandConn(id)}
              onSelectDatabase={(cid, db) => void ctrl.conn.selectDatabase(cid, db)}
              onTogglePinDatabase={ctrl.conn.togglePinDatabase}
              onToggleShowSystemDbs={ctrl.conn.toggleShowSystemDbs}
              onNewDatabase={ctrl.openCreateDbDialog}
              onDropDatabase={ctrl.requestDropDatabase}
              connGroupMode={ctrl.conn.connGroupMode}
              collapsedGroups={ctrl.conn.collapsedGroups}
              existingFolders={ctrl.conn.existingFolders}
              onSetConnGroupMode={ctrl.conn.setConnGroupMode}
              onToggleGroupCollapse={ctrl.conn.toggleGroupCollapse}
              onTestConnDraft={ctrl.conn.testConnDraft}
              onSshHostCreated={ctrl.conn.handleSshHostCreated}
            />
          </aside>
        {/snippet}

        {#snippet second()}
          <section
            class="db-main-pane"
            class:drop-active={ctrl.ops.draggingSQL}
            data-file-drop-target
            aria-label="Database workbench and dump dropzone"
            ondragenter={ctrl.ops.handleSQLDragEnter}
            ondragover={ctrl.ops.handleSQLDragOver}
            ondragleave={ctrl.ops.handleSQLDragLeave}
            ondrop={ctrl.ops.handleSQLDrop}
          >
            <DbWorkspaceTabs
              value={ctrl.workspaceTab}
              onValueChange={ctrl.handleWorkspaceTabChange}
              hasActive={Boolean(ctrl.conn.active)}
              activeDatabase={ctrl.conn.activeDatabase}
              activeTable={ctrl.conn.activeTable}
              objectCount={ctrl.conn.objects.length}
              rowCount={ctrl.query.activeResultSet?.rowCount}
              erTableCount={ctrl.ops.erDiagram?.tables.length}
              backupCount={ctrl.ops.backups.length}
              sqlLogCount={ctrl.activityLog.count}
              sqlLogOpen={ctrl.sqlLogOpen}
              onToggleSqlLog={ctrl.toggleSqlLog}
            />

            <DbWorkspaceHost bind:this={workspaceHostRef} {ctrl} bind:queryResultTab onOpenDdl={openDdlView} {onLog} />

            <DbSqlActivityLog
              entries={ctrl.activityLog.entries}
              open={ctrl.sqlLogOpen}
              onToggleOpen={ctrl.toggleSqlLog}
              onClear={ctrl.activityLog.clear}
              onOpenInQuery={(sql) => ctrl.openSqlInQueryTab(sql)}
            />
          </section>
        {/snippet}
      </UiSplitPane>
    </div>
    <SavedQueriesPanel
      open={savedQueriesOpen}
      connId={ctrl.conn.active?.id ?? ''}
      currentSql={ctrl.query.sql}
      onLoadSql={(sqlText, title) => {
        ctrl.openSqlInQueryTab(sqlText, title);
        onLog('db', 'info', `Loaded saved query "${title}"`);
      }}
      onClose={() => (savedQueriesOpen = false)}
      {onLog}
    />
  </div>
</div>

<DbDialogsHost
  {ctrl}
  {ddlModalOpen}
  {ddlDesignerOpen}
  onCloseDdlModal={() => (ddlModalOpen = false)}
  onCloseDdlDesigner={() => (ddlDesignerOpen = false)}
  onLoadSql={(sql, closeDesigner) => {
    ctrl.openSqlInQueryTab(sql, 'ddl.sql');
    if (closeDesigner) ddlDesignerOpen = false;
    onLog('db', 'info', 'Loaded DDL preview into SQL editor');
  }}
  {onLog}
/>

<DbQuickJumpDialog
  open={quickJumpOpen}
  onClose={() => (quickJumpOpen = false)}
  onJump={(hit) => void ctrl.jumpToCatalogHit(hit)}
/>

<style>
  .db-plugin-drawer-wrap {
    padding: 8px 12px 0;
  }
  .banner-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  .db-wb-row,
  .db-split-wrap {
    display: flex;
    flex-direction: row;
    min-width: 0;
    min-height: 0;
    flex: 1;
  }
  .db-sidebar,
  .db-main-pane {
    height: 100%;
    min-width: 0;
    min-height: 0;
  }
  .db-main-pane {
    display: flex;
    flex-direction: column;
    flex: 1;
    overflow: hidden;
  }
  .db-main-pane.drop-active {
    outline: 2px dashed var(--accent);
    outline-offset: -2px;
  }
</style>
