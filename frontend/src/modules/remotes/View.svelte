<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiDropdownMenu, UiEmptyState, UiSplitPane, UiToolbar, type UiMenuItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { SSHTunnelStatus } from '../../lib/types';
  import RemoteDetailPanel from './RemoteDetailPanel.svelte';
  import RemoteDialogs from './RemoteDialogs.svelte';
  import RemoteFormModal from './RemoteFormModal.svelte';
  import RemoteLogsDrawer from './RemoteLogsDrawer.svelte';
  import RemoteSidebar from './RemoteSidebar.svelte';
  import type { RemoteLogBatchEvent, RemoteLogEndedEvent } from './api';
  import { RemotesController } from './remotesController.svelte';

  let { ctx }: { ctx: ShellContext } = $props();

  const ctrl = new RemotesController({
    pushLog: (source, level, message) => ctx.pushLog(source, level, message),
  });

  const toolbarMenuItems = $derived<UiMenuItem[]>([
    {
      id: 'sync-workspaces',
      label: ctrl.syncing ? 'Syncing workspaces…' : 'Sync from workspaces',
      icon: 'download',
      disabled: ctrl.syncing,
      onSelect: () => void ctrl.syncWorkspaces(),
    },
    {
      id: 'refresh',
      label: 'Refresh',
      icon: 'refresh',
      disabled: ctrl.loading,
      onSelect: () => void ctrl.refresh(),
    },
  ]);

  let offTunnels: (() => void) | null = null;
  let offLogBatch: (() => void) | null = null;
  let offLogEnded: (() => void) | null = null;
  onMount(() => {
    void ctrl.refresh();
    if (coreApi.isDesktop()) {
      offTunnels = Events.On('ssh:tunnels-changed', (ev) => {
        if (Array.isArray(ev.data)) {
          ctrl.applyLiveTunnels(ev.data as SSHTunnelStatus[]);
        }
      });
      offLogBatch = Events.On('remotes:log-batch', (ev) => {
        if (ev.data && typeof ev.data === 'object') {
          ctrl.applyLogBatch(ev.data as RemoteLogBatchEvent);
        }
      });
      offLogEnded = Events.On('remotes:log-ended', (ev) => {
        if (ev.data && typeof ev.data === 'object') {
          ctrl.applyLogEnded(ev.data as RemoteLogEndedEvent);
        }
      });
    }
  });
  onDestroy(() => {
    offTunnels?.();
    offTunnels = null;
    offLogBatch?.();
    offLogBatch = null;
    offLogEnded?.();
    offLogEnded = null;
    void ctrl.stopLiveLogs();
  });
</script>

