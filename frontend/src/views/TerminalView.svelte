<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import XTermPane from '../components/XTermPane.svelte';
  import { UiButton, UiEmptyState, type UiMenuItem, type UiSelectItem } from '../components/ui';
  import { loadPref, savePref } from '../lib/ui';
  import { makeWindowInstanceTag } from '../lib/window';
  import { sitesApi } from '../modules/sites/api';
  import { terminalApi } from '../modules/terminal/api';
  import type { ProjectTask, Site } from '../lib/types';
  import TerminalHistoryPane from './terminal/TerminalHistoryPane.svelte';
  import TerminalRunnerPane from './terminal/TerminalRunnerPane.svelte';
  import TerminalTabBar from './terminal/TerminalTabBar.svelte';
  import TerminalToolbar from './terminal/TerminalToolbar.svelte';
  import { ptySessionId, type OpenRequest, type TerminalTab } from './terminal/terminalHelpers';
  import { createTerminalState } from './terminal/terminalState.svelte';

  interface Props {
    sites: Site[];
    fontSize?: number;
    isActive?: boolean;
    openRequest?: OpenRequest | null;
    initialTargetId?: string;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let {
    sites,
    fontSize = 13,
    isActive = true,
    openRequest = null,
    initialTargetId = '',
    onLog = () => {},
  }: Props = $props();

  const ts = createTerminalState({
    windowInstanceTag: makeWindowInstanceTag('term'),
    getSites: () => sites,
    onLog: (src, lvl, msg) => onLog(src, lvl, msg),
  });

  let siteTasks = $state.raw<ProjectTask[]>([]);
  let showInteractiveHistory = $state(false);
  let runnerHistoryCollapsed = $state(false);
  let lastOpenSeq = 0;
  let stageEl = $state<HTMLDivElement | null>(null);
  let splitDragging = $state(false);
  let splitSizes = $state<{ horizontal: number; vertical: number }>({
    horizontal: clampSplitSize(Number(loadPref('termSplit-horizontal', '')) || 420),
    vertical: clampSplitSize(Number(loadPref('termSplit-vertical', '')) || 260),
  });

  const SPLIT_MIN = 180;
  const SPLIT_DEFAULT_H = 420;
  const SPLIT_DEFAULT_V = 260;

  function clampSplitSize(val: number, total?: number): number {
    const maxAllowed = total && total > SPLIT_MIN * 2 ? total - SPLIT_MIN : Math.max(SPLIT_MIN, val);
    return Math.round(Math.max(SPLIT_MIN, Math.min(maxAllowed, val)));
  }

  const isSplitActive = $derived(
    Boolean(
      ts.initialized &&
      ts.splitMode !== 'none' &&
      ts.secondaryTab &&
      ts.activeTab &&
      ts.secondaryTab.id !== ts.activeTab.id,
    ),
  );
  const activeSplitSize = $derived(ts.splitMode === 'vertical' ? splitSizes.vertical : splitSizes.horizontal);

  function updateSplitSize(dir: 'horizontal' | 'vertical', next: number, total?: number) {
    const clamped = clampSplitSize(next, total);
    splitSizes = { ...splitSizes, [dir]: clamped };
    savePref(`termSplit-${dir}`, String(clamped));
  }

  function onSplitPointerDown(e: PointerEvent) {
    if (!stageEl || ts.splitMode === 'none') return;
    const dir = ts.splitMode;
    e.preventDefault();
    splitDragging = true;
    const target = e.currentTarget as HTMLElement;
    target.setPointerCapture(e.pointerId);
    const rect = stageEl.getBoundingClientRect();
    const onMove = (ev: PointerEvent) => {
      const val = dir === 'horizontal' ? ev.clientX - rect.left : ev.clientY - rect.top;
      const total = dir === 'horizontal' ? rect.width : rect.height;
      splitSizes = { ...splitSizes, [dir]: clampSplitSize(val, total) };
    };
    const onUp = () => {
      splitDragging = false;
      target.removeEventListener('pointermove', onMove);
      target.removeEventListener('pointerup', onUp);
      target.removeEventListener('pointercancel', onUp);
      savePref(`termSplit-${dir}`, String(splitSizes[dir]));
    };
    target.addEventListener('pointermove', onMove);
    target.addEventListener('pointerup', onUp);
    target.addEventListener('pointercancel', onUp);
  }

  function onSplitKeyDown(e: KeyboardEvent) {
    if (ts.splitMode === 'none') return;
    const dir = ts.splitMode;
    const step = e.shiftKey ? 24 : 8;
    const [decKey, incKey] = dir === 'horizontal' ? ['ArrowLeft', 'ArrowRight'] : ['ArrowUp', 'ArrowDown'];
    if (e.key !== decKey && e.key !== incKey && e.key !== 'Home') return;
    e.preventDefault();
    const total = stageEl ? (dir === 'horizontal' ? stageEl.clientWidth : stageEl.clientHeight) : undefined;
    const next =
      e.key === 'Home'
        ? dir === 'horizontal'
          ? SPLIT_DEFAULT_H
          : SPLIT_DEFAULT_V
        : splitSizes[dir] + (e.key === decKey ? -step : step);
    updateSplitSize(dir, next, total);
  }

  function resetSplitSize() {
    if (ts.splitMode === 'none') return;
    const dir = ts.splitMode;
    updateSplitSize(dir, dir === 'horizontal' ? SPLIT_DEFAULT_H : SPLIT_DEFAULT_V);
  }

  function launchProjectTask(cmd: string) {
    if (!cmd) return;
    if (ts.mode === 'runner') {
      ts.command = cmd;
      void ts.runCmd();
    } else if (!ts.activeTab) {
      onLog('terminal', 'warn', 'Open a terminal tab before launching a task.');
    } else if (ts.activeTab.status !== 'connected') {
      onLog('terminal', 'warn', 'Connect the active terminal tab before launching a task.');
    } else {
      void terminalApi
        .writeLocalPTY(ptySessionId(ts.activeTab), `${cmd}\r`)
        .catch((err) => onLog('terminal', 'err', `Failed to launch task: ${String(err)}`));
    }
  }

  const allDirs = $derived.by(() => {
    const seen = new Set<string>(['.', ...sites.map((s) => s.path)]);
    return ts.customDirs.filter((d) => {
      if (!d || seen.has(d)) return false;
      seen.add(d);
      return true;
    });
  });

  const workDirItems = $derived<UiSelectItem[]>([
    { value: '.', label: 'Current folder' },
    ...sites.map((site) => ({ value: site.path, label: site.domain || site.name })),
    ...allDirs.map((dir) => ({ value: dir, label: dir })),
  ]);
  const shellItems = $derived<UiSelectItem[]>(ts.shells.map((sh) => ({ value: sh.id, label: sh.label })));
  const overflowItems = $derived.by<UiMenuItem[]>(() => [
    { id: 'browse', label: 'Browse folder…', icon: 'folder', onSelect: () => void ts.browseWorkDir() },
    ...(ts.mode === 'interactive'
      ? [
          { id: 'restart', label: 'Restart shell', icon: 'refresh', onSelect: ts.requestRestartActive },
          {
            id: 'history-toggle',
            label: showInteractiveHistory ? 'Hide recent commands' : 'Show recent commands',
            icon: 'history',
            onSelect: () => (showInteractiveHistory = !showInteractiveHistory),
          },
        ]
      : [
          {
            id: 'runner-history-toggle',
            label: runnerHistoryCollapsed ? 'Show recent commands' : 'Hide recent commands',
            icon: 'history',
            onSelect: () => (runnerHistoryCollapsed = !runnerHistoryCollapsed),
          },
        ]),
    ...(siteTasks.length > 0
      ? [
          { kind: 'separator', id: 'sep-tasks' } as UiMenuItem,
          ...siteTasks.slice(0, 8).map((task) => ({
            id: `task-${task.source}-${task.name}`,
            label: `${task.source}: ${task.name}`,
            icon: 'play',
            onSelect: () => launchProjectTask(task.command),
          })),
        ]
      : []),
  ]);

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
      (err) => {
        if (ts.currentWorkDir === dir) {
          siteTasks = [];
          onLog('terminal', 'warn', `Failed to load project tasks: ${String(err)}`);
        }
      },
    );
  });

  $effect(() => {
    const req = openRequest;
    if (!req || req.seq === lastOpenSeq || !ts.initialized) return;
    untrack(() => {
      lastOpenSeq = req.seq;
      ts.mode = 'interactive';
      ts.createTab(req.workDir, req.shell, req.title);
    });
  });

  onMount(() => {
    let cancelled = false;
    ts.initShells(initialTargetId, () => cancelled);
    return () => {
      cancelled = true;
    };
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

{#snippet xtermFor(tab: TerminalTab, paneActive: boolean)}
  {@const sessId = ptySessionId(tab)}
  <XTermPane
    streamName="pty:local"
    streamOpen={{ sessionId: sessId, workDir: tab.workDir, shellId: tab.shell }}
    dataEvent={`pty:data:${sessId}`}
    exitEvent={`pty:exit:${sessId}`}
    active={paneActive}
    {fontSize}
    onStart={(cols, rows) => terminalApi.startLocalPTYWithShell(sessId, tab.workDir, tab.shell, cols, rows)}
    onInput={(data) => terminalApi.writeLocalPTY(sessId, data)}
    onResize={(cols, rows) => terminalApi.resizeLocalPTY(sessId, cols, rows)}
    onClose={() => terminalApi.closeLocalPTY(sessId)}
    onReconnect={() => ts.restartTab(tab.id)}
    onStatus={(st) => ts.setTabStatus(tab.id, st)}
  />
{/snippet}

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

  <div class="wb-pane flex-1" class:hidden={ts.mode !== 'interactive'}>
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

    <div
      bind:this={stageEl}
      class="term-stage"
      class:split-h={isSplitActive && ts.splitMode === 'horizontal'}
      class:split-v={isSplitActive && ts.splitMode === 'vertical'}
      class:dragging={splitDragging}
      style:grid-template-columns={isSplitActive && ts.splitMode === 'horizontal'
        ? `${activeSplitSize}px 1px minmax(0, 1fr)`
        : undefined}
      style:grid-template-rows={isSplitActive && ts.splitMode === 'vertical'
        ? `${activeSplitSize}px 1px minmax(0, 1fr)`
        : undefined}
    >
      {#if ts.tabs.length === 0}
        <UiEmptyState centered icon="terminal" title="No terminal tabs open">
          {#snippet action()}
            <UiButton variant="primary" size="sm" icon="plus" onclick={() => ts.createTab()}>New tab</UiButton>
          {/snippet}
        </UiEmptyState>
      {:else if ts.initialized}
        {#each ts.tabs as tab (tab.id)}
          {@const isPrimary = tab.id === ts.activeTabId}
          {@const isSecondary = isSplitActive && tab.id === ts.secondaryTab?.id}
          {@const isVisible = isPrimary || isSecondary}
          <div
            id="term-panel-{tab.id}"
            class="term-pane"
            class:hidden={!isVisible}
            class:pane-first={isPrimary}
            class:pane-second={isSecondary}
            class:active-pane={isSplitActive && isPrimary}
            role="tabpanel"
            aria-labelledby="term-tab-{tab.id}"
          >
            {#key ptySessionId(tab)}
              {@render xtermFor(tab, isActive && ts.mode === 'interactive' && isPrimary)}
            {/key}
          </div>
        {/each}
        {#if isSplitActive}
          <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
          <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
          <div
            class="term-split-handle"
            role="separator"
            tabindex="0"
            aria-label="Resize split terminal panes"
            aria-orientation={ts.splitMode === 'horizontal' ? 'vertical' : 'horizontal'}
            aria-valuemin={SPLIT_MIN}
            aria-valuenow={activeSplitSize}
            onpointerdown={onSplitPointerDown}
            onkeydown={onSplitKeyDown}
            ondblclick={resetSplitSize}
          ></div>
        {/if}
      {/if}
    </div>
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
    collapsed={ts.mode === 'interactive' ? !showInteractiveHistory : runnerHistoryCollapsed}
    onToggleCollapsed={() => {
      if (ts.mode === 'interactive') showInteractiveHistory = false;
      else runnerHistoryCollapsed = true;
    }}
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

<style>
  .hidden {
    display: none;
  }
  .term-stage {
    flex: 1;
    min-height: 0;
    position: relative;
    background: var(--term-bg);
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    overflow: hidden;
  }
  .term-stage.dragging {
    user-select: none;
  }
  .term-pane {
    grid-column: 1;
    grid-row: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .term-stage.split-h > .term-pane.pane-first,
  .term-stage.split-v > .term-pane.pane-first {
    grid-column: 1;
    grid-row: 1;
  }
  .term-stage.split-h > .term-pane.pane-second {
    grid-column: 3;
    grid-row: 1;
  }
  .term-stage.split-v > .term-pane.pane-second {
    grid-column: 1;
    grid-row: 3;
  }
  .term-pane.active-pane {
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .term-split-handle {
    position: relative;
    background: var(--border);
    z-index: var(--z-sticky);
    touch-action: none;
  }
  .term-split-handle::after {
    content: '';
    position: absolute;
  }
  .term-stage.split-h > .term-split-handle {
    grid-column: 2;
    grid-row: 1;
    cursor: col-resize;
  }
  .term-stage.split-h > .term-split-handle::after {
    inset: 0 -3px;
  }
  .term-stage.split-v > .term-split-handle {
    grid-column: 1;
    grid-row: 2;
    cursor: row-resize;
  }
  .term-stage.split-v > .term-split-handle::after {
    inset: -3px 0;
  }
  .term-split-handle:hover,
  .term-split-handle:focus-visible,
  .term-stage.dragging > .term-split-handle {
    background: var(--accent);
  }
  .term-split-handle:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
  }
</style>
