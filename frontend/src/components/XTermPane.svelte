<script lang="ts" module>
  import type { ITheme } from '@xterm/xterm';

  const textEncoder = new TextEncoder();
  const textDecoder = new TextDecoder();

  interface TermThemeSpec {
    key: string;
    theme: ITheme;
  }

  function readTermThemeSpec(): TermThemeSpec {
    const css = getComputedStyle(document.documentElement);
    const isLight = document.documentElement.dataset.resolvedTheme === 'light';
    const background = css.getPropertyValue('--term-bg').trim() || (isLight ? '#f7f4ee' : '#11100e');
    const foreground = css.getPropertyValue('--term-fg').trim() || (isLight ? '#1e1b17' : '#e6dfd3');
    const cursor = css.getPropertyValue('--accent').trim() || (isLight ? '#835714' : '#e5a93b');
    const key = `${isLight ? 'light' : 'dark'}|${background}|${foreground}|${cursor}`;
    const ansi = isLight
      ? {
          selectionBackground: 'rgba(131, 87, 20, 0.22)',
          black: '#1e1b17',
          red: '#a82824',
          green: '#176659',
          yellow: '#8a5a0a',
          blue: '#1f4e8c',
          magenta: '#7c326e',
          cyan: '#0e6a73',
          white: '#5c554b',
          brightBlack: '#6f675c',
          brightRed: '#c0322d',
          brightGreen: '#1e7d6d',
          brightYellow: '#9e680c',
          brightBlue: '#2860a8',
          brightMagenta: '#943d84',
          brightCyan: '#14828d',
          brightWhite: '#1a1815',
        }
      : {
          selectionBackground: 'rgba(229, 169, 59, 0.26)',
          black: '#292520',
          red: '#f0736f',
          green: '#57b8a8',
          yellow: '#e5a93b',
          blue: '#79a8e8',
          magenta: '#cfa0d6',
          cyan: '#6dc5cf',
          white: '#d6cfc4',
          brightBlack: '#7d7468',
          brightRed: '#f89390',
          brightGreen: '#78cebf',
          brightYellow: '#f4ce82',
          brightBlue: '#9bc0f0',
          brightMagenta: '#e0bce5',
          brightCyan: '#8ed8e0',
          brightWhite: '#f2ede4',
        };
    return {
      key,
      theme: {
        background,
        foreground,
        cursor,
        cursorAccent: background,
        ...ansi,
      },
    };
  }

  type ThemeListener = (spec: TermThemeSpec) => void;
  const themeListeners = new Set<ThemeListener>();
  let sharedThemeObs: MutationObserver | null = null;
  let lastSharedThemeKey = '';

  function syncSharedThemeKey(key: string) {
    lastSharedThemeKey = key;
  }

  function subscribeTheme(listener: ThemeListener): () => void {
    themeListeners.add(listener);
    if (!sharedThemeObs && typeof MutationObserver !== 'undefined') {
      sharedThemeObs = new MutationObserver(() => {
        const next = readTermThemeSpec();
        if (next.key === lastSharedThemeKey) return;
        lastSharedThemeKey = next.key;
        for (const fn of themeListeners) fn(next);
      });
      sharedThemeObs.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['data-resolved-theme', 'style'],
      });
    }
    return () => {
      themeListeners.delete(listener);
      if (themeListeners.size === 0 && sharedThemeObs) {
        sharedThemeObs.disconnect();
        sharedThemeObs = null;
        lastSharedThemeKey = '';
      }
    };
  }
</script>