<div class="workbench">
  <UiToolbar title="Remotes">
    {#snippet meta()}
      <span class="muted">{ctrl.devboxes.length} devbox{ctrl.devboxes.length === 1 ? '' : 'es'}</span>
    {/snippet}
    {#snippet actions()}
      <UiButton
        size="sm"
        variant="ghost"
        icon="download"
        loading={ctrl.syncing}
        onclick={() => void ctrl.syncWorkspaces()}
      >
        Sync
      </UiButton>
      <UiButton
        size="sm"
        variant={ctrl.selected ? 'ghost' : 'primary'}
        icon="plus"
        onclick={() => {
          ctrl.editingBox = null;
          ctrl.formOpen = true;
        }}
      >
        New devbox
      </UiButton>
      <UiDropdownMenu
        align="end"
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        ariaLabel="More remotes actions"
        items={toolbarMenuItems}
      />
    {/snippet}
  </UiToolbar>

  {#if ctrl.bannerErr}
    <div class="inline-banner err" role="alert">
      <span class="rm-err-msg">{ctrl.bannerErr}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (ctrl.bannerErr = '')} />
    </div>
  {/if}

  <UiSplitPane
    storageKey="remotesSplit"
    defaultSize={260}
    minFirst={200}
    maxFirst={420}
    minSecond={320}
    ariaLabel="Resize remote devboxes sidebar"
    className="rm-split"
  >
    {#snippet first()}
      <RemoteSidebar
        devboxes={ctrl.filtered}
        totalCount={ctrl.devboxes.length}
        loading={ctrl.loading}
        filter={ctrl.filter}
        selectedId={ctrl.selectedId}
        trustMap={ctrl.trustMap}
        onFilterChange={(v) => (ctrl.filter = v)}
        onSelect={(id) => (ctrl.selectedId = id)}
        onEdit={(box) => {
          ctrl.editingBox = box;
          ctrl.formOpen = true;
        }}
        onDelete={(box) => (ctrl.deleteTarget = box)}
      />
    {/snippet}

    {#snippet second()}
      <section class="wb-pane rm-pane" aria-label="Remote devbox details">
        {#if ctrl.loadErr && ctrl.devboxes.length === 0}
          <UiEmptyState icon="alert-circle" title="Could not load remotes" description={ctrl.loadErr} centered>
            {#snippet action()}<UiButton size="sm" icon="refresh" onclick={() => void ctrl.refresh()}>
                Retry
              </UiButton>{/snippet}
          </UiEmptyState>
        {:else if !ctrl.selected}
          <UiEmptyState
            icon="server"
            title="No remote devboxes yet"
            description="Add an SSH devbox to check services, read logs, and run local tunnels."
            centered
          >
            {#snippet action()}
              <UiButton
                variant="primary"
                size="sm"
                icon="plus"
                onclick={() => {
                  ctrl.editingBox = null;
                  ctrl.formOpen = true;
                }}
              >
                New devbox
              </UiButton>
            {/snippet}
          </UiEmptyState>
        {:else}
          {const box = $derived(ctrl.selected)}
          <div class="rm-scroll">
            <RemoteDetailPanel
              devbox={box}
              trust={ctrl.trustMap[box.id] ?? null}
              computedSha={ctrl.shaMap[box.id] ?? ''}
              report={ctrl.reportMap[box.id] ?? null}
              checkingStatus={ctrl.checkingId === box.id}
              busyService={ctrl.busyService}
              validatingTunnels={ctrl.validatingId === box.id}
              startingTunnels={ctrl.startingTunnelsId === box.id}
              stoppingTunnels={ctrl.stoppingTunnelsId === box.id}
              activeTunnels={ctrl.activeTunnelsMap[box.id] ?? []}
              tunnelValidation={ctrl.tunnelMap[box.id] ?? null}
              onTrust={() => (ctrl.trustTarget = box)}
              onRevoke={() => (ctrl.revokeTarget = box)}
              onCheckStatus={() => void ctrl.checkStatus(box)}
              onEdit={() => {
                ctrl.editingBox = box;
                ctrl.formOpen = true;
              }}
              onDelete={() => (ctrl.deleteTarget = box)}
              onServiceAction={(svc, act) => ctrl.requestServiceAction(box, svc, act)}
              onViewLogs={(svc) => ctrl.openLogs(box, svc)}
              onValidateTunnels={() => ctrl.requestValidateTunnels(box)}
              onStartTunnels={() => ctrl.requestStartTunnels(box)}
              onStopTunnels={() => void ctrl.runStopTunnels(box)}
            />
          </div>
        {/if}
      </section>
    {/snippet}
  </UiSplitPane>
</div>

<RemoteFormModal
  open={ctrl.formOpen}
  editing={ctrl.editingBox}
  sshHosts={ctrl.sshHosts}
  saving={ctrl.saving}
  onSave={ctrl.handleSave}
  onClose={() => {
    ctrl.formOpen = false;
    ctrl.editingBox = null;
  }}
/>

<RemoteLogsDrawer
  open={ctrl.logsOpen}
  devboxName={ctrl.selected?.name ?? ''}
  service={ctrl.logsService}
  lines={ctrl.logsLines}
  loading={ctrl.logsLoading}
  streaming={ctrl.logsStreaming}
  streamBusy={ctrl.logsStreamBusy}
  error={ctrl.logsErr}
  result={ctrl.logsResult}
  onLinesChange={(n) => {
    ctrl.logsLines = n;
    if (ctrl.selected && ctrl.logsService) void ctrl.fetchLogs(ctrl.selected, ctrl.logsService, n);
  }}
  onRefresh={() =>
    ctrl.selected && ctrl.logsService && void ctrl.fetchLogs(ctrl.selected, ctrl.logsService, ctrl.logsLines)}
  onToggleLive={() => ctrl.selected && ctrl.logsService && void ctrl.toggleLiveLogs(ctrl.selected, ctrl.logsService)}
  onClose={ctrl.closeLogs}
  onLog={(lvl, msg) => ctx.pushLog('remotes', lvl, msg)}
/>

<RemoteDialogs
  trustTarget={ctrl.trustTarget}
  trustSha={ctrl.trustTarget ? (ctrl.shaMap[ctrl.trustTarget.id] ?? '') : ''}
  revokeTarget={ctrl.revokeTarget}
  deleteTarget={ctrl.deleteTarget}
  prodAction={ctrl.prodAction}
  prodTunnelTarget={ctrl.prodTunnelTarget}
  onCancelTrust={() => (ctrl.trustTarget = null)}
  onConfirmTrust={() => void ctrl.confirmTrust()}
  onCancelRevoke={() => (ctrl.revokeTarget = null)}
  onConfirmRevoke={() => void ctrl.confirmRevoke()}
  onCancelDelete={() => (ctrl.deleteTarget = null)}
  onConfirmDelete={() => void ctrl.confirmDelete()}
  onCancelProdAction={() => (ctrl.prodAction = null)}
  onConfirmProdAction={() => {
    const target = ctrl.prodAction;
    ctrl.prodAction = null;
    if (target) void ctrl.runServiceAction(target.box, target.service, target.action, true);
  }}
  onCancelProdTunnel={() => (ctrl.prodTunnelTarget = null)}
  onConfirmProdTunnel={() => {
    const target = ctrl.prodTunnelTarget;
    ctrl.prodTunnelTarget = null;
    if (!target) return;
    if (target.mode === 'start') void ctrl.runStartTunnels(target.box, true);
    else void ctrl.runValidateTunnels(target.box, true);
  }}
/>

<style>
  .rm-pane {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .rm-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .rm-err-msg {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
