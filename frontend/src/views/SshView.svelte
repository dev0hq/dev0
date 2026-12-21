<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { UiSplitPane } from '../components/ui';
  import { coreApi } from '../lib/coreApi';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import { makeWindowInstanceTag, shouldHandleWindowEvent } from '../lib/window';
  import { sshApi } from '../modules/ssh/api';
  import type { SSHHost, SSHTunnelStatus } from '../lib/types';
  import HostEditorModal from './ssh/HostEditorModal.svelte';
  import SshConfigImportDialog from './ssh/SshConfigImportDialog.svelte';
  import SshInspectorDrawer from './ssh/SshInspectorDrawer.svelte';
  import SshSessionSidebar from './ssh/SshSessionSidebar.svelte';
  import SshTofuDialog from './ssh/SshTofuDialog.svelte';
  import SshToolbar from './ssh/SshToolbar.svelte';
  import SshV18Modals from './ssh/SshV18Modals.svelte';
  import SshWorkspacePane from './ssh/SshWorkspacePane.svelte';
  import {
    buildHostContextMenuItems,
    buildSshToolbarMenuItems,
    computeHostConnStateMap,
    envBadgeClass,
    envShort,
    groupSshHosts,
    type ConfirmState,
    type TofuModalState,
  } from './ssh/sshHelpers';
  import { createSshResourcesState } from './ssh/sshResourcesState.svelte';
  import { createSftpState } from './ssh/sshSftpState.svelte';
  import { createSshTabsState } from './ssh/sshTabsState.svelte';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
    isActive?: boolean;
    fontSize?: number;
    windowName?: string;
    initialTargetId?: string;
    onPopoutTitleChange?: (suffix: string) => void;
    onOpenSafetySettings?: () => void;
  }

  let {
    onLog,
    isActive = true,
    fontSize = 13,
    windowName = 'main',
    initialTargetId = '',
    onPopoutTitleChange,
    onOpenSafetySettings,
  }: Props = $props();

  const isDesktop = coreApi.isDesktop();
  const currentWindowName = $derived(windowName.trim() || 'main');
  const isPopout = $derived(currentWindowName !== 'main');
  const windowInstanceTag = makeWindowInstanceTag('ssh');

  let hostKeyChangedMsg = $state('');
  let selectedId = $state(loadPref('sshHostId', ''));
  let search = $state('');
  let showSidebar = $state(loadPref('sshSidebar', 'true') === 'true');
  let drawerTab = $state<'none' | 'sftp' | 'tunnels' | 'snippets'>('none');
  let quickCmd = $state('');
  let keygenOpen = $state(false);
  let multiHostOpen = $state(false);
  let configImportOpen = $state(false);
  let confirmState = $state<ConfirmState | null>(null);
  let tofuModal = $state<TofuModalState | null>(null);

  function checkHostKeyChanged(msg: string) {
    if (msg.includes('HOST KEY CHANGED')) hostKeyChangedMsg = msg;
  }

  function pickHost(id: string) {
    selectedId = id;
    if (!isPopout) savePref('sshHostId', id);
  }

  const tabsState = createSshTabsState({
    windowInstanceTag,
    getActiveHost: () => activeHost,
    onPickHost: pickHost,
    onHostKeyChanged: checkHostKeyChanged,
    onClearHostKeyChanged: () => (hostKeyChangedMsg = ''),
    onTofuRequired: (state) => (tofuModal = state),
    onConfirm: (state) => (confirmState = state),
    onClearQuickCmd: () => (quickCmd = ''),
    onLog: (src, lvl, msg) => onLog(src, lvl, msg),
  });

  const sftp = createSftpState({
    getActiveHost: () => activeHost,
    onHostKeyChanged: checkHostKeyChanged,
    onConfirm: (state) => (confirmState = state),
    onLog: (src, lvl, msg) => onLog(src, lvl, msg),
  });

  const res = createSshResourcesState({
    getInitialTargetId: () => initialTargetId,
    getSelectedId: () => selectedId,
    getActiveHost: () => activeHost,
    onSelectHost: pickHost,
    onOpenInitialTab: (host) => tabsState.openSessionTab(host, 'pty'),
    onHostSaved: (saved, editing) => tabsState.markHostSaved(saved, editing),
    onHostDeleted: (hostId) => tabsState.removeHostTabs(hostId),
    onHostKeyChanged: checkHostKeyChanged,
    onConfirm: (state) => (confirmState = state),
    onLog: (src, lvl, msg) => onLog(src, lvl, msg),
  });

  const selectedHost = $derived(res.hosts.find((h) => h.id === selectedId) ?? null);
  const activeTab = $derived(tabsState.tabs.find((t) => t.tabId === tabsState.activeTabId) ?? null);
  const activeHost = $derived(activeTab ? (res.hosts.find((h) => h.id === activeTab.hostId) ?? null) : selectedHost);
  const editorActiveTabCount = $derived(
    res.editingExisting && res.hostForm.id ? tabsState.tabs.filter((t) => t.hostId === res.hostForm.id).length : 0,
  );
  const editorActiveTunnelCount = $derived(
    res.editingExisting && res.hostForm.id ? res.tunnels.filter((t) => t.hostId === res.hostForm.id).length : 0,
  );
  const groupedHosts = $derived(groupSshHosts(res.hosts, search));
  const hostConnStateMap = $derived(computeHostConnStateMap(tabsState.tabs));
  const toolbarMenuItems = $derived(
    buildSshToolbarMenuItems({
      hostsCount: res.hosts.length,
      activeHost,
      onImport: () => (configImportOpen = true),
      onKeygen: () => (keygenOpen = true),
      onMultiHost: () => (multiHostOpen = true),
      onEditActive: res.openEditHostModal,
    }),
  );

  function hostConnState(hostId: string): 'connected' | 'connecting' | 'error' | 'idle' {
    return hostConnStateMap.get(hostId) ?? 'idle';
  }

  function hostContextMenuItems(host: SSHHost) {
    return buildHostContextMenuItems(host, isDesktop, {
      onConnect: (h) => tabsState.openSessionTab(h, 'pty'),
      onCmd: (h) => tabsState.openSessionTab(h, 'cmd'),
      onPopout: (h) => void coreApi.openModuleWindow('ssh', h.id),
      onEdit: res.openEditHostModal,
      onDuplicate: res.duplicateHost,
      onDelete: res.askDeleteHost,
    });
  }

  function cancelTofu() {
    const modal = tofuModal;
    tofuModal = null;
    if (modal?.isPTY) tabsState.closeTab(modal.tabId);
  }

  async function copyTofuFingerprint() {
    if (!tofuModal) return;
    const ok = await copyText(tofuModal.fp);
    onLog('ssh', ok ? 'ok' : 'warn', ok ? 'Copied host key fingerprint.' : 'Clipboard write failed.');
  }

  async function trustAndRetry() {
    if (!tofuModal) return;
    const { challengeId, tabId, pendingCmd, isPTY } = tofuModal;
    try {
      await sshApi.trustSSHHostChallenge(challengeId);
      tofuModal = null;
      hostKeyChangedMsg = '';
      const tab = tabsState.tabs.find((t) => t.tabId === tabId);
      if (!tab) return;
      if (isPTY) tabsState.reconnectTab(tab);
      else await tabsState.execCmdOnTab(tab, pendingCmd);
    } catch (err) {
      onLog('ssh', 'err', String(err));
    }
  }

  function toggleSidebar() {
    showSidebar = !showSidebar;
    savePref('sshSidebar', String(showSidebar));
  }

  function toggleDrawer(kind: 'sftp' | 'tunnels' | 'snippets') {
    drawerTab = drawerTab === kind ? 'none' : kind;
    if (drawerTab === 'sftp' && activeHost) {
      sftp.markSynced(activeHost.id);
      void sftp.load();
    }
  }

  function openCtx(e: MouseEvent, host: SSHHost) {
    pickHost(host.id);
    if (isDesktop) {
      e.preventDefault();
      void coreApi.openSSHHostContextMenu(host.id, Math.round(e.clientX), Math.round(e.clientY), currentWindowName);
    }
  }

  $effect(() => {
    const curId = activeHost?.id ?? '';
    const isSftpOpen = drawerTab === 'sftp';
    untrack(() => sftp.resetForHostChange(curId, isSftpOpen));
  });

  $effect(() => {
    if (!isPopout || !onPopoutTitleChange) return;
    onPopoutTitleChange(activeHost?.label ?? '');
  });

  let offCtxAction: (() => void) | null = null;
  let offTunnelsChanged: (() => void) | null = null;
  let offHostState: (() => void) | null = null;
  onMount(() => {
    void res.refresh(true, false);
    if (isDesktop) {
      offTunnelsChanged = Events.On('ssh:tunnels-changed', (event) => {
        const list = Array.isArray(event.data) ? (event.data as SSHTunnelStatus[]) : null;
        if (list) res.setTunnelsFromEvent(list);
        else void res.refresh(false, 'tunnels');
      });
      offHostState = Events.On('ssh:host-state', (event) => {
        const payload = (event.data ?? {}) as { hostId?: string; state?: string; reason?: string };
        if (!payload.hostId || !payload.state) return;
        tabsState.markHostState(payload.hostId, payload.state);
        if (payload.state === 'evicted') {
          const host = res.hosts.find((h) => h.id === payload.hostId);
          const label = host?.label || payload.hostId;
          onLog('ssh', 'warn', `SSH connection to ${label} dropped (${payload.reason || 'keepalive failed'}).`);
        }
      });
      offCtxAction = Events.On('ssh:ctx-action', (event) => {
        const payload = (event.data ?? {}) as { action?: string; hostId?: string; window?: string };
        if (!shouldHandleWindowEvent(payload.window, currentWindowName)) return;
        const host = res.hosts.find((h) => h.id === payload.hostId);
        if (!host) return;
        if (payload.action === 'connect') tabsState.openSessionTab(host, 'pty');
        else if (payload.action === 'edit') res.openEditHostModal(host);
        else if (payload.action === 'delete') res.askDeleteHost(host);
        else if (payload.action === 'copy') {
          const cmd = `ssh ${host.username ? `${host.username}@` : ''}${host.host}${host.port && host.port !== 22 ? ` -p ${host.port}` : ''}`;
          void copyText(cmd).then((ok) =>
            onLog('ssh', ok ? 'ok' : 'warn', ok ? `Copied: ${cmd}` : 'Clipboard write failed'),
          );
        }
      });
    }
  });
  onDestroy(() => {
    offCtxAction?.();
    offCtxAction = null;
    offTunnelsChanged?.();
    offTunnelsChanged = null;
    offHostState?.();
    offHostState = null;
  });
