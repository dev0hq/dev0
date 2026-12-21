<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import XTermPane from '../components/XTermPane.svelte';
  import { UiButton, UiEmptyState, UiSelect, UiTabs, UiToolbar, type UiSelectItem } from '../components/ui';
  import { loadPref, savePref } from '../lib/ui';
  import { makeWindowInstanceTag } from '../lib/window';
  import { sitesApi } from '../modules/sites/api';
  import { terminalApi } from '../modules/terminal/api';
  import type { ProjectTask, Site } from '../lib/types';
  import TerminalHistoryPane from './terminal/TerminalHistoryPane.svelte';
  import TerminalRunnerPane from './terminal/TerminalRunnerPane.svelte';
  import TerminalTabBar from './terminal/TerminalTabBar.svelte';
  import { MODE_ITEMS, ptySessionId, type OpenRequest, type TerminalTab } from './terminal/terminalHelpers';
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

    function onMove(ev: PointerEvent) {
      const next =
        dir === 'horizontal'
          ? clampSplitSize(ev.clientX - rect.left, rect.width)
          : clampSplitSize(ev.clientY - rect.top, rect.height);
      splitSizes = { ...splitSizes, [dir]: next };
    }

    function onUp() {
      splitDragging = false;
      target.removeEventListener('pointermove', onMove);
      target.removeEventListener('pointerup', onUp);
      target.removeEventListener('pointercancel', onUp);
      savePref(`termSplit-${dir}`, String(splitSizes[dir]));
    }

    target.addEventListener('pointermove', onMove);
    target.addEventListener('pointerup', onUp);
    target.addEventListener('pointercancel', onUp);
  }

  function onSplitKeyDown(e: KeyboardEvent) {
    if (ts.splitMode === 'none') return;
    const dir = ts.splitMode;
    const step = e.shiftKey ? 24 : 8;
    const decKey = dir === 'horizontal' ? 'ArrowLeft' : 'ArrowUp';
    const incKey = dir === 'horizontal' ? 'ArrowRight' : 'ArrowDown';
    if (e.key !== decKey && e.key !== incKey && e.key !== 'Home') return;
    e.preventDefault();
    const total = stageEl ? (dir === 'horizontal' ? stageEl.clientWidth : stageEl.clientHeight) : undefined;
    const def = dir === 'horizontal' ? SPLIT_DEFAULT_H : SPLIT_DEFAULT_V;
    const cur = splitSizes[dir];
    if (e.key === 'Home') updateSplitSize(dir, def, total);
    else if (e.key === decKey) updateSplitSize(dir, cur - step, total);
    else updateSplitSize(dir, cur + step, total);
  }

  function resetSplitSize() {
    if (ts.splitMode === 'none') return;
    const dir = ts.splitMode;
    updateSplitSize(dir, dir === 'horizontal' ? SPLIT_DEFAULT_H : SPLIT_DEFAULT_V);
  }

  const allDirs = $derived.by(() => {
    const seen = new Set<string>(['.']);
    const extras: string[] = [];
    for (const s of sites) seen.add(s.path);
    for (const d of ts.customDirs) {
      if (d && !seen.has(d)) {
        seen.add(d);
        extras.push(d);
      }
    }
    return extras;
  });

  const workDirItems = $derived<UiSelectItem[]>([
    { value: '.', label: 'Current folder' },
    ...sites.map((site) => ({ value: site.path, label: `${site.domain} (${site.path})` })),
    ...allDirs.map((dir) => ({ value: dir, label: dir })),
  ]);
  const shellItems = $derived<UiSelectItem[]>(ts.shells.map((sh) => ({ value: sh.id, label: sh.label })));

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!isActive || ts.confirmState) return;
    const target = e.target as HTMLElement | null;
    if (ts.renamingTabId && target?.classList.contains('tab-rename-in')) return;
    const ctrl = e.ctrlKey || e.metaKey;
    if (ctrl && e.shiftKey && e.key.toLowerCase() === 't') {
      e.preventDefault();
      ts.mode = 'interactive';
      ts.createTab();
      return;
    }
    if (ctrl && !e.shiftKey && e.key.toLowerCase() === 'w' && ts.mode === 'interactive' && ts.activeTabId) {
      e.preventDefault();
      ts.requestCloseTab(ts.activeTabId);
    }
  }

  $effect(() => {
    const dir = ts.currentWorkDir;
    if (!dir || dir === '.') {
      siteTasks = [];
      return;
    }
    void sitesApi
      .listSiteTasks(dir)
      .then((list) => {
        if (ts.currentWorkDir === dir) siteTasks = list;
      })
      .catch((err) => {
        if (ts.currentWorkDir === dir) {
          siteTasks = [];
          onLog('terminal', 'warn', `Failed to load project tasks: ${String(err)}`);
        }
      });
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
  <UiToolbar title="Terminal">
    {#snippet actions()}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Terminal mode"
        items={MODE_ITEMS}
        value={ts.mode}
        onValueChange={(next) => ts.setMode(next as 'interactive' | 'runner')}
      />
      {#if ts.mode === 'interactive'}
        <UiButton
          size="sm"
          variant="ghost"
          active={ts.splitMode === 'horizontal'}
          title="Split horizontally"
          onclick={() => ts.toggleSplit('horizontal')}
        >
          Split H
        </UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          active={ts.splitMode === 'vertical'}
          title="Split vertically"
          onclick={() => ts.toggleSplit('vertical')}
        >
          Split V
        </UiButton>
        <UiButton size="sm" icon="refresh" onclick={ts.requestRestartActive}>Restart</UiButton>
      {/if}
    {/snippet}
  </UiToolbar>

  <div class="term-controls">
    <UiSelect
      compact
      mono
      maxWidth="280px"
      ariaLabel="Working directory"
      items={workDirItems}
      value={ts.currentWorkDir}
      onValueChange={ts.handleWorkDirChange}
    />
    <UiButton size="sm" ariaLabel="Browse working directory" onclick={() => void ts.browseWorkDir()}>Browse…</UiButton>
    {#if siteTasks.length > 0}
      <UiSelect
        compact
        mono
        maxWidth="180px"
        ariaLabel="Run project task"
        placeholder="Tasks…"
        items={siteTasks.map((t) => ({ value: t.command, label: `${t.source}: ${t.name}` }))}
        value=""
        onValueChange={(cmd) => {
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
        }}
      />
    {/if}
    {#if ts.mode === 'interactive'}
      <UiSelect
        compact
        ariaLabel="Shell executable"
        items={shellItems}
        value={ts.currentShell}
        onValueChange={ts.handleShellChange}
      />
    {:else}
      <input
        class="ui-input runner-cmd mono flex-1"
        type="text"
        aria-label="Command to execute"
        placeholder="Command (e.g. git status, php -v, go test ./...)"
        bind:value={ts.command}
        onkeydown={ts.handleCommandKeydown}
      />
      <UiButton
        variant="primary"
        size="sm"
        icon="play"
        loading={ts.running}
        disabled={ts.running || !ts.command.trim()}
        onclick={() => void ts.runCmd()}
      >
        {ts.running ? 'Running…' : 'Run'}
      </UiButton>
    {/if}
  </div>

  <!-- Interactive tabs stay mounted (hidden via CSS) when viewing Runner -->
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
  .term-controls {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 14px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
    flex: none;
  }
  .runner-cmd {
    height: var(--input-h-sm);
    min-width: 180px;
    font-size: 0.8571rem;
  }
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
  .term-stage.split-h > .term-pane.pane-first {
    grid-column: 1;
    grid-row: 1;
  }
  .term-stage.split-h > .term-pane.pane-second {
    grid-column: 3;
    grid-row: 1;
  }
  .term-stage.split-v > .term-pane.pane-first {
    grid-column: 1;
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
