<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import PresetInspectModal from './PresetInspectModal.svelte';
  import RuntimeInstallModal from './RuntimeInstallModal.svelte';
  import RuntimesModal from './RuntimesModal.svelte';
  import ScheduledJobsModal from './ScheduledJobsModal.svelte';
  import ServicePresetModal from './ServicePresetModal.svelte';
  import type { ServicesController } from './servicesState.svelte';
  import { runtimeApi } from '../../lib/coreApi';
  import { servicesApi } from '../../modules/services/api';
  import type { PortOwner, ServiceStatus } from '../../lib/types';

  interface Props {
    ctrl: ServicesController;
    services: ServiceStatus[];
    runningServices: ServiceStatus[];
    runningCount: number;
    confirmStopAll: boolean;
    killTarget: { svcName: string; owner: PortOwner } | null;
    showScheduledJobsModal: boolean;
    showInspectModal: boolean;
    inspectTab: 'minio' | 'meili';
    onUpdate: (next: ServiceStatus[]) => void;
    onLog: (source: string, level: string, message: string) => void;
    onCloseStopAll: () => void;
    onClearKillTarget: () => void;
    onCloseScheduledJobs: () => void;
    onCloseInspect: () => void;
  }

  let {
    ctrl,
    services,
    runningServices,
    runningCount,
    confirmStopAll,
    killTarget,
    showScheduledJobsModal,
    showInspectModal,
    inspectTab,
    onUpdate,
    onLog,
    onCloseStopAll,
    onClearKillTarget,
    onCloseScheduledJobs,
    onCloseInspect,
  }: Props = $props();
</script>

<ConfirmModal
  open={confirmStopAll}
  title="Stop all running services?"
  message={`Stop ${runningCount} running service${runningCount === 1 ? '' : 's'}?`}
  detail={runningServices.map((s) => `${s.name}${s.activePort ? ` (:${s.activePort})` : ''}`).join('\n')}
  confirmLabel="Stop all"
  danger={true}
  busy={ctrl.busy === 'stop-all'}
  onCancel={() => {
    if (ctrl.busy !== 'stop-all') onCloseStopAll();
  }}
  onConfirm={async () => {
    const ok = await ctrl.act('stop-all', async () => {
      const next = await servicesApi.stopAllServices();
      onUpdate(next);
      return next;
    });
    if (ok) onCloseStopAll();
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
  onCancel={onClearKillTarget}
  onConfirm={() => {
    const tgt = killTarget;
    onClearKillTarget();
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

<ScheduledJobsModal open={showScheduledJobsModal} onClose={onCloseScheduledJobs} {onLog} />

<PresetInspectModal open={showInspectModal} initialTab={inspectTab} onClose={onCloseInspect} {onLog} />
