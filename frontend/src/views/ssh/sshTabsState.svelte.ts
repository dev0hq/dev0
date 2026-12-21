import { sshApi } from '../../modules/ssh/api';
import type { Snippet, SSHHost } from '../../lib/types';
import {
  currentPtySessionId,
  formatCmdOutput,
  MAX_SSH_TABS,
  parseTofuError,
  TOFU_SENTINEL,
  type ConfirmState,
  type SessionTab,
  type TofuModalState,
} from './sshHelpers';

export interface SshTabsDeps {
  windowInstanceTag: string;
  getActiveHost: () => SSHHost | null;
  onPickHost: (id: string) => void;
  onHostKeyChanged: (msg: string) => void;
  onClearHostKeyChanged: () => void;
  onTofuRequired: (state: TofuModalState) => void;
  onConfirm: (state: ConfirmState) => void;
  onClearQuickCmd: () => void;
  onLog: (source: string, level: string, message: string) => void;
}

export function createSshTabsState(deps: SshTabsDeps) {
  let tabs = $state.raw<SessionTab[]>([]);
  let activeTabId = $state('');
  let tabSeq = 0;

  function openSessionTab(h: SSHHost, mode: 'pty' | 'cmd' = 'pty'): SessionTab | null {
    if (tabs.length >= MAX_SSH_TABS) {
      deps.onLog('ssh', 'warn', `Maximum of ${MAX_SSH_TABS} open SSH tabs reached. Close a tab first.`);
      return null;
    }
    deps.onPickHost(h.id);
    const tabId = `${deps.windowInstanceTag}-${h.id}-${++tabSeq}`;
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

  function removeHostTabs(hostId: string) {
    tabs = tabs.filter((x) => x.hostId !== hostId);
    if (activeTabId && !tabs.some((x) => x.tabId === activeTabId)) {
      activeTabId = tabs[0]?.tabId ?? '';
    }
  }

  function markHostSaved(saved: SSHHost, editingExisting: boolean) {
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
  }

  function setTabStatus(tabId: string, st: SessionTab['status']) {
    tabs = tabs.map((t) => (t.tabId === tabId ? { ...t, status: st } : t));
  }

  function markHostState(hostId: string, state: string) {
    if (state !== 'evicted' && state !== 'disconnected') return;
    tabs = tabs.map((t) =>
      t.hostId === hostId && (t.status === 'connected' || t.status === 'connecting')
        ? { ...t, status: state === 'evicted' ? 'error' : 'closed' }
        : t,
    );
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
    deps.onClearHostKeyChanged();
    tabs = tabs.map((t) =>
      t.tabId === tab.tabId ? { ...t, mode: 'pty', ptyMounted: true, ptySeq: t.ptySeq + 1, status: 'connecting' } : t,
    );
    activeTabId = tab.tabId;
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
        deps.onTofuRequired({
          challengeId: tofu.challengeId,
          host: tofu.host,
          keyType: tofu.keyType,
          fp: tofu.fingerprint,
          authorized: Boolean(tofu.authorized),
          tabId: tab.tabId,
          pendingCmd: '',
          isPTY: true,
        });
        throw new Error(TOFU_SENTINEL, { cause: err });
      }
      deps.onHostKeyChanged(msg);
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
          deps.onLog('ssh', 'err', errText);
          return;
        }
        deps.onTofuRequired({
          challengeId: tofu.challengeId,
          host: tofu.host,
          keyType: tofu.keyType,
          fp: tofu.fingerprint,
          authorized: Boolean(tofu.authorized),
          tabId: tab.tabId,
          pendingCmd: command,
          isPTY: false,
        });
        return;
      }
      deps.onHostKeyChanged(msg);
      tabs = tabs.map((t) => (t.tabId === tab.tabId ? { ...t, cmdOut: msg } : t));
      deps.onLog('ssh', 'err', msg);
    }
  }

  function sendCommand(command: string, snippet?: Snippet) {
    const clean = command.trim();
    if (!clean) return;
    const host = deps.getActiveHost();
    if (!host) return;
    const targetTab = tabs.find((t) => t.tabId === activeTabId) ?? null;

    const execute = async () => {
      if (targetTab && targetTab.mode === 'pty') {
        try {
          await sshApi.writeSSHPTY(currentPtySessionId(targetTab), clean + '\r');
          deps.onClearQuickCmd();
        } catch (err) {
          deps.onLog('ssh', 'err', String(err));
        }
        return;
      }
      const tab = targetTab ?? openSessionTab(host, 'cmd');
      if (tab) {
        deps.onClearQuickCmd();
        await execCmdOnTab(tab, clean);
      }
    };

    if (host.env === 'production' || (snippet?.envGuard === 'confirm-prod' && host.env === 'production')) {
      const guardNote =
        snippet?.envGuard === 'confirm-prod' ? ` Snippet "${snippet.name}" requires confirmation on production.` : '';
      deps.onConfirm({
        title: `Run on production (${host.label})?`,
        message: `This host is tagged production. Confirm before sending this command.${guardNote}`,
        detail: clean,
        confirmLabel: 'Send command',
        danger: true,
        run: execute,
      });
      return;
    }
    void execute();
  }

  function handleTabStreamError(tab: SessionTab, msg: string) {
    if (msg.includes('TOFU_REQUIRED_JSON:')) {
      const tofu = parseTofuError(msg);
      if (!tofu) {
        deps.onLog('ssh', 'err', 'Host key verification payload was malformed and could not be parsed.');
        return;
      }
      deps.onTofuRequired({
        challengeId: tofu.challengeId,
        host: tofu.host,
        keyType: tofu.keyType,
        fp: tofu.fingerprint,
        authorized: Boolean(tofu.authorized),
        tabId: tab.tabId,
        pendingCmd: '',
        isPTY: true,
      });
      return;
    }
    deps.onHostKeyChanged(msg);
    deps.onLog('ssh', 'err', msg);
  }

  return {
    get tabs() {
      return tabs;
    },
    get activeTabId() {
      return activeTabId;
    },
    set activeTabId(id: string) {
      activeTabId = id;
    },
    openSessionTab,
    closeTab,
    removeHostTabs,
    markHostSaved,
    markHostState,
    setTabStatus,
    toggleTabMode,
    reconnectTab,
    startTabPTY,
    execCmdOnTab,
    sendCommand,
    handleTabStreamError,
  };
}