<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events, Stream, type WailsSocket } from '@wailsio/runtime';
  import { Terminal } from '@xterm/xterm';
  import { FitAddon } from '@xterm/addon-fit';
  import '@xterm/xterm/css/xterm.css';
  import { copyText } from '../lib/ui';
  import { coreApi } from '../lib/coreApi';
  import { isDesktop } from '../lib/invoke';

  const FRAME_DATA = 0x00;
  const FRAME_CTRL = 0x01;

  interface Props {
    dataEvent: string;
    exitEvent: string;
    streamName?: string;
    streamOpen?: Record<string, unknown>;
    active?: boolean;
    fontSize?: number;
    onStart: (cols: number, rows: number) => Promise<void>;
    onInput: (data: string) => void;
    onResize: (cols: number, rows: number) => void;
    onClose: () => void;
    onReconnect?: () => void;
    onStreamError?: (message: string) => void;
    onStatus?: (state: 'connecting' | 'connected' | 'error' | 'closed') => void;
  }

  let {
    dataEvent,
    exitEvent,
    streamName = '',
    streamOpen,
    active = true,
    fontSize = 13,
    onStart,
    onInput,
    onResize,
    onClose,
    onReconnect,
    onStreamError,
    onStatus,
  }: Props = $props();

  let hostEl: HTMLDivElement | undefined = $state();
  let status = $state('Connecting…');
  let connState = $state<'connecting' | 'connected' | 'error' | 'closed'>('connecting');
  let dims = $state('');
  let fontZoomOffset = $state(0);
  const termFontSize = $derived(Math.min(20, Math.max(11, fontSize + fontZoomOffset)));
  let searchOpen = $state(false);
  let searchQuery = $state('');
  let searchMatches = $state.raw<number[]>([]);
  let searchIdx = $state(-1);
  let searchInputEl: HTMLInputElement | undefined = $state();
  let lastAppliedFontSize = 0;
  let term: Terminal | null = null;
  let fit: FitAddon | null = null;
  let resizeObs: ResizeObserver | null = null;
  let unsubscribeTheme: (() => void) | null = null;
  let lastThemeKey = '';
  let dataDisposable: { dispose: () => void } | null = null;
  let offData: (() => void) | null = null;
  let offExit: (() => void) | null = null;
  let socket: WailsSocket | WebSocket | null = null;
  let rafId: number | null = null;
  let lastCols = 0;
  let lastRows = 0;
  let destroyed = false;
  let started = false;
  let usedEvents = false;
  let usedStream = false;

  function encodeFrame(tag: number, payload: Uint8Array): Uint8Array {
    const out = new Uint8Array(1 + payload.byteLength);
    out[0] = tag;
    out.set(payload, 1);
    return out;
  }

  function sendCtrl(msg: Record<string, unknown>) {
    if (!socket || socket.readyState !== socket.OPEN) return;
    socket.send(encodeFrame(FRAME_CTRL, textEncoder.encode(JSON.stringify(msg))));
  }

  function stripControlSeqs(input: string): string {
    /* eslint-disable no-control-regex */
    return input
      .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '')
      .replace(/\x1b[PX^_][\s\S]*?(?:\x1b\\|\x07)/g, '')
      .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '')
      .replace(/\x1b[@-Z\\-_]/g, '')
      .replace(/[\x00-\x1f\x7f-\x9f]/g, '');
    /* eslint-enable no-control-regex */
  }

  function runBufferSearch(query: string, jumpTo: 'first' | 'next' | 'prev' = 'first') {
    if (!term) return;
    const needle = query.trim().toLowerCase();
    if (!needle) {
      searchMatches = [];
      searchIdx = -1;
      return;
    }
    const buf = term.buffer.active;
    const hits: number[] = [];
    for (let i = 0; i < buf.length; i++) {
      const line = buf.getLine(i)?.translateToString(true) ?? '';
      if (line.toLowerCase().includes(needle)) hits.push(i);
    }
    searchMatches = hits;
    if (hits.length === 0) {
      searchIdx = -1;
      return;
    }
    if (jumpTo === 'next') {
      searchIdx = searchIdx < 0 ? 0 : (searchIdx + 1) % hits.length;
    } else if (jumpTo === 'prev') {
      searchIdx = searchIdx <= 0 ? hits.length - 1 : searchIdx - 1;
    } else {
      searchIdx = hits.length - 1;
    }
    term.scrollToLine(hits[searchIdx]);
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
    term?.focus();
  }

  function applyZoom(delta: number) {
    const nextSize = Math.min(20, Math.max(11, termFontSize + delta));
    fontZoomOffset = nextSize - fontSize;
  }

  $effect(() => {
    const target = termFontSize;
    if (!term || target === lastAppliedFontSize) return;
    lastAppliedFontSize = target;
    term.options.fontSize = target;
    fit?.fit();
    dims = `${term.cols}×${term.rows}`;
    if (usedStream && socket && socket.readyState === socket.OPEN) {
      sendCtrl({ type: 'resize', cols: term.cols, rows: term.rows });
    } else if (usedEvents) {
      onResize(term.cols, term.rows);
    }
  });

  async function pasteFromClipboard() {
    let text = '';
    try {
      text = await navigator.clipboard.readText();
    } catch {
      if (coreApi.isDesktop()) {
        text = await coreApi.getClipboardText();
      }
    }
    if (!text) return;
    if (usedStream && socket && socket.readyState === socket.OPEN) {
      socket.send(encodeFrame(FRAME_DATA, textEncoder.encode(text)));
    } else if (usedEvents) {
      onInput(text);
    }
  }

  async function copySelectionOrNotify(): Promise<boolean> {
    const sel = term?.getSelection() ?? '';
    if (!sel) return false;
    return copyText(sel);
  }

  function clearScreen() {
    term?.clear();
  }

  function focusTerm() {
    term?.focus();
  }

  $effect(() => {
    if (term) {
      term.options.cursorBlink = active;
    }
    if (active && term && hostEl && hostEl.clientWidth > 0 && hostEl.clientHeight > 0) {
      queueMicrotask(() => {
        if (destroyed || !term || !fit) return;
        fit.fit();
        dims = `${term.cols}×${term.rows}`;
        term.focus();
      });
    }
  });

  function hasDesktopRuntime(): boolean {
    return isDesktop();
  }

  onMount(async () => {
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

    term.attachCustomKeyEventHandler((e) => {
      if (e.type !== 'keydown') return true;
      const ctrl = e.ctrlKey || e.metaKey;
      if (ctrl && e.shiftKey && e.key.toLowerCase() === 'c') {
        void copySelectionOrNotify();
        return false;
      }
      if (ctrl && e.shiftKey && e.key.toLowerCase() === 'v') {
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
      if (ctrl && !e.shiftKey && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        openSearchBar();
        return false;
      }
      if (ctrl && e.key === '0') {
        e.preventDefault();
        fontZoomOffset = 0;
        return false;
      }
      return true;
    });

    unsubscribeTheme = subscribeTheme((next) => {
      if (destroyed || !term || next.key === lastThemeKey) return;
      lastThemeKey = next.key;
      term.options.theme = next.theme;
    });

    if (!hasDesktopRuntime()) {
      status = 'Preview mode (desktop runtime required for ConPTY / SSH PTY)';
      term.writeln('dev0 interactive shell requires the desktop executable.');
      return;
    }

    onStatus?.('connecting');

    if (streamName && streamOpen) {
      usedStream = true;
      const ws = Stream(streamName);
      ws.binaryType = 'arraybuffer';
      socket = ws;

      ws.onopen = () => {
        if (destroyed || !term) {
          ws.close();
          return;
        }
        sendCtrl({ type: 'open', ...streamOpen, cols: term.cols, rows: term.rows });
      };

      ws.onmessage = (ev) => {
        if (destroyed || !(ev.data instanceof ArrayBuffer)) return;
        const bytes = new Uint8Array(ev.data);
        if (bytes.byteLength === 0) return;
        if (bytes[0] === FRAME_DATA) {
          term?.write(bytes.subarray(1));
          return;
        }
        if (bytes[0] === FRAME_CTRL) {
          let ctrl: { type?: string; code?: number; message?: string };
          try {
            ctrl = JSON.parse(textDecoder.decode(bytes.subarray(1)));
          } catch {
            return;
          }
          if (ctrl.type === 'ready') {
            started = true;
            status = 'Connected';
            connState = 'connected';
            onStatus?.('connected');
          } else if (ctrl.type === 'exit') {
            started = false;
            const cleanErr = ctrl.message ? stripControlSeqs(ctrl.message) : '';
            status = cleanErr ? `Exited: ${cleanErr}` : `Session ended (code ${ctrl.code ?? 0})`;
            connState = ctrl.message ? 'error' : 'closed';
            onStatus?.(connState);
            term?.writeln(`\r\n[${status}]`);
          } else if (ctrl.type === 'error') {
            started = false;
            const rawMsg = ctrl.message || 'stream error';
            if (onStreamError) onStreamError(rawMsg);
            status = `Error: ${stripControlSeqs(rawMsg)}`;
            connState = 'error';
            onStatus?.('error');
            term?.writeln(status);
          }
        }
      };

      ws.onerror = () => {
        if (destroyed) return;
        if (!started) {
          status = 'Stream connection error';
          connState = 'error';
          onStatus?.('error');
        }
      };

      dataDisposable = term.onData((data) => {
        if (!destroyed && socket && socket.readyState === socket.OPEN) {
          socket.send(encodeFrame(FRAME_DATA, textEncoder.encode(data)));
        }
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
            sendCtrl({ type: 'resize', cols: term.cols, rows: term.rows });
          }
        });
      });
      resizeObs.observe(hostEl);
      return;
    }

    usedEvents = true;
    offData = Events.On(dataEvent, (event) => {
      if (destroyed) return;
      const chunk = typeof event.data === 'string' ? event.data : String(event.data ?? '');
      term?.write(chunk);
    });

    offExit = Events.On(exitEvent, (event) => {
      if (destroyed) return;
      const payload = (event.data ?? {}) as { code?: number; err?: string };
      const cleanErr = payload?.err ? stripControlSeqs(String(payload.err)) : '';
      status = cleanErr ? `Exited: ${cleanErr}` : `Session ended (code ${payload?.code ?? 0})`;
      connState = payload?.err ? 'error' : 'closed';
      onStatus?.(connState);
      term?.writeln(`\r\n[${status}]`);
    });

    dataDisposable = term.onData((data) => {
      if (!destroyed) onInput(data);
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
          onResize(term.cols, term.rows);
        }
      });
    });
    resizeObs.observe(hostEl);

    try {
      await onStart(term.cols, term.rows);
      if (destroyed) {
        onClose();
        return;
      }
      started = true;
      status = 'Connected';
      connState = 'connected';
      onStatus?.('connected');
    } catch (err) {
      if (destroyed) return;
      status = `Error: ${stripControlSeqs(String(err))}`;
      connState = 'error';
      onStatus?.('error');
      term?.writeln(status);
    }
  });

  onDestroy(() => {
    destroyed = true;
    if (rafId !== null) {
      cancelAnimationFrame(rafId);
      rafId = null;
    }
    resizeObs?.disconnect();
    resizeObs = null;
    unsubscribeTheme?.();
    unsubscribeTheme = null;
    dataDisposable?.dispose();
    dataDisposable = null;
    if (usedStream && socket) {
      try {
        if (socket.readyState === socket.OPEN) {
          sendCtrl({ type: 'close' });
        }
        socket.close();
      } catch {
        // Ignore teardown socket errors.
      }
      socket = null;
    }
    if (offData) {
      offData();
      offData = null;
    } else if (usedEvents) {
      Events.Off(dataEvent);
    }
    if (offExit) {
      offExit();
      offExit = null;
    } else if (usedEvents) {
      Events.Off(exitEvent);
    }
    if (started && !usedStream) {
      started = false;
      onClose();
    }
    term?.dispose();
    term = null;
    fit = null;
  });
