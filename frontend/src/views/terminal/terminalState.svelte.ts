import { coreApi } from '../../lib/coreApi';
import { copyText } from '../../lib/ui';
import { terminalApi } from '../../modules/terminal/api';
import type { ExecResult, ShellOption, Site } from '../../lib/types';
import {
  DEFAULT_SHELLS,
  defaultTitle,
  formatOutputPreview,
  MAX_TABS,
  ptySessionId,
  stripHistoryOutputs,
  type TerminalConfirmState,
  type TerminalTab,
} from './terminalHelpers';

export interface TerminalStateDeps {
  windowInstanceTag: string;
  getSites: () => Site[];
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

  let renamingTabId = $state('');
  let renameDraft = $state('');

  let runnerWorkDir = $state('.');
  let command = $state('');
  let output = $state('Ready. Run PowerShell commands rooted at any project directory.');
  let lastExit = $state.raw<{ exitCode: number; durationMs: number; command: string } | null>(null);
  let running = $state(false);
  let history = $state.raw<ExecResult[]>([]);
  let historyError = $state('');
  let historyIdx = $state(-1);
  let commandDraftBeforeHistory = $state('');
  let confirmState = $state<TerminalConfirmState | null>(null);

  const activeTab = $derived(tabs.find((t) => t.id === activeTabId) ?? null);
  const secondaryTab = $derived(tabs.find((t) => t.id === secondaryTabId) ?? null);
  const currentWorkDir = $derived(mode === 'interactive' ? (activeTab?.workDir ?? '.') : runnerWorkDir);
  const currentShell = $derived(activeTab?.shell ?? shells[0]?.id ?? 'powershell');

  function shellLabel(id: string): string {
    return shells.find((s) => s.id === id)?.label ?? id;
  }

  function rememberCustomDir(dir: string) {
    if (!dir || dir === '.' || deps.getSites().some((s) => s.path === dir) || customDirs.includes(dir)) return;
    customDirs = [...customDirs, dir];
  }

