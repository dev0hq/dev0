<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events, Stream, type WailsSocket } from '@wailsio/runtime';
  import { Terminal } from '@xterm/xterm';
  import { FitAddon } from '@xterm/addon-fit';
  import '@xterm/xterm/css/xterm.css';
  import XTermToolbar from './terminal/XTermToolbar.svelte';
  import {
    encodeFrame,
    findBufferMatches,
    FRAME_CTRL,
    FRAME_DATA,
    readTermThemeSpec,
    stripControlSeqs,
    subscribeTheme,
    syncSharedThemeKey,
    textDecoder,
    textEncoder,
  } from './terminal/xtermHelpers';
  import { copyText } from '../lib/ui';
  import { coreApi } from '../lib/coreApi';
  import { isDesktop } from '../lib/invoke';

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

  function sendCtrl(msg: Record<string, unknown>) {
    if (!socket || socket.readyState !== socket.OPEN) return;
    socket.send(encodeFrame(FRAME_CTRL, textEncoder.encode(JSON.stringify(msg))));
  }

  function runBufferSearch(query: string, jumpTo: 'first' | 'next' | 'prev' = 'first') {
    if (!term) return;
    const hits = findBufferMatches(term, query);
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

  function observeResize(onChanged: (cols: number, rows: number) => void) {
    if (!hostEl) return;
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
          onChanged(term.cols, term.rows);
        }
      });
    });
    resizeObs.observe(hostEl);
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
      if (ctrl && e.shiftKey && e.key.toLowerCase() === 'k') {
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
    });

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
        if (destroyed || started) return;
        status = 'Stream connection error';
        connState = 'error';
        onStatus?.('error');
      };

      dataDisposable = term.onData((data) => {
        if (!destroyed && socket && socket.readyState === socket.OPEN) {
          socket.send(encodeFrame(FRAME_DATA, textEncoder.encode(data)));
        }
      });

      observeResize((cols, rows) => sendCtrl({ type: 'resize', cols, rows }));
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

    observeResize((cols, rows) => onResize(cols, rows));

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
        if (socket.readyState === socket.OPEN) sendCtrl({ type: 'close' });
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
  <XTermToolbar
    {status}
    {connState}
    {dims}
    {searchOpen}
    {searchQuery}
    searchMatchCount={searchMatches.length}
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
  .xterm-host {
    flex: 1;
    min-height: 120px;
    padding: 6px;
    overflow: hidden;
  }
</style>
