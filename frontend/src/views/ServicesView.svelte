<script lang="ts">
  import { onMount } from 'svelte';
  import type { UiMenuItem } from '../components/ui';
  import PhpIniPanel from './services/PhpIniPanel.svelte';
  import PhpPoolsStrip from './services/PhpPoolsStrip.svelte';
  import ServicesModalsHost from './services/ServicesModalsHost.svelte';
  import ServicesToolbar from './services/ServicesToolbar.svelte';
  import ServiceTable from './services/ServiceTable.svelte';
  import StackTopologyPane from './services/StackTopologyPane.svelte';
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
  let viewMode = $state<'table' | 'topology'>('table');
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
        id: 'jobs',
        label: 'Scheduled Jobs',
        icon: 'clock',
        onSelect: () => (showScheduledJobsModal = true),
      },
      {
        id: 'php-ini',
        label: ctrl.showPHPPanel ? 'Hide PHP ini' : 'PHP ini',
        icon: 'sliders',
        onSelect: () => void ctrl.togglePHPPanel(),
      },
    ];
    if (hasInspectablePreset) {
      items.push({
        id: 'inspect',
        label: 'Inspect presets',
        icon: 'search',
        onSelect: () => {
          inspectTab = services.some((s) => s.id === 'minio') ? 'minio' : 'meili';
          showInspectModal = true;
        },
      });
    }
    items.push(
      { kind: 'separator', id: 'sep-scan' },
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
    );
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
    {svcQuery}
    filteredCount={filteredServices.length}
    totalCount={services.length}
    busy={ctrl.busy}
    {allInstalledRunning}
    installedCount={installedServices.length}
    {moreMenuItems}
    {viewMode}
    onViewModeChange={(m) => (viewMode = m)}
    onQueryChange={(v) => (svcQuery = v)}
    {onOpenMailpit}
    onOpenPresetModal={ctrl.openPresetModal}
    onOpenRuntimesModal={() => ctrl.openRuntimesModal('node')}
    onStopAll={() => (confirmStopAll = true)}
    onStartAll={() =>
      void ctrl.act('start-all', async () => {
        const next = await servicesApi.startAllServices();
        onUpdate(next);
        return next;
      })}
  />

  <div class="wb-body">
    {#if viewMode === 'topology'}
      <StackTopologyPane {onLog} />
    {:else}
      <div class="svc-scroll">
        <ServiceTable
          services={filteredServices}
          filterQuery={svcQuery}
          portOwners={ctrl.portOwners}
          portEditId={ctrl.portEditId}
          portEditVal={ctrl.portEditVal}
          busy={ctrl.busy}
          loading={ctrl.initialLoading || (ctrl.busy === 'scan' && services.length === 0)}
          {badgeClass}
          onClearFilter={() => (svcQuery = '')}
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
          onSetPoolWorkers={(ver, workers) => void ctrl.setPoolWorkers(ver, workers)}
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
    {/if}
  </div>
</div>

<ServicesModalsHost
  {ctrl}
  {services}
  {runningServices}
  {runningCount}
  {confirmStopAll}
  {killTarget}
  {showScheduledJobsModal}
  {showInspectModal}
  {inspectTab}
  {onUpdate}
  {onLog}
  onCloseStopAll={() => (confirmStopAll = false)}
  onClearKillTarget={() => (killTarget = null)}
  onCloseScheduledJobs={() => (showScheduledJobsModal = false)}
  onCloseInspect={() => (showInspectModal = false)}
/>

<style>
  .svc-scroll {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
  }
</style>
