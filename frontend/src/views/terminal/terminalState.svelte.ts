import type { Osc133CommandState } from '../../components/terminal/xtermOsc';
import { coreApi } from '../../lib/coreApi';
import { terminalApi, type PTYSessionInfo } from '../../modules/terminal/api';
import type { ExecResult, ShellOption, Site } from '../../lib/types';
import {
  DEFAULT_SHELLS,
  defaultTitle,
  MAX_TABS,
  ptySessionId,
  type TerminalConfirmState,
  type TerminalTab,
} from './terminalHelpers';
import { loadTerminalLayout, saveTerminalLayout } from './terminalLayout';
import { createTerminalRunnerState } from './terminalRunnerState.svelte';

export interface TerminalStateDeps {
  windowInstanceTag: string;
  getSites: () => Site[];
  getWorkspaceKey?: () => string;
  onLog: (source: string, level: string, message: string) => void;
}

export function createTerminalState(deps: TerminalStateDeps) {
  let mode = $state<'interactive' | 'runner'>('interactive');
  let shells = $state.raw<ShellOption[]>(DEFAULT_SHELLS);
  let customDirs = $state.raw<string[]>([]);
  let tabs = $state.raw<TerminalTab[]>([]);
  let activeTabId = $state('');
  let splitMode = $state<'none' | 'horizontal' | 'vertical'>('none');
  let secondaryTabId = $state('');
  let initialized = $state(false);
  let tabIdSeq = 0;
  let tabNumSeq = 0;
  let persistEnabled = false;
  const pendingWrites = new Map<string, string[]>();

  let renamingTabId = $state('');
  let renameDraft = $state('');
  let confirmState = $state<TerminalConfirmState | null>(null);
  let daemonPTYs = $state.raw<PTYSessionInfo[]>([]);
  let daemonPTYsLoading = $state(false);
  let daemonPTYsError = $state('');

  function rememberCustomDir(dir: string) {
    if (!dir || dir === '.' || deps.getSites().some((s) => s.path === dir) || customDirs.includes(dir)) return;
    customDirs = [...customDirs, dir];
  }

  const runner = createTerminalRunnerState({ rememberCustomDir, onLog: deps.onLog });

  const activeTab = $derived(tabs.find((t) => t.id === activeTabId) ?? null);
  const secondaryTab = $derived(tabs.find((t) => t.id === secondaryTabId) ?? null);
  const currentWorkDir = $derived(mode === 'interactive' ? (activeTab?.workDir ?? '.') : runner.runnerWorkDir);
  const currentShell = $derived(activeTab?.shell ?? shells[0]?.id ?? 'powershell');

  function persistLayout() {
    if (!persistEnabled || !initialized) return;
    const activeIdx = Math.max(
      0,
      tabs.findIndex((t) => t.id === activeTabId),
    );
    const secondaryIdx = secondaryTabId ? tabs.findIndex((t) => t.id === secondaryTabId) : -1;
    saveTerminalLayout(deps.getWorkspaceKey?.(), {
      tabs: tabs.map((t) => ({ workDir: t.workDir, shell: t.shell, title: t.title, customTitle: t.customTitle })),
      activeIdx,
      splitMode,
      secondaryIdx,
    });
  }

  function shellLabel(id: string): string {
    return shells.find((s) => s.id === id)?.label ?? id;
  }

  function createTab(workDir?: string, shell?: string, title?: string, customTitle = false): TerminalTab | null {
    if (tabs.length >= MAX_TABS) {
      deps.onLog('terminal', 'warn', `Maximum of ${MAX_TABS} open terminal tabs reached. Close a tab first.`);
      return null;
    }
    const dir = workDir || activeTab?.workDir || deps.getSites()[0]?.path || '.';
    const sh = shell || activeTab?.shell || shells[0]?.id || 'powershell';
    rememberCustomDir(dir);
    const num = ++tabNumSeq;
    const id = `${deps.windowInstanceTag}-local-${++tabIdSeq}`;
    const tab: TerminalTab = {
      id,
      title: title?.trim() || defaultTitle(dir, num),
      customTitle,
      workDir: dir,
      shell: sh,
      status: 'connecting',
      seq: 1,
    };
    tabs = [...tabs, tab];
    activeTabId = id;
    persistLayout();
    return tab;
  }

  function toggleSplit(next: 'horizontal' | 'vertical') {
    if (splitMode === next) {
      splitMode = 'none';
      persistLayout();
      return;
    }
    if (!secondaryTabId || secondaryTabId === activeTabId || !tabs.some((t) => t.id === secondaryTabId)) {
      const other = tabs.find((t) => t.id !== activeTabId);
      if (other) {
        secondaryTabId = other.id;
      } else {
        const prevActiveId = activeTabId;
        const created = createTab();
        if (!created) return;
        secondaryTabId = created.id;
        if (prevActiveId) activeTabId = prevActiveId;
      }
    }
    splitMode = next;
    persistLayout();
  }

  function selectTab(tabId: string) {
    if (splitMode !== 'none' && tabId === secondaryTabId && activeTabId && activeTabId !== tabId) {
      secondaryTabId = activeTabId;
    }
    activeTabId = tabId;
    persistLayout();
  }

  function duplicateActiveTab() {
    if (!activeTab) {
      createTab();
      return;
    }
    createTab(activeTab.workDir, activeTab.shell, `${activeTab.title} Copy`, true);
  }

  function closeTabImmediate(tabId: string) {
    const idx = tabs.findIndex((t) => t.id === tabId);
    if (idx < 0) return;
    pendingWrites.delete(tabId);
    const next = tabs.filter((t) => t.id !== tabId);
    tabs = next;
    if (renamingTabId === tabId) renamingTabId = '';
    if (activeTabId === tabId) activeTabId = next[Math.max(0, idx - 1)]?.id ?? '';
    if (next.length < 2) {
      splitMode = 'none';
      secondaryTabId = '';
    } else if (secondaryTabId === tabId || secondaryTabId === activeTabId) {
      secondaryTabId = next.find((t) => t.id !== activeTabId)?.id ?? '';
    }
    persistLayout();
  }

  function requestCloseTab(tabId: string) {
    const tab = tabs.find((t) => t.id === tabId);
    if (!tab) return;
    if (tab.status === 'connected' || tab.status === 'connecting') {
      confirmState = {
        title: `Close "${tab.title}"?`,
        message: 'This shell session is still running. Closing the tab terminates the process.',
        detail: tab.workDir === '.' ? shellLabel(tab.shell) : `${shellLabel(tab.shell)} — ${tab.workDir}`,
        confirmLabel: 'Close tab',
        danger: true,
        run: () => killTabSession(tabId),
      };
      return;
    }
    closeTabImmediate(tabId);
  }

  function killTabSession(tabId: string) {
    const tab = tabs.find((t) => t.id === tabId);
    if (!tab) return;
    const sessId = ptySessionId(tab);
    closeTabImmediate(tabId);
    void terminalApi
      .killLocalPTY(sessId)
      .then(() => refreshDaemonPTYs())
      .catch((err) => deps.onLog('terminal', 'warn', `Failed to kill PTY ${sessId}: ${String(err)}`));
  }

  async function refreshDaemonPTYs() {
    daemonPTYsLoading = true;
    daemonPTYsError = '';
    try {
      daemonPTYs = await terminalApi.listDaemonPTYs();
    } catch (err) {
      daemonPTYsError = String(err);
      daemonPTYs = [];
    } finally {
      daemonPTYsLoading = false;
    }
  }

  function attachDaemonPTY(session: PTYSessionInfo) {
    const existing = tabs.find((t) => ptySessionId(t) === session.id);
    if (existing) {
      mode = 'interactive';
      selectTab(existing.id);
      return;
    }
    const tab = createTab(session.workDir || '.', session.shell || currentShell, session.id, true);
    if (!tab) return;
    mode = 'interactive';
    tabs = tabs.map((t) => (t.id === tab.id ? { ...t, daemonSessionId: session.id } : t));
    persistLayout();
  }

  async function killDaemonPTY(sessionId: string) {
    const matching = tabs.find((t) => ptySessionId(t) === sessionId);
    if (matching) closeTabImmediate(matching.id);
    try {
      await terminalApi.killLocalPTY(sessionId);
      deps.onLog('terminal', 'ok', `Killed daemon PTY ${sessionId}`);
    } catch (err) {
      deps.onLog('terminal', 'err', `Failed to kill daemon PTY ${sessionId}: ${String(err)}`);
    }
    await refreshDaemonPTYs();
  }

  function restartTab(tabId: string, patch?: { workDir?: string; shell?: string }) {
    tabs = tabs.map((t) =>
      t.id !== tabId
        ? t
        : {
            ...t,
            workDir: patch?.workDir ?? t.workDir,
            cwd: patch?.workDir ? undefined : t.cwd,
            shell: patch?.shell ?? t.shell,
            status: 'connecting',
            commandState: 'idle',
            lastExitCode: null,
            seq: t.seq + 1,
          },
    );
    persistLayout();
  }

  function flushPendingWrites(tab: TerminalTab) {
    const queued = pendingWrites.get(tab.id);
    if (!queued || queued.length === 0) return;
    pendingWrites.delete(tab.id);
    void terminalApi
      .writeLocalPTY(ptySessionId(tab), queued.join(''))
      .catch((err) => deps.onLog('terminal', 'err', `Failed to dispatch command: ${String(err)}`));
  }

  function setTabStatus(tabId: string, status: TerminalTab['status']) {
    tabs = tabs.map((t) => (t.id === tabId ? { ...t, status } : t));
    if (status === 'connected') {
      const target = tabs.find((t) => t.id === tabId);
      if (target) flushPendingWrites(target);
    }
  }

  function setTabCwd(tabId: string, cwd: string, basename: string) {
    tabs = tabs.map((t) =>
      t.id !== tabId ? t : { ...t, cwd, title: !t.customTitle && basename ? basename : t.title },
    );
    persistLayout();
  }

  function setTabCommandState(tabId: string, commandState: Osc133CommandState, exitCode: number | null) {
    tabs = tabs.map((t) => (t.id === tabId ? { ...t, commandState, lastExitCode: exitCode } : t));
  }

  function dispatchToPTY(cmdText: string, opts?: { workDir?: string; execute?: boolean; newTab?: boolean }) {
    const clean = cmdText.trim();
    if (!clean) return;
    mode = 'interactive';
    const target = opts?.newTab ? createTab(opts.workDir) : (activeTab ?? createTab(opts?.workDir));
    if (!target) return;
    const payload = opts?.execute === false ? clean : `${clean}\r`;
    if (target.status === 'connected') {
      void terminalApi
        .writeLocalPTY(ptySessionId(target), payload)
        .catch((err) => deps.onLog('terminal', 'err', `Failed to dispatch command: ${String(err)}`));
    } else {
      const list = pendingWrites.get(target.id) ?? [];
      list.push(payload);
      pendingWrites.set(target.id, list);
    }
  }

  function requestRestartActive() {
    if (!activeTab) {
      createTab();
      return;
    }
    if (activeTab.status === 'connected' || activeTab.status === 'connecting') {
      const targetId = activeTab.id;
      confirmState = {
        title: `Restart "${activeTab.title}"?`,
        message: 'Restarting clears the current terminal screen and terminates any command running in this tab.',
        confirmLabel: 'Restart shell',
        danger: true,
        run: () => restartTab(targetId),
      };
      return;
    }
    restartTab(activeTab.id);
  }

  function startRename(tab: TerminalTab) {
    renamingTabId = tab.id;
    renameDraft = tab.title;
    queueMicrotask(() => {
      const el = document.getElementById(`term-rename-${tab.id}`) as HTMLInputElement | null;
      el?.focus();
      el?.select();
    });
  }

  function commitRename() {
    const id = renamingTabId;
    const trimmed = renameDraft.trim();
    renamingTabId = '';
    if (!id || !trimmed) return;
    tabs = tabs.map((t) => (t.id === id ? { ...t, title: trimmed, customTitle: true } : t));
    persistLayout();
  }

  function setMode(next: 'interactive' | 'runner') {
    if (mode === next) return;
    if (next === 'runner' && activeTab) runner.runnerWorkDir = activeTab.cwd || activeTab.workDir;
    mode = next;
  }

  function handleWorkDirChange(nextDir: string) {
    rememberCustomDir(nextDir);
    if (mode === 'runner') {
      runner.runnerWorkDir = nextDir;
      return;
    }
    if (!activeTab) {
      createTab(nextDir, currentShell);
      return;
    }
    if (activeTab.workDir === nextDir) return;
    const targetTab = activeTab;
    if (targetTab.status === 'connected' || targetTab.status === 'connecting') {
      confirmState = {
        title: `Restart "${targetTab.title}" in new folder?`,
        message: 'Changing the working directory restarts this live shell session.',
        detail: nextDir === '.' ? 'Current folder' : nextDir,
        confirmLabel: 'Restart in folder',
        danger: true,
        run: () => restartTab(targetTab.id, { workDir: nextDir }),
      };
      return;
    }
    restartTab(targetTab.id, { workDir: nextDir });
  }

  function handleShellChange(nextShell: string) {
    if (!activeTab) {
      createTab(currentWorkDir, nextShell);
      return;
    }
    if (activeTab.shell === nextShell) return;
    const targetTab = activeTab;
    if (targetTab.status === 'connected' || targetTab.status === 'connecting') {
      confirmState = {
        title: `Restart "${targetTab.title}" with ${shellLabel(nextShell)}?`,
        message: 'Switching shells restarts this live terminal session.',
        confirmLabel: 'Switch & restart',
        danger: true,
        run: () => restartTab(targetTab.id, { shell: nextShell }),
      };
      return;
    }
    restartTab(targetTab.id, { shell: nextShell });
  }

  async function browseWorkDir() {
    try {
      const picked = await coreApi.pickDirectory(
        'Select terminal working directory',
        currentWorkDir === '.' ? '' : currentWorkDir,
      );
      if (picked) handleWorkDirChange(picked);
    } catch (err) {
      deps.onLog('terminal', 'err', String(err));
    }
  }

  function handleTabKeydown(e: KeyboardEvent, idx: number) {
    if (tabs.length === 0) return;
    let nextIdx = -1;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % tabs.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + tabs.length) % tabs.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = tabs.length - 1;
    if (nextIdx >= 0) {
      e.preventDefault();
      const target = tabs[nextIdx];
      selectTab(target.id);
      queueMicrotask(() => document.getElementById(`term-tab-${target.id}`)?.focus());
    }
  }

  function restoreOrCreateInitialTabs(
    initialDir: string,
    defaultShell: string,
    matchedSiteName: string | undefined,
    allowRestore: boolean,
  ) {
    const saved = allowRestore ? loadTerminalLayout(deps.getWorkspaceKey?.()) : null;
    if (saved && saved.tabs.length > 0) {
      const validShellIds = new Set(shells.map((s) => s.id));
      const created = saved.tabs
        .map((spec) =>
          createTab(
            spec.workDir,
            spec.shell && validShellIds.has(spec.shell) ? spec.shell : defaultShell,
            spec.title,
            Boolean(spec.customTitle),
          ),
        )
        .filter((t): t is TerminalTab => t !== null);
      if (created.length > 0) {
        activeTabId = created[Math.min(saved.activeIdx, created.length - 1)].id;
        if (saved.splitMode !== 'none' && created.length >= 2) {
          const secIdx = saved.secondaryIdx >= 0 && saved.secondaryIdx < created.length ? saved.secondaryIdx : 0;
          secondaryTabId =
            created[secIdx].id !== activeTabId
              ? created[secIdx].id
              : (created.find((t) => t.id !== activeTabId)?.id ?? '');
          splitMode = secondaryTabId ? saved.splitMode : 'none';
        }
        return;
      }
    }
    createTab(initialDir, defaultShell, matchedSiteName);
  }

  function finishInit(
    initialDir: string,
    defaultShell: string,
    matchedSiteName: string | undefined,
    allowRestore: boolean,
  ) {
    restoreOrCreateInitialTabs(initialDir, defaultShell, matchedSiteName, allowRestore);
    initialized = true;
    persistEnabled = allowRestore;
    persistLayout();
  }

  function initShells(initialTargetId: string, isCancelled: () => boolean) {
    const targetKey = initialTargetId.trim();
    const sites = deps.getSites();
    const matchedSite =
      targetKey && targetKey !== 'default'
        ? sites.find((s) => s.id === targetKey || s.domain === targetKey || s.name === targetKey)
        : undefined;
    const initialDir = matchedSite?.path || (sites.length > 0 ? sites[0].path : '.');
    const allowRestore = !matchedSite;
    runner.runnerWorkDir = initialDir;

    void terminalApi
      .listShells()
      .then((list) => {
        if (isCancelled()) return;
        if (list.length > 0) shells = list;
        finishInit(initialDir, list[0]?.id || 'powershell', matchedSite?.name, allowRestore);
      })
      .catch((err) => {
        if (isCancelled()) return;
        deps.onLog('terminal', 'err', `Failed to list local shells: ${String(err)}`);
        finishInit(initialDir, 'powershell', matchedSite?.name, allowRestore);
      });
    void runner.loadHistory();
    void refreshDaemonPTYs();
  }

  return {
    get mode() {
      return mode;
    },
    set mode(v: 'interactive' | 'runner') {
      mode = v;
    },
    get shells() {
      return shells;
    },
    get customDirs() {
      return customDirs;
    },
    get tabs() {
      return tabs;
    },
    get activeTabId() {
      return activeTabId;
    },
    set activeTabId(v: string) {
      activeTabId = v;
    },
    get activeTab() {
      return activeTab;
    },
    get secondaryTab() {
      return secondaryTab;
    },
    get splitMode() {
      return splitMode;
    },
    get initialized() {
      return initialized;
    },
    get currentWorkDir() {
      return currentWorkDir;
    },
    get currentShell() {
      return currentShell;
    },
    get renamingTabId() {
      return renamingTabId;
    },
    set renamingTabId(v: string) {
      renamingTabId = v;
    },
    get renameDraft() {
      return renameDraft;
    },
    set renameDraft(v: string) {
      renameDraft = v;
    },
    get runnerWorkDir() {
      return runner.runnerWorkDir;
    },
    get command() {
      return runner.command;
    },
    set command(v: string) {
      runner.command = v;
    },
    get output() {
      return runner.output;
    },
    get lastExit() {
      return runner.lastExit;
    },
    get running() {
      return runner.running;
    },
    get history() {
      return runner.history;
    },
    get historyError() {
      return runner.historyError;
    },
    get historyPreview() {
      return runner.historyPreview;
    },
    get historyPreviewLoading() {
      return runner.historyPreviewLoading;
    },
    get confirmState() {
      return confirmState;
    },
    set confirmState(v: TerminalConfirmState | null) {
      confirmState = v;
    },
    get daemonPTYs() {
      return daemonPTYs;
    },
    get daemonPTYsLoading() {
      return daemonPTYsLoading;
    },
    get daemonPTYsError() {
      return daemonPTYsError;
    },
    shellLabel,
    createTab,
    selectTab,
    toggleSplit,
    duplicateActiveTab,
    requestCloseTab,
    killTabSession,
    refreshDaemonPTYs,
    attachDaemonPTY,
    killDaemonPTY,
    restartTab,
    setTabStatus,
    setTabCwd,
    setTabCommandState,
    dispatchToPTY,
    requestRestartActive,
    startRename,
    commitRename,
    setMode,
    handleWorkDirChange,
    handleShellChange,
    browseWorkDir,
    loadHistory: runner.loadHistory,
    toggleHistoryPreview: runner.toggleHistoryPreview,
    selectRunnerHistoryItem: runner.selectHistoryItem,
    sendHistoryToPTY: (item: ExecResult, execute: boolean) => dispatchToPTY(item.command, { execute }),
    runCmd: runner.runCmd,
    copyRunnerOutput: runner.copyOutput,
    clearRunnerOutput: runner.clearOutput,
    handleCommandKeydown: runner.handleCommandKeydown,
    handleTabKeydown,
    initShells,
    persistLayout,
  };
}
