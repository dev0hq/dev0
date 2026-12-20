<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import SshSessionSidebar from './ssh/SshSessionSidebar.svelte';
  import SshWorkspacePane from './ssh/SshWorkspacePane.svelte';
  import SshInspectorDrawer from './ssh/SshInspectorDrawer.svelte';
  import HostEditorModal from './ssh/HostEditorModal.svelte';
  import SshV18Modals from './ssh/SshV18Modals.svelte';
  import { coreApi } from '../lib/coreApi';
  import { UiButton, UiDialog, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../components/ui';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { sshApi } from '../modules/ssh/api';
  import { copyText, loadPref, savePref } from '../lib/ui';
  import { makeWindowInstanceTag, shouldHandleWindowEvent } from '../lib/window';
  import type { SFTPEntry, Snippet, SSHHost, SSHTunnelStatus } from '../lib/types';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
    isActive?: boolean;
    fontSize?: number;
    windowName?: string;
    initialTargetId?: string;
    onPopoutTitleChange?: (suffix: string) => void;
    onOpenSafetySettings?: () => void;
  }

  interface SessionTab {
    tabId: string;
    ptySeq: number;
    ptyMounted: boolean;
    hostId: string;
    label: string;
    env: string;
    mode: 'pty' | 'cmd';
    status: 'connecting' | 'connected' | 'error' | 'closed' | 'idle';
    cmdOut: string;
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
  let targetApplied = false;
  let hosts = $state.raw<SSHHost[]>([]);
  let snippets = $state.raw<Snippet[]>([]);
  let tunnels = $state.raw<SSHTunnelStatus[]>([]);
  let loading = $state(true);
  let loadError = $state('');
  let hostKeyChangedMsg = $state('');
  let selectedId = $state(loadPref('sshHostId', ''));
  let search = $state('');

  // Multi-pane WindTerm state
  let showSidebar = $state(loadPref('sshSidebar', 'true') === 'true');
  let drawerTab = $state<'none' | 'sftp' | 'tunnels' | 'snippets'>('none');
  let tabs = $state.raw<SessionTab[]>([]);
  let activeTabId = $state('');
  let tabSeq = 0;

  // Quick bar command
  let quickCmd = $state('');

  // SFTP drawer state
  let sftpHostId = $state('');
  let sftpDir = $state('.');
  let sftpEntries = $state.raw<SFTPEntry[]>([]);
  let sftpLoading = $state(false);
  let sftpError = $state('');
  let sftpFile = $state('');
  let sftpContent = $state('');
  let sftpSavedContent = $state('');
  let sftpSeq = 0;
  let lastSyncedSftpHostId = '';

  // Tunnels & snippets inputs
  let tunLocal = $state(15432);
  let tunRemote = $state('127.0.0.1:5432');
  let snipName = $state('');
  let snipCmd = $state('');
  let snipEnvGuard = $state('confirm-prod');

  // Host Editor Modal (Create + Edit)
  let editorOpen = $state(false);
  let editingExisting = $state(false);
  let savingHost = $state(false);
  let hostForm = $state<SSHHost>(emptyHost());
  let hostSecret = $state('');

  let confirmState = $state<{
    title: string;
    message: string;
    detail: string;
    confirmLabel: string;
    danger: boolean;
    run: () => void | Promise<void>;
  } | null>(null);
  let tofuModal = $state<{
    challengeId: string;
    host: string;
    keyType: string;
    fp: string;
    authorized: boolean;
    tabId: string;
    pendingCmd: string;
    isPTY: boolean;
  } | null>(null);

  function emptyHost(): SSHHost {
    return {
      id: '',
      label: '',
      host: '',
      port: 22,
      username: 'deploy',
      authType: 'key',
      keyPath: '',
      secretRef: '',
      jumpHostId: '',
      env: 'staging',
      folder: '',
    };
  }

  const selectedHost = $derived(hosts.find((h) => h.id === selectedId) ?? null);
  const activeTab = $derived(tabs.find((t) => t.tabId === activeTabId) ?? null);
  const activeHost = $derived(activeTab ? (hosts.find((h) => h.id === activeTab.hostId) ?? null) : selectedHost);
  const sftpMatchesActive = $derived(Boolean(activeHost && sftpHostId && activeHost.id === sftpHostId));
  const sftpTargetHost = $derived(hosts.find((h) => h.id === sftpHostId) ?? null);
  const editorActiveTabCount = $derived(
    editingExisting && hostForm.id ? tabs.filter((t) => t.hostId === hostForm.id).length : 0,
  );
  const editorActiveTunnelCount = $derived(
    editingExisting && hostForm.id ? tunnels.filter((t) => t.hostId === hostForm.id).length : 0,
  );

  let keygenOpen = $state(false);
  let multiHostOpen = $state(false);
  let sftpEditModalOpen = $state(false);
  let sftpEditMtime = $state(0);

  const toolbarMenuItems = $derived<UiMenuItem[]>([
    { id: 'import', label: 'Import ~/.ssh/config', icon: 'download', onSelect: () => void importConfig() },
    { id: 'keygen', label: 'Generate Ed25519 key…', icon: 'key', onSelect: () => (keygenOpen = true) },
    {
      id: 'multi-host',
      label: 'Run multi-host snippet…',
      icon: 'terminal',
      disabled: hosts.length === 0,
      onSelect: () => (multiHostOpen = true),
    },
    ...(activeHost
      ? [
          { id: 'sep-host', kind: 'separator' as const },
          { id: 'edit-host', label: 'Edit active host…', icon: 'edit', onSelect: () => openEditHostModal(activeHost) },
        ]
      : []),
  ]);

  // Auto-reset sftpDir = '.' and reload SFTP when switching active host tabs with SFTP open.
  $effect(() => {
    const curId = activeHost?.id ?? '';
    const isSftpOpen = drawerTab === 'sftp';
    untrack(() => {
      if (sftpHostId && curId !== sftpHostId) {
        sftpSeq++;
        sftpHostId = '';
        sftpDir = '.';
        sftpEntries = [];
        sftpError = '';
        sftpFile = '';
        sftpContent = '';
        sftpSavedContent = '';
      }
      if (isSftpOpen && curId && curId !== lastSyncedSftpHostId) {
        lastSyncedSftpHostId = curId;
        sftpDir = '.';
        void loadSFTP();
      } else if (!isSftpOpen) {
        lastSyncedSftpHostId = '';
      } else if (!curId) {
        lastSyncedSftpHostId = '';
      }
    });
  });

  const groupedHosts = $derived.by(() => {
    const q = search.trim().toLowerCase();
    const filtered = hosts.filter(
      (h) =>
        !q ||
        h.label.toLowerCase().includes(q) ||
        h.host.toLowerCase().includes(q) ||
        h.username.toLowerCase().includes(q) ||
        (h.folder || '').toLowerCase().includes(q),
    );
    const map = new Map<string, SSHHost[]>();
    for (const h of filtered) {
      const grp = h.folder?.trim() || 'General';
      if (!map.has(grp)) map.set(grp, []);
      map.get(grp)!.push(h);
    }
    return Array.from(map.entries()).sort(([a], [b]) => a.localeCompare(b));
  });

  function connDotTone(state?: string): 'ok' | 'warn' | 'err' | 'idle' {
    if (state === 'connected') return 'ok';
    if (state === 'connecting') return 'warn';
    if (state === 'error') return 'err';
    return 'idle';
  }

  const MAX_SSH_TABS = 12;
  const MAX_CMD_OUTPUT_CHARS = 128 * 1024;
  const TOFU_SENTINEL = 'Host key verification required';

  function formatCmdOutput(raw: string): string {
    const body = raw || '(no output)';
    if (body.length <= MAX_CMD_OUTPUT_CHARS) return body;
    return `${body.slice(0, MAX_CMD_OUTPUT_CHARS)}\n\n…[output truncated at 128 KiB; ${body.length} chars received]`;
  }

  const hostConnStateMap = $derived.by(() => {
    const map = new Map<string, 'connected' | 'connecting' | 'error' | 'idle'>();
    for (const t of tabs) {
      const cur = map.get(t.hostId);
      if (t.status === 'connected') {
        map.set(t.hostId, 'connected');
      } else if (t.status === 'connecting' && cur !== 'connected') {
        map.set(t.hostId, 'connecting');
      } else if (t.status === 'error' && cur !== 'connected' && cur !== 'connecting') {
        map.set(t.hostId, 'error');
      } else if (!cur) {
        map.set(t.hostId, 'idle');
      }
    }
    return map;
  });

  function hostConnState(hostId: string): 'connected' | 'connecting' | 'error' | 'idle' {
    return hostConnStateMap.get(hostId) ?? 'idle';
  }

  function envShort(env: string): string {
    if (env === 'production') return 'prod';
    if (env === 'staging') return 'stg';
    return 'loc';
  }

  function envBadgeClass(env: string): string {
    if (env === 'production') return 'red';
    if (env === 'staging') return 'warn';
    return 'ok';
  }

  function hostContextMenuItems(host: SSHHost): UiMenuItem[] {
    const items: UiMenuItem[] = [
      { id: 'connect', label: 'Connect (Shell)', icon: 'terminal', onSelect: () => openSessionTab(host, 'pty') },
      { id: 'cmd', label: 'Open Cmd Runner', icon: 'code', onSelect: () => openSessionTab(host, 'cmd') },
    ];
    if (isDesktop) {
      items.push({
        id: 'popout',
        label: 'Open in new window',
        icon: 'external',
        onSelect: () => void coreApi.openModuleWindow('ssh', host.id),
      });
    }
    items.push(
      { id: 'sep-1', kind: 'separator' },
      { id: 'edit', label: 'Edit host details…', icon: 'edit', onSelect: () => openEditHostModal(host) },
      { id: 'dup', label: 'Duplicate host', icon: 'copy', onSelect: () => duplicateHost(host) },
      { id: 'sep-2', kind: 'separator' },
      { id: 'delete', label: 'Delete host', icon: 'trash', danger: true, onSelect: () => askDeleteHost(host) },
    );
    return items;
  }

  async function importConfig() {
    try {
      const imported = await sshApi.importSSHConfig();
      invalidateCache('ssh:hosts');
      onLog('ssh', 'ok', `Imported ${imported.length} host${imported.length === 1 ? '' : 's'} from ~/.ssh/config`);
      await refresh(true, true);
    } catch (err) {
      onLog('ssh', 'err', `SSH config import failed: ${String(err)}`);
    }
  }

  async function refresh(showSpinner = false, force: boolean | 'hosts' | 'snippets' | 'tunnels' = false) {
    if (showSpinner) loading = true;
    loadError = '';
    try {
      const [hList, sList, tList] = await Promise.all([
        cachedFetch('ssh:hosts', 45_000, () => sshApi.listSSHHosts(), force === true || force === 'hosts'),
        cachedFetch('ssh:snippets', 45_000, () => sshApi.listSnippets(), force === true || force === 'snippets'),
        cachedFetch('ssh:tunnels', 30_000, () => sshApi.listSSHTunnels(), force === true || force === 'tunnels'),
      ]);
      hosts = hList;
      snippets = sList;
      tunnels = tList;
      if (!targetApplied && initialTargetId && initialTargetId !== 'default') {
        targetApplied = true;
        const targetHost = hosts.find((h) => h.id === initialTargetId);
        if (targetHost) {
          pickHost(targetHost.id);
          openSessionTab(targetHost, 'pty');
          return;
        }
        onLog('ssh', 'warn', `Requested SSH host "${initialTargetId}" was not found.`);
      }
      if (hosts.length > 0 && !hosts.some((h) => h.id === selectedId)) {
        selectedId = hosts[0].id;
        if (!isPopout) savePref('sshHostId', selectedId);
      }
    } catch (err) {
      const msg = String(err);
      loadError = msg;
      onLog('ssh', 'err', `Failed to load SSH workspace: ${msg}`);
    } finally {
      loading = false;
    }
  }

  function pickHost(id: string) {
    selectedId = id;
    if (!isPopout) savePref('sshHostId', id);
  }

  function openNewHostModal() {
    editingExisting = false;
    hostForm = emptyHost();
    hostSecret = '';
    editorOpen = true;
  }

  function openEditHostModal(h: SSHHost) {
    editingExisting = true;
    hostForm = { ...h };
    hostSecret = '';
    editorOpen = true;
  }

  function duplicateHost(h: SSHHost) {
    editingExisting = false;
    hostForm = { ...h, id: '', label: `${h.label} Copy`, secretRef: '' };
    hostSecret = '';
    editorOpen = true;
  }

  async function saveHost() {
    if (savingHost || !hostForm.label.trim() || !hostForm.host.trim()) return;
    savingHost = true;
    try {
      const saved = await sshApi.saveSSHHost(hostForm, hostSecret);
      invalidateCache('ssh:hosts');
      // Saving disconnects the host in Go; mark any open tabs closed so users can reconnect cleanly.
      tabs = tabs.map((t) =>
        t.hostId === saved.id
          ? {
              ...t,
              label: saved.label,
              env: saved.env,
              status: editingExisting && (t.status === 'connected' || t.status === 'connecting') ? 'closed' : t.status,
            }
          : t,
      );
      hostSecret = '';
      editorOpen = false;
      pickHost(saved.id);
      onLog('ssh', 'ok', `${editingExisting ? 'Updated' : 'Saved'} host ${saved.label}`);
      await refresh(false, 'hosts');
    } catch (err) {
      onLog('ssh', 'err', String(err));
    } finally {
      savingHost = false;
    }
  }

  function askDeleteHost(h: SSHHost) {
    confirmState = {
      title: `Delete host "${h.label}"?`,
      message: `Remove ${h.username}@${h.host}:${h.port} from saved hosts and close its active tabs?`,
      detail: '',
      confirmLabel: 'Delete host',
      danger: true,
      run: async () => {
        try {
          await sshApi.deleteSSHHost(h.id);
          invalidateCache('ssh:hosts');
          tabs = tabs.filter((x) => x.hostId !== h.id);
          if (activeTabId && !tabs.some((x) => x.tabId === activeTabId)) {
            activeTabId = tabs[0]?.tabId ?? '';
          }
          editorOpen = false;
          onLog('ssh', 'info', `Deleted host ${h.label}`);
          await refresh(false, 'hosts');
        } catch (err) {
          onLog('ssh', 'err', String(err));
        }
      },
    };
  }

  function openSessionTab(h: SSHHost, mode: 'pty' | 'cmd' = 'pty'): SessionTab | null {
    if (tabs.length >= MAX_SSH_TABS) {
      onLog('ssh', 'warn', `Maximum of ${MAX_SSH_TABS} open SSH tabs reached. Close a tab first.`);
      return null;
    }
    pickHost(h.id);
    const tabId = `${windowInstanceTag}-${h.id}-${++tabSeq}`;
    const next: SessionTab = {
      tabId,
      ptySeq: 1,
      ptyMounted: mode === 'pty',
      hostId: h.id,
      label: h.label,
      env: h.env,
      mode,
      status: mode === 'pty' ? 'connecting' : 'idle',
      cmdOut: `Ready on ${h.username}@${h.host}:${h.port}.`,
    };
    tabs = [...tabs, next];
    activeTabId = tabId;
    return next;
  }

  function closeTab(tabId: string) {
    const idx = tabs.findIndex((t) => t.tabId === tabId);
    if (idx < 0) return;
    tabs = tabs.filter((t) => t.tabId !== tabId);
    if (activeTabId === tabId) {
      activeTabId = tabs[Math.max(0, idx - 1)]?.tabId ?? '';
    }
  }

  function toggleTabMode(tab: SessionTab) {
    const nextMode = tab.mode === 'pty' ? 'cmd' : 'pty';
    tabs = tabs.map((t) =>
      t.tabId === tab.tabId
        ? {
            ...t,
            mode: nextMode,
            ptyMounted: t.ptyMounted || nextMode === 'pty',
            status: nextMode === 'pty' && !t.ptyMounted ? 'connecting' : t.status,
          }
        : t,
    );
  }

  function reconnectTab(tab: SessionTab) {
    hostKeyChangedMsg = '';
    tabs = tabs.map((t) =>
      t.tabId === tab.tabId
        ? {
            ...t,
            mode: 'pty',
            ptyMounted: true,
            ptySeq: t.ptySeq + 1,
            status: 'connecting',
          }
        : t,
    );
    activeTabId = tab.tabId;
  }

  interface TofuPayload {
    challengeId: string;
    host: string;
    keyType: string;
    fingerprint: string;
    authorized?: boolean;
  }

  function parseTofuError(msg: string): TofuPayload | null {
    const marker = 'TOFU_REQUIRED_JSON:';
    const idx = msg.indexOf(marker);
    if (idx < 0) return null;
    try {
      const parsed = JSON.parse(msg.slice(idx + marker.length).trim()) as Partial<TofuPayload>;
      if (
        typeof parsed.challengeId !== 'string' ||
        !parsed.challengeId ||
        typeof parsed.host !== 'string' ||
        !parsed.host ||
        typeof parsed.keyType !== 'string' ||
        typeof parsed.fingerprint !== 'string'
      ) {
        return null;
      }
      return {
        challengeId: parsed.challengeId,
        host: parsed.host,
        keyType: parsed.keyType,
        fingerprint: parsed.fingerprint,
        authorized: Boolean(parsed.authorized),
      };
    } catch {
      return null;
    }
  }

  function checkHostKeyChanged(msg: string) {
    if (msg.includes('HOST KEY CHANGED')) {
      hostKeyChangedMsg = msg;
    }
  }

  async function startTabPTY(tab: SessionTab, ptySessId: string, cols: number, rows: number) {
    try {
      await sshApi.startSSHPTY(ptySessId, tab.hostId, cols, rows);
    } catch (err) {
      const msg = String(err);
      if (msg.includes('TOFU_REQUIRED_JSON:')) {
        const tofu = parseTofuError(msg);
        if (!tofu) {
          throw new Error('Host key verification payload was malformed and could not be parsed.', { cause: err });
        }
        tofuModal = {
          challengeId: tofu.challengeId,
          host: tofu.host,
          keyType: tofu.keyType,
          fp: tofu.fingerprint,
          authorized: Boolean(tofu.authorized),
          tabId: tab.tabId,
          pendingCmd: '',
          isPTY: true,
        };
        throw new Error(TOFU_SENTINEL, { cause: err });
      }
      checkHostKeyChanged(msg);
      throw err;
    }
  }

  async function execCmdOnTab(tab: SessionTab, command: string) {
    try {
      const res = await sshApi.runSSHCommand(tab.hostId, command);
      const out = `$ ${res.command}\n${formatCmdOutput(res.output)}\n[exit ${res.exitCode} in ${res.durationMs} ms]`;
      tabs = tabs.map((t) => (t.tabId === tab.tabId ? { ...t, cmdOut: out } : t));
    } catch (err) {
      const msg = String(err);
      if (msg.includes('TOFU_REQUIRED_JSON:')) {
        const tofu = parseTofuError(msg);
        if (!tofu) {
          const errText = 'Host key verification payload was malformed and could not be parsed.';
          tabs = tabs.map((t) => (t.tabId === tab.tabId ? { ...t, cmdOut: errText } : t));
          onLog('ssh', 'err', errText);
          return;
        }
        tofuModal = {
          challengeId: tofu.challengeId,
          host: tofu.host,
          keyType: tofu.keyType,
          fp: tofu.fingerprint,
          authorized: Boolean(tofu.authorized),
          tabId: tab.tabId,
          pendingCmd: command,
          isPTY: false,
        };
        return;
      }
      checkHostKeyChanged(msg);
      tabs = tabs.map((t) => (t.tabId === tab.tabId ? { ...t, cmdOut: msg } : t));
      onLog('ssh', 'err', msg);
    }
  }

  function currentPtySessionId(tab: SessionTab): string {
    return tab.ptySeq > 1 ? `${tab.tabId}-${tab.ptySeq}` : tab.tabId;
  }

  function sendCommand(command: string, snippet?: Snippet) {
    const clean = command.trim();
    if (!clean) return;
    const host = activeHost;
    if (!host) return;
    const targetTab = activeTab ?? null;

    const execute = async () => {
      if (targetTab && targetTab.mode === 'pty') {
        try {
          await sshApi.writeSSHPTY(currentPtySessionId(targetTab), clean + '\r');
          quickCmd = '';
        } catch (err) {
          onLog('ssh', 'err', String(err));
        }
        return;
      }
      let tab = targetTab;
      if (!tab) {
        tab = openSessionTab(host, 'cmd');
      }
      if (tab) {
        quickCmd = '';
        await execCmdOnTab(tab, clean);
      }
    };

    if (host.env === 'production' || (snippet?.envGuard === 'confirm-prod' && host.env === 'production')) {
      const guardNote =
        snippet?.envGuard === 'confirm-prod' ? ` Snippet "${snippet.name}" requires confirmation on production.` : '';
      confirmState = {
        title: `Run on production (${host.label})?`,
        message: `This host is tagged production. Confirm before sending this command.${guardNote}`,
        detail: clean,
        confirmLabel: 'Send command',
        danger: true,
        run: execute,
      };
      return;
    }
    void execute();
  }

  function cancelTofu() {
    const modal = tofuModal;
    tofuModal = null;
    if (modal?.isPTY) {
      closeTab(modal.tabId);
    }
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
      if (isPTY) {
        const old = tabs.find((t) => t.tabId === tabId);
        if (old) reconnectTab(old);
      } else {
        const tab = tabs.find((t) => t.tabId === tabId);
        if (tab) await execCmdOnTab(tab, pendingCmd);
      }
    } catch (err) {
      onLog('ssh', 'err', String(err));
    }
  }

  async function pickKeyFile() {
    try {
      const picked = await coreApi.pickFile('Select SSH private key', 'SSH Keys', '*');
      if (picked) hostForm.keyPath = picked;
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
      lastSyncedSftpHostId = activeHost.id;
      void loadSFTP();
    }
  }

  async function loadSFTP() {
    if (!activeHost) return;
    const targetHostId = activeHost.id;
    const targetDir = sftpDir;
    const seq = ++sftpSeq;
    sftpLoading = true;
    sftpError = '';
    try {
      const list = await sshApi.sftpList(targetHostId, targetDir);
      if (seq !== sftpSeq || activeHost?.id !== targetHostId) return;
      if (sftpHostId !== targetHostId) {
        sftpFile = '';
        sftpContent = '';
        sftpSavedContent = '';
      }
      sftpHostId = targetHostId;
      sftpEntries = [...list].sort((a, b) => {
        if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
        return a.name.localeCompare(b.name);
      });
    } catch (err) {
      if (seq !== sftpSeq) return;
      const msg = String(err);
      sftpError = msg;
      checkHostKeyChanged(msg);
      onLog('sftp', 'err', msg);
    } finally {
      if (seq === sftpSeq) sftpLoading = false;
    }
  }

  async function sftpUp() {
    if (sftpDir === '.' || sftpDir === '/') return;
    const parts = sftpDir.replace(/\/+$/, '').split('/');
    parts.pop();
    sftpDir = parts.join('/') || (sftpDir.startsWith('/') ? '/' : '.');
    await loadSFTP();
  }

  async function openSFTPFile(entry: SFTPEntry) {
    if (!activeHost) return;
    const targetHostId = activeHost.id;
    if (entry.isDir) {
      sftpDir = entry.path;
      await loadSFTP();
      return;
    }
    const seq = ++sftpSeq;
    sftpError = '';
    try {
      const txt = await sshApi.sftpReadText(targetHostId, entry.path);
      if (seq !== sftpSeq || activeHost?.id !== targetHostId) return;
      sftpHostId = targetHostId;
      sftpFile = entry.path;
      sftpContent = txt.content;
      sftpSavedContent = txt.content;
      sftpEditMtime = txt.modTimeUnix;
      sftpEditModalOpen = true;
    } catch (err) {
      if (seq !== sftpSeq) return;
      const msg = String(err);
      sftpError = msg;
      onLog('sftp', 'err', msg);
    }
  }

  function saveSFTPFile() {
    if (!activeHost || !sftpFile || !sftpHostId || activeHost.id !== sftpHostId) return;
    const host = activeHost;
    const targetPath = sftpFile;
    const targetContent = sftpContent;
    const performWrite = async () => {
      if (sftpHostId !== host.id) return;
      try {
        await sshApi.sftpWriteFile(host.id, targetPath, targetContent);
        if (sftpHostId === host.id && sftpFile === targetPath) {
          sftpSavedContent = targetContent;
        }
        onLog('sftp', 'ok', `Saved ${targetPath} on ${host.label}`);
      } catch (err) {
        onLog('sftp', 'err', String(err));
      }
    };
    if (host.env === 'production') {
      confirmState = {
        title: `Overwrite file on production (${host.label})?`,
        message: 'This host is tagged production. Confirm before saving changes over SFTP.',
        detail: targetPath,
        confirmLabel: 'Save file',
        danger: true,
        run: performWrite,
      };
      return;
    }
    void performWrite();
  }

  async function saveSnippet() {
    if (!snipName.trim() || !snipCmd.trim()) return;
    try {
      await sshApi.saveSnippet({
        id: '',
        name: snipName.trim(),
        command: snipCmd.trim(),
        category: 'deploy',
        envGuard: snipEnvGuard,
      });
      invalidateCache('ssh:snippets');
      snipName = '';
      snipCmd = '';
      await refresh(false, 'snippets');
    } catch (err) {
      onLog('ssh', 'err', String(err));
    }
  }

  function askDeleteSnippet(s: Snippet) {
    confirmState = {
      title: `Delete snippet "${s.name}"?`,
      message: 'Remove this quick command snippet?',
      detail: s.command,
      confirmLabel: 'Delete',
      danger: true,
      run: async () => {
        try {
          await sshApi.deleteSnippet(s.id);
          invalidateCache('ssh:snippets');
          await refresh(false, 'snippets');
        } catch (err) {
          onLog('ssh', 'err', String(err));
        }
      },
    };
  }

  async function startTunnel() {
    if (!activeHost) return;
    try {
      await sshApi.startSSHTunnel(`${activeHost.id}-${tunLocal}`, activeHost.id, Number(tunLocal), tunRemote.trim());
      invalidateCache('ssh:tunnels');
      await refresh(false, 'tunnels');
    } catch (err) {
      const msg = String(err);
      checkHostKeyChanged(msg);
      onLog('ssh', 'err', msg);
    }
  }

  async function stopTunnel(id: string) {
    try {
      await sshApi.stopSSHTunnel(id);
      invalidateCache('ssh:tunnels');
      await refresh(false, 'tunnels');
    } catch (err) {
      onLog('ssh', 'err', String(err));
    }
  }

  function handleTabStreamError(tab: SessionTab, msg: string) {
    if (msg.includes('TOFU_REQUIRED_JSON:')) {
      const tofu = parseTofuError(msg);
      if (!tofu) {
        onLog('ssh', 'err', 'Host key verification payload was malformed and could not be parsed.');
        return;
      }
      tofuModal = {
        challengeId: tofu.challengeId,
        host: tofu.host,
        keyType: tofu.keyType,
        fp: tofu.fingerprint,
        authorized: Boolean(tofu.authorized),
        tabId: tab.tabId,
        pendingCmd: '',
        isPTY: true,
      };
      return;
    }
    checkHostKeyChanged(msg);
    onLog('ssh', 'err', msg);
  }

  function openCtx(e: MouseEvent, host: SSHHost) {
    pickHost(host.id);
    if (isDesktop) {
      e.preventDefault();
      void coreApi.openSSHHostContextMenu(host.id, Math.round(e.clientX), Math.round(e.clientY), currentWindowName);
    }
  }

  $effect(() => {
    if (!isPopout || !onPopoutTitleChange) return;
    onPopoutTitleChange(activeHost?.label ?? '');
  });

  let offCtxAction: (() => void) | null = null;
  onMount(() => {
    void refresh(true, false);
    if (isDesktop) {
      offCtxAction = Events.On('ssh:ctx-action', (event) => {
        const payload = (event.data ?? {}) as { action?: string; hostId?: string; window?: string };
        if (!shouldHandleWindowEvent(payload.window, currentWindowName)) return;
        const host = hosts.find((h) => h.id === payload.hostId);
        if (!host) return;
        switch (payload.action) {
          case 'connect':
            openSessionTab(host, 'pty');
            break;
          case 'copy': {
            const cmd = `ssh ${host.username ? `${host.username}@` : ''}${host.host}${host.port && host.port !== 22 ? ` -p ${host.port}` : ''}`;
            void copyText(cmd).then((ok) => {
              onLog('ssh', ok ? 'ok' : 'warn', ok ? `Copied: ${cmd}` : 'Clipboard write failed');
            });
            break;
          }
          case 'edit':
            openEditHostModal(host);
            break;
          case 'delete':
            askDeleteHost(host);
            break;
        }
      });
    }
  });
  onDestroy(() => {
    offCtxAction?.();
    offCtxAction = null;
  });
