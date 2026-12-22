<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Terminal, type IDisposable } from '@xterm/xterm';
  import { FitAddon } from '@xterm/addon-fit';
  import '@xterm/xterm/css/xterm.css';
  import XTermToolbar from './terminal/XTermToolbar.svelte';
  import { readTermThemeSpec, subscribeTheme, syncSharedThemeKey } from './terminal/xtermHelpers';
  import { registerTerminalLinkProvider, resolveTerminalFileDir } from './terminal/xtermLinks';
  import { registerTerminalOscHandlers, type Osc133CommandState } from './terminal/xtermOsc';
  import { createXTermSearchController, type XTermSearchController } from './terminal/xtermSearch';
  import { connectXTermTransport, type XTermTransportHandle } from './terminal/xtermTransport';
  import { copyText } from '../lib/ui';
  import { coreApi, runtimeApi } from '../lib/coreApi';
  import { isDesktop } from '../lib/invoke';

  interface Props {
    dataEvent: string;
    exitEvent: string;
    streamName?: string;
    streamOpen?: Record<string, unknown>;
    workDir?: string;
    active?: boolean;
    fontSize?: number;
    clearSeq?: number;
    findSeq?: number;
    onStart: (cols: number, rows: number) => Promise<void>;
    onInput: (data: string) => void;
    onResize: (cols: number, rows: number) => void;
    onClose: () => void;
    onReconnect?: () => void;
    onStreamError?: (message: string) => void;
    onStatus?: (state: 'connecting' | 'connected' | 'error' | 'closed') => void;
    onOpenUrl?: (url: string, kind: 'url' | 'test-domain') => void;
    onOpenFile?: (filePath: string, line: number, col?: number) => void;
    onCwdChange?: (cwd: string, basename: string) => void;
    onCommandState?: (state: Osc133CommandState, exitCode: number | null) => void;
  }

  let {
    dataEvent,
    exitEvent,
    streamName = '',
    streamOpen,
    workDir = '.',
    active = true,
    fontSize = 13,
    clearSeq = 0,
    findSeq = 0,
    onStart,
    onInput,
    onResize,
    onClose,
    onReconnect,
    onStreamError,
    onStatus,
    onOpenUrl,
    onOpenFile,
    onCwdChange,
    onCommandState,
  }: Props = $props();

  let hostEl: HTMLDivElement | undefined = $state();
  let status = $state('Connecting…');
  let connState = $state<'connecting' | 'connected' | 'error' | 'closed'>('connecting');
  let dims = $state('');
  let fontZoomOffset = $state(0);
  const termFontSize = $derived(Math.min(20, Math.max(11, fontSize + fontZoomOffset)));
  let searchOpen = $state(false);
  let searchQuery = $state('');
  let searchMatchCount = $state(0);
  let searchIdx = $state(-1);
  let searchInputEl: HTMLInputElement | undefined = $state();
  let lastAppliedFontSize = 0;
  let lastClearSeq = 0;
  let lastFindSeq = 0;
  let term: Terminal | null = null;
  let fit: FitAddon | null = null;
  let transport: XTermTransportHandle | null = null;
  let searchCtrl: XTermSearchController | null = null;
  let linkDisposable: IDisposable | null = null;
  let disposeOsc: (() => void) | null = null;
  let resizeObs: ResizeObserver | null = null;
  let unsubscribeTheme: (() => void) | null = null;
  let lastThemeKey = '';
  let rafId: number | null = null;
  let lastCols = 0;
  let lastRows = 0;
  let destroyed = false;

  function runBufferSearch(query: string, jumpTo: 'first' | 'next' | 'prev' = 'first') {
    if (!searchCtrl) return;
    const res = searchCtrl.run(query, jumpTo);
    searchMatchCount = res.count;
    searchIdx = res.activeIdx;
  }

  function openSearchBar() {
    searchOpen = true;
    queueMicrotask(() => {
      searchInputEl?.focus();
      searchInputEl?.select();
    });
  }

  function closeSearchBar() {
    searchOpen = false;
    searchCtrl?.clear();
    searchMatchCount = 0;
    searchIdx = -1;
    term?.focus();
  }

  function applyZoom(delta: number) {
    fontZoomOffset = Math.min(20, Math.max(11, termFontSize + delta)) - fontSize;
  }

  async function pasteFromClipboard() {
    let text = '';
    try {
      text = await navigator.clipboard.readText();
    } catch {
      if (coreApi.isDesktop()) text = await coreApi.getClipboardText();
    }
    if (text) transport?.sendData(text);
  }

  async function copySelectionOrNotify(): Promise<boolean> {
    const sel = term?.getSelection() ?? '';
    return sel ? copyText(sel) : false;
  }

  function handleCustomKey(e: KeyboardEvent): boolean {
    if (e.type !== 'keydown') return true;
    const ctrl = e.ctrlKey || e.metaKey;
    const key = e.key.toLowerCase();
    if (ctrl && e.key === 'Tab') return false;
    if (ctrl && e.shiftKey && (key === 't' || e.key === '\\' || e.key === '|')) return false;
    if (ctrl && !e.shiftKey && key === 'w') return false;
    if (e.altKey && !ctrl && !e.shiftKey && e.key >= '1' && e.key <= '9') return false;
    if (ctrl && e.shiftKey && key === 'c') {
      void copySelectionOrNotify();
      return false;
    }
    if (ctrl && e.shiftKey && key === 'v') {
      void pasteFromClipboard();
      return false;
    }
    if (ctrl && (e.key === '=' || e.key === '+')) {
      e.preventDefault();
      applyZoom(1);
      return false;
    }
    if (ctrl && e.key === '-') {
      e.preventDefault();
      applyZoom(-1);
      return false;
    }
    if (ctrl && !e.shiftKey && key === 'f') {
      e.preventDefault();
      openSearchBar();
      return false;
    }
    if (ctrl && e.shiftKey && key === 'k') {
      e.preventDefault();
      term?.clear();
      return false;
    }
    if (ctrl && e.key === '0') {
      e.preventDefault();
      fontZoomOffset = 0;
      return false;
    }
    return true;
  }

  $effect(() => {
    const target = termFontSize;
    if (!term || target === lastAppliedFontSize) return;
    lastAppliedFontSize = target;
    term.options.fontSize = target;
    fit?.fit();
    dims = `${term.cols}×${term.rows}`;
    transport?.sendResize(term.cols, term.rows);
  });

  $effect(() => {
    if (clearSeq > 0 && clearSeq !== lastClearSeq) {
      lastClearSeq = clearSeq;
      term?.clear();
    }
  });

  $effect(() => {
    if (findSeq > 0 && findSeq !== lastFindSeq) {
      lastFindSeq = findSeq;
      openSearchBar();
    }
  });

  $effect(() => {
    if (term) term.options.cursorBlink = active;
    if (active && term && hostEl && hostEl.clientWidth > 0 && hostEl.clientHeight > 0) {
      queueMicrotask(() => {
        if (destroyed || !term || !fit) return;
        fit.fit();
        dims = `${term.cols}×${term.rows}`;
        term.focus();
      });
    }
  });

  onMount(() => {
    if (!hostEl || destroyed) return;
    const initialTheme = readTermThemeSpec();
    lastThemeKey = initialTheme.key;
    syncSharedThemeKey(initialTheme.key);
    term = new Terminal({
      cursorBlink: active,
      scrollback: 5000,
      fontSize: fontSize + fontZoomOffset,
      fontFamily:
        getComputedStyle(document.documentElement).getPropertyValue('--font-mono').trim() ||
        'JetBrains Mono, Cascadia Mono, Consolas, monospace',
      theme: initialTheme.theme,
    });
    fit = new FitAddon();
    term.loadAddon(fit);
    term.open(hostEl);
    fit.fit();
    lastCols = term.cols;
    lastRows = term.rows;
    dims = `${term.cols}×${term.rows}`;
    if (active) term.focus();

    searchCtrl = createXTermSearchController(term);
    linkDisposable = registerTerminalLinkProvider(term, {
      onOpenUrl: (url, kind) => {
        if (onOpenUrl) onOpenUrl(url, kind);
        else void coreApi.openURL(url);
      },
      onOpenFile: (filePath, line, col) => {
        if (onOpenFile) onOpenFile(filePath, line, col);
        else void runtimeApi.openInEditor(resolveTerminalFileDir(filePath, workDir));
      },
    });
    disposeOsc = registerTerminalOscHandlers(term, {
      onCwdChange: (cwd, basename) => onCwdChange?.(cwd, basename),
      onCommandState: (st, exitCode) => onCommandState?.(st, exitCode),
    });

    term.attachCustomKeyEventHandler(handleCustomKey);
    unsubscribeTheme = subscribeTheme((next) => {
      if (destroyed || !term || next.key === lastThemeKey) return;
      lastThemeKey = next.key;
      term.options.theme = next.theme;
    });

    if (!isDesktop()) {
      status = 'Preview mode (desktop runtime required for ConPTY / SSH PTY)';
      term.writeln('dev0 interactive shell requires the desktop executable.');
      return;
    }

    transport = connectXTermTransport({
      term,
      streamName,
      streamOpen,
      dataEvent,
      exitEvent,
      onStart,
      onInput,
      onResize,
      onClose,
      onStreamError,
      onStateChange: (nextState, statusText) => {
        if (destroyed) return;
        connState = nextState;
        status = statusText;
        onStatus?.(nextState);
      },
    });

    resizeObs = new ResizeObserver(() => {
      if (destroyed || rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        if (destroyed || !fit || !term || !hostEl || hostEl.clientWidth === 0 || hostEl.clientHeight === 0) return;
        fit.fit();
        if (term.cols !== lastCols || term.rows !== lastRows) {
          lastCols = term.cols;
          lastRows = term.rows;
          dims = `${term.cols}×${term.rows}`;
          transport?.sendResize(term.cols, term.rows);
        }
      });
    });
    resizeObs.observe(hostEl);
  });

  onDestroy(() => {
    destroyed = true;
    if (rafId !== null) cancelAnimationFrame(rafId);
    searchCtrl?.dispose();
    linkDisposable?.dispose();
    disposeOsc?.();
    resizeObs?.disconnect();
    unsubscribeTheme?.();
    transport?.dispose();
    term?.dispose();
    term = null;
    fit = null;
  });
