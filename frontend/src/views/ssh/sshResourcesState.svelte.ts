import { coreApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { sshApi } from '../../modules/ssh/api';
import type { Snippet, SSHHost, SSHTunnelStatus } from '../../lib/types';
import { emptyHost, type ConfirmState } from './sshHelpers';

export interface SshResourcesDeps {
  getInitialTargetId: () => string;
  getSelectedId: () => string;
  getActiveHost: () => SSHHost | null;
  onSelectHost: (id: string) => void;
  onOpenInitialTab: (host: SSHHost) => void;
  onHostSaved: (saved: SSHHost, editingExisting: boolean) => void;
  onHostDeleted: (hostId: string) => void;
  onHostKeyChanged: (msg: string) => void;
  onConfirm: (state: ConfirmState) => void;
  onLog: (source: string, level: string, message: string) => void;
}

export function createSshResourcesState(deps: SshResourcesDeps) {
  let hosts = $state.raw<SSHHost[]>([]);
  let snippets = $state.raw<Snippet[]>([]);
  let tunnels = $state.raw<SSHTunnelStatus[]>([]);
  let loading = $state(true);
  let loadError = $state('');
  let targetApplied = false;

  let editorOpen = $state(false);
  let editingExisting = $state(false);
  let savingHost = $state(false);
  let saveError = $state('');
  let hostForm = $state<SSHHost>(emptyHost());
  let hostSecret = $state('');

  let tunLocal = $state(15432);
  let tunRemote = $state('127.0.0.1:5432');
  let snipName = $state('');
  let snipCmd = $state('');
  let snipEnvGuard = $state('confirm-prod');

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
      const initTarget = deps.getInitialTargetId();
      if (!targetApplied && initTarget && initTarget !== 'default') {
        targetApplied = true;
        const targetHost = hosts.find((h) => h.id === initTarget);
        if (targetHost) {
          deps.onSelectHost(targetHost.id);
          deps.onOpenInitialTab(targetHost);
          return;
        }
        deps.onLog('ssh', 'warn', `Requested SSH host "${initTarget}" was not found.`);
      }
      if (hosts.length > 0 && !hosts.some((h) => h.id === deps.getSelectedId())) {
        deps.onSelectHost(hosts[0].id);
      } else if (hosts.length === 0 && deps.getSelectedId()) {
        deps.onSelectHost('');
      }
    } catch (err) {
      loadError = String(err);
      deps.onLog('ssh', 'err', `Failed to load SSH workspace: ${loadError}`);
    } finally {
      loading = false;
    }
  }

  async function importConfig() {
    try {
      const imported = await sshApi.importSSHConfig();
      invalidateCache('ssh:hosts');
      deps.onLog('ssh', 'ok', `Imported ${imported.length} host${imported.length === 1 ? '' : 's'} from ~/.ssh/config`);
      await refresh(true, true);
    } catch (err) {
      deps.onLog('ssh', 'err', `SSH config import failed: ${String(err)}`);
    }
  }

  function openNewHostModal() {
    editingExisting = false;
    saveError = '';
    hostForm = emptyHost();
    hostSecret = '';
    editorOpen = true;
  }

  function openEditHostModal(h: SSHHost) {
    editingExisting = true;
    saveError = '';
    hostForm = { ...h };
    hostSecret = '';
    editorOpen = true;
  }

  function duplicateHost(h: SSHHost) {
    editingExisting = false;
    saveError = '';
    hostForm = { ...h, id: '', label: `${h.label} Copy`, secretRef: '' };
    hostSecret = '';
    editorOpen = true;
  }

  async function saveHost() {
    if (savingHost || !hostForm.label.trim() || !hostForm.host.trim()) return;
    savingHost = true;
    saveError = '';
    try {
      const saved = await sshApi.saveSSHHost(hostForm, hostSecret);
      invalidateCache('ssh:hosts');
      deps.onHostSaved(saved, editingExisting);
      hostSecret = '';
      editorOpen = false;
      deps.onSelectHost(saved.id);
      deps.onLog('ssh', 'ok', `${editingExisting ? 'Updated' : 'Saved'} host ${saved.label}`);
      await refresh(false, 'hosts');
    } catch (err) {
      saveError = String(err);
      deps.onLog('ssh', 'err', saveError);
    } finally {
      savingHost = false;
    }
  }

  function askDeleteHost(h: SSHHost) {
    deps.onConfirm({
      title: `Delete host "${h.label}"?`,
      message: `Remove ${h.username}@${h.host}:${h.port} from saved hosts and close its active tabs?`,
      detail: '',
      confirmLabel: 'Delete host',
      danger: true,
      run: async () => {
        try {
          await sshApi.deleteSSHHost(h.id);
          invalidateCache('ssh:hosts');
          deps.onHostDeleted(h.id);
          editorOpen = false;
          deps.onLog('ssh', 'info', `Deleted host ${h.label}`);
          await refresh(false, 'hosts');
        } catch (err) {
          deps.onLog('ssh', 'err', String(err));
        }
      },
    });
  }

  async function pickKeyFile() {
    try {
      const picked = await coreApi.pickFile('Select SSH private key', 'SSH Keys', '*');
      if (picked) hostForm.keyPath = picked;
    } catch (err) {
      deps.onLog('ssh', 'err', String(err));
    }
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
      deps.onLog('ssh', 'err', String(err));
    }
  }

  function askDeleteSnippet(s: Snippet) {
    deps.onConfirm({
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
          deps.onLog('ssh', 'err', String(err));
        }
      },
    });
  }

  async function startTunnel() {
    const activeHost = deps.getActiveHost();
    if (!activeHost) return;
    try {
      await sshApi.startSSHTunnel(`${activeHost.id}-${tunLocal}`, activeHost.id, Number(tunLocal), tunRemote.trim());
      invalidateCache('ssh:tunnels');
      await refresh(false, 'tunnels');
    } catch (err) {
      const msg = String(err);
      deps.onHostKeyChanged(msg);
      deps.onLog('ssh', 'err', msg);
    }
  }

  async function stopTunnel(id: string) {
    try {
      await sshApi.stopSSHTunnel(id);
      invalidateCache('ssh:tunnels');
      await refresh(false, 'tunnels');
    } catch (err) {
      deps.onLog('ssh', 'err', String(err));
    }
  }

  return {
    get hosts() {
      return hosts;
    },
    get snippets() {
      return snippets;
    },
    get tunnels() {
      return tunnels;
    },
    get loading() {
      return loading;
    },
    get loadError() {
      return loadError;
    },
    get editorOpen() {
      return editorOpen;
    },
    set editorOpen(v: boolean) {
      editorOpen = v;
    },
    get editingExisting() {
      return editingExisting;
    },
    get savingHost() {
      return savingHost;
    },
    get saveError() {
      return saveError;
    },
    get hostForm() {
      return hostForm;
    },
    set hostForm(v: SSHHost) {
      hostForm = v;
    },
    get hostSecret() {
      return hostSecret;
    },
    set hostSecret(v: string) {
      hostSecret = v;
    },
    get tunLocal() {
      return tunLocal;
    },
    set tunLocal(v: number) {
      tunLocal = v;
    },
    get tunRemote() {
      return tunRemote;
    },
    set tunRemote(v: string) {
      tunRemote = v;
    },
    get snipName() {
      return snipName;
    },
    set snipName(v: string) {
      snipName = v;
    },
    get snipCmd() {
      return snipCmd;
    },
    set snipCmd(v: string) {
      snipCmd = v;
    },
    get snipEnvGuard() {
      return snipEnvGuard;
    },
    set snipEnvGuard(v: string) {
      snipEnvGuard = v;
    },
    refresh,
    importConfig,
    openNewHostModal,
    openEditHostModal,
    duplicateHost,
    saveHost,
    askDeleteHost,
    pickKeyFile,
    saveSnippet,
    askDeleteSnippet,
    startTunnel,
    stopTunnel,
  };
}
