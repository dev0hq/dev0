<script lang="ts">
  import type { SSHHost } from '../../lib/types';
  import SshInspectorDrawer from './SshInspectorDrawer.svelte';
  import type { createSshResourcesState } from './sshResourcesState.svelte';
  import type { createSftpState } from './sshSftpState.svelte';

  interface Props {
    drawerTab: 'sftp' | 'tunnels' | 'snippets';
    res: ReturnType<typeof createSshResourcesState>;
    sftp: ReturnType<typeof createSftpState>;
    activeHost: SSHHost | null;
    connStateFor: (hostId: string) => 'connected' | 'connecting' | 'error' | 'idle';
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
    onClose: () => void;
    onRunSnippet: (cmd: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { drawerTab, res, sftp, activeHost, connStateFor, envBadgeClass, envShort, onClose, onRunSnippet, onLog }: Props =
    $props();
</script>

<SshInspectorDrawer
  {drawerTab}
  hosts={res.hosts}
  {activeHost}
  sftpDir={sftp.dir}
  sftpEntries={sftp.entries}
  sftpLoading={sftp.loading}
  sftpBusy={sftp.busy}
  sftpError={sftp.error}
  sftpTransfers={sftp.transfers}
  sftpSelectedPaths={sftp.selectedPaths}
  sftpErrorEntry={sftp.errorDownloadEntry}
  tunnels={res.tunnels}
  savedTunnels={res.savedTunnels}
  tunKind={res.tunKind}
  tunLocal={res.tunLocal}
  tunRemote={res.tunRemote}
  tunRemotePort={res.tunRemotePort}
  tunLocalAddr={res.tunLocalAddr}
  tunLabel={res.tunLabel}
  snippets={res.snippets}
  snipName={res.snipName}
  snipCmd={res.snipCmd}
  snipEnvGuard={res.snipEnvGuard}
  {connStateFor}
  {envBadgeClass}
  {envShort}
  {onClose}
  onSftpDirChange={(v) => (sftp.dir = v)}
  onSftpUp={sftp.up}
  onSftpLoad={sftp.load}
  onSftpOpen={sftp.openEntry}
  onSftpUpload={() => void sftp.uploadFile()}
  onSftpDownload={(entry) => void sftp.downloadEntry(entry)}
  onSftpDownloadSelected={() => void sftp.downloadSelected()}
  onSftpToggleSelect={sftp.toggleSelectEntry}
  onSftpSelectAll={sftp.selectAllFiles}
  onSftpClearSelection={sftp.clearSelection}
  onSftpCancelTransfer={sftp.cancelTransfer}
  onSftpDismissTransfer={sftp.dismissTransfer}
  onSftpClearFinished={sftp.clearFinishedTransfers}
  onSftpRetryTransfer={(t) => void sftp.retryTransfer(t)}
  onSftpOpenTransferFolder={sftp.openTransferFolder}
  onSftpMkdir={sftp.mkdir}
  onSftpRename={sftp.renameEntry}
  onSftpChmod={sftp.chmodEntry}
  onSftpDelete={sftp.deleteEntry}
  onTunKindChange={(v) => (res.tunKind = v)}
  onTunLocalChange={(v) => (res.tunLocal = v)}
  onTunRemoteChange={(v) => (res.tunRemote = v)}
  onTunRemotePortChange={(v) => (res.tunRemotePort = v)}
  onTunLocalAddrChange={(v) => (res.tunLocalAddr = v)}
  onTunLabelChange={(v) => (res.tunLabel = v)}
  onStartTunnel={res.startTunnel}
  onSaveTunnelProfile={res.saveTunnelProfile}
  onStartSavedTunnel={res.startSavedTunnel}
  onDeleteSavedTunnel={res.deleteSavedTunnel}
  onStopTunnel={res.stopTunnel}
  onSnipNameChange={(v) => (res.snipName = v)}
  onSnipCmdChange={(v) => (res.snipCmd = v)}
  onSnipEnvGuardChange={(v) => (res.snipEnvGuard = v)}
  onSaveSnippet={res.saveSnippet}
  {onRunSnippet}
  onDeleteSnippet={res.askDeleteSnippet}
  {onLog}
/>