  function createTab(workDir?: string, shell?: string, title?: string): TerminalTab | null {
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
      workDir: dir,
      shell: sh,
      status: 'connecting',
      seq: 1,
    };
    tabs = [...tabs, tab];
    activeTabId = id;
    return tab;
  }

  function toggleSplit(next: 'horizontal' | 'vertical') {
    if (splitMode === next) {
      splitMode = 'none';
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
  }

  function selectTab(tabId: string) {
    if (splitMode !== 'none' && tabId === secondaryTabId && activeTabId && activeTabId !== tabId) {
      secondaryTabId = activeTabId;
    }
    activeTabId = tabId;
  }

  function duplicateActiveTab() {
    if (!activeTab) {
      createTab();
      return;
    }
    createTab(activeTab.workDir, activeTab.shell, `${activeTab.title} Copy`);
  }

  function closeTabImmediate(tabId: string) {
    const idx = tabs.findIndex((t) => t.id === tabId);
    if (idx < 0) return;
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
  }

  function requestCloseTab(tabId: string) {
    const tab = tabs.find((t) => t.id === tabId);
    if (!tab) return;
    if (tab.status === 'connected' || tab.status === 'connecting') {
      confirmState = {
        title: `Close "${tab.title}"?`,
        message: 'This shell session is still running. Closing the tab terminates the process.',
        detail: tab.workDir === '.' ? shellLabel(tab.shell) : `${shellLabel(tab.shell)} · ${tab.workDir}`,
        confirmLabel: 'Close tab',
        danger: true,
        run: () => closeTabImmediate(tabId),
      };
      return;
    }
    closeTabImmediate(tabId);
  }

  function restartTab(tabId: string, patch?: { workDir?: string; shell?: string }) {
    tabs = tabs.map((t) =>
      t.id !== tabId
        ? t
        : {
            ...t,
            workDir: patch?.workDir ?? t.workDir,
            shell: patch?.shell ?? t.shell,
            status: 'connecting',
            seq: t.seq + 1,
          },
    );
  }

  function setTabStatus(tabId: string, status: TerminalTab['status']) {
    tabs = tabs.map((t) => (t.id === tabId ? { ...t, status } : t));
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
    tabs = tabs.map((t) => (t.id === id ? { ...t, title: trimmed } : t));
  }

  function setMode(next: 'interactive' | 'runner') {
    if (mode === next) return;
    if (next === 'runner' && activeTab) runnerWorkDir = activeTab.workDir;
    mode = next;
  }

  function handleWorkDirChange(nextDir: string) {
    rememberCustomDir(nextDir);
    if (mode === 'runner') {
      runnerWorkDir = nextDir;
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
      const start = currentWorkDir === '.' ? '' : currentWorkDir;
      const picked = await coreApi.pickDirectory('Select terminal working directory', start);
      if (picked) handleWorkDirChange(picked);
    } catch (err) {
      deps.onLog('terminal', 'err', String(err));
    }
  }

  async function loadHistory() {
    try {
      historyError = '';
      history = stripHistoryOutputs(await terminalApi.localCommandHistory());
    } catch (err) {
      historyError = String(err);
      deps.onLog('terminal', 'err', `Failed to load command history: ${historyError}`);
    }
  }

  function selectRunnerHistoryItem(item: ExecResult) {
    if (item.workDir) {
      rememberCustomDir(item.workDir);
      runnerWorkDir = item.workDir;
    }
    command = item.command;
    historyIdx = -1;
  }

  async function sendHistoryToPTY(item: ExecResult, execute: boolean) {
    if (!activeTab || mode !== 'interactive') return;
    if (activeTab.status !== 'connected') {
      deps.onLog('terminal', 'warn', 'Connect the active terminal tab before sending commands.');
      return;
    }
    try {
      await terminalApi.writeLocalPTY(ptySessionId(activeTab), execute ? `${item.command}\r` : item.command);
    } catch (err) {
      deps.onLog('terminal', 'err', String(err));
    }
  }

  async function runCmd() {
    if (!command.trim() || running) return;
    running = true;
    const cmdText = command;
    historyIdx = -1;
    try {
      const res = await terminalApi.runLocalCommand(runnerWorkDir, cmdText);
      lastExit = { exitCode: res.exitCode, durationMs: res.durationMs, command: res.command };
      output = `$ ${res.command}\n${formatOutputPreview(res.output || '(no output)')}\n[exit ${res.exitCode} in ${res.durationMs} ms]`;
      command = '';
      await loadHistory();
    } catch (err) {
      lastExit = { exitCode: 1, durationMs: 0, command: cmdText };
      output = String(err);
      deps.onLog('terminal', 'err', String(err));
    } finally {
      running = false;
    }
  }

  async function copyRunnerOutput() {
    const ok = await copyText(output);
    deps.onLog('terminal', ok ? 'ok' : 'warn', ok ? 'Copied runner output.' : 'Clipboard write failed.');
  }

  function clearRunnerOutput() {
    output = '';
    lastExit = null;
  }

  function handleCommandKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      void runCmd();
      return;
    }
    if (e.key === 'ArrowUp' && history.length > 0) {
      e.preventDefault();
      if (historyIdx === -1) {
        commandDraftBeforeHistory = command;
        historyIdx = 0;
      } else if (historyIdx < history.length - 1) {
        historyIdx += 1;
      }
      command = history[historyIdx]?.command ?? command;
      return;
    }
    if (e.key === 'ArrowDown' && historyIdx !== -1) {
      e.preventDefault();
      if (historyIdx === 0) {
        historyIdx = -1;
        command = commandDraftBeforeHistory;
      } else {
        historyIdx -= 1;
        command = history[historyIdx]?.command ?? '';
      }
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
      activeTabId = target.id;
      queueMicrotask(() => document.getElementById(`term-tab-${target.id}`)?.focus());
    }
  }

  function initShells(initialTargetId: string, isCancelled: () => boolean) {
    const targetKey = initialTargetId.trim();
    const sites = deps.getSites();
    const matchedSite =
      targetKey && targetKey !== 'default'
        ? sites.find((s) => s.id === targetKey || s.domain === targetKey || s.name === targetKey)
        : undefined;
    const initialDir = matchedSite?.path || (sites.length > 0 ? sites[0].path : '.');
    runnerWorkDir = initialDir;

    void terminalApi
      .listShells()
      .then((list) => {
        if (isCancelled()) return;
        if (list.length > 0) shells = list;
        createTab(initialDir, list[0]?.id || 'powershell', matchedSite?.name);
        initialized = true;
      })
      .catch((err) => {
        if (isCancelled()) return;
        deps.onLog('terminal', 'err', `Failed to list local shells: ${String(err)}`);
        createTab(initialDir, 'powershell', matchedSite?.name);
        initialized = true;
      });
    void loadHistory();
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
      return runnerWorkDir;
    },
    get command() {
      return command;
    },
    set command(v: string) {
      command = v;
    },
    get output() {
      return output;
    },
    get lastExit() {
      return lastExit;
    },
    get running() {
      return running;
    },
    get history() {
      return history;
    },
    get historyError() {
      return historyError;
    },
    get confirmState() {
      return confirmState;
    },
    set confirmState(v: TerminalConfirmState | null) {
      confirmState = v;
    },
    shellLabel,
    createTab,
    selectTab,
    toggleSplit,
    duplicateActiveTab,
    requestCloseTab,
    restartTab,
    setTabStatus,
    requestRestartActive,
    startRename,
    commitRename,
    setMode,
    handleWorkDirChange,
    handleShellChange,
    browseWorkDir,
    loadHistory,
    selectRunnerHistoryItem,
    sendHistoryToPTY,
    runCmd,
    copyRunnerOutput,
    clearRunnerOutput,
    handleCommandKeydown,
    handleTabKeydown,
    initShells,
  };
}
