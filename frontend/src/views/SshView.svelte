<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import SshSessionSidebar from './ssh/SshSessionSidebar.svelte';
  import SshWorkspacePane from './ssh/SshWorkspacePane.svelte';
  import SshInspectorDrawer from './ssh/SshInspectorDrawer.svelte';
  import HostEditorModal from './ssh/HostEditorModal.svelte';
  import { coreApi } from '../lib/coreApi';
  import { focusTrap } from '../lib/focusTrap';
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

  // Context menu & modals
  let ctxMenu = $state<{ x: number; y: number; host: SSHHost } | null>(null);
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

  function connDotColor(state?: string): string {
    if (state === 'connected') return 'var(--teal)';
    if (state === 'connecting') return 'var(--accent)';
    if (state === 'error') return 'var(--red)';
    return 'var(--muted)';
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
    ctxMenu = null;
    editingExisting = false;
    hostForm = emptyHost();
    hostSecret = '';
    editorOpen = true;
  }

  function openEditHostModal(h: SSHHost) {
    ctxMenu = null;
    editingExisting = true;
    hostForm = { ...h };
    hostSecret = '';
    editorOpen = true;
  }

  function duplicateHost(h: SSHHost) {
    ctxMenu = null;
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
    ctxMenu = null;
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
    ctxMenu = null;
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
      const content = await sshApi.sftpReadFile(targetHostId, entry.path);
      if (seq !== sftpSeq || activeHost?.id !== targetHostId) return;
      sftpHostId = targetHostId;
      sftpFile = entry.path;
      sftpContent = content;
      sftpSavedContent = content;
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
    e.preventDefault();
    pickHost(host.id);
    if (coreApi.isDesktop()) {
      void coreApi.openSSHHostContextMenu(host.id, Math.round(e.clientX), Math.round(e.clientY), currentWindowName);
      return;
    }
    ctxMenu = {
      x: Math.min(e.clientX, window.innerWidth - 180),
      y: Math.min(e.clientY, window.innerHeight - 170),
      host,
    };
  }

  $effect(() => {
    if (!isPopout || !onPopoutTitleChange) return;
    onPopoutTitleChange(activeHost?.label ?? '');
  });

  let offCtxAction: (() => void) | null = null;
  onMount(() => {
    void refresh(true, false);
    if (coreApi.isDesktop()) {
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

<svelte:window
  onclick={() => (ctxMenu = null)}
  onkeydown={(e) => {
    if (e.key !== 'Escape' || confirmState || tofuModal || editorOpen) return;
    if (ctxMenu) ctxMenu = null;
  }}
/>

<div class="wt-root">
  <!-- Compact WindTerm Top Toolbar -->
  <div class="wt-toolbar">
    <div class="wt-tb-left">
      <button
        class="wt-btn"
        class:active={showSidebar}
        type="button"
        aria-pressed={showSidebar}
        onclick={toggleSidebar}
      >
        Sessions
      </button>
      <span class="wt-title">SSH</span>
      {#if activeHost}
        {@const activeConn = hostConnState(activeHost.id)}
        <span class="wt-conn mono muted">
          <span class="dot" title={activeConn} style="background:{connDotColor(activeConn)};"></span>
          {activeHost.username}@{activeHost.host}:{activeHost.port}
          <span class="env-pill {envBadgeClass(activeHost.env)}">{envShort(activeHost.env)}</span>
        </span>
      {/if}
    </div>
    <div class="wt-tb-right">
      <button class="wt-btn primary" type="button" onclick={openNewHostModal}>
        <Icon name="plus" size={14} /> New Host
      </button>
      {#if activeHost}
        <button class="wt-btn" type="button" onclick={() => openEditHostModal(activeHost)}>Edit Host</button>
      {/if}
      <span class="sep"></span>
      <button
        class="wt-btn"
        class:active={drawerTab === 'sftp'}
        type="button"
        aria-pressed={drawerTab === 'sftp'}
        onclick={() => toggleDrawer('sftp')}
      >
        SFTP
      </button>
      <button
        class="wt-btn"
        class:active={drawerTab === 'tunnels'}
        type="button"
        aria-pressed={drawerTab === 'tunnels'}
        onclick={() => toggleDrawer('tunnels')}
      >
        Tunnels ({tunnels.length})
      </button>
      <button
        class="wt-btn"
        class:active={drawerTab === 'snippets'}
        type="button"
        aria-pressed={drawerTab === 'snippets'}
        onclick={() => toggleDrawer('snippets')}
      >
        Snippets ({snippets.length})
      </button>
    </div>
  </div>

  {#if loadError}
    <div class="wt-banner err" role="alert">
      <span>Could not load SSH data: {loadError}</span>
      <button class="btn btn-sm" type="button" onclick={() => void refresh(true, true)}>Retry</button>
    </div>
  {/if}

  {#if hostKeyChangedMsg}
    <div class="wt-banner warn" role="alert">
      <span class="trunc">
        <strong>HOST KEY CHANGED:</strong>
        {hostKeyChangedMsg} Verify the change out-of-band before removing the old key.
      </span>
      <div class="actions" style="flex:none;">
        {#if onOpenSafetySettings}
          <button class="btn btn-sm" type="button" onclick={onOpenSafetySettings}>Settings -> Safety</button>
        {/if}
        <button class="btn btn-sm" type="button" onclick={() => (hostKeyChangedMsg = '')}>Dismiss</button>
      </div>
    </div>
  {/if}

  <!-- 3-Pane IDE Split -->
  <div class="wt-body">
    {#if showSidebar}
      <SshSessionSidebar
        {groupedHosts}
        totalHostsCount={hosts.length}
        {loading}
        {selectedId}
        {search}
        onSearchChange={(val) => (search = val)}
        onSelect={pickHost}
        onConnect={(h) => openSessionTab(h, 'pty')}
        onPopOutHost={coreApi.isDesktop() ? (h) => void coreApi.openModuleWindow('ssh', h.id) : undefined}
        onEdit={openEditHostModal}
        onNew={openNewHostModal}
        onContextMenu={openCtx}
        connStateFor={hostConnState}
        {connDotColor}
        {envBadgeClass}
        {envShort}
      />
    {/if}

    <!-- Center Tabbed Terminal Pane -->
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
      {connDotColor}
      {envBadgeClass}
      {envShort}
      onSelectTab={(id) => (activeTabId = id)}
      onCloseTab={closeTab}
      onToggleTabMode={toggleTabMode}
      onReconnectTab={reconnectTab}
      onOpenSessionTab={openSessionTab}
      onOpenNewHostModal={openNewHostModal}
      onOpenEditHostModal={openEditHostModal}
      onPopOutHost={coreApi.isDesktop() ? (h) => void coreApi.openModuleWindow('ssh', h.id) : undefined}
      onStartTabPTY={startTabPTY}
      onTabStreamError={handleTabStreamError}
      onTabStatus={(tabId, st) => {
        tabs = tabs.map((t) => (t.tabId === tabId ? { ...t, status: st } : t));
      }}
      onManageSnippets={() => (drawerTab = 'snippets')}
      onQuickCmdChange={(v) => (quickCmd = v)}
      onSendCommand={sendCommand}
    />

    <!-- Right Toggleable Inspector Drawer -->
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
        {connDotColor}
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

<!-- Right-click Context Menu -->
{#if ctxMenu}
  <div class="ctx-menu" style="left:{ctxMenu.x}px;top:{ctxMenu.y}px;" role="menu">
    <button type="button" role="menuitem" onclick={() => ctxMenu && openSessionTab(ctxMenu.host, 'pty')}>
      Connect (Shell)
    </button>
    <button type="button" role="menuitem" onclick={() => ctxMenu && openSessionTab(ctxMenu.host, 'cmd')}>
      Open Cmd Runner
    </button>
    {#if coreApi.isDesktop()}
      <button
        type="button"
        role="menuitem"
        onclick={() => {
          if (!ctxMenu) return;
          const hostId = ctxMenu.host.id;
          ctxMenu = null;
          void coreApi.openModuleWindow('ssh', hostId);
        }}
      >
        Open in new window
      </button>
    {/if}
    <button type="button" role="menuitem" onclick={() => ctxMenu && openEditHostModal(ctxMenu.host)}>
      Edit host details…
    </button>
    <button type="button" role="menuitem" onclick={() => ctxMenu && duplicateHost(ctxMenu.host)}>Duplicate host</button>
    <button type="button" role="menuitem" class="danger" onclick={() => ctxMenu && askDeleteHost(ctxMenu.host)}>
      Delete host
    </button>
  </div>
{/if}

<!-- Host Create / Edit Modal -->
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

{#if tofuModal}
  <div
    class="veil"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) cancelTofu();
    }}
  >
    <div
      class="modal modal-scroll"
      role="dialog"
      aria-modal="true"
      aria-label="Verify host key"
      use:focusTrap={{ active: Boolean(tofuModal), initialFocus: '.tofu-cancel', onEscape: cancelTofu }}
    >
      <h2>Verify host key fingerprint</h2>
      <p style="margin:0;font-size:13px;">
        First connection to <strong>{tofuModal.host}</strong> ({tofuModal.keyType}). Confirm this fingerprint
        out-of-band before trusting.
      </p>
      <div class="tofu-warn">
        Accepting an unverified or unexpected host key can expose credentials to a man-in-the-middle (MITM) attack.
      </div>
      <div class="fp-row">
        <pre class="fp">{tofuModal.fp}</pre>
        <button class="btn btn-sm" type="button" onclick={() => void copyTofuFingerprint()}>Copy fingerprint</button>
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
            Settings -> Safety
          </button>
        {:else}
          Settings -> Safety
        {/if}.
      </div>
      <div class="actions" style="justify-content:flex-end;">
        <button class="btn tofu-cancel" type="button" onclick={cancelTofu}>Cancel</button>
        <button class="btn btn-primary" type="button" onclick={trustAndRetry}>Trust and connect</button>
      </div>
    </div>
  </div>
{/if}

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
  .wt-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 220px;
    border: 1px solid var(--border);
    border-radius: 6px;
    overflow: hidden;
    background: var(--bg-deep);
  }
  .wt-toolbar {
    min-height: 38px;
    flex: none;
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 10px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    gap: 8px;
    overflow-x: auto;
  }
  .wt-tb-left,
  .wt-tb-right {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .wt-tb-right {
    flex: none;
  }
  .wt-title {
    font-family: var(--font-display);
    font-weight: 700;
    font-size: 13px;
    margin: 0 4px;
    white-space: nowrap;
  }
  .wt-conn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 11px;
    font-weight: 600;
    text-transform: uppercase;
    padding: 1px 5px;
    border-radius: 3px;
    border: 1px solid var(--border);
    color: var(--muted);
    flex: none;
  }
  .env-pill.red {
    color: var(--red);
    border-color: var(--banner-prod-border);
    background: var(--red-bg);
  }
  .env-pill.warn {
    color: var(--accent);
    border-color: var(--accent-border);
    background: var(--accent-bg);
  }
  .env-pill.ok {
    color: var(--teal);
    border-color: var(--border);
  }
  .sep {
    width: 1px;
    height: 18px;
    background: var(--border);
    margin: 0 2px;
    flex: none;
  }
  .wt-btn {
    height: 26px;
    padding: 0 9px;
    border-radius: 4px;
    font-size: 12px;
    color: var(--text-2);
    border: 1px solid transparent;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    white-space: nowrap;
    flex: none;
  }
  .wt-btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .wt-btn.active {
    background: var(--accent-bg);
    color: var(--accent);
    border-color: var(--accent-border);
  }
  .wt-btn.primary {
    background: var(--accent);
    color: var(--accent-ink);
    font-weight: 600;
  }
  .wt-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: var(--list-row-pad);
    font-size: 12px;
    flex: none;
    border-bottom: 1px solid var(--border);
  }
  .wt-banner.err {
    background: var(--red-bg);
    color: var(--red);
    border-bottom-color: var(--red-border);
  }
  .wt-banner.warn {
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
    border-bottom-color: var(--accent-border);
  }
  .trunc {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }

  .wt-body {
    flex: 1;
    min-height: 0;
    display: flex;
    position: relative;
    overflow: hidden;
  }
  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    flex: none;
  }

  .ctx-menu {
    position: fixed;
    z-index: 120;
    width: 174px;
    padding: 4px;
    border-radius: 6px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    box-shadow: var(--shadow-lg);
    display: flex;
    flex-direction: column;
  }
  .ctx-menu button {
    text-align: left;
    padding: 7px 10px;
    border-radius: 4px;
    font-size: 12.5px;
    color: var(--text);
  }
  .ctx-menu button:hover {
    background: var(--surface-2);
  }
  .ctx-menu button.danger {
    color: var(--red);
  }

  .veil {
    position: fixed;
    inset: 0;
    background: var(--overlay);
    display: grid;
    place-items: center;
    z-index: 100;
  }
  .modal {
    width: min(520px, 94vw);
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: 8px;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    box-shadow: var(--shadow-lg);
  }
  .modal h2 {
    margin: 0;
    font-family: var(--font-display);
    font-size: 17px;
  }
  .tofu-warn {
    padding: 8px 10px;
    border-radius: 5px;
    border: 1px solid var(--red-border);
    background: var(--red-bg);
    color: var(--red);
    font-size: 12px;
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
    border-radius: 5px;
    font-family: var(--font-mono);
    font-size: 13px;
    overflow-x: auto;
  }
  .tofu-note {
    font-size: 12px;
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
