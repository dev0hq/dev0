<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import type { UiSelectItem } from '../components/ui';
  import { makeWindowInstanceTag } from '../lib/window';
  import { sitesApi } from '../modules/sites/api';
  import type { ProjectTask, Site } from '../lib/types';
  import DaemonSessionsDialog from './terminal/DaemonSessionsDialog.svelte';
  import TerminalHistoryPane from './terminal/TerminalHistoryPane.svelte';
  import TerminalRunnerPane from './terminal/TerminalRunnerPane.svelte';
  import TerminalStage from './terminal/TerminalStage.svelte';
  import TerminalTabBar from './terminal/TerminalTabBar.svelte';
  import TerminalToolbar from './terminal/TerminalToolbar.svelte';
  import type { DispatchRequest, OpenRequest, TerminalActionRequest } from './terminal/terminalHelpers';
  import { createTerminalState } from './terminal/terminalState.svelte';
  import {
    buildTerminalOverflowItems,
    buildTerminalWorkDirItems,
    openTerminalFileLink,
    openTerminalLinkUrl,
  } from './terminal/terminalViewHelpers';

  interface Props {
    sites: Site[];
    fontSize?: number;
    isActive?: boolean;
    workspaceKey?: string;
    openRequest?: OpenRequest | null;
    dispatchRequest?: DispatchRequest | null;
    actionRequest?: TerminalActionRequest | null;
    initialTargetId?: string;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let {
    sites,
    fontSize = 13,
    isActive = true,
    workspaceKey = 'default',
    openRequest = null,
    dispatchRequest = null,
    actionRequest = null,
    initialTargetId = '',
    onLog = () => {},
  }: Props = $props();

  const ts = createTerminalState({
    windowInstanceTag: makeWindowInstanceTag('term'),
    getSites: () => sites,
    getWorkspaceKey: () => workspaceKey || 'default',
    onLog: (src, lvl, msg) => onLog(src, lvl, msg),
  });

  let siteTasks = $state.raw<ProjectTask[]>([]);
  let showInteractiveHistory = $state(false);
  let runnerHistoryCollapsed = $state(false);
  let showDaemonSessions = $state(false);
  let lastOpenSeq = 0;
  let lastDispatchSeq = 0;
  let lastActionSeq = 0;
  let clearSeqByTab = $state<Record<string, number>>({});
  let findSeqByTab = $state<Record<string, number>>({});

  function triggerActiveTabAction(kind: 'clear' | 'find') {
    const id = ts.activeTabId;
    if (!id) return;
    if (kind === 'clear') clearSeqByTab = { ...clearSeqByTab, [id]: (clearSeqByTab[id] ?? 0) + 1 };
    else findSeqByTab = { ...findSeqByTab, [id]: (findSeqByTab[id] ?? 0) + 1 };
  }

  function launchProjectTask(cmd: string) {
    if (!cmd) return;
    if (ts.mode === 'runner') {
      ts.command = cmd;
      void ts.runCmd();
    } else {
      ts.dispatchToPTY(cmd, { execute: true });
    }
  }

  const workDirItems = $derived(buildTerminalWorkDirItems(sites, ts.customDirs));
  const shellItems = $derived<UiSelectItem[]>(ts.shells.map((sh) => ({ value: sh.id, label: sh.label })));
  const overflowItems = $derived(
    buildTerminalOverflowItems({
      mode: ts.mode,
      activeTabId: ts.activeTabId,
      daemonCount: ts.daemonPTYs.length,
      showInteractiveHistory,
      runnerHistoryCollapsed,
      siteTasks,
      onBrowseWorkDir: () => void ts.browseWorkDir(),
      onFind: () => triggerActiveTabAction('find'),
      onClear: () => triggerActiveTabAction('clear'),
      onRestart: ts.requestRestartActive,
      onKillSession: (tabId) => ts.killTabSession(tabId),
      onOpenDaemonSessions: () => {
        showDaemonSessions = true;
        void ts.refreshDaemonPTYs();
      },
      onToggleInteractiveHistory: () => (showInteractiveHistory = !showInteractiveHistory),
      onToggleRunnerHistory: () => (runnerHistoryCollapsed = !runnerHistoryCollapsed),
      onLaunchTask: launchProjectTask,
    }),
  );

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!isActive || ts.confirmState) return;
    if (ts.renamingTabId && (e.target as HTMLElement | null)?.classList.contains('tab-rename-in')) return;
    const ctrl = e.ctrlKey || e.metaKey;
    const key = e.key.toLowerCase();
    if (ctrl && e.shiftKey && key === 't') {
      e.preventDefault();
      ts.mode = 'interactive';
      ts.createTab();
    } else if (ctrl && !e.shiftKey && key === 'w' && ts.mode === 'interactive' && ts.activeTabId) {
      e.preventDefault();
      ts.requestCloseTab(ts.activeTabId);
    } else if (ctrl && e.key === 'Tab' && ts.mode === 'interactive' && ts.tabs.length > 1) {
      e.preventDefault();
      const idx = ts.tabs.findIndex((t) => t.id === ts.activeTabId);
      ts.selectTab(ts.tabs[(idx + (e.shiftKey ? -1 : 1) + ts.tabs.length) % ts.tabs.length].id);
    } else if (ctrl && e.shiftKey && (e.key === '\\' || e.key === '|') && ts.mode === 'interactive') {
      e.preventDefault();
      ts.toggleSplit('horizontal');
    } else if (ctrl && e.shiftKey && key === 'k' && ts.mode === 'interactive') {
      e.preventDefault();
      triggerActiveTabAction('clear');
    } else if (e.altKey && !ctrl && !e.shiftKey && ts.mode === 'interactive' && e.key >= '1' && e.key <= '9') {
      const targetTab = ts.tabs[Number(e.key) - 1];
      if (targetTab) {
        e.preventDefault();
        ts.selectTab(targetTab.id);
      }
    }
  }

  $effect(() => {
    const dir = ts.currentWorkDir;
    if (!dir || dir === '.') {
      siteTasks = [];
      return;
    }
    void sitesApi.listSiteTasks(dir).then(
      (list) => {
        if (ts.currentWorkDir === dir) siteTasks = list;
      },
      () => {
        if (ts.currentWorkDir === dir) siteTasks = [];
      },
    );
  });

  $effect(() => {
    const req = openRequest;
    if (!req || req.seq === lastOpenSeq || !ts.initialized) return;
    untrack(() => {
      lastOpenSeq = req.seq;
      ts.mode = 'interactive';
      ts.createTab(req.workDir, req.shell, req.title, Boolean(req.title));
    });
  });

  $effect(() => {
    const req = dispatchRequest;
    if (!req || req.seq === lastDispatchSeq || !ts.initialized) return;
    untrack(() => {
      lastDispatchSeq = req.seq;
      ts.dispatchToPTY(req.command, { workDir: req.workDir, execute: req.execute, newTab: req.newTab });
    });
  });

  $effect(() => {
    const req = actionRequest;
    if (!req || req.seq === lastActionSeq || !ts.initialized) return;
    untrack(() => {
      lastActionSeq = req.seq;
      if (req.action === 'new-tab') {
        ts.mode = 'interactive';
        ts.createTab();
      } else if (req.action === 'split-horizontal') ts.toggleSplit('horizontal');
      else if (req.action === 'split-vertical') ts.toggleSplit('vertical');
      else if (req.action === 'clear') triggerActiveTabAction('clear');
      else if (req.action === 'find') triggerActiveTabAction('find');
    });
  });

  onMount(() => {
    let cancelled = false;
    ts.initShells(initialTargetId, () => cancelled);
    const onCustomDispatch = (ev: Event) => {
      const detail = (ev as CustomEvent<{ command?: string; workDir?: string; execute?: boolean; newTab?: boolean }>)
        .detail;
      if (detail?.command) {
        ts.dispatchToPTY(detail.command, {
          workDir: detail.workDir,
          execute: detail.execute,
          newTab: detail.newTab,
        });
      }
    };
    window.addEventListener('dev0:terminal-dispatch', onCustomDispatch);
    return () => {
      cancelled = true;
      window.removeEventListener('dev0:terminal-dispatch', onCustomDispatch);
    };
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="workbench">
  <TerminalToolbar
    mode={ts.mode}
    splitMode={ts.splitMode}
    currentWorkDir={ts.currentWorkDir}
    currentShell={ts.currentShell}
    {workDirItems}
    {shellItems}
    bind:command={ts.command}
    running={ts.running}
    {overflowItems}
    onWorkDirChange={ts.handleWorkDirChange}
    onShellChange={ts.handleShellChange}
    onModeChange={(next) => ts.setMode(next)}
    onToggleSplit={(dir) => ts.toggleSplit(dir)}
    onCommandKeydown={ts.handleCommandKeydown}
    onRunCommand={() => void ts.runCmd()}
  />

  <div class={['wb-pane flex-1', { hidden: Boolean(ts.mode !== 'interactive') }]}>
    <TerminalTabBar
      tabs={ts.tabs}
      activeTabId={ts.activeTabId}
      hasActiveTab={Boolean(ts.activeTab)}
      renamingTabId={ts.renamingTabId}
      bind:renameDraft={ts.renameDraft}
      shellLabel={ts.shellLabel}
      onSelectTab={ts.selectTab}
      onStartRename={ts.startRename}
      onCommitRename={ts.commitRename}
      onCancelRename={() => (ts.renamingTabId = '')}
      onCloseTab={ts.requestCloseTab}
      onDuplicateActive={ts.duplicateActiveTab}
      onCreateTab={() => ts.createTab()}
      onTabKeydown={ts.handleTabKeydown}
    />

    <TerminalStage
      tabs={ts.tabs}
      activeTabId={ts.activeTabId}
      secondaryTab={ts.secondaryTab}
      splitMode={ts.splitMode}
      initialized={ts.initialized}
      {isActive}
      isInteractive={ts.mode === 'interactive'}
      {fontSize}
      {clearSeqByTab}
      {findSeqByTab}
      onCreateTab={() => ts.createTab()}
      onRestartTab={ts.restartTab}
      onTabStatus={ts.setTabStatus}
      onTabCwd={ts.setTabCwd}
      onTabCommandState={ts.setTabCommandState}
      onOpenUrl={(url, kind) => openTerminalLinkUrl(sites, url, kind, onLog)}
      onOpenFile={(tab, filePath) => openTerminalFileLink(tab, filePath, onLog)}
    />
  </div>

  {#if ts.mode === 'runner'}
    <TerminalRunnerPane
      output={ts.output}
      lastExit={ts.lastExit}
      runnerWorkDir={ts.runnerWorkDir}
      onCopy={() => void ts.copyRunnerOutput()}
      onClear={ts.clearRunnerOutput}
    />
  {/if}

  <TerminalHistoryPane
    mode={ts.mode}
    history={ts.history}
    historyError={ts.historyError}
    showPreview={ts.historyPreview}
    previewLoading={ts.historyPreviewLoading}
    collapsed={ts.mode === 'interactive' ? !showInteractiveHistory : runnerHistoryCollapsed}
    onToggleCollapsed={() => {
      if (ts.mode === 'interactive') showInteractiveHistory = false;
      else runnerHistoryCollapsed = true;
    }}
    onTogglePreview={() => void ts.toggleHistoryPreview()}
    canSendToPTY={Boolean(ts.activeTab && ts.activeTab.status === 'connected')}
    onRetry={() => void ts.loadHistory()}
    onSelectRunnerItem={ts.selectRunnerHistoryItem}
    onSendToPTY={(item, exec) => void ts.sendHistoryToPTY(item, exec)}
  />
</div>

<ConfirmModal
  open={ts.confirmState !== null}
  title={ts.confirmState?.title ?? ''}
  message={ts.confirmState?.message ?? ''}
  detail={ts.confirmState?.detail ?? ''}
  confirmLabel={ts.confirmState?.confirmLabel ?? 'Confirm'}
  danger={ts.confirmState?.danger ?? false}
  onCancel={() => (ts.confirmState = null)}
  onConfirm={() => {
    const fn = ts.confirmState?.run;
    ts.confirmState = null;
    fn?.();
  }}
/>

<DaemonSessionsDialog
  open={showDaemonSessions}
  sessions={ts.daemonPTYs}
  loading={ts.daemonPTYsLoading}
  error={ts.daemonPTYsError}
  onClose={() => (showDaemonSessions = false)}
  onRefresh={() => void ts.refreshDaemonPTYs()}
  onAttach={(session) => {
    ts.attachDaemonPTY(session);
    showDaemonSessions = false;
  }}
  onKill={(id) => void ts.killDaemonPTY(id)}
/>

<style>
  .hidden {
    display: none;
  }
</style>
