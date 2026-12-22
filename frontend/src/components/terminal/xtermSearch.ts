import type { IDecoration, IMarker, Terminal } from '@xterm/xterm';

export interface TerminalSearchMatch {
  line: number; // 0-based buffer line index
  col: number; // 0-based column index
  length: number;
}

const MAX_SEARCH_MATCHES = 2000;
const MAX_HIGHLIGHT_DECORATIONS = 160;

export function findMatchesInLines(lines: string[], query: string): TerminalSearchMatch[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [];
  const matches: TerminalSearchMatch[] = [];
  const len = needle.length;
  for (let line = 0; line < lines.length && matches.length < MAX_SEARCH_MATCHES; line++) {
    const lower = lines[line].toLowerCase();
    let idx = lower.indexOf(needle);
    while (idx !== -1 && matches.length < MAX_SEARCH_MATCHES) {
      matches.push({ line, col: idx, length: len });
      idx = lower.indexOf(needle, idx + Math.max(1, len));
    }
  }
  return matches;
}

function readHexToken(varName: string, fallback: string): string {
  if (typeof document === 'undefined') return fallback;
  const val = getComputedStyle(document.documentElement).getPropertyValue(varName).trim();
  return /^#[0-9a-fA-F]{6}$/.test(val) ? val : fallback;
}

export interface XTermSearchController {
  run: (query: string, jumpTo?: 'first' | 'next' | 'prev') => { count: number; activeIdx: number };
  clear: () => void;
  dispose: () => void;
}

export function createXTermSearchController(term: Terminal): XTermSearchController {
  let matches: TerminalSearchMatch[] = [];
  let activeIdx = -1;
  let markers: IMarker[] = [];
  let decorations: IDecoration[] = [];

  function clearDecorations() {
    for (const d of decorations) {
      try {
        d.dispose();
      } catch {
        // Ignore teardown decoration error.
      }
    }
    for (const m of markers) {
      try {
        m.dispose();
      } catch {
        // Ignore teardown marker error.
      }
    }
    decorations = [];
    markers = [];
  }

  function applyDecorations() {
    clearDecorations();
    if (matches.length === 0 || activeIdx < 0) return;

    const isLight = typeof document !== 'undefined' && document.documentElement.dataset.resolvedTheme === 'light';
    const matchBg = readHexToken('--surface-2', isLight ? '#edeae3' : '#23201c');
    const matchFg = readHexToken('--text', isLight ? '#1e1b17' : '#e6dfd3');
    const activeBg = readHexToken('--accent', isLight ? '#835714' : '#e5a93b');
    const activeFg = readHexToken('--accent-ink', isLight ? '#fcfbf8' : '#11100e');

    const buf = term.buffer.active;
    const cursorAbsY = buf.baseY + buf.cursorY;

    // Window decorations around activeIdx so huge scrollbacks stay fast.
    const half = Math.floor(MAX_HIGHLIGHT_DECORATIONS / 2);
    const start = Math.max(0, activeIdx - half);
    const end = Math.min(matches.length, start + MAX_HIGHLIGHT_DECORATIONS);

    for (let i = start; i < end; i++) {
      const hit = matches[i];
      const offset = hit.line - cursorAbsY;
      const marker = term.registerMarker(offset);
      if (!marker) continue;
      markers.push(marker);
      const isCurrent = i === activeIdx;
      const dec = term.registerDecoration({
        marker,
        x: hit.col,
        width: hit.length,
        height: 1,
        backgroundColor: isCurrent ? activeBg : matchBg,
        foregroundColor: isCurrent ? activeFg : matchFg,
        layer: 'top',
      });
      if (dec) decorations.push(dec);
    }
  }

  function run(query: string, jumpTo: 'first' | 'next' | 'prev' = 'first') {
    const buf = term.buffer.active;
    const lines: string[] = [];
    for (let i = 0; i < buf.length; i++) {
      lines.push(buf.getLine(i)?.translateToString(true) ?? '');
    }
    matches = findMatchesInLines(lines, query);
    if (matches.length === 0) {
      activeIdx = -1;
      clearDecorations();
      term.clearSelection();
      return { count: 0, activeIdx: -1 };
    }
    if (jumpTo === 'next') {
      activeIdx = activeIdx < 0 ? 0 : (activeIdx + 1) % matches.length;
    } else if (jumpTo === 'prev') {
      activeIdx = activeIdx <= 0 ? matches.length - 1 : activeIdx - 1;
    } else {
      activeIdx = matches.length - 1;
    }

    const active = matches[activeIdx];
    applyDecorations();
    term.scrollToLine(Math.max(0, active.line - Math.floor(term.rows / 3)));
    term.select(active.col, active.line, active.length);
    return { count: matches.length, activeIdx };
  }

  function clear() {
    matches = [];
    activeIdx = -1;
    clearDecorations();
    term.clearSelection();
  }

  return {
    run,
    clear,
    dispose: clearDecorations,
  };
}
