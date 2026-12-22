<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import type { SSHHost } from '../../lib/types';
  import HostEditorModal from './HostEditorModal.svelte';
  import SshConfigImportDialog from './SshConfigImportDialog.svelte';
  import SshTofuDialog from './SshTofuDialog.svelte';
  import SshV18Modals from './SshV18Modals.svelte';
  import type { ConfirmState, TofuModalState } from './sshHelpers';
  import type { createSshResourcesState } from './sshResourcesState.svelte';
  import type { createSftpState } from './sshSftpState.svelte';

  interface Props {
    res: ReturnType<typeof createSshResourcesState>;
    sftp: ReturnType<typeof createSftpState>;
    activeHost: SSHHost | null;
    configImportOpen: boolean;
    keygenOpen: boolean;
    multiHostOpen: boolean;
    editorActiveTabCount: number;
    editorActiveTunnelCount: number;
    tofuModal: TofuModalState | null;
    confirmState: ConfirmState | null;
    onCloseConfigImport: () => void;
    onCloseKeygen: () => void;
    onCloseMultiHost: () => void;
    onCancelTofu: () => void;
    onCopyTofuFingerprint: () => void;
    onTrustAndRetry: () => void;
    onOpenSafetySettings?: () => void;
    onClearConfirm: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    res,
    sftp,
    activeHost,
    configImportOpen,
    keygenOpen,
    multiHostOpen,
    editorActiveTabCount,
    editorActiveTunnelCount,
    tofuModal,
    confirmState,
    onCloseConfigImport,
    onCloseKeygen,
    onCloseMultiHost,
    onCancelTofu,
    onCopyTofuFingerprint,
    onTrustAndRetry,
    onOpenSafetySettings,
    onClearConfirm,
    onLog,
  }: Props = $props();
</script>

<SshConfigImportDialog
  open={configImportOpen}
  existingHosts={res.hosts}
  onClose={onCloseConfigImport}
  onImported={async () => {
    await res.refresh(true, 'hosts');
  }}
  {onLog}
/>

<SshV18Modals
  hosts={res.hosts}
  sftpEditOpen={sftp.editModalOpen}
  sftpHost={activeHost}
  sftpPath={sftp.file}
  bind:sftpContent={sftp.content}
  bind:sftpModTime={sftp.editMtime}
  onCloseSftpEdit={() => (sftp.editModalOpen = false)}
  {keygenOpen}
  {onCloseKeygen}
  {multiHostOpen}
  {onCloseMultiHost}
  {onLog}
/>

<HostEditorModal
  open={res.editorOpen}
  editingExisting={res.editingExisting}
  hostForm={res.hostForm}
  hostSecret={res.hostSecret}
  hosts={res.hosts}
  saving={res.savingHost}
  saveError={res.saveError}
  activeTabCount={editorActiveTabCount}
  activeTunnelCount={editorActiveTunnelCount}
  onClose={() => {
    if (!res.savingHost) res.editorOpen = false;
  }}
  onSave={res.saveHost}
  onDelete={res.askDeleteHost}
  onPickKey={res.pickKeyFile}
  onFormChange={(next) => (res.hostForm = next)}
  onSecretChange={(val) => (res.hostSecret = val)}
/>

<SshTofuDialog
  {tofuModal}
  onCancel={onCancelTofu}
  onCopyFingerprint={onCopyTofuFingerprint}
  {onTrustAndRetry}
  {onOpenSafetySettings}
/>

<ConfirmModal
  open={confirmState !== null}
  title={confirmState?.title ?? ''}
  message={confirmState?.message ?? ''}
  detail={confirmState?.detail ?? ''}
  confirmLabel={confirmState?.confirmLabel ?? 'Confirm'}
  danger={confirmState?.danger ?? false}
  onCancel={onClearConfirm}
  onConfirm={async () => {
    const fn = confirmState?.run;
    try {
      await fn?.();
    } finally {
      onClearConfirm();
    }
  }}
/>
