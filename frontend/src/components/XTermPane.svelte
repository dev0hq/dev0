<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Terminal } from '@xterm/xterm';
  import { FitAddon } from '@xterm/addon-fit';
  import '@xterm/xterm/css/xterm.css';

  interface Props {
    dataEvent: string;
    exitEvent: string;
    onStart: (cols: number, rows: number) => Promise<void>;
    onInput: (data: string) => void;
    onResize: (cols: number, rows: number) => void;
    onClose: () => void;
    onStatus?: (state: 'connecting' | 'connected' | 'error' | 'closed') => void;
  }

  let { dataEvent, exitEvent, onStart, onInput, onResize, onClose, onStatus }: Props = $props();
  let hostEl: HTMLDivElement | undefined = $state();
  let status = $state('Connecting…');
  let term: Terminal | null = null;
  let fit: FitAddon | null = null;
  let resizeObs: ResizeObserver | null = null;
  let themeObs: MutationObserver | null = null;
  let dataDisposable: { dispose: () => void } | null = null;
  let offData: (() => void) | null = null;
  let offExit: (() => void) | null = null;
  let rafId: number | null = null;
  let lastCols = 0;
  let lastRows = 0;
  let destroyed = false;
  let started = false;
  let usedEvents = false;

  function stripControlSeqs(input: string): string {
    return input
      .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '')
      .replace(/\x1b[PX^_][\s\S]*?(?:\x1b\\|\x07)/g, '')
      .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '')
      .replace(/\x1b[@-Z\\-_]/g, '')
      .replace(/[\x00-\x1f\x7f-\x9f]/g, '');
  }

  function readTermTheme() {
    const css = getComputedStyle(document.documentElement);
    const background = css.getPropertyValue('--term-bg').trim() || '#11100e';
    const foreground = css.getPropertyValue('--term-fg').trim() || '#e6dfd3';
    const cursor = css.getPropertyValue('--accent').trim() || '#e5a93b';
    return {
      background,
      foreground,
      cursor,
      cursorAccent: background,
    };
  }

  function wailsRuntime() {
    const win = window as unknown as {
      runtime?: {
        EventsOn: (name: string, cb: (data: any) => void) => (() => void) | void;
        EventsOff: (name: string) => void;
      };
    };
    return win.runtime ?? null;
  }

  onMount(async () => {
    if (!hostEl || destroyed) return;
    term = new Terminal({
      cursorBlink: true,
      scrollback: 1000,
      fontSize: 13,
      fontFamily: 'JetBrains Mono, Cascadia Mono, Consolas, monospace',
      theme: readTermTheme(),
    });
    fit = new FitAddon();
    term.loadAddon(fit);
    term.open(hostEl);
    fit.fit();
    lastCols = term.cols;
    lastRows = term.rows;

    themeObs = new MutationObserver(() => {
      if (!destroyed && term) term.options.theme = readTermTheme();
    });
    themeObs.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-resolved-theme', 'style'],
    });

    const rt = wailsRuntime();
    if (!rt) {
      status = 'Preview mode (desktop runtime required for ConPTY / SSH PTY)';
      term.writeln('dev0 interactive shell requires the desktop executable.');
      return;
    }

    usedEvents = true;
    const maybeOffData = rt.EventsOn(dataEvent, (chunk: string) => {
      if (destroyed) return;
      term?.write(chunk);
    });
    offData = typeof maybeOffData === 'function' ? maybeOffData : null;

    const maybeOffExit = rt.EventsOn(exitEvent, (payload: { code?: number; err?: string }) => {
      if (destroyed) return;
      const cleanErr = payload?.err ? stripControlSeqs(String(payload.err)) : '';
      status = cleanErr ? `Exited: ${cleanErr}` : `Session ended (code ${payload?.code ?? 0})`;
      onStatus?.(payload?.err ? 'error' : 'closed');
      term?.writeln(`\r\n[${status}]`);
    });
    offExit = typeof maybeOffExit === 'function' ? maybeOffExit : null;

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
          onResize(term.cols, term.rows);
        }
      });
    });
    resizeObs.observe(hostEl);

    onStatus?.('connecting');
    try {
      await onStart(term.cols, term.rows);
      if (destroyed) {
        onClose();
        return;
      }
      started = true;
      status = 'Connected';
      onStatus?.('connected');
    } catch (err) {
      if (destroyed) return;
      status = `Error: ${stripControlSeqs(String(err))}`;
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
    themeObs?.disconnect();
    themeObs = null;
    dataDisposable?.dispose();
    dataDisposable = null;
    const rt = wailsRuntime();
    if (offData) {
      offData();
      offData = null;
    } else if (rt && usedEvents) {
      rt.EventsOff(dataEvent);
    }
    if (offExit) {
      offExit();
      offExit = null;
    } else if (rt && usedEvents) {
      rt.EventsOff(exitEvent);
    }
    if (started) {
      started = false;
      onClose();
    }
    term?.dispose();
    term = null;
    fit = null;
  });
</script>

<div class="xterm-wrap">
  <div class="xterm-status mono muted">{status}</div>
  <div class="xterm-host" bind:this={hostEl}></div>
</div>

<style>
  .xterm-wrap { display: flex; flex-direction: column; height: 100%; min-height: 290px; background: var(--term-bg); }
  .xterm-status { padding: 4px 10px; font-size: 12px; border-bottom: 1px solid var(--border); background: var(--bg-ctx); }
  .xterm-host { flex: 1; min-height: 260px; padding: 6px; overflow: hidden; }
</style>
