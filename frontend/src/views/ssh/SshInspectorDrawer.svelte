<script lang="ts">
  import { UiButton } from '../../components/ui';
  import SshSftpTab from './SshSftpTab.svelte';
  import SshSnippetsTab from './SshSnippetsTab.svelte';
  import SshTunnelsTab from './SshTunnelsTab.svelte';
  import type {
    SavedTunnel,
    SFTPEntry,
    SFTPTransferProgress,
    Snippet,
    SSHHost,
    SSHTunnelStatus,
  } from '../../lib/types';

  interface Props {
    drawerTab: 'sftp' | 'tunnels' | 'snippets';
    hosts?: SSHHost[];
    activeHost: SSHHost | null;
    sftpDir: string;
    sftpEntries: SFTPEntry[];
    sftpLoading?: boolean;
    sftpBusy?: boolean;
    sftpError?: string;
    sftpTransfers?: SFTPTransferProgress[];
    sftpSelectedPaths?: string[];
    sftpErrorEntry?: SFTPEntry | null;
    tunnels: SSHTunnelStatus[];
    savedTunnels?: SavedTunnel[];
    tunKind?: 'local' | 'remote' | 'socks';
    tunLocal: number;
    tunRemote: string;
    tunRemotePort?: number;
    tunLocalAddr?: string;
    tunLabel?: string;
    snippets: Snippet[];
    snipName: string;
    snipCmd: string;
    snipEnvGuard?: string;
    connStateFor?: (hostId: string) => string;
    envBadgeClass?: (env: string) => string;
    envShort?: (env: string) => string;
    onClose: () => void;
    onSftpDirChange: (v: string) => void;
    onSftpUp: () => void;
    onSftpLoad: () => void;
    onSftpOpen: (entry: SFTPEntry) => void;
    onSftpUpload: () => void;
    onSftpDownload: (entry: SFTPEntry) => void;
    onSftpDownloadSelected?: () => void;
    onSftpToggleSelect?: (path: string) => void;
    onSftpSelectAll?: () => void;
    onSftpClearSelection?: () => void;
    onSftpCancelTransfer?: (id: string) => void;
    onSftpDismissTransfer?: (id: string) => void;
    onSftpClearFinished?: () => void;
    onSftpRetryTransfer?: (transfer: SFTPTransferProgress) => void;
    onSftpOpenTransferFolder?: (localPath: string) => void;
    onSftpMkdir: (name: string) => string | null;
    onSftpRename: (entry: SFTPEntry, nextName: string) => string | null;
    onSftpChmod: (entry: SFTPEntry, modeOctal: string) => string | null;
    onSftpDelete: (entry: SFTPEntry) => void;
    onTunKindChange?: (v: 'local' | 'remote' | 'socks') => void;
    onTunLocalChange: (v: number) => void;
    onTunRemoteChange: (v: string) => void;
    onTunRemotePortChange?: (v: number) => void;
    onTunLocalAddrChange?: (v: string) => void;
    onTunLabelChange?: (v: string) => void;
    onStartTunnel: () => void;
    onSaveTunnelProfile?: () => void;
    onStartSavedTunnel?: (profile: SavedTunnel) => void;
    onDeleteSavedTunnel?: (id: string) => void;
    onStopTunnel: (id: string) => void;
    onSnipNameChange: (v: string) => void;
    onSnipCmdChange: (v: string) => void;
    onSnipEnvGuardChange?: (v: string) => void;
    onSaveSnippet: () => void;
    onRunSnippet: (cmd: string, snip: Snippet) => void;
    onDeleteSnippet: (snip: Snippet) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    drawerTab,
    hosts = [],
    activeHost,
    sftpDir,
    sftpEntries,
    sftpLoading = false,
    sftpBusy = false,
    sftpError = '',
    sftpTransfers = [],
    sftpSelectedPaths = [],
    sftpErrorEntry = null,
    tunnels,
    savedTunnels = [],
    tunKind = 'local',
    tunLocal,
    tunRemote,
    tunRemotePort = 8080,
    tunLocalAddr = '127.0.0.1:8000',
    tunLabel = '',
    snippets,
    snipName,
    snipCmd,
    snipEnvGuard = 'confirm-prod',
    connStateFor = () => 'idle',
    envBadgeClass = () => 'ok',
    envShort = (env) => (env === 'production' ? 'prod' : env === 'staging' ? 'stg' : 'loc'),
    onClose,
    onSftpDirChange,
    onSftpUp,
    onSftpLoad,
    onSftpOpen,
    onSftpUpload,
    onSftpDownload,
    onSftpDownloadSelected = () => {},
    onSftpToggleSelect = () => {},
    onSftpSelectAll = () => {},
    onSftpClearSelection = () => {},
    onSftpCancelTransfer = () => {},
    onSftpDismissTransfer = () => {},
    onSftpClearFinished,
    onSftpRetryTransfer,
    onSftpOpenTransferFolder = () => {},
    onSftpMkdir,
    onSftpRename,
    onSftpChmod,
    onSftpDelete,
    onTunKindChange = () => {},
    onTunLocalChange,
    onTunRemoteChange,
    onTunRemotePortChange = () => {},
    onTunLocalAddrChange = () => {},
    onTunLabelChange = () => {},
    onStartTunnel,
    onSaveTunnelProfile = () => {},
    onStartSavedTunnel = () => {},
    onDeleteSavedTunnel = () => {},
    onStopTunnel,
    onSnipNameChange,
    onSnipCmdChange,
    onSnipEnvGuardChange = () => {},
    onSaveSnippet,
    onRunSnippet,
    onDeleteSnippet,
    onLog,
  }: Props = $props();
  const drawerTitle = $derived(drawerTab === 'sftp' ? 'SFTP' : drawerTab === 'tunnels' ? 'Tunnels' : 'Snippets');