</script>

<div class="xterm-wrap">
  <XTermToolbar
    {status}
    {connState}
    {dims}
    {searchOpen}
    {searchQuery}
    {searchMatchCount}
    {searchIdx}
    bind:searchInputEl
    canReconnect={connState === 'error' || connState === 'closed'}
    onCopy={() => void copySelectionOrNotify()}
    onPaste={() => void pasteFromClipboard()}
    onOpenSearch={openSearchBar}
    onCloseSearch={closeSearchBar}
    onClear={() => term?.clear()}
    {onReconnect}
    onSearchQueryChange={(val) => (searchQuery = val)}
    onRunSearch={runBufferSearch}
  />
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions, a11y_click_events_have_key_events -->
  <div
    class="xterm-host"
    role="region"
    aria-label="Terminal output"
    bind:this={hostEl}
    onclick={() => term?.focus()}
    oncontextmenu={(e) => {
      e.preventDefault();
      if (term?.hasSelection()) void copySelectionOrNotify();
      else void pasteFromClipboard();
    }}
  ></div>
</div>

<style>
  .xterm-wrap {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 150px;
    background: var(--term-bg);
  }
  .xterm-host {
    flex: 1;
    min-height: 120px;
    padding: 6px;
    overflow: hidden;
  }
</style>
