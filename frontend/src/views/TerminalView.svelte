<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import XTermPane from '../components/XTermPane.svelte';
  import { coreApi } from '../lib/coreApi';
  import { terminalApi } from '../modules/terminal/api';
  import { copyText } from '../lib/ui';
  import { makeWindowInstanceTag } from '../lib/window';
  import type { ExecResult, ShellOption, Site } from '../lib/types';

  interface OpenRequest {
    seq: number;
    workDir: string;
    title?: string;
    shell?: string;
  }

  interface Props {
    sites: Site[];
    fontSize?: number;
    isActive?: boolean;
    openRequest?: OpenRequest | null;
    initialTargetId?: string;
    onLog?: (source: string, level: string, message: string) => void;
  }

  interface TerminalTab {
    id: string;
    title: string;
    workDir: string;
    shell: string;
    status: 'connecting' | 'connected' | 'closed' | 'error';
    seq: number;
  }

  const MAX_OUTPUT_BYTES = 64 * 1024;
  const MAX_TABS = 12;
  const DEFAULT_SHELLS: ShellOption[] = [{ id: 'powershell', label: 'PowerShell 5.1', path: 'powershell.exe' }];

  let {
    sites,
    fontSize = 13,
    isActive = true,
    openRequest = null,
    initialTargetId = '',
    onLog = () => {},
  }: Props = $props();
  const windowInstanceTag = makeWindowInstanceTag('term');

  let mode = $state<'interactive' | 'runner'>('interactive');
  let shells = $state.raw<ShellOption[]>(DEFAULT_SHELLS);
  let customDirs = $state.raw<string[]>([]);
  let tabs = $state.raw<TerminalTab[]>([]);
  let activeTabId = $state('');
  let tabIdSeq = 0;
  let tabNumSeq = 0;
  let initialized = $state(false);
  let lastOpenSeq = 0;

  let renamingTabId = $state('');
  let renameDraft = $state('');

  // Toolbar draft state for the runner (kept separate so changing runner cwd never restarts a live shell).
  let runnerWorkDir = $state('.');
  let command = $state('');
  let output = $state('Ready. Run PowerShell commands rooted at any project directory.');
  let lastExit = $state.raw<{ exitCode: number; durationMs: number; command: string } | null>(null);
  let running = $state(false);
  let history = $state.raw<ExecResult[]>([]);
  let historyError = $state('');
  let historyIdx = $state(-1);
  let commandDraftBeforeHistory = $state('');

  let confirmState = $state<{
    title: string;
    message: string;
    detail?: string;
    confirmLabel: string;
    danger: boolean;
    run: () => void;
  } | null>(null);

  const activeTab = $derived(tabs.find((t) => t.id === activeTabId) ?? null);
  const currentWorkDir = $derived(mode === 'interactive' ? (activeTab?.workDir ?? '.') : runnerWorkDir);
  const currentShell = $derived(activeTab?.shell ?? shells[0]?.id ?? 'powershell');
  const allDirs = $derived.by(() => {
    const seen = new Set<string>(['.']);
    const extras: string[] = [];
    for (const s of sites) seen.add(s.path);
    for (const d of customDirs) {
      if (d && !seen.has(d)) {
        seen.add(d);
        extras.push(d);
      }
    }
    return extras;
  });

  function ptySessionId(tab: TerminalTab): string {
    return `${tab.id}-${tab.seq}`;
  }

  function formatOutputPreview(raw: string): string {
    if (raw.length <= MAX_OUTPUT_BYTES) return raw;
    return `${raw.slice(0, MAX_OUTPUT_BYTES)}\n\n…[output truncated at 64 KiB; ${raw.length} chars total]`;
  }

  function stripHistoryOutputs(items: ExecResult[]): ExecResult[] {
    return items.map((item) => ({ ...item, output: '' }));
  }

  function baseFolderName(dir: string): string {
    if (!dir || dir === '.') return '';
    const cleaned = dir.replace(/[\\/]+$/, '');
    const parts = cleaned.split(/[\\/]/);
    return parts[parts.length - 1] || dir;
  }

  function shellLabel(id: string): string {
    return shells.find((s) => s.id === id)?.label ?? id;
  }

  function rememberCustomDir(dir: string) {
    if (!dir || dir === '.') return;
    if (sites.some((s) => s.path === dir)) return;
    if (!customDirs.includes(dir)) {
      customDirs = [...customDirs, dir];
    }
  }

  function defaultTitle(workDir: string, num: number): string {
    const name = baseFolderName(workDir);
    return name ? `${name}` : `Shell ${num}`;
  }

  function createTab(workDir?: string, shell?: string, title?: string): TerminalTab | null {
    if (tabs.length >= MAX_TABS) {
      onLog('terminal', 'warn', `Maximum of ${MAX_TABS} open terminal tabs reached. Close a tab first.`);
      return null;
    }
    const dir = workDir || activeTab?.workDir || sites[0]?.path || '.';
    const sh = shell || activeTab?.shell || shells[0]?.id || 'powershell';
    rememberCustomDir(dir);
    const num = ++tabNumSeq;
    const id = `${windowInstanceTag}-local-${++tabIdSeq}`;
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
    if (activeTabId === tabId) {
      activeTabId = next[Math.max(0, idx - 1)]?.id ?? '';
    }
  }

  function requestCloseTab(tabId: string) {
    const tab = tabs.find((t) => t.id === tabId);
    if (!tab) return;
    if (tab.status === 'connected' || tab.status === 'connecting') {
      confirmState = {
        title: `Close "${tab.title}"?`,
        message: 'This shell session is still running. Closing the tab terminates the process.',
        detail: `${shellLabel(tab.shell)} · ${tab.workDir === '.' ? 'App working directory (.)' : tab.workDir}`,
        confirmLabel: 'Close tab',
        danger: true,
        run: () => closeTabImmediate(tabId),
      };
      return;
    }
    closeTabImmediate(tabId);
  }

  function restartTab(tabId: string, patch?: { workDir?: string; shell?: string }) {
    tabs = tabs.map((t) => {
      if (t.id !== tabId) return t;
      const nextDir = patch?.workDir ?? t.workDir;
      const nextShell = patch?.shell ?? t.shell;
      return {
        ...t,
        workDir: nextDir,
        shell: nextShell,
        status: 'connecting',
        seq: t.seq + 1,
      };
    });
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
    if (next === 'runner' && activeTab) {
      runnerWorkDir = activeTab.workDir;
    }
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
        detail: nextDir === '.' ? 'App working directory (.)' : nextDir,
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
      if (!picked) return;
      handleWorkDirChange(picked);
    } catch (err) {
      onLog('terminal', 'err', String(err));
    }
  }

  async function loadHistory() {
    try {
      historyError = '';
      const items = await terminalApi.localCommandHistory();
      history = stripHistoryOutputs(items);
    } catch (err) {
      historyError = String(err);
      onLog('terminal', 'err', `Failed to load command history: ${historyError}`);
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
      onLog('terminal', 'warn', 'Connect the active terminal tab before sending commands.');
      return;
    }
    try {
      await terminalApi.writeLocalPTY(ptySessionId(activeTab), execute ? `${item.command}\r` : item.command);
    } catch (err) {
      onLog('terminal', 'err', String(err));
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
      onLog('terminal', 'err', String(err));
    } finally {
      running = false;
    }
  }

  async function copyRunnerOutput() {
    const ok = await copyText(output);
    onLog('terminal', ok ? 'ok' : 'warn', ok ? 'Copied runner output.' : 'Clipboard write failed.');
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
    if (e.key === 'ArrowUp') {
      if (history.length === 0) return;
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
    if (e.key === 'ArrowDown') {
      if (historyIdx === -1) return;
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
      queueMicrotask(() => {
        document.getElementById(`term-tab-${target.id}`)?.focus();
      });
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!isActive || confirmState) return;
    const target = e.target as HTMLElement | null;
    if (renamingTabId && target?.classList.contains('tab-rename-in')) return;
    const ctrl = e.ctrlKey || e.metaKey;
    if (ctrl && e.shiftKey && e.key.toLowerCase() === 't') {
      e.preventDefault();
      mode = 'interactive';
      createTab();
      return;
    }
    if (ctrl && !e.shiftKey && e.key.toLowerCase() === 'w' && mode === 'interactive' && activeTabId) {
      e.preventDefault();
      requestCloseTab(activeTabId);
    }
  }

  function dotColor(status: TerminalTab['status']): string {
    if (status === 'connected') return 'var(--teal)';
    if (status === 'connecting') return 'var(--accent)';
    if (status === 'error') return 'var(--red)';
    return 'var(--muted)';
  }

  $effect(() => {
    const req = openRequest;
    if (!req || req.seq === lastOpenSeq || !initialized) return;
    untrack(() => {
      lastOpenSeq = req.seq;
      mode = 'interactive';
      createTab(req.workDir, req.shell, req.title);
    });
  });

  onMount(() => {
    let cancelled = false;
    const targetKey = initialTargetId.trim();
    const matchedSite =
      targetKey && targetKey !== 'default'
        ? sites.find((s) => s.id === targetKey || s.domain === targetKey || s.name === targetKey)
        : undefined;
    const initialDir = matchedSite?.path || (sites.length > 0 ? sites[0].path : '.');
    runnerWorkDir = initialDir;

    void terminalApi
      .listShells()
      .then((list) => {
        if (cancelled) return;
        if (list.length > 0) shells = list;
        createTab(initialDir, list[0]?.id || 'powershell', matchedSite?.name);
        initialized = true;
      })
      .catch((err) => {
        if (cancelled) return;
        onLog('terminal', 'err', `Failed to list local shells: ${String(err)}`);
        createTab(initialDir, 'powershell', matchedSite?.name);
        initialized = true;
      });
    void loadHistory();

    return () => {
      cancelled = true;
    };
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="term-root">
  <div class="page-head">
    <div>
      <h1>Terminal</h1>
      <p class="page-sub">Multi-tab Windows ConPTY shells (with active runtime PATH) or bounded command runner.</p>
    </div>
    <div class="actions">
      <button
        class="btn btn-sm"
        class:btn-primary={mode === 'interactive'}
        type="button"
        aria-pressed={mode === 'interactive'}
        onclick={() => setMode('interactive')}
      >
        Interactive (ConPTY)
      </button>
      <button
        class="btn btn-sm"
        class:btn-primary={mode === 'runner'}
        type="button"
        aria-pressed={mode === 'runner'}
        onclick={() => setMode('runner')}
      >
        Command runner
      </button>
      {#if mode === 'interactive'}
        <button class="btn btn-sm" type="button" onclick={requestRestartActive}>Restart shell</button>
      {/if}
    </div>
  </div>

  <div class="bar">
    <select
      aria-label="Working directory"
      value={currentWorkDir}
      title={currentWorkDir === '.' ? 'App working directory (.)' : currentWorkDir}
      onchange={(e) => {
        const sel = e.currentTarget as HTMLSelectElement;
        const next = sel.value;
        sel.value = currentWorkDir;
        handleWorkDirChange(next);
      }}
    >
      <option value=".">Current folder (app cwd: .)</option>
      {#each sites as site (site.path)}
        <option value={site.path}>{site.domain} ({site.path})</option>
      {/each}
      {#each allDirs as dir (dir)}
        <option value={dir}>{dir}</option>
      {/each}
    </select>
    <button class="btn btn-sm" type="button" aria-label="Browse working directory" onclick={browseWorkDir}>
      Browse…
    </button>
    {#if mode === 'interactive'}
      <select
        aria-label="Shell executable"
        value={currentShell}
        onchange={(e) => {
          const sel = e.currentTarget as HTMLSelectElement;
          const next = sel.value;
          sel.value = currentShell;
          handleShellChange(next);
        }}
      >
        {#each shells as sh (sh.id)}
          <option value={sh.id}>{sh.label}</option>
        {/each}
      </select>
      <span
        class="cwd-hint mono muted"
        title={currentWorkDir === '.' ? 'Uses dev0 process working directory (.)' : currentWorkDir}
      >
        {currentWorkDir === '.' ? 'cwd: .' : currentWorkDir}
      </span>
    {:else}
      <input
        type="text"
        aria-label="Command to execute"
        placeholder="Command (e.g. git status, php -v, go test ./...)"
        bind:value={command}
        onkeydown={handleCommandKeydown}
      />
      <button class="btn btn-primary btn-sm" type="button" disabled={running || !command.trim()} onclick={runCmd}>
        {running ? 'Running…' : 'Run'}
      </button>
    {/if}
  </div>

  <!-- Interactive tabs stay mounted (hidden via CSS) when viewing Command runner -->
  <div class="panel term-panel" class:hidden={mode !== 'interactive'}>
    <div class="term-tabbar">
      <div class="term-tabs" role="tablist" aria-label="Local terminal tabs">
        {#each tabs as tab, idx (tab.id)}
          <div class="term-tab-wrap" class:active={tab.id === activeTabId}>
            {#if renamingTabId === tab.id}
              <input
                id="term-rename-{tab.id}"
                class="tab-rename-in"
                type="text"
                aria-label="Rename terminal tab"
                bind:value={renameDraft}
                onblur={commitRename}
                onkeydown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    commitRename();
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    renamingTabId = '';
                  }
                }}
              />
            {:else}
              <button
                id="term-tab-{tab.id}"
                class="term-tab-btn"
                type="button"
                role="tab"
                tabindex={tab.id === activeTabId ? 0 : -1}
                aria-selected={tab.id === activeTabId}
                aria-controls="term-panel-{tab.id}"
                title="{tab.title} — {shellLabel(tab.shell)} · Double-click to rename, middle-click to close"
                onclick={() => (activeTabId = tab.id)}
                ondblclick={() => startRename(tab)}
                onmousedown={(e) => {
                  if (e.button === 1) e.preventDefault();
                }}
                onauxclick={(e) => {
                  if (e.button === 1) requestCloseTab(tab.id);
                }}
                onkeydown={(e) => handleTabKeydown(e, idx)}
              >
                <span class="dot" style="background:{dotColor(tab.status)};"></span>
                <span class="tab-title">{tab.title}</span>
              </button>
            {/if}
            <button
              class="term-tab-x"
              type="button"
              aria-label="Close {tab.title}"
              onclick={() => requestCloseTab(tab.id)}
            >
              <Icon name="close" size={12} />
            </button>
          </div>
        {/each}
      </div>
      <div class="term-tab-acts">
        <button
          class="term-act-btn"
          type="button"
          title="Duplicate active tab"
          aria-label="Duplicate active terminal tab"
          disabled={!activeTab}
          onclick={duplicateActiveTab}
        >
          Duplicate
        </button>
        <button
          class="term-icon-add"
          type="button"
          title="New terminal tab (Ctrl+Shift+T)"
          aria-label="New terminal tab"
          onclick={() => createTab()}
        >
          <Icon name="plus" size={14} />
        </button>
      </div>
    </div>

    <div class="term-stage">
      {#if tabs.length === 0}
        <div class="empty-state">
          <p>No terminal tabs open.</p>
          <button class="btn btn-sm btn-primary" type="button" onclick={() => createTab()}>
            <Icon name="plus" size={13} /> Open terminal tab
          </button>
        </div>
      {:else if initialized}
        {#each tabs as tab (tab.id)}
          <div
            id="term-panel-{tab.id}"
            class="term-pane"
            class:hidden={tab.id !== activeTabId}
            role="tabpanel"
            aria-labelledby="term-tab-{tab.id}"
          >
            {#key ptySessionId(tab)}
              {@const sessId = ptySessionId(tab)}
              <XTermPane
                streamName="pty:local"
                streamOpen={{ sessionId: sessId, workDir: tab.workDir, shellId: tab.shell }}
                dataEvent={`pty:data:${sessId}`}
                exitEvent={`pty:exit:${sessId}`}
                active={isActive && mode === 'interactive' && tab.id === activeTabId}
                {fontSize}
                onStart={(cols, rows) => terminalApi.startLocalPTYWithShell(sessId, tab.workDir, tab.shell, cols, rows)}
                onInput={(data) => terminalApi.writeLocalPTY(sessId, data)}
                onResize={(cols, rows) => terminalApi.resizeLocalPTY(sessId, cols, rows)}
                onClose={() => terminalApi.closeLocalPTY(sessId)}
                onReconnect={() => restartTab(tab.id)}
                onStatus={(st) => {
                  tabs = tabs.map((t) => (t.id === tab.id ? { ...t, status: st } : t));
                }}
              />
            {/key}
          </div>
        {/each}
      {/if}
    </div>
  </div>

  {#if mode === 'runner'}
    <div class="panel runner-panel">
      <div class="panel-head">
        <div class="runner-head-left">
          <span>Output</span>
          {#if lastExit}
            <span class="badge {lastExit.exitCode === 0 ? 'ok' : 'red'}">
              exit {lastExit.exitCode} ({lastExit.durationMs} ms)
            </span>
          {/if}
        </div>
        <div class="actions">
          <span class="mono muted cwd-pill">{runnerWorkDir === '.' ? 'app cwd (.)' : runnerWorkDir}</span>
          <button class="btn btn-sm" type="button" disabled={!output} onclick={copyRunnerOutput}>Copy output</button>
          <button class="btn btn-sm" type="button" disabled={!output && !lastExit} onclick={clearRunnerOutput}>
            Clear output
          </button>
        </div>
      </div>
      <pre class="term">{output || '(cleared)'}</pre>
    </div>
  {/if}

  {#if historyError || history.length > 0}
    <div class="panel hist-panel">
      <div class="panel-head">
        <span>Recent commands</span>
        <span class="mono muted">{history.length}</span>
      </div>
      {#if historyError}
        <div class="hist-err">
          <span>Could not load command history: {historyError}</span>
          <button class="btn btn-sm" type="button" onclick={loadHistory}>Retry</button>
        </div>
      {/if}
      {#if history.length > 0}
        <div class="hist">
          {#each history as item, idx (`${idx}-${item.command}-${item.workDir}`)}
            {#if mode === 'runner'}
              <button class="hrow hrow-btn" type="button" onclick={() => selectRunnerHistoryItem(item)}>
                <span class="mono hcmd">{item.command}</span>
                <span class="badge {item.exitCode === 0 ? 'ok' : 'red'}">
                  exit {item.exitCode} ({item.durationMs} ms)
                </span>
              </button>
            {:else}
              <div class="hrow">
                <span class="mono hcmd" title={item.command}>{item.command}</span>
                <div class="hrow-right">
                  <span class="badge {item.exitCode === 0 ? 'ok' : 'red'}">
                    exit {item.exitCode} ({item.durationMs} ms)
                  </span>
                  <button
                    class="btn btn-sm"
                    type="button"
                    aria-label="Paste {item.command} into terminal"
                    disabled={!activeTab || activeTab.status !== 'connected'}
                    onclick={() => void sendHistoryToPTY(item, false)}
                  >
                    Paste
                  </button>
                  <button
                    class="btn btn-sm btn-primary"
                    type="button"
                    aria-label="Send and run {item.command} in terminal"
                    disabled={!activeTab || activeTab.status !== 'connected'}
                    onclick={() => void sendHistoryToPTY(item, true)}
                  >
                    Send
                  </button>
                </div>
              </div>
            {/if}
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>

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
  .term-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    gap: var(--control-gap);
  }
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--control-gap);
    flex: none;
  }
  .bar select,
  .bar input {
    height: 30px;
    padding: 0 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
    min-width: 0;
  }
  .bar select {
    max-width: 300px;
  }
  .bar input {
    flex: 1;
    min-width: 180px;
    font-family: var(--font-mono);
  }
  .cwd-hint {
    font-size: 0.8571rem;
    max-width: 280px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .cwd-pill {
    font-size: 0.8571rem;
    max-width: 220px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .term-panel {
    flex: 1;
    min-height: 180px;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .runner-panel {
    flex: 1;
    min-height: 180px;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .runner-head-left {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .hidden {
    display: none;
  }
  .term-tabbar {
    height: 32px;
    flex: none;
    display: flex;
    align-items: center;
    justify-content: space-between;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    padding-right: 4px;
    gap: 6px;
  }
  .term-tabs {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: stretch;
    overflow-x: auto;
    height: 100%;
  }
  .term-tab-wrap {
    display: inline-flex;
    align-items: center;
    border-right: 1px solid var(--border);
    max-width: 190px;
    flex: none;
    padding-right: 4px;
    border-bottom: 2px solid transparent;
  }
  .term-tab-wrap.active {
    background: var(--term-bg);
    border-bottom-color: var(--accent);
  }
  .term-tab-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 100%;
    padding: 0 6px 0 10px;
    font-size: 0.8571rem;
    color: var(--muted);
    min-width: 0;
  }
  .term-tab-wrap.active .term-tab-btn {
    color: var(--text);
  }
  .tab-title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 120px;
  }
  .tab-rename-in {
    width: 120px;
    height: 22px;
    margin: 0 4px 0 6px;
    padding: 0 6px;
    font-size: 0.8571rem;
    border-radius: 3px;
    border: 1px solid var(--accent);
    background: var(--bg-deep);
    color: var(--text);
  }
  .term-tab-x {
    display: grid;
    place-items: center;
    color: var(--muted);
    width: 20px;
    height: 20px;
    border-radius: 3px;
    flex: none;
  }
  .term-tab-x:hover {
    color: var(--text);
    background: var(--surface-2);
  }
  .term-tab-acts {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  .term-act-btn {
    height: 22px;
    padding: 0 7px;
    border-radius: 3px;
    font-size: 0.7857rem;
    color: var(--text-2);
    border: 1px solid var(--border-strong);
    white-space: nowrap;
  }
  .term-act-btn:hover:not(:disabled) {
    background: var(--surface-2);
    color: var(--text);
  }
  .term-act-btn:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .term-icon-add {
    width: 24px;
    height: 24px;
    display: grid;
    place-items: center;
    border-radius: 4px;
    color: var(--text-2);
  }
  .term-icon-add:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .term-stage {
    flex: 1;
    min-height: 0;
    position: relative;
    background: var(--term-bg);
  }
  .term-pane {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
  }
  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    flex: none;
  }
  .term {
    margin: 0;
    padding: var(--panel-pad);
    flex: 1;
    min-height: 120px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    line-height: 1.55;
    white-space: pre-wrap;
    overflow: auto;
  }
  .hist-panel {
    flex: none;
  }
  .hist {
    max-height: 160px;
    overflow-y: auto;
  }
  .hist-err {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: var(--list-row-pad);
    font-size: 0.8571rem;
    color: var(--red);
    background: var(--red-bg);
    border-bottom: 1px solid var(--red-border);
  }
  .hrow {
    width: 100%;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    padding: var(--list-row-pad);
    border-bottom: 1px solid var(--border);
    text-align: left;
  }
  .hrow-btn:hover {
    background: var(--surface-hover);
  }
  .hrow:last-child {
    border-bottom: none;
  }
  .hcmd {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hrow-right {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
</style>
