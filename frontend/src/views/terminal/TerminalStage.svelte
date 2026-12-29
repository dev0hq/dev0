<script lang="ts">
  import XTermPane from '../../components/XTermPane.svelte';
  import type { Osc133CommandState } from '../../components/terminal/xtermOsc';
  import { UiButton, UiEmptyState } from '../../components/ui';
  import { loadPref, savePref } from '../../lib/ui';
  import { terminalApi } from '../../modules/terminal/api';
  import { ptySessionId, type TerminalTab } from './terminalHelpers';
  import { clampSplitSize, SPLIT_DEFAULT_H, SPLIT_DEFAULT_V, SPLIT_MIN } from './terminalLayout';

  interface Props {
    tabs: TerminalTab[];
    activeTabId: string;
    secondaryTab: TerminalTab | null;
    splitMode: 'none' | 'horizontal' | 'vertical';
    initialized: boolean;
    isActive: boolean;
    isInteractive: boolean;
    fontSize: number;
    clearSeqByTab: Record<string, number>;
    findSeqByTab: Record<string, number>;
    onCreateTab: () => void;
    onRestartTab: (tabId: string) => void;
    onTabStatus: (tabId: string, st: 'connecting' | 'connected' | 'error' | 'closed') => void;
    onTabCwd: (tabId: string, cwd: string, basename: string) => void;
    onTabCommandState: (tabId: string, st: Osc133CommandState, exitCode: number | null) => void;
    onOpenUrl: (url: string, kind: 'url' | 'test-domain') => void;
    onOpenFile: (tab: TerminalTab, filePath: string) => void;
  }

  let {
    tabs,
    activeTabId,
    secondaryTab,
    splitMode,
    initialized,
    isActive,
    isInteractive,
    fontSize,
    clearSeqByTab,
    findSeqByTab,
    onCreateTab,
    onRestartTab,
    onTabStatus,
    onTabCwd,
    onTabCommandState,
    onOpenUrl,
    onOpenFile,
  }: Props = $props();

  let stageEl = $state<HTMLDivElement | null>(null);
  let splitDragging = $state(false);
  let splitSizes = $state<{ horizontal: number; vertical: number }>({
    horizontal: clampSplitSize(Number(loadPref('termSplit-horizontal', '')) || SPLIT_DEFAULT_H),
    vertical: clampSplitSize(Number(loadPref('termSplit-vertical', '')) || SPLIT_DEFAULT_V),
  });

  const isSplitActive = $derived(
    Boolean(initialized && splitMode !== 'none' && secondaryTab && activeTabId && secondaryTab.id !== activeTabId),
  );
  const activeSplitSize = $derived(splitMode === 'vertical' ? splitSizes.vertical : splitSizes.horizontal);

  function updateSplitSize(dir: 'horizontal' | 'vertical', next: number, total?: number) {
    const clamped = clampSplitSize(next, total);
    splitSizes = { ...splitSizes, [dir]: clamped };
    savePref(`termSplit-${dir}`, String(clamped));
  }

  function onSplitPointerDown(e: PointerEvent) {
    if (!stageEl || splitMode === 'none') return;
    const dir = splitMode;
    e.preventDefault();
    splitDragging = true;
    const target = e.currentTarget as HTMLElement;
    target.setPointerCapture(e.pointerId);
    const rect = stageEl.getBoundingClientRect();
    const onMove = (ev: PointerEvent) => {
      const val = dir === 'horizontal' ? ev.clientX - rect.left : ev.clientY - rect.top;
      splitSizes = { ...splitSizes, [dir]: clampSplitSize(val, dir === 'horizontal' ? rect.width : rect.height) };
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
    if (splitMode === 'none') return;
    const dir = splitMode;
    const step = e.shiftKey ? 24 : 8;
    const [decKey, incKey] = dir === 'horizontal' ? ['ArrowLeft', 'ArrowRight'] : ['ArrowUp', 'ArrowDown'];
    if (e.key !== decKey && e.key !== incKey && e.key !== 'Home') return;
    e.preventDefault();
    const total = stageEl ? (dir === 'horizontal' ? stageEl.clientWidth : stageEl.clientHeight) : undefined;
    const base = dir === 'horizontal' ? SPLIT_DEFAULT_H : SPLIT_DEFAULT_V;
    updateSplitSize(dir, e.key === 'Home' ? base : splitSizes[dir] + (e.key === decKey ? -step : step), total);
  }
</script>

<div
  bind:this={stageEl}
  class={[
    'term-stage',
    {
      'split-h': Boolean(isSplitActive && splitMode === 'horizontal'),
      'split-v': Boolean(isSplitActive && splitMode === 'vertical'),
      dragging: Boolean(splitDragging),
    },
  ]}
  style:grid-template-columns={isSplitActive && splitMode === 'horizontal'
    ? `${activeSplitSize}px 1px minmax(0, 1fr)`
    : undefined}
  style:grid-template-rows={isSplitActive && splitMode === 'vertical'
    ? `${activeSplitSize}px 1px minmax(0, 1fr)`
    : undefined}
>
  {#if tabs.length === 0}
    <UiEmptyState centered icon="terminal" title="No terminal tabs open">
      {#snippet action()}
        <UiButton variant="primary" size="sm" icon="plus" onclick={onCreateTab}>New tab</UiButton>
      {/snippet}
    </UiEmptyState>
  {:else if initialized}
    {#each tabs as tab (tab.id)}
      {const isPrimary = $derived(tab.id === activeTabId)}
      {const isSecondary = $derived(isSplitActive && tab.id === secondaryTab?.id)}
      {const sessId = $derived(ptySessionId(tab))}
      <div
        id="term-panel-{tab.id}"
        class={[
          'term-pane',
          {
            hidden: Boolean(!isPrimary && !isSecondary),
            'pane-first': Boolean(isPrimary),
            'pane-second': Boolean(isSecondary),
            'active-pane': Boolean(isSplitActive && isPrimary),
          },
        ]}
        role="tabpanel"
        aria-labelledby="term-tab-{tab.id}"
      >
        {#key sessId}
          <XTermPane
            streamName="pty:local"
            streamOpen={{ sessionId: sessId, workDir: tab.workDir, shellId: tab.shell }}
            workDir={tab.cwd || tab.workDir}
            dataEvent={`pty:data:${sessId}`}
            exitEvent={`pty:exit:${sessId}`}
            active={isActive && isInteractive && isPrimary}
            {fontSize}
            clearSeq={clearSeqByTab[tab.id] ?? 0}
            findSeq={findSeqByTab[tab.id] ?? 0}
            onStart={(cols, rows) => terminalApi.startLocalPTYWithShell(sessId, tab.workDir, tab.shell, cols, rows)}
            onInput={(data) => terminalApi.writeLocalPTY(sessId, data)}
            onResize={(cols, rows) => terminalApi.resizeLocalPTY(sessId, cols, rows)}
            onClose={() => terminalApi.closeLocalPTY(sessId)}
            onReconnect={() => onRestartTab(tab.id)}
            onStatus={(st) => onTabStatus(tab.id, st)}
            {onOpenUrl}
            onOpenFile={(filePath) => onOpenFile(tab, filePath)}
            onCwdChange={(cwd, basename) => onTabCwd(tab.id, cwd, basename)}
            onCommandState={(st, code) => onTabCommandState(tab.id, st, code)}
          />
        {/key}
      </div>
    {/each}
    {#if isSplitActive}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
      <div
        class="term-split-handle"
        role="separator"
        tabindex="0"
        aria-label="Resize split terminal panes"
        aria-orientation={splitMode === 'horizontal' ? 'vertical' : 'horizontal'}
        aria-valuemin={SPLIT_MIN}
        aria-valuenow={activeSplitSize}
        onpointerdown={onSplitPointerDown}
        onkeydown={onSplitKeyDown}
        ondblclick={() =>
          splitMode !== 'none' &&
          updateSplitSize(splitMode, splitMode === 'horizontal' ? SPLIT_DEFAULT_H : SPLIT_DEFAULT_V)}
      ></div>
    {/if}
  {/if}
</div>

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