</script>

<div class="workbench">
  <header class="wb-toolbar">
    <UiButton
      variant="icon"
      size="sm"
      icon="panel-left"
      active={showSidebar}
      ariaPressed={showSidebar}
      ariaLabel="Toggle sessions sidebar"
      title="Sessions"
      onclick={toggleSidebar}
    />
    <h1 class="wb-toolbar-title">SSH</h1>
    {#if activeHost}
      {@const activeConn = hostConnState(activeHost.id)}
      <span class="wb-toolbar-sep" aria-hidden="true"></span>
      <div class="wb-toolbar-meta ssh-conn">
        <UiStatusDot tone={connDotTone(activeConn)} title={activeConn} />
        <span class="mono truncate">{activeHost.username}@{activeHost.host}:{activeHost.port}</span>
        <span class="env-pill {envBadgeClass(activeHost.env)}">{envShort(activeHost.env)}</span>
      </div>
    {/if}
    <div class="wb-toolbar-spacer"></div>
    <div class="wb-toolbar-actions">
      <UiButton variant="primary" size="sm" icon="plus" onclick={openNewHostModal}>New Host</UiButton>
      {#if activeHost}
        <UiButton size="sm" variant="ghost" onclick={() => openEditHostModal(activeHost)}>Edit</UiButton>
      {/if}
      <UiDropdownMenu
        align="end"
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        ariaLabel="More SSH actions"
        items={toolbarMenuItems}
      />
      <span class="wb-toolbar-sep" aria-hidden="true"></span>
      <button
        class="btn btn-sm btn-ghost drawer-toggle"
        class:active={drawerTab === 'sftp'}
        type="button"
        aria-pressed={drawerTab === 'sftp'}
        onclick={() => toggleDrawer('sftp')}
      >
        SFTP
      </button>
      <button
        class="btn btn-sm btn-ghost drawer-toggle"
        class:active={drawerTab === 'tunnels'}
        type="button"
        aria-pressed={drawerTab === 'tunnels'}
        onclick={() => toggleDrawer('tunnels')}
      >
        Tunnels{#if tunnels.length > 0}&nbsp;({tunnels.length}){/if}
      </button>
      <button
        class="btn btn-sm btn-ghost drawer-toggle"
        class:active={drawerTab === 'snippets'}
        type="button"
        aria-pressed={drawerTab === 'snippets'}
        onclick={() => toggleDrawer('snippets')}
      >
        Snippets{#if snippets.length > 0}&nbsp;({snippets.length}){/if}
      </button>
    </div>
  </header>

  {#if loadError}
    <div class="inline-banner err" role="alert">
      <span class="truncate">Could not load SSH data: {loadError}</span>
      <UiButton size="sm" variant="ghost" onclick={() => void refresh(true, true)}>Retry</UiButton>
    </div>
  {/if}

  {#if hostKeyChangedMsg}
    <div class="inline-banner warn" role="alert">
      <span class="truncate">
        <strong>HOST KEY CHANGED:</strong>
        {hostKeyChangedMsg} Verify the change out-of-band before removing the old key.
      </span>
      <div class="row-gap-sm banner-acts">
        {#if onOpenSafetySettings}
          <UiButton size="sm" variant="ghost" onclick={onOpenSafetySettings}>Settings → Safety</UiButton>
        {/if}
        <UiButton size="sm" variant="ghost" onclick={() => (hostKeyChangedMsg = '')}>Dismiss</UiButton>
      </div>
    </div>
  {/if}

  <div class="wb-body ssh-body">
    {#if showSidebar}
      <SshSessionSidebar
        {groupedHosts}
        totalHostsCount={hosts.length}
        {loading}
        {selectedId}
        {search}
        disableContextMenu={isDesktop}
        contextMenuItems={hostContextMenuItems}
        onSearchChange={(val) => (search = val)}
        onSelect={pickHost}
        onConnect={(h) => openSessionTab(h, 'pty')}
        onPopOutHost={isDesktop ? (h) => void coreApi.openModuleWindow('ssh', h.id) : undefined}
        onEdit={openEditHostModal}
        onNew={openNewHostModal}
        onContextMenu={openCtx}
        connStateFor={hostConnState}
        {envBadgeClass}
        {envShort}
      />
    {/if}

    <SshWorkspacePane
      {hosts}
      {tabs}
      {activeTabId}
      {selectedHost}
      {activeHost}
      {snippets}
      {quickCmd}
      {isActive}
      {fontSize}
      connStateFor={hostConnState}
      {envBadgeClass}
      {envShort}
      onSelectTab={(id) => (activeTabId = id)}
      onCloseTab={closeTab}
      onToggleTabMode={toggleTabMode}
      onReconnectTab={reconnectTab}
      onOpenSessionTab={openSessionTab}
      onOpenNewHostModal={openNewHostModal}
      onOpenEditHostModal={openEditHostModal}
      onPopOutHost={isDesktop ? (h) => void coreApi.openModuleWindow('ssh', h.id) : undefined}
      onStartTabPTY={startTabPTY}
      onTabStreamError={handleTabStreamError}
      onTabStatus={(tabId, st) => {
        tabs = tabs.map((t) => (t.tabId === tabId ? { ...t, status: st } : t));
      }}
      onManageSnippets={() => (drawerTab = 'snippets')}
      onQuickCmdChange={(v) => (quickCmd = v)}
      onSendCommand={sendCommand}
    />

    {#if drawerTab !== 'none'}
      <SshInspectorDrawer
        {drawerTab}
        {hosts}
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
        {tunnels}
        {tunLocal}
        {tunRemote}
        {snippets}
        {snipName}
        {snipCmd}
        {snipEnvGuard}
        connStateFor={hostConnState}
        {envBadgeClass}
        {envShort}
        onClose={() => (drawerTab = 'none')}
        onSftpDirChange={(v) => (sftpDir = v)}
        onSftpContentChange={(v) => (sftpContent = v)}
        onSftpUp={sftpUp}
        onSftpLoad={loadSFTP}
        onSftpOpen={openSFTPFile}
        onSftpSave={saveSFTPFile}
        onTunLocalChange={(v) => (tunLocal = v)}
        onTunRemoteChange={(v) => (tunRemote = v)}
        onStartTunnel={startTunnel}
        onStopTunnel={stopTunnel}
        onSnipNameChange={(v) => (snipName = v)}
        onSnipCmdChange={(v) => (snipCmd = v)}
        onSnipEnvGuardChange={(v) => (snipEnvGuard = v)}
        onSaveSnippet={saveSnippet}
        onRunSnippet={sendCommand}
        onDeleteSnippet={askDeleteSnippet}
        {onLog}
      />
    {/if}
  </div>
</div>

<SshV18Modals
  {hosts}
  sftpEditOpen={sftpEditModalOpen}
  sftpHost={activeHost}
  sftpPath={sftpFile}
  bind:sftpContent
  bind:sftpModTime={sftpEditMtime}
  onCloseSftpEdit={() => (sftpEditModalOpen = false)}
  {keygenOpen}
  onCloseKeygen={() => (keygenOpen = false)}
  {multiHostOpen}
  onCloseMultiHost={() => (multiHostOpen = false)}
  {onLog}
/>

<HostEditorModal
  open={editorOpen}
  {editingExisting}
  {hostForm}
  {hostSecret}
  {hosts}
  saving={savingHost}
  activeTabCount={editorActiveTabCount}
  activeTunnelCount={editorActiveTunnelCount}
  onClose={() => {
    if (!savingHost) editorOpen = false;
  }}
  onSave={saveHost}
  onDelete={askDeleteHost}
  onPickKey={pickKeyFile}
  onFormChange={(next) => (hostForm = next)}
  onSecretChange={(val) => (hostSecret = val)}
/>

<UiDialog
  open={Boolean(tofuModal)}
  onClose={cancelTofu}
  title="Verify host key fingerprint"
  level="top"
  width="520px"
  initialFocus=".tofu-cancel"
>
  {#if tofuModal}
    <div class="stack">
      <p class="tofu-lead">
        First connection to <strong>{tofuModal.host}</strong> ({tofuModal.keyType}). Confirm this fingerprint
        out-of-band before trusting.
      </p>
      <div class="tofu-warn">
        Accepting an unverified or unexpected host key can expose credentials to a man-in-the-middle (MITM) attack.
      </div>
      <div class="fp-row">
        <pre class="fp">{tofuModal.fp}</pre>
        <UiButton size="sm" icon="copy" onclick={() => void copyTofuFingerprint()}>Copy fingerprint</UiButton>
      </div>
      <div class="tofu-note">
        If a previously trusted host rotated keys (<code>HOST KEY CHANGED</code>), revoke the old entry in
        {#if onOpenSafetySettings}
          <button
            class="link-btn"
            type="button"
            onclick={() => {
              cancelTofu();
              onOpenSafetySettings();
            }}
          >
            Settings → Safety
          </button>
        {:else}
          Settings → Safety
        {/if}.
      </div>
      <div class="form-actions">
        <UiButton className="tofu-cancel" onclick={cancelTofu}>Cancel</UiButton>
        <UiButton variant="primary" onclick={trustAndRetry}>Trust and connect</UiButton>
      </div>
    </div>
  {/if}
</UiDialog>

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
  .ssh-conn {
    gap: 6px;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    font-weight: 600;
    text-transform: uppercase;
    padding: 0 4px;
    border-radius: var(--radius-xs);
    color: var(--muted);
    flex: none;
  }
  .env-pill.red {
    color: var(--red);
    background: var(--red-bg);
  }
  .env-pill.warn {
    color: var(--accent);
    background: var(--accent-bg);
  }
  .env-pill.ok {
    color: var(--teal);
    background: var(--teal-bg);
  }
  .drawer-toggle {
    position: relative;
  }
  .drawer-toggle.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .drawer-toggle.active::after {
    content: '';
    position: absolute;
    left: 6px;
    right: 6px;
    bottom: 0;
    height: var(--indicator-w);
    background: var(--accent);
  }
  .banner-acts {
    flex: none;
  }
  .ssh-body {
    flex-direction: row;
    position: relative;
  }
  .tofu-lead {
    margin: 0;
    font-size: 0.9286rem;
  }
  .tofu-warn {
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--red-border);
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.8571rem;
    line-height: 1.45;
  }
  .fp-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .fp {
    flex: 1;
    min-width: 0;
    margin: 0;
    padding: 10px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    overflow-x: auto;
  }
  .tofu-note {
    font-size: 0.8571rem;
    color: var(--text-2);
    line-height: 1.45;
  }
  .link-btn {
    color: var(--accent);
    text-decoration: underline;
    font-size: inherit;
    padding: 0;
  }
</style>
