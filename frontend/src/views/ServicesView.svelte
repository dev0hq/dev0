<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import type { UiMenuItem } from '../components/ui';
  import PhpIniPanel from './services/PhpIniPanel.svelte';
  import PhpPoolsStrip from './services/PhpPoolsStrip.svelte';
  import PresetInspectModal from './services/PresetInspectModal.svelte';
  import RuntimeInstallModal from './services/RuntimeInstallModal.svelte';
  import RuntimesModal from './services/RuntimesModal.svelte';
  import ScheduledJobsModal from './services/ScheduledJobsModal.svelte';
  import ServicePresetModal from './services/ServicePresetModal.svelte';
  import ServicesToolbar from './services/ServicesToolbar.svelte';
  import ServiceTable from './services/ServiceTable.svelte';
  import { ServicesController } from './services/servicesState.svelte';
  import { runtimeApi } from '../lib/coreApi';
  import { servicesApi } from '../modules/services/api';
  import type { PortOwner, ServiceStatus } from '../lib/types';

  interface Props {
    services: ServiceStatus[];
    bindAddress: string;
    tld: string;
    safeMode: boolean;
    activePhp?: string;
    mailpitUnread: number;
    onOpenMailpit: () => void;
    onUpdate: (next: ServiceStatus[]) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    services,
    bindAddress,
    tld,
    safeMode: _safeMode,
    activePhp = '',
    mailpitUnread,
    onOpenMailpit,
    onUpdate,
    onLog,
  }: Props = $props();

  const ctrl = new ServicesController({
    getServices: () => services,
    onUpdate: (next) => onUpdate(next),
    onLog: (source, level, message) => onLog(source, level, message),
  });

  let svcQuery = $state('');
  let killTarget = $state<{ svcName: string; owner: PortOwner } | null>(null);
  let confirmStopAll = $state(false);
  let showScheduledJobsModal = $state(false);
  let showInspectModal = $state(false);
  let inspectTab = $state<'minio' | 'meili'>('minio');

  const runningServices = $derived(services.filter((s) => s.status === 'running'));
  const runningCount = $derived(runningServices.length);
  const conflictCount = $derived(services.filter((s) => s.status === 'conflict').length);
  const installedServices = $derived(services.filter((s) => s.status !== 'missing' && s.binaryPath !== ''));
  const allInstalledRunning = $derived(
    installedServices.length > 0 && installedServices.every((s) => s.status === 'running'),
  );
  const hasApache = $derived(services.some((s) => s.id === 'apache'));
  const hasInspectablePreset = $derived(services.some((s) => s.id === 'minio' || s.id === 'meilisearch'));
  const phpLabel = $derived(activePhp || (ctrl.phpVersions.length > 0 ? ctrl.phpVersions[0].version : ''));
  const filteredServices = $derived.by(() => {
    const q = svcQuery.trim().toLowerCase();
    if (!q) return services;
    return services.filter(
      (s) =>
        s.name.toLowerCase().includes(q) ||
        s.id.toLowerCase().includes(q) ||
        s.category.toLowerCase().includes(q) ||
        s.status.toLowerCase().includes(q),
    );
  });

  const moreMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'scan',
        label: ctrl.busy === 'scan' ? 'Scanning…' : 'Scan installed',
        icon: 'search',
        disabled: ctrl.busy !== '',
        onSelect: ctrl.scanInstalled,
      },
      {
        id: 'reload',
        label: ctrl.busy === 'reload' ? 'Reloading…' : 'Reload manifests',
        icon: 'refresh',
        disabled: ctrl.busy !== '',
        onSelect: () => {
          void ctrl.act(
            'reload',
            async () => {
              const next = await servicesApi.reloadManifests();
              onUpdate(next);
              onLog('services', 'ok', `Reloaded ${next.length} service manifests`);
              return next;
            },
            { refreshPorts: true },
          );
        },
      },
    ];
    if (!hasApache) {
      items.push({
        id: 'apache',
        label: 'Add Apache',
        icon: 'plus',
        disabled: ctrl.busy !== '',
        onSelect: () => {
          void ctrl.act(
            'apache',
            async () => {
              const next = await runtimeApi.installApachePreset(8080);
              onUpdate(next);
              return next;
            },
            { refreshPorts: true },
          );
        },
      });
    }
    items.push(
      { kind: 'separator', id: 'sep-mail' },
      {
        id: 'mailpit',
        label: mailpitUnread > 0 ? `Mailpit (${mailpitUnread})` : 'Mailpit',
        icon: 'mail',
        onSelect: onOpenMailpit,
      },
    );
    if (runningCount > 0 && !allInstalledRunning) {
      items.push(
        { kind: 'separator', id: 'sep-stop' },
        {
          id: 'stop-all',
          label: 'Stop all running',
          icon: 'stop',
          danger: true,
          disabled: ctrl.busy !== '',
          onSelect: () => (confirmStopAll = true),
        },
      );
    }
    return items;
  });

  function badgeClass(status: string): string {
    if (status === 'running') return 'ok';
    if (status === 'conflict' || status === 'error') return 'red';
    if (status === 'missing') return 'warn';
    return 'off';
  }

  function handleWindowClick(e: MouseEvent) {
    if (!ctrl.portEditId) return;
    const t = e.target as HTMLElement | null;
    if (!t?.closest('.port-cell') && !t?.closest('.port-popover-inner')) {
      ctrl.portEditId = '';
    }
  }

  onMount(() => {
    void ctrl.refreshExtras(false);
    void ctrl.refreshPHPPools();
  });
