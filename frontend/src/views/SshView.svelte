<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import XTermPane from '../components/XTermPane.svelte';
  import SshSessionSidebar from './ssh/SshSessionSidebar.svelte';
  import SshInspectorDrawer from './ssh/SshInspectorDrawer.svelte';
  import HostEditorModal from './ssh/HostEditorModal.svelte';
  import { backend } from '../lib/backend';
  import { loadPref, savePref } from '../lib/ui';
  import type { SFTPEntry, Snippet, SSHHost, SSHTunnelStatus } from '../lib/types';

  interface Props {
    onLog: (source: string, level: string, message: string) => void;
  }

  interface SessionTab {
    tabId: string;
    hostId: string;
    label: string;
    env: string;
    mode: 'pty' | 'cmd';
    status: 'connecting' | 'connected' | 'error' | 'closed' | 'idle';
    cmdOut: string;
  }

  let { onLog }: Props = $props();
  let hosts = $state<SSHHost[]>([]);
  let snippets = $state<Snippet[]>([]);
  let tunnels = $state<SSHTunnelStatus[]>([]);
  let selectedId = $state(loadPref('sshHostId', ''));
  let search = $state('');

  // Multi-pane WindTerm state
  let showSidebar = $state(loadPref('sshSidebar', 'true') === 'true');
  let drawerTab = $state<'none' | 'sftp' | 'tunnels' | 'snippets'>('none');
  let tabs = $state<SessionTab[]>([]);
  let activeTabId = $state('');
  let tabSeq = 0;

  // Quick bar command
  let quickCmd = $state('');

  // SFTP drawer state
  let sftpHostId = $state('');
  let sftpDir = $state('.');
  let sftpEntries = $state<SFTPEntry[]>([]);
  let sftpFile = $state('');
  let sftpContent = $state('');
  let sftpSeq = 0;

  // Tunnels & snippets inputs
  let tunLocal = $state(15432);
  let tunRemote = $state('127.0.0.1:5432');
  let snipName = $state('');
  let snipCmd = $state('');

  // Host Editor Modal (Create + Edit)
  let editorOpen = $state(false);
  let editingExisting = $state(false);
  let hostForm = $state<SSHHost>(emptyHost());
  let hostSecret = $state('');

  // Context menu & modals
  let ctxMenu = $state<{ x: number; y: number; host: SSHHost } | null>(null);
  let confirmState = $state<{ title: string; message: string; detail: string; confirmLabel: string; danger: boolean; run: () => void } | null>(null);
  let tofuModal = $state<{ challengeId: string; host: string; keyType: string; fp: string; authorized: boolean; tabId: string; pendingCmd: string; isPTY: boolean } | null>(null);

  function emptyHost(): SSHHost {
    return { id: '', label: '', host: '', port: 22, username: 'deploy', authType: 'key', keyPath: '', secretRef: '', jumpHostId: '', env: 'staging', folder: '' };
  }

  const selectedHost = $derived(hosts.find((h) => h.id === selectedId) ?? null);
  const activeTab = $derived(tabs.find((t) => t.tabId === activeTabId) ?? null);
  const activeHost = $derived(activeTab ? hosts.find((h) => h.id === activeTab.hostId) ?? null : selectedHost);
  const sftpMatchesActive = $derived(Boolean(activeHost && sftpHostId && activeHost.id === sftpHostId));
  const sftpTargetHost = $derived(hosts.find((h) => h.id === sftpHostId) ?? null);

  $effect(() => {
    const curId = activeHost?.id ?? '';
    untrack(() => {
      if (sftpHostId && curId !== sftpHostId) {
        sftpSeq++;
        sftpHostId = '';
        sftpDir = '.';
        sftpEntries = [];
        sftpFile = '';
        sftpContent = '';
      }
    });
  });

  const groupedHosts = $derived.by(() => {
    const q = search.trim().toLowerCase();
    const filtered = hosts.filter((h) =>
      !q ||
      h.label.toLowerCase().includes(q) ||
      h.host.toLowerCase().includes(q) ||
      h.username.toLowerCase().includes(q) ||
      (h.folder || '').toLowerCase().includes(q)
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

  async function refresh() {
    hosts = await backend.listSSHHosts();
    snippets = await backend.listSnippets();
    tunnels = await backend.listSSHTunnels();
    if (hosts.length > 0 && !hosts.some((h) => h.id === selectedId)) {
      selectedId = hosts[0].id;
      savePref('sshHostId', selectedId);
    }
  }

  function pickHost(id: string) {
    selectedId = id;
    savePref('sshHostId', id);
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
    if (!hostForm.label.trim() || !hostForm.host.trim()) return;
    try {
      const saved = await backend.saveSSHHost(hostForm, hostSecret);
      // Update any open tab labels/env if renamed.
      tabs = tabs.map((t) => (t.hostId === saved.id ? { ...t, label: saved.label, env: saved.env } : t));
      hostSecret = '';
      editorOpen = false;
      pickHost(saved.id);
      onLog('ssh', 'ok', `${editingExisting ? 'Updated' : 'Saved'} host ${saved.label}`);
      await refresh();
    } catch (err) {
      onLog('ssh', 'err', String(err));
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
        tabs = tabs.filter((x) => x.hostId !== h.id);
        if (activeTabId && !tabs.some((x) => x.tabId === activeTabId)) {
          activeTabId = tabs[0]?.tabId ?? '';
        }
        await backend.deleteSSHHost(h.id);
        editorOpen = false;
        onLog('ssh', 'info', `Deleted host ${h.label}`);
        await refresh();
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
    const tabId = `ssh-${h.id}-${++tabSeq}`;
    const next: SessionTab = {
      tabId,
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
    tabs = tabs.map((t) => (t.tabId === tab.tabId ? { ...t, mode: nextMode } : t));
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

  async function startTabPTY(tab: SessionTab, cols: number, rows: number) {
    try {
      await backend.startSSHPTY(tab.tabId, tab.hostId, cols, rows);
    } catch (err) {
      const msg = String(err);
      if (msg.includes('TOFU_REQUIRED_JSON:')) {
        const tofu = parseTofuError(msg);
        if (!tofu) {
          throw new Error('Host key verification payload was malformed and could not be parsed.');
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
        throw new Error(TOFU_SENTINEL);
      }
      throw err;
    }
  }

  async function execCmdOnTab(tab: SessionTab, command: string) {
    try {
      const res = await backend.runSSHCommand(tab.hostId, command);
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
      tabs = tabs.map((t) => (t.tabId === tab.tabId ? { ...t, cmdOut: msg } : t));
      onLog('ssh', 'err', msg);
    }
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
          await backend.writeSSHPTY(targetTab.tabId, clean + '\r');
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
      const guardNote = snippet?.envGuard === 'confirm-prod' ? ` Snippet "${snippet.name}" requires confirmation on production.` : '';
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
    execute();
  }

  function cancelTofu() {
    const modal = tofuModal;
    tofuModal = null;
    if (modal?.isPTY) {
      closeTab(modal.tabId);
    }
  }

  async function trustAndRetry() {
    if (!tofuModal) return;
    const { challengeId, tabId, pendingCmd, isPTY } = tofuModal;
    try {
      await backend.trustSSHHostChallenge(challengeId);
      tofuModal = null;
      if (isPTY) {
        // Recreate tabId key to force fresh XTermPane mount & connect.
        const old = tabs.find((t) => t.tabId === tabId);
        if (old) {
          const nextId = `ssh-${old.hostId}-${++tabSeq}`;
          tabs = tabs.map((t) => (t.tabId === tabId ? { ...t, tabId: nextId, status: 'connecting' } : t));
          activeTabId = nextId;
        }
      } else {
        const tab = tabs.find((t) => t.tabId === tabId);
        if (tab) await execCmdOnTab(tab, pendingCmd);
      }
    } catch (err) {
      onLog('ssh', 'err', String(err));
    }
  }

  async function pickKeyFile() {
    const picked = await backend.pickFile('Select SSH private key', 'SSH Keys', '*');
    if (picked) hostForm.keyPath = picked;
  }

  function toggleSidebar() {
    showSidebar = !showSidebar;
    savePref('sshSidebar', String(showSidebar));
  }

  function toggleDrawer(kind: 'sftp' | 'tunnels' | 'snippets') {
    drawerTab = drawerTab === kind ? 'none' : kind;
    if (drawerTab === 'sftp' && activeHost) loadSFTP();
  }

  async function loadSFTP() {
    if (!activeHost) return;
    const targetHostId = activeHost.id;
    const targetDir = sftpDir;
    const seq = ++sftpSeq;
    try {
      const list = await backend.sftpList(targetHostId, targetDir);
      if (seq !== sftpSeq || activeHost?.id !== targetHostId) return;
      if (sftpHostId !== targetHostId) {
        sftpFile = '';
        sftpContent = '';
      }
      sftpHostId = targetHostId;
      sftpEntries = [...list].sort((a, b) => {
        if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
        return a.name.localeCompare(b.name);
      });
    } catch (err) {
      if (seq !== sftpSeq) return;
      onLog('sftp', 'err', String(err));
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
    try {
      const content = await backend.sftpReadFile(targetHostId, entry.path);
      if (seq !== sftpSeq || activeHost?.id !== targetHostId) return;
      sftpHostId = targetHostId;
      sftpFile = entry.path;
      sftpContent = content;
    } catch (err) {
      if (seq !== sftpSeq) return;
      onLog('sftp', 'err', String(err));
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
        await backend.sftpWriteFile(host.id, targetPath, targetContent);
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
        run: () => {
          void performWrite();
        },
      };
      return;
    }
    void performWrite();
  }

  async function saveSnippet() {
    if (!snipName.trim() || !snipCmd.trim()) return;
    await backend.saveSnippet({ id: '', name: snipName.trim(), command: snipCmd.trim(), category: 'deploy', envGuard: 'confirm-prod' });
    snipName = '';
    snipCmd = '';
    await refresh();
  }

  function askDeleteSnippet(s: Snippet) {
    confirmState = {
      title: `Delete snippet "${s.name}"?`,
      message: 'Remove this quick command snippet?',
      detail: s.command,
      confirmLabel: 'Delete',
      danger: true,
      run: () => backend.deleteSnippet(s.id).then(refresh),
    };
  }

  async function startTunnel() {
    if (!activeHost) return;
    try {
      await backend.startSSHTunnel(`${activeHost.id}-${tunLocal}`, activeHost.id, Number(tunLocal), tunRemote);
      await refresh();
    } catch (err) {
      onLog('ssh', 'err', String(err));
    }
  }

  function openCtx(e: MouseEvent, host: SSHHost) {
    e.preventDefault();
    pickHost(host.id);
    ctxMenu = { x: Math.min(e.clientX, window.innerWidth - 180), y: Math.min(e.clientY, window.innerHeight - 170), host };
  }

  onMount(refresh);
</script>

<svelte:window
  onclick={() => (ctxMenu = null)}
  onkeydown={(e) => {
    if (e.key !== 'Escape' || confirmState) return;
    if (ctxMenu) ctxMenu = null;
    else if (tofuModal) cancelTofu();
    else if (editorOpen) editorOpen = false;
  }}
/>

<div class="wt-root">
  <!-- Compact WindTerm Top Toolbar -->
  <div class="wt-toolbar">
    <div class="wt-tb-left">
      <button class="wt-btn" class:active={showSidebar} type="button" onclick={toggleSidebar}>Sessions</button>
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
      <button class="wt-btn primary" type="button" onclick={openNewHostModal}>+ New Host</button>
      {#if activeHost}
        <button class="wt-btn" type="button" onclick={() => openEditHostModal(activeHost)}>Edit Host</button>
      {/if}
      <span class="sep"></span>
      <button class="wt-btn" class:active={drawerTab === 'sftp'} type="button" onclick={() => toggleDrawer('sftp')}>SFTP</button>
      <button class="wt-btn" class:active={drawerTab === 'tunnels'} type="button" onclick={() => toggleDrawer('tunnels')}>Tunnels ({tunnels.length})</button>
      <button class="wt-btn" class:active={drawerTab === 'snippets'} type="button" onclick={() => toggleDrawer('snippets')}>Snippets ({snippets.length})</button>
    </div>
  </div>

  <!-- 3-Pane IDE Split -->
  <div class="wt-body">
    {#if showSidebar}
      <SshSessionSidebar
        {groupedHosts}
        {selectedId}
        {search}
        onSearchChange={(val) => (search = val)}
        onSelect={pickHost}
        onConnect={(h) => openSessionTab(h, 'pty')}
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
    <section class="wt-center" aria-label="SSH sessions workspace">
      <div class="wt-tabbar">
        <div class="wt-tabs">
          {#each tabs as tab (tab.tabId)}
            <div
              class="wt-tab"
              class:active={tab.tabId === activeTabId}
              role="tab"
              tabindex="0"
              aria-selected={tab.tabId === activeTabId}
              onclick={() => (activeTabId = tab.tabId)}
              onkeydown={(e) => { if (e.key === 'Enter') activeTabId = tab.tabId; }}
            >
              <span class="dot" title={tab.status} style="background:{connDotColor(tab.status)};"></span>
              <span class="wt-tab-label">{tab.label}</span>
              <button class="wt-tab-x" type="button" aria-label="Close {tab.label}" onclick={(e) => { e.stopPropagation(); closeTab(tab.tabId); }}><Icon name="close" size={12} /></button>
            </div>
          {/each}
        </div>
        {#if activeTab}
          <button class="wt-mode-btn mono" type="button" onclick={() => toggleTabMode(activeTab)}>
            {activeTab.mode === 'pty' ? 'Shell (PTY)' : 'Cmd runner'}
          </button>
        {/if}
        <button class="wt-tab-add" type="button" title="New session tab" aria-label="New session tab" onclick={() => (selectedHost ? openSessionTab(selectedHost, 'pty') : openNewHostModal())}><Icon name="plus" size={13} /></button>
      </div>

      <div class="wt-stage">
        {#if tabs.length === 0}
          <div class="wt-welcome">
            <div class="wt-welcome-title">Double-click a session on the left to connect</div>
            <div class="wt-welcome-sub">Right-click or click Edit on any host to update credentials, port, key path, folder, or bastion host.</div>
            {#if hosts.length > 0}
              <div class="wt-quick-grid">
                {#each hosts.slice(0, 6) as h (h.id)}
                  {@const cardConn = hostConnState(h.id)}
                  <div class="wt-card">
                    <div class="wt-card-top">
                      <span class="dot" title={cardConn} style="background:{connDotColor(cardConn)};"></span>
                      <strong>{h.label}</strong>
                      <span class="env-pill {envBadgeClass(h.env)}" style="margin-left:auto;">{envShort(h.env)}</span>
                    </div>
                    <div class="mono muted" style="font-size:12px;">{h.username}@{h.host}:{h.port}</div>
                    <div class="actions" style="margin-top:6px;">
                      <button class="btn btn-sm btn-primary" type="button" onclick={() => openSessionTab(h, 'pty')}>Connect</button>
                      <button class="btn btn-sm" type="button" onclick={() => openEditHostModal(h)}>Edit</button>
                    </div>
                  </div>
                {/each}
              </div>
            {:else}
              <button class="btn btn-primary" type="button" onclick={openNewHostModal}>+ Create your first SSH host</button>
            {/if}
          </div>
        {:else}
          {#each tabs as tab (tab.tabId)}
            <div class="wt-pane" class:hidden={tab.tabId !== activeTabId}>
              {#if tab.mode === 'pty'}
                <XTermPane
                  dataEvent={`sshpty:data:${tab.tabId}`}
                  exitEvent={`sshpty:exit:${tab.tabId}`}
                  onStart={(cols, rows) => startTabPTY(tab, cols, rows)}
                  onInput={(data) => backend.writeSSHPTY(tab.tabId, data)}
                  onResize={(cols, rows) => backend.resizeSSHPTY(tab.tabId, cols, rows)}
                  onClose={() => backend.closeSSHPTY(tab.tabId)}
                  onStatus={(st) => {
                    tabs = tabs.map((t) => (t.tabId === tab.tabId ? { ...t, status: st } : t));
                  }}
                />
              {:else}
                <pre class="wt-cmd-out">{tab.cmdOut}</pre>
              {/if}
            </div>
          {/each}
        {/if}
      </div>

      <!-- WindTerm-style Bottom Quick Bar -->
      <div class="wt-quickbar">
        <div class="wt-chips">
          {#each snippets.slice(0, 6) as s (s.id)}
            <button class="wt-chip mono" type="button" disabled={!activeHost} title={s.command} onclick={() => sendCommand(s.command, s)}>{s.name}</button>
          {/each}
          <button class="wt-chip" type="button" aria-label="Manage snippets" onclick={() => (drawerTab = 'snippets')}><Icon name="plus" size={12} /></button>
        </div>
        {#if activeTab?.mode === 'cmd'}
          <div class="wt-send">
            <input
              class="mono"
              placeholder={activeHost ? `Send command to ${activeHost.label}…` : 'Select a host first'}
              bind:value={quickCmd}
              disabled={!activeHost}
              onkeydown={(e) => { if (e.key === 'Enter') sendCommand(quickCmd); }}
            />
            <button class="btn btn-sm btn-primary" type="button" disabled={!activeHost || !quickCmd.trim()} onclick={() => sendCommand(quickCmd)}>Send</button>
          </div>
        {/if}
      </div>
    </section>

    <!-- Right Toggleable Inspector Drawer -->
    {#if drawerTab !== 'none'}
      <SshInspectorDrawer
        {drawerTab}
        {activeHost}
        {sftpDir}
        {sftpEntries}
        {sftpFile}
        {sftpContent}
        {sftpMatchesActive}
        {sftpTargetHost}
        {tunnels}
        {tunLocal}
        {tunRemote}
        {snippets}
        {snipName}
        {snipCmd}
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
        onStopTunnel={(id) => backend.stopSSHTunnel(id).then(refresh)}
        onSnipNameChange={(v) => (snipName = v)}
        onSnipCmdChange={(v) => (snipCmd = v)}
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
    <button type="button" role="menuitem" onclick={() => ctxMenu && openSessionTab(ctxMenu.host, 'pty')}>Connect (Shell)</button>
    <button type="button" role="menuitem" onclick={() => ctxMenu && openSessionTab(ctxMenu.host, 'cmd')}>Open Cmd Runner</button>
    <button type="button" role="menuitem" onclick={() => ctxMenu && openEditHostModal(ctxMenu.host)}>Edit host details…</button>
    <button type="button" role="menuitem" onclick={() => ctxMenu && duplicateHost(ctxMenu.host)}>Duplicate host</button>
    <button type="button" role="menuitem" class="danger" onclick={() => ctxMenu && askDeleteHost(ctxMenu.host)}>Delete host</button>
  </div>
{/if}

<!-- Host Create / Edit Modal -->
<HostEditorModal
  open={editorOpen}
  {editingExisting}
  {hostForm}
  {hostSecret}
  {hosts}
  onClose={() => (editorOpen = false)}
  onSave={saveHost}
  onDelete={askDeleteHost}
  onPickKey={pickKeyFile}
  onFormChange={(next) => (hostForm = next)}
  onSecretChange={(val) => (hostSecret = val)}
/>

{#if tofuModal}
  <div class="veil">
    <div class="modal" role="dialog" aria-modal="true" aria-label="Verify host key">
      <h2>Verify host key fingerprint</h2>
      <p style="margin:0;font-size:13px;">First connection to <strong>{tofuModal.host}</strong> ({tofuModal.keyType}). Confirm this fingerprint before trusting.</p>
      <pre class="fp">{tofuModal.fp}</pre>
      <div class="actions" style="justify-content:flex-end;">
        <button class="btn" type="button" onclick={cancelTofu}>Cancel</button>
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
  onConfirm={() => {
    const fn = confirmState?.run;
    confirmState = null;
    fn?.();
  }}
/>

<style>
  .wt-root { display: flex; flex-direction: column; flex: 1; min-height: 360px; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; background: var(--bg-deep); }
  .wt-toolbar { height: 38px; flex: none; display: flex; align-items: center; justify-content: space-between; padding: 0 10px; background: var(--bg-ctx); border-bottom: 1px solid var(--border); gap: 8px; }
  .wt-tb-left, .wt-tb-right { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .wt-title { font-family: var(--font-display); font-weight: 700; font-size: 13px; margin: 0 4px; }
  .wt-conn { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sep { width: 1px; height: 18px; background: var(--border); margin: 0 2px; }
  .wt-btn { height: 26px; padding: 0 9px; border-radius: 4px; font-size: 12px; color: var(--text-2); border: 1px solid transparent; }
  .wt-btn:hover { background: var(--surface-2); color: var(--text); }
  .wt-btn.active { background: var(--accent-bg); color: var(--accent); border-color: var(--accent-border); }
  .wt-btn.primary { background: var(--accent); color: var(--accent-ink); font-weight: 600; }

  .wt-body { flex: 1; min-height: 0; display: flex; overflow: hidden; }
  .dot { width: 7px; height: 7px; border-radius: 50%; flex: none; }
  .env-pill { font-family: var(--font-mono); font-size: 11px; font-weight: 600; text-transform: uppercase; padding: 1px 5px; border-radius: 3px; border: 1px solid var(--border); color: var(--muted); }
  .env-pill.red { color: var(--red); border-color: var(--banner-prod-border); background: var(--red-bg); }
  .env-pill.warn { color: var(--accent); border-color: var(--accent-border); background: var(--accent-bg); }
  .env-pill.ok { color: var(--teal); border-color: var(--border); }

  .wt-center { flex: 1; min-width: 0; display: flex; flex-direction: column; overflow: hidden; }
  .wt-tabbar { height: 32px; flex: none; display: flex; align-items: center; background: var(--bg-ctx); border-bottom: 1px solid var(--border); padding-right: 4px; }
  .wt-tabs { flex: 1; display: flex; align-items: stretch; overflow-x: auto; height: 100%; }
  .wt-tab { display: inline-flex; align-items: center; gap: 6px; padding: 0 10px; border-right: 1px solid var(--border); font-size: 12px; color: var(--muted); cursor: pointer; max-width: 170px; }
  .wt-tab.active { background: var(--term-bg); color: var(--text); border-bottom: 2px solid var(--accent); }
  .wt-tab-label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .wt-tab-x { display: grid; place-items: center; color: var(--muted); padding: 2px; border-radius: 3px; }
  .wt-tab-x:hover { color: var(--text); background: var(--surface-2); }
  .wt-mode-btn { height: 22px; padding: 0 8px; margin-right: 4px; font-size: 12px; border-radius: 3px; border: 1px solid var(--border-strong); color: var(--text-2); }
  .wt-tab-add { width: 24px; height: 24px; display: grid; place-items: center; border-radius: 4px; color: var(--text-2); }
  .wt-tab-add:hover { background: var(--surface-2); color: var(--text); }

  .wt-stage { flex: 1; min-height: 0; position: relative; background: var(--term-bg); overflow: hidden; }
  .wt-pane { position: absolute; inset: 0; display: flex; flex-direction: column; }
  .wt-pane.hidden { display: none; }
  .wt-cmd-out { margin: 0; padding: 14px; height: 100%; overflow: auto; font-family: var(--font-mono); font-size: 13px; color: var(--term-text); white-space: pre-wrap; }

  .wt-welcome { height: 100%; padding: 28px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px; color: var(--text-2); text-align: center; background: var(--bg-deep); }
  .wt-welcome-title { font-size: 16px; font-weight: 600; color: var(--text); }
  .wt-welcome-sub { font-size: 13px; color: var(--muted); max-width: 440px; }
  .wt-quick-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 10px; width: min(640px, 100%); margin-top: 8px; }
  .wt-card { text-align: left; padding: 12px; border: 1px solid var(--border); border-radius: 6px; background: var(--surface); display: flex; flex-direction: column; gap: 4px; }
  .wt-card-top { display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text); }

  .wt-quickbar { flex: none; display: flex; flex-direction: column; gap: 6px; padding: 6px 8px; background: var(--bg-ctx); border-top: 1px solid var(--border); }
  .wt-chips { display: flex; gap: 4px; flex-wrap: nowrap; overflow-x: auto; }
  .wt-chip { height: 22px; padding: 0 8px; display: inline-flex; align-items: center; border-radius: 3px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text-2); font-size: 12px; white-space: nowrap; }
  .wt-chip:hover:not(:disabled) { border-color: var(--accent); color: var(--text); }
  .wt-send { display: flex; gap: 6px; }
  .wt-send input { flex: 1; height: 28px; padding: 0 9px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 12px; }

  .ctx-menu { position: fixed; z-index: 120; width: 174px; padding: 4px; border-radius: 6px; background: var(--surface); border: 1px solid var(--border-strong); box-shadow: var(--shadow-lg); display: flex; flex-direction: column; }
  .ctx-menu button { text-align: left; padding: 7px 10px; border-radius: 4px; font-size: 12.5px; color: var(--text); }
  .ctx-menu button:hover { background: var(--surface-2); }
  .ctx-menu button.danger { color: var(--red); }

  .veil { position: fixed; inset: 0; background: var(--overlay); display: grid; place-items: center; z-index: 100; }
  .modal { width: min(520px, 94vw); background: var(--surface); border: 1px solid var(--border-strong); border-radius: 8px; padding: 20px; display: flex; flex-direction: column; gap: 14px; box-shadow: var(--shadow-lg); }
  .modal h2 { margin: 0; font-family: var(--font-display); font-size: 17px; }
  .fp { margin: 0; padding: 10px; background: var(--bg-deep); border-radius: 5px; font-family: var(--font-mono); font-size: 13px; }
</style>