</script>

<aside class="wt-drawer" aria-label="SSH inspector drawer">
  <div class="wt-drawer-head">
    <strong class="drawer-title">{drawerTitle}</strong>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close drawer" onclick={onClose} />
  </div>

  {#if drawerTab === 'sftp'}
    <SshSftpTab
      {activeHost}
      {sftpDir}
      {sftpEntries}
      {sftpLoading}
      {sftpBusy}
      {sftpError}
      {sftpTransfers}
      {sftpSelectedPaths}
      {sftpErrorEntry}
      {onSftpDirChange}
      {onSftpUp}
      {onSftpLoad}
      {onSftpOpen}
      {onSftpUpload}
      {onSftpDownload}
      {onSftpDownloadSelected}
      {onSftpToggleSelect}
      {onSftpSelectAll}
      {onSftpClearSelection}
      {onSftpCancelTransfer}
      {onSftpDismissTransfer}
      {onSftpClearFinished}
      {onSftpRetryTransfer}
      {onSftpOpenTransferFolder}
      {onSftpMkdir}
      {onSftpRename}
      {onSftpChmod}
      {onSftpDelete}
    />
  {:else if drawerTab === 'tunnels'}
    <SshTunnelsTab
      {hosts}
      {activeHost}
      {tunnels}
      {savedTunnels}
      {tunKind}
      {tunLocal}
      {tunRemote}
      {tunRemotePort}
      {tunLocalAddr}
      {tunLabel}
      {connStateFor}
      {envBadgeClass}
      {envShort}
      {onTunKindChange}
      {onTunLocalChange}
      {onTunRemoteChange}
      {onTunRemotePortChange}
      {onTunLocalAddrChange}
      {onTunLabelChange}
      {onStartTunnel}
      {onSaveTunnelProfile}
      {onStartSavedTunnel}
      {onDeleteSavedTunnel}
      {onStopTunnel}
      {onLog}
    />
  {:else}
    <SshSnippetsTab
      {activeHost}
      {snippets}
      {snipName}
      {snipCmd}
      {snipEnvGuard}
      {onSnipNameChange}
      {onSnipCmdChange}
      {onSnipEnvGuardChange}
      {onSaveSnippet}
      {onRunSnippet}
      {onDeleteSnippet}
    />
  {/if}
</aside>

<style>
  .wt-drawer {
    width: 290px;
    flex: none;
    border-left: 1px solid var(--border);
    background: var(--bg);
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  .wt-drawer-head {
    height: 34px;
    padding: 0 8px 0 12px;
    border-bottom: 1px solid var(--border);
    display: flex;
    align-items: center;
    justify-content: space-between;
    background: var(--bg);
    flex: none;
  }
  .drawer-title {
    font-size: 0.7857rem;
    font-weight: 600;
  }
  @media (max-width: 980px) {
    .wt-drawer {
      position: absolute;
      top: 0;
      right: 0;
      bottom: 0;
      z-index: var(--z-popover);
      width: min(300px, 88vw);
      box-shadow: var(--shadow-lg);
    }
  }
</style>
