<script lang="ts">
  import { onMount } from 'svelte';
  import RedisToolbarHeader from './redis/RedisToolbarHeader.svelte';
  import RedisKeysSidebar from './redis/RedisKeysSidebar.svelte';
  import RedisInspectorPane from './redis/RedisInspectorPane.svelte';
  import RedisStatsTab from './redis/RedisStatsTab.svelte';
  import RedisLuaPipelinePane from './redis/RedisLuaPipelinePane.svelte';
  import RedisMemoryTreePane from './redis/RedisMemoryTreePane.svelte';
  import RedisConnectionDialog from './redis/RedisConnectionDialog.svelte';
  import RedisSetKeyDialog from './redis/RedisSetKeyDialog.svelte';
  import RedisConfirmModals from './redis/RedisConfirmModals.svelte';
  import { RedisController } from './redis/redisController.svelte';
  import { UiSplitPane } from '../components/ui';
  import { redisApi } from '../modules/redis/api';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
    safeModeDefault?: boolean;
  }

  let { onLog, safeModeDefault = true }: Props = $props();
  const ctrl = new RedisController((source, level, message) => onLog(source, level, message));

  const hasPanePrimary = $derived(
    ctrl.mainPaneMode === 'explorer' &&
      (ctrl.inspectorTab === 'console' ||
        ctrl.inspectorTab === 'streams' ||
        ctrl.inspectorTab === 'pubsub' ||
        ctrl.inspectorTab === 'prob' ||
        (ctrl.inspectorTab === 'value' && Boolean(ctrl.detail))),
  );

  onMount(() => void ctrl.refresh(false));
</script>

