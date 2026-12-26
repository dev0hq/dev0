<script lang="ts">
  import WorkspaceBundleDialog from './WorkspaceBundleDialog.svelte';
  import WorkspacesConfirmDialog from './WorkspacesConfirmDialog.svelte';
  import WorkspacesVaultModal from './WorkspacesVaultModal.svelte';
  import type { WorkspaceInspection, WorkspaceVaultStatus } from './api';

  interface Props {
    confirmAction: 'trust' | 'revoke' | 'migrate' | null;
    inspection: WorkspaceInspection | null;
    trustHookEntries: [string, string][];
    bundleModalOpen: boolean;
    vaultModalOpen: boolean;
    projectDir: string;
    vaultStatus: WorkspaceVaultStatus | null;
    onCloseConfirm: () => void;
    onConfirm: () => void;
    onCloseBundle: () => void;
    onCloseVault: () => void;
    onVaultCompleted: (
      action: 'seal' | 'unseal' | 'rotate' | 'lock' | 'delete-key',
      res: { secretCount: number },
    ) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    confirmAction,
    inspection,
    trustHookEntries,
    bundleModalOpen,
    vaultModalOpen,
    projectDir,
    vaultStatus,
    onCloseConfirm,
    onConfirm,
    onCloseBundle,
    onCloseVault,
    onVaultCompleted,
    onLog,
  }: Props = $props();
</script>

<WorkspacesConfirmDialog action={confirmAction} {inspection} {trustHookEntries} onClose={onCloseConfirm} {onConfirm} />

<WorkspaceBundleDialog
  open={bundleModalOpen}
  projectDir={inspection?.path ?? projectDir}
  workspaceName={inspection?.manifest?.name ?? ''}
  onClose={onCloseBundle}
  {onLog}
/>

{#if inspection?.path}
  <WorkspacesVaultModal
    open={vaultModalOpen}
    projectDir={inspection.path}
    {vaultStatus}
    onClose={onCloseVault}
    onCompleted={onVaultCompleted}
  />
{/if}