</script>

<div class="workbench">
  <SshToolbar
    {showSidebar}
    {activeHost}
    activeConn={activeHost ? hostConnState(activeHost.id) : 'idle'}
    {toolbarMenuItems}
    {drawerTab}
    tunnelsCount={res.tunnels.length}
    snippetsCount={res.snippets.length}
    loadError={res.loadError}
    {hostKeyChangedMsg}
    onToggleSidebar={toggleSidebar}
    onNewHost={res.openNewHostModal}
    onToggleDrawer={toggleDrawer}
    onRetry={() => void res.refresh(true, true)}
    onDismissHostKey={() => (hostKeyChangedMsg = '')}
    {onOpenSafetySettings}
  />

  <div class="wb-body ssh-body">
    <UiSplitPane
      storageKey="sshSplit"
      defaultSize={240}
      minFirst={180}
      maxFirst={420}
      minSecond={320}
      ariaLabel="Resize SSH sessions sidebar"
      className={showSidebar ? 'ssh-split' : 'ssh-split ssh-sidebar-hidden'}
    >
      {#snippet first()}
        <SshSessionSidebar
          {groupedHosts}
          totalHostsCount={res.hosts.length}
          loading={res.loading}
          {selectedId}
          {search}
          disableContextMenu={isDesktop}
          contextMenuItems={hostContextMenuItems}
          onSearchChange={(val) => (search = val)}
          onSelect={pickHost}
          onConnect={(h) => tabsState.openSessionTab(h, 'pty')}
          onPopOutHost={isDesktop ? (h) => void coreApi.openModuleWindow('ssh', h.id) : undefined}
          onEdit={res.openEditHostModal}
          onNew={res.openNewHostModal}
          onContextMenu={openCtx}
          connStateFor={hostConnState}
          {envBadgeClass}
          {envShort}
        />
      {/snippet}

      {#snippet second()}
        <SshWorkspacePane
          hosts={res.hosts}
          tabs={tabsState.tabs}
          activeTabId={tabsState.activeTabId}
          {selectedHost}
          {activeHost}
          snippets={res.snippets}
          {quickCmd}
          {isActive}
          {fontSize}
          connStateFor={hostConnState}
          {envBadgeClass}
          {envShort}
          onSelectTab={(id) => (tabsState.activeTabId = id)}
          onCloseTab={tabsState.closeTab}
          onToggleTabMode={tabsState.toggleTabMode}
          onReconnectTab={tabsState.reconnectTab}
          onOpenSessionTab={tabsState.openSessionTab}
          onOpenNewHostModal={res.openNewHostModal}
          onOpenEditHostModal={res.openEditHostModal}
          onPopOutHost={isDesktop ? (h) => void coreApi.openModuleWindow('ssh', h.id) : undefined}
          onStartTabPTY={tabsState.startTabPTY}
          onTabStreamError={tabsState.handleTabStreamError}
          onTabStatus={tabsState.setTabStatus}
          onManageSnippets={() => (drawerTab = 'snippets')}
          onQuickCmdChange={(v) => (quickCmd = v)}
          onSendCommand={tabsState.sendCommand}
        />
      {/snippet}
    </UiSplitPane>

    {#if drawerTab !== 'none'}
      <SshInspectorDrawer
        {drawerTab}
        hosts={res.hosts}
        {activeHost}
        sftpDir={sftp.dir}
        sftpEntries={sftp.entries}
        sftpLoading={sftp.loading}
        sftpBusy={sftp.busy}
        sftpError={sftp.error}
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
        connStateFor={hostConnState}
        {envBadgeClass}
        {envShort}
        onClose={() => (drawerTab = 'none')}
        onSftpDirChange={(v) => (sftp.dir = v)}
        onSftpUp={sftp.up}
        onSftpLoad={sftp.load}
        onSftpOpen={sftp.openEntry}
        onSftpUpload={() => void sftp.uploadFile()}
        onSftpDownload={(entry) => void sftp.downloadEntry(entry)}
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
        onRunSnippet={tabsState.sendCommand}
        onDeleteSnippet={res.askDeleteSnippet}
        {onLog}
      />
    {/if}
  </div>
</div>

<SshConfigImportDialog
  open={configImportOpen}
  existingHosts={res.hosts}
  onClose={() => (configImportOpen = false)}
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
  onCloseKeygen={() => (keygenOpen = false)}
  {multiHostOpen}
  onCloseMultiHost={() => (multiHostOpen = false)}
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
  onCancel={cancelTofu}
  onCopyFingerprint={() => void copyTofuFingerprint()}
  onTrustAndRetry={() => void trustAndRetry()}
  {onOpenSafetySettings}
/>

<ConfirmModal
  open={confirmState !== null}
  title={confirmState?.title ?? ''}
  message={confirmState?.message ?? ''}
  detail={confirmState?.detail ?? ''}
  confirmLabel={confirmState?.confirmLabel ?? 'Confirm'}
  danger={confirmState?.danger ?? false}
  onCancel={() => (confirmState = null)}
  onConfirm={async () => {
    const fn = confirmState?.run;
    try {
      await fn?.();
    } finally {
      confirmState = null;
    }
  }}
/>

<style>
  .ssh-body {
    flex-direction: row;
    position: relative;
  }
  .ssh-body :global(.ssh-split) {
    flex: 1;
    min-width: 0;
  }
  .ssh-body :global(.ssh-sidebar-hidden) {
    grid-template-columns: 0px 0px minmax(0, 1fr) !important;
  }
  .ssh-body :global(.ssh-sidebar-hidden > .ui-split-pane.first),
  .ssh-body :global(.ssh-sidebar-hidden > .ui-split-handle) {
    visibility: hidden;
    pointer-events: none;
  }
</style>