<div class="workbench">
  <RedisToolbarHeader
    activeConn={ctrl.activeConn}
    {safeModeDefault}
    connMenuItems={ctrl.connMenuItems}
    errMsg={ctrl.errMsg}
    mainPaneMode={ctrl.mainPaneMode}
    onMainPaneModeChange={(mode) => (ctrl.mainPaneMode = mode)}
    activeDbIndex={ctrl.activeDbIndex}
    keyspaceDbs={ctrl.keyspaceDbs}
    onSelectDb={(dbIdx) => void ctrl.switchLogicalDB(dbIdx)}
    onNewKey={() => ctrl.openKeyEditor()}
    onDismissErr={() => (ctrl.errMsg = '')}
  />

  <div class="wb-body">
    <UiSplitPane
      storageKey="redisSplit"
      defaultSize={276}
      minFirst={210}
      maxFirst={420}
      minSecond={320}
      ariaLabel="Resize Redis sidebar"
    >
      {#snippet first()}
        <RedisKeysSidebar
          redisConns={ctrl.redisConns}
          connSelectItems={ctrl.connSelectItems}
          activeConn={ctrl.activeConn}
          selectedId={ctrl.selectedId}
          loadingConns={ctrl.loadingConns}
          pattern={ctrl.pattern}
          keyFilter={ctrl.keyFilter}
          keyTypeFilter={ctrl.keyTypeFilter}
          keys={ctrl.keys}
          nextCursorToken={ctrl.nextCursorToken}
          hasScanned={ctrl.hasScanned}
          scanning={ctrl.scanning}
          loadingMore={ctrl.loadingMore}
          detail={ctrl.detail}
          selectedKeys={ctrl.selectedKeys}
          {hasPanePrimary}
          onSelectConn={ctrl.selectConn}
          onNewConn={() => ctrl.openConnForm()}
          onEditConn={ctrl.openConnForm}
          onPatternChange={(v) => (ctrl.pattern = v)}
          onKeyFilterChange={(v) => (ctrl.keyFilter = v)}
          onKeyTypeFilterChange={(v) => (ctrl.keyTypeFilter = v)}
          onScan={ctrl.scan}
          onInspect={ctrl.inspect}
          onSelectedKeysChange={(next) => (ctrl.selectedKeys = next)}
          onRequestBulkDelete={(targets) => (ctrl.pendingBulkDeleteKeys = targets)}
        />
      {/snippet}
      {#snippet second()}
        <div class="wb-pane redis-pane-host">
          {#if ctrl.mainPaneMode === 'stats'}
            <RedisStatsTab
              conn={ctrl.activeConn}
              modules={ctrl.modules}
              onInspectKey={(k) => {
                ctrl.mainPaneMode = 'explorer';
                void ctrl.inspect(k);
              }}
              {onLog}
            />
          {:else if ctrl.mainPaneMode === 'lua'}
            <RedisLuaPipelinePane conn={ctrl.activeConn} onGuardMutation={ctrl.guardProdMutation} {onLog} />
          {:else if ctrl.mainPaneMode === 'memory'}
            <RedisMemoryTreePane conn={ctrl.activeConn} onGuardMutation={ctrl.guardProdMutation} {onLog} />
          {:else if ctrl.mainPaneMode === 'snapshots'}
            {#await import('./redis/RedisSnapshotPane.svelte') then mod}
              <mod.default
                connId={ctrl.selectedId}
                connEnv={ctrl.activeConn?.env ?? ''}
                connLabel={ctrl.activeConn?.label ?? ''}
                onGuardMutation={ctrl.guardProdMutation}
                {onLog}
              />
            {/await}
          {:else}
            <RedisInspectorPane
              inspectorTab={ctrl.inspectorTab}
              activeConn={ctrl.activeConn}
              selectedId={ctrl.selectedId}
              detail={ctrl.detail}
              inspecting={ctrl.inspecting}
              renameVal={ctrl.renameVal}
              ttlVal={ctrl.ttlVal}
              cliCmd={ctrl.cliCmd}
              cliOut={ctrl.cliOut}
              cliRunning={ctrl.cliRunning}
              cliHistory={ctrl.cliHistory}
              keyMenuItems={ctrl.keyMenuItems}
              onTabChange={(t) => (ctrl.inspectorTab = t)}
              onRefreshKey={ctrl.inspect}
              onCopy={(text, msg) => void ctrl.safeCopy(text, msg)}
              onClearCliOut={() => (ctrl.cliOut = '')}
              onRenameValChange={(v) => (ctrl.renameVal = v)}
              onTtlValChange={(v) => (ctrl.ttlVal = v)}
              onRename={ctrl.renameActiveKey}
              onUpdateTTL={ctrl.updateActiveTTL}
              onCliCmdChange={(v) => (ctrl.cliCmd = v)}
              onRunCli={ctrl.requestRunCli}
              onLoadServerInfo={ctrl.loadServerInfo}
              onLoadSlowLog={ctrl.loadSlowLog}
              onClearHistory={() => void ctrl.clearConsoleHistory()}
              onCliKeydown={ctrl.handleCliKeydown}
              onGuardMutation={ctrl.guardProdMutation}
              {onLog}
            />
          {/if}
        </div>
      {/snippet}
    </UiSplitPane>
  </div>
</div>

<RedisConnectionDialog
  open={ctrl.formOpen}
  editingConn={ctrl.editingConn}
  sshSelectItems={ctrl.sshSelectItems}
  folders={ctrl.folders}
  onClose={() => {
    ctrl.editingConn = null;
    ctrl.formOpen = false;
  }}
  onSaved={ctrl.handleSavedConn}
/>

<RedisSetKeyDialog
  open={ctrl.editKeyOpen && Boolean(ctrl.activeConn && !ctrl.activeConn.readOnly)}
  title={ctrl.editKeyName && ctrl.detail?.key === ctrl.editKeyName ? 'Edit key' : 'Set key'}
  keyName={ctrl.editKeyName}
  keyValue={ctrl.editKeyValue}
  keyTTL={ctrl.editKeyTTL}
  onKeyNameChange={(v) => (ctrl.editKeyName = v)}
  onKeyValueChange={(v) => (ctrl.editKeyValue = v)}
  onKeyTTLChange={(v) => (ctrl.editKeyTTL = v)}
  onClose={() => (ctrl.editKeyOpen = false)}
  onSave={ctrl.saveKeyEntry}
/>

<RedisConfirmModals
  deleteConnTarget={ctrl.deleteConnTarget}
  pendingCliConfirm={ctrl.pendingCliConfirm}
  pendingDeleteKey={ctrl.pendingDeleteKey}
  pendingBulkDeleteKeys={ctrl.pendingBulkDeleteKeys}
  bulkDeleteConn={ctrl.activeConn}
  pendingProdAction={ctrl.pendingProdAction}
  onCancelDeleteConn={() => (ctrl.deleteConnTarget = null)}
  onConfirmDeleteConn={ctrl.confirmDeleteConn}
  onCancelCliConfirm={() => (ctrl.pendingCliConfirm = null)}
  onConfirmCli={() => {
    const tgt = ctrl.pendingCliConfirm;
    ctrl.pendingCliConfirm = null;
    if (tgt) void ctrl.runCliCall(() => redisApi.redisExecConfirmed(tgt.conn.id, tgt.cmd, true), tgt.conn.id, tgt.cmd);
  }}
  onCancelDeleteKey={() => (ctrl.pendingDeleteKey = null)}
  onConfirmDeleteKey={ctrl.confirmDeleteSingleKey}
  onCancelBulkDelete={() => (ctrl.pendingBulkDeleteKeys = [])}
  onConfirmBulkDelete={ctrl.confirmBulkDelete}
  onCancelProdAction={() => (ctrl.pendingProdAction = null)}
  onConfirmProdAction={async () => {
    const fn = ctrl.pendingProdAction?.run;
    ctrl.pendingProdAction = null;
    await fn?.();
  }}
/>

<style>
  .redis-pane-host {
    height: 100%;
  }
</style>