</script>

<svelte:window onclick={handleWindowClick} />

<div class="workbench">
  <ServicesToolbar
    {bindAddress}
    {tld}
    {runningCount}
    {conflictCount}
    {phpLabel}
    {mailpitUnread}
    busy={ctrl.busy}
    {hasInspectablePreset}
    showPHPPanel={ctrl.showPHPPanel}
    {allInstalledRunning}
    installedCount={installedServices.length}
    {moreMenuItems}
    {onOpenMailpit}
    onOpenPresetModal={ctrl.openPresetModal}
    onOpenRuntimesModal={() => ctrl.openRuntimesModal('node')}
    onOpenJobsModal={() => (showScheduledJobsModal = true)}
    onOpenInspectModal={() => {
      inspectTab = services.some((s) => s.id === 'minio') ? 'minio' : 'meili';
      showInspectModal = true;
    }}
    onTogglePHPPanel={() => void ctrl.togglePHPPanel()}
    onStopAll={() => (confirmStopAll = true)}
    onStartAll={() =>
      void ctrl.act('start-all', async () => {
        const next = await servicesApi.startAllServices();
        onUpdate(next);
        return next;
      })}
  />

  <div class="wb-body">
    <div class="svc-filter-bar">
      <div class="search-wrap">
        <span class="search-ico" aria-hidden="true"><Icon name="search" size={13} /></span>
        <input
          class="ui-input svc-search"
          type="search"
          aria-label="Filter services"
          placeholder="Filter services…"
          bind:value={svcQuery}
        />
      </div>
      {#if svcQuery}
        <button class="btn-icon sm" type="button" aria-label="Clear filter" onclick={() => (svcQuery = '')}>
          <Icon name="close" size={12} />
        </button>
      {/if}
      <span class="mono muted filter-count">{filteredServices.length} / {services.length}</span>
    </div>

    <div class="svc-scroll">
      <ServiceTable
        services={filteredServices}
        portOwners={ctrl.portOwners}
        portEditId={ctrl.portEditId}
        portEditVal={ctrl.portEditVal}
        busy={ctrl.busy}
        loading={ctrl.initialLoading || (ctrl.busy === 'scan' && services.length === 0)}
        {badgeClass}
        onOpenPortEdit={(svc) => {
          ctrl.portEditId = svc.id;
          ctrl.portEditVal = String(svc.activePort || svc.ports[0] || '');
        }}
        onClosePortEdit={() => (ctrl.portEditId = '')}
        onPortValChange={(v) => (ctrl.portEditVal = v)}
        onSavePort={ctrl.savePort}
        onAssignFreePort={ctrl.assignFreePort}
        onRequestKill={(svcName, owner) => (killTarget = { svcName, owner })}
        onSetBinary={(id, binaryPath) =>
          ctrl.act(`bin-${id}`, async () => {
            const next = await servicesApi.setServiceBinary(id, binaryPath);
            onUpdate(next);
            return next;
          })}
        onStart={(id) =>
          ctrl.act(`start-${id}`, async () => {
            const next = await servicesApi.startService(id);
            ctrl.applySingleService(next);
            return next;
          })}
        onStop={(id) => ctrl.act(`stop-${id}`, () => servicesApi.stopService(id), { refreshServices: true })}
        onRestart={(id) =>
          ctrl.act(`restart-${id}`, async () => {
            const next = await servicesApi.restartService(id);
            ctrl.applySingleService(next);
            return next;
          })}
        onOpenInstall={ctrl.openInstall}
        {onOpenMailpit}
        onScan={ctrl.scanInstalled}
        {onLog}
      />

      <PhpPoolsStrip
        phpPools={ctrl.phpPools}
        busy={ctrl.busy}
        onSyncPools={() => void ctrl.syncSitePools()}
        onTogglePool={(pool) => void ctrl.togglePHPPool(pool)}
      />

      {#if ctrl.showPHPPanel}
        <PhpIniPanel
          phpVersions={ctrl.phpVersions}
          selectedPHPDir={ctrl.selectedPHPDir}
          iniState={ctrl.iniState}
          iniLoading={ctrl.iniLoading}
          iniError={ctrl.iniError}
          iniDirtyCount={ctrl.iniDirtyCount}
          extDraft={ctrl.extDraft}
          dirDraft={ctrl.dirDraft}
          busy={ctrl.busy}
          onSelectDir={ctrl.requestSelectPHPDir}
          onSwitchActive={ctrl.switchGlobalPHP}
          onSaveIni={() => ctrl.saveIni(false)}
          onSaveAndRestart={() => ctrl.saveIni(true)}
          onExtChange={(name, val) => (ctrl.extDraft = { ...ctrl.extDraft, [name]: val })}
          onDirChange={(key, val) => (ctrl.dirDraft = { ...ctrl.dirDraft, [key]: val })}
        />
      {/if}
    </div>
  </div>
</div>

<ConfirmModal
  open={confirmStopAll}
  title="Stop all running services?"
  message={`Stop ${runningCount} running service${runningCount === 1 ? '' : 's'}?`}
  detail={runningServices.map((s) => `${s.name}${s.activePort ? ` (:${s.activePort})` : ''}`).join('\n')}
  confirmLabel="Stop all"
  danger={true}
  busy={ctrl.busy === 'stop-all'}
  onCancel={() => {
    if (ctrl.busy !== 'stop-all') confirmStopAll = false;
  }}
  onConfirm={async () => {
    const ok = await ctrl.act('stop-all', async () => {
      const next = await servicesApi.stopAllServices();
      onUpdate(next);
      return next;
    });
    if (ok) confirmStopAll = false;
  }}
/>

<ConfirmModal
  open={ctrl.pendingPHPDir !== null}
  title="Discard unsaved php.ini changes?"
  message={`Switching PHP versions will discard ${ctrl.iniDirtyCount} unsaved change${ctrl.iniDirtyCount === 1 ? '' : 's'}.`}
  confirmLabel="Discard & switch"
  danger={true}
  onCancel={() => (ctrl.pendingPHPDir = null)}
  onConfirm={() => {
    const nextDir = ctrl.pendingPHPDir;
    ctrl.pendingPHPDir = null;
    if (nextDir) void ctrl.loadIni(nextDir);
  }}
/>

<ConfirmModal
  open={killTarget !== null}
  title="Stop blocking process?"
  message={`Terminate ${killTarget?.owner.processName ?? ''} (PID ${killTarget?.owner.pid ?? 0}) occupying port ${killTarget?.owner.port ?? 0} for ${killTarget?.svcName ?? ''}?`}
  confirmLabel="Stop PID"
  danger={true}
  onCancel={() => (killTarget = null)}
  onConfirm={() => {
    const tgt = killTarget;
    killTarget = null;
    if (tgt) {
      void ctrl.act(
        `kill-${tgt.owner.pid}`,
        () => runtimeApi.killPortOwner(tgt.owner.port, tgt.owner.pid, tgt.owner.processName),
        { refreshServices: true, refreshPorts: true },
      );
    }
  }}
/>

<RuntimeInstallModal
  service={ctrl.installSvc}
  installURL={ctrl.installURL}
  installSHA={ctrl.installSHA}
  installPage={ctrl.installPage}
  installBusy={ctrl.installBusy}
  installPhase={ctrl.installPhase}
  urlValid={ctrl.installURLValid}
  shaValid={ctrl.installSHAValid}
  onURLChange={(v) => (ctrl.installURL = v)}
  onSHAChange={(v) => (ctrl.installSHA = v)}
  onResolveLatest={ctrl.resolveLatest}
  onInstall={ctrl.runInstall}
  onClose={ctrl.closeInstall}
/>

<ServicePresetModal
  open={ctrl.showPresetModal}
  presets={ctrl.presets}
  installedIds={services.map((s) => s.id)}
  loading={ctrl.presetsLoading}
  installingId={ctrl.presetInstallingId}
  error={ctrl.presetError}
  onInstall={ctrl.installPreset}
  onRetry={ctrl.loadPresets}
  onClose={ctrl.closePresetModal}
/>

<RuntimesModal
  open={ctrl.showRuntimesModal}
  nodeVersions={ctrl.nodeVersions}
  composerStatus={ctrl.composerStatus}
  phpVersions={ctrl.phpVersions}
  selectedPHPDir={ctrl.rtPHPDir || ctrl.selectedPHPDir}
  phpABI={ctrl.phpABI}
  phpDLLs={ctrl.phpDLLs}
  nodeLoading={ctrl.nodeRuntimesLoading}
  phpLoading={ctrl.phpRuntimesLoading}
  busy={ctrl.runtimesBusy}
  nodeError={ctrl.nodeRuntimesError}
  phpError={ctrl.phpRuntimesError}
  initialTab={ctrl.runtimesTab}
  onSelectPHPDir={(dir) => {
    void ctrl.refreshPHPRuntimes(dir);
  }}
  onRefreshNode={() => {
    void ctrl.refreshNodeRuntimes();
  }}
  onInstallComposer={(sha) => {
    void ctrl.handleInstallComposer(sha);
  }}
  onRefreshPHP={() => {
    void ctrl.refreshPHPRuntimes();
  }}
  onInstallDLL={(dir, src, enable) => {
    void ctrl.handleInstallDLL(dir, src, enable);
  }}
  onClose={ctrl.closeRuntimesModal}
/>

<ScheduledJobsModal open={showScheduledJobsModal} onClose={() => (showScheduledJobsModal = false)} {onLog} />

<PresetInspectModal
  open={showInspectModal}
  initialTab={inspectTab}
  onClose={() => (showInspectModal = false)}
  {onLog}
/>

<style>
  .svc-filter-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    flex: 1;
    max-width: 340px;
    min-width: 0;
  }
  .search-ico {
    position: absolute;
    left: 9px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .svc-search {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 10px 0 28px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .filter-count {
    margin-left: auto;
    font-size: 0.8571rem;
    flex: none;
  }
  .svc-scroll {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
  }
</style>