</script>

<div class="xterm-wrap">
  <div class="xterm-status mono muted">
    <span class="st-text" class:st-ok={connState === 'connected'} class:st-err={connState === 'error'}>{status}</span>
    <div class="st-right">
      {#if dims}<span class="dims">{dims}</span>{/if}
      <button
        class="st-btn"
        type="button"
        title="Copy selection (Ctrl+Shift+C)"
        onclick={() => void copySelectionOrNotify()}
      >
        Copy
      </button>
      <button
        class="st-btn"
        type="button"
        title="Paste clipboard (Ctrl+Shift+V)"
        onclick={() => void pasteFromClipboard()}
      >
        Paste
      </button>
      <button class="st-btn" type="button" title="Find in buffer (Ctrl+F)" onclick={openSearchBar}>Find</button>
      <button class="st-btn" type="button" title="Clear screen" onclick={clearScreen}>Clear</button>
      {#if (connState === 'error' || connState === 'closed') && onReconnect}
        <button class="st-btn reconnect" type="button" onclick={onReconnect}>Reconnect</button>
      {/if}
    </div>
  </div>
  {#if searchOpen}
    <div class="xterm-search">
      <input
        bind:this={searchInputEl}
        type="search"
        aria-label="Search terminal output"
        placeholder="Search scrollback…"
        bind:value={searchQuery}
        oninput={() => runBufferSearch(searchQuery, 'first')}
        onkeydown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            runBufferSearch(searchQuery, e.shiftKey ? 'prev' : 'next');
          } else if (e.key === 'Escape') {
            e.preventDefault();
            closeSearchBar();
          }
        }}
      />
      <span class="mono muted search-count">
        {searchMatches.length === 0 ? (searchQuery ? '0' : '') : `${searchIdx + 1}/${searchMatches.length}`}
      </span>
      <button class="st-btn" type="button" onclick={() => runBufferSearch(searchQuery, 'prev')}>Prev</button>
      <button class="st-btn" type="button" onclick={() => runBufferSearch(searchQuery, 'next')}>Next</button>
      <button class="st-btn" type="button" onclick={closeSearchBar}>Close</button>
    </div>
  {/if}
  <!-- svelte-ignore a11y_no_static_element_interactions, a11y_click_events_have_key_events -->
  <div
    class="xterm-host"
    bind:this={hostEl}
    onclick={focusTerm}
    oncontextmenu={(e) => {
      e.preventDefault();
      if (term?.hasSelection()) {
        void copySelectionOrNotify();
      } else {
        void pasteFromClipboard();
      }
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
  .xterm-status {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 3px 10px;
    font-size: 0.7857rem;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .st-text {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .st-ok {
    color: var(--teal);
  }
  .st-err {
    color: var(--red);
  }
  .st-right {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
  .dims {
    opacity: 0.75;
    padding-right: 4px;
  }
  .st-btn {
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    border: 1px solid transparent;
    color: var(--muted);
    font-family: var(--font-mono);
    font-size: 0.7857rem;
  }
  .st-btn:hover,
  .st-btn:focus-visible {
    background: var(--surface-2);
    color: var(--text);
    border-color: var(--border-strong);
  }
  .st-btn.reconnect {
    color: var(--accent);
    border-color: var(--accent-border);
    background: var(--accent-bg);
  }
  .xterm-host {
    flex: 1;
    min-height: 120px;
    padding: 6px;
    overflow: hidden;
  }
  .xterm-search {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
  }
  .xterm-search input {
    flex: 1;
    min-width: 120px;
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg);
    font-size: 0.8571rem;
  }
  .search-count {
    font-size: 0.7857rem;
    min-width: 34px;
    text-align: right;
  }
</style>
