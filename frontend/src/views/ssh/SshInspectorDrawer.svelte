<script lang="ts">
  import { UiButton } from '../../components/ui';
  import SshSftpTab from './SshSftpTab.svelte';
  import SshSnippetsTab from './SshSnippetsTab.svelte';
  import SshTunnelsTab from './SshTunnelsTab.svelte';
  import type { SFTPEntry, Snippet, SSHHost, SSHTunnelStatus } from '../../lib/types';

  interface Props {
    drawerTab: 'sftp' | 'tunnels' | 'snippets';
    hosts?: SSHHost[];
    activeHost: SSHHost | null;
    sftpDir: string;
    sftpEntries: SFTPEntry[];
    sftpLoading?: boolean;
    sftpError?: string;
    sftpFile: string;
    sftpContent: string;
    sftpSavedContent?: string;
    sftpMatchesActive: boolean;
    sftpTargetHost: SSHHost | null;
    tunnels: SSHTunnelStatus[];
    tunLocal: number;
    tunRemote: string;
    snippets: Snippet[];
    snipName: string;
    snipCmd: string;
    snipEnvGuard?: string;
    connStateFor?: (hostId: string) => string;
    envBadgeClass?: (env: string) => string;
    envShort?: (env: string) => string;
    onClose: () => void;
    onSftpDirChange: (v: string) => void;
    onSftpContentChange: (v: string) => void;
    onSftpUp: () => void;
    onSftpLoad: () => void;
    onSftpOpen: (entry: SFTPEntry) => void;
    onSftpSave: () => void;
    onTunLocalChange: (v: number) => void;
    onTunRemoteChange: (v: string) => void;
    onStartTunnel: () => void;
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
    sftpError = '',
    sftpFile,
    sftpContent,
    sftpSavedContent = '',
    sftpMatchesActive,
    sftpTargetHost,
    tunnels,
    tunLocal,
    tunRemote,
    snippets,
    snipName,
    snipCmd,
    snipEnvGuard = 'confirm-prod',
    connStateFor = () => 'idle',
    envBadgeClass = () => 'ok',
    envShort = (env) => (env === 'production' ? 'prod' : env === 'staging' ? 'stg' : 'loc'),
    onClose,
    onSftpDirChange,
    onSftpContentChange,
    onSftpUp,
    onSftpLoad,
    onSftpOpen,
    onSftpSave,
    onTunLocalChange,
    onTunRemoteChange,
    onStartTunnel,
    onStopTunnel,
    onSnipNameChange,
    onSnipCmdChange,
    onSnipEnvGuardChange = () => {},
    onSaveSnippet,
    onRunSnippet,
    onDeleteSnippet,
    onLog,
  }: Props = $props();
</script>

<aside class="wt-drawer" aria-label="SSH inspector drawer">
  <div class="wt-drawer-head">
    <strong class="drawer-title">{drawerTab}</strong>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close drawer" onclick={onClose} />
  </div>

  {#if drawerTab === 'sftp'}
    <SshSftpTab
      {activeHost}
      {sftpDir}
      {sftpEntries}
      {sftpLoading}
      {sftpError}
      {sftpFile}
      {sftpContent}
      {sftpSavedContent}
      {sftpMatchesActive}
      {sftpTargetHost}
      {onSftpDirChange}
      {onSftpContentChange}
      {onSftpUp}
      {onSftpLoad}
      {onSftpOpen}
      {onSftpSave}
    />
  {:else if drawerTab === 'tunnels'}
    <SshTunnelsTab
      {hosts}
      {activeHost}
      {tunnels}
      {tunLocal}
      {tunRemote}
      {connStateFor}
      {envBadgeClass}
      {envShort}
      {onTunLocalChange}
      {onTunRemoteChange}
      {onStartTunnel}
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
    background: var(--bg-ctx);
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
    background: var(--bg-ctx);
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
