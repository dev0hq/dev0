<script lang="ts">
  import { UiEmptyState } from '../../components/ui';
  import type { WorkspaceActionResult, WorkspaceDoctorReport, WorkspaceInspection, WorkspaceVaultStatus } from './api';
  import WorkspaceOverlaysPanel from './WorkspaceOverlaysPanel.svelte';
  import WorkspacesActionCard from './WorkspacesActionCard.svelte';
  import WorkspacesDetailCard from './WorkspacesDetailCard.svelte';
  import WorkspacesDoctorSection from './WorkspacesDoctorSection.svelte';

  interface Props {
    inspection: WorkspaceInspection | null;
    vaultStatus: WorkspaceVaultStatus | null;
    doctor: WorkspaceDoctorReport | null;
    actionResult: WorkspaceActionResult | null;
    errMsg: string;
    isActive: boolean;
    hasOtherActive: boolean;
    busyAction: string;
    onLifecycle: (action: 'up' | 'down' | 'switch') => void;
    onConfirm: (action: 'trust' | 'revoke' | 'migrate') => void;
    onDoctor: () => void;
    onGenerateLock: (portable?: boolean) => void;
    onOpenVault: () => void;
    onOverlaysApplied: (path: string) => void;
    onDismissResult: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    inspection,
    vaultStatus,
    doctor,
    actionResult,
    errMsg,
    isActive,
    hasOtherActive,
    busyAction,
    onLifecycle,
    onConfirm,
    onDoctor,
    onGenerateLock,
    onOpenVault,
    onOverlaysApplied,
    onDismissResult,
    onLog,
  }: Props = $props();
</script>

<div class="ws-pane">
  {#if !inspection}
    <UiEmptyState
      icon={errMsg ? 'alert-circle' : 'layers'}
      title={errMsg ? 'Could not inspect workspace' : 'Select a workspace'}
      description={errMsg
        ? 'Check the directory path and permissions, then retry.'
        : 'Pick a local site from the rail or browse to a folder containing .dev0.json v10.'}
      centered={true}
    />
  {:else}
    <WorkspacesDetailCard
      {inspection}
      {vaultStatus}
      {isActive}
      {hasOtherActive}
      {busyAction}
      {onLifecycle}
      {onConfirm}
      {onDoctor}
      {onGenerateLock}
      {onOpenVault}
    />

    {#if inspection.path}
      <WorkspaceOverlaysPanel
        projectDir={inspection.path}
        manifestSha={inspection.manifestSha256}
        onApplied={() => {
          if (inspection?.path) onOverlaysApplied(inspection.path);
        }}
        {onLog}
      />
    {/if}

    {#if actionResult}
      <WorkspacesActionCard result={actionResult} onDismiss={onDismissResult} />
    {/if}

    {#if doctor}
      <WorkspacesDoctorSection {doctor} />
    {/if}
  {/if}
</div>

<style>
  .ws-pane {
    height: 100%;
    overflow: auto;
    display: flex;
    flex-direction: column;
  }
</style>
