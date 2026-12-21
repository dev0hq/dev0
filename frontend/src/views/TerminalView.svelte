<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import XTermPane from '../components/XTermPane.svelte';
  import {
    UiButton,
    UiEmptyState,
    UiSelect,
    UiSplitPane,
    UiTabs,
    UiToolbar,
    type UiSelectItem,
  } from '../components/ui';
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

    <div class="term-stage">
      {#if ts.tabs.length === 0}
        <UiEmptyState centered icon="terminal" title="No terminal tabs open">
          {#snippet action()}
            <UiButton variant="primary" size="sm" icon="plus" onclick={() => ts.createTab()}>New tab</UiButton>
          {/snippet}
        </UiEmptyState>
      {:else if ts.initialized && ts.splitMode !== 'none' && ts.secondaryTab && ts.activeTab && ts.secondaryTab.id !== ts.activeTab.id}
        <UiSplitPane
          direction={ts.splitMode}
          storageKey={`termSplit-${ts.splitMode}`}
          defaultSize={420}
          minFirst={180}
          minSecond={180}
          ariaLabel="Resize split terminal panes"
        >
          {#snippet first()}
            <div class="split-pane-box active-pane">
              {#key ptySessionId(ts.activeTab!)}
                {@render xtermFor(ts.activeTab!, isActive && ts.mode === 'interactive')}
              {/key}
            </div>
          {/snippet}
          {#snippet second()}
            <div class="split-pane-box">
              {#key ptySessionId(ts.secondaryTab!)}
                {@render xtermFor(ts.secondaryTab!, isActive && ts.mode === 'interactive')}
              {/key}
            </div>
          {/snippet}
        </UiSplitPane>
      {:else if ts.initialized}
        {#each ts.tabs as tab (tab.id)}
          <div
            id="term-panel-{tab.id}"
            class="term-pane"
            class:hidden={tab.id !== ts.activeTabId}
            role="tabpanel"
            aria-labelledby="term-tab-{tab.id}"
          >
            {#key ptySessionId(tab)}
              {@render xtermFor(tab, isActive && ts.mode === 'interactive' && tab.id === ts.activeTabId)}
            {/key}
          </div>
        {/each}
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
    display: flex;
    flex-direction: column;
  }
  .term-pane {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
  }
  .split-pane-box {
    width: 100%;
    height: 100%;
    min-height: 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .split-pane-box.active-pane {
    box-shadow: inset 2px 0 0 var(--accent);
  }
</style>
